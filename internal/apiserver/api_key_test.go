package apiserver

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/apikeys"
	"k8s.io/client-go/kubernetes/fake"
)

func newTestKeyStore(t *testing.T) (*apikeys.Store, *fake.Clientset) {
	t.Helper()
	client := fake.NewSimpleClientset()
	return apikeys.NewStore(client, "test-ns"), client
}

func createTestKey(t *testing.T, store *apikeys.Store, owner, email, name string, scope apikeys.Scope, days int) *apikeys.Key {
	t.Helper()
	key, err := store.Create(nil, owner, email, name, scope, time.Now().UTC().Add(time.Duration(days)*24*time.Hour), name)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return key
}

func TestAPIKeyAuthenticatorNotApplicable(t *testing.T) {
	store, _ := newTestKeyStore(t)
	auth := NewAPIKeyAuthenticator(store, nil, nil)

	// No Authorization header
	req := httptest.NewRequest("GET", "/test", nil)
	_, err := auth.Auth(req)
	if !errors.Is(err, ErrNotApplicable) {
		t.Errorf("no header: error = %v, want ErrNotApplicable", err)
	}

	// Non-Bearer Authorization
	req.Header.Set("Authorization", "Token abc123")
	_, err = auth.Auth(req)
	if !errors.Is(err, ErrNotApplicable) {
		t.Errorf("non-bearer: error = %v, want ErrNotApplicable", err)
	}

	// Bearer but not ahk_
	req.Header.Set("Authorization", "Bearer eyJhbGciOiJIUzI1NiJ9.test")
	_, err = auth.Auth(req)
	if !errors.Is(err, ErrNotApplicable) {
		t.Errorf("non-ahk: error = %v, want ErrNotApplicable", err)
	}
}

func TestAPIKeyAuthenticatorInvalidKey(t *testing.T) {
	store, _ := newTestKeyStore(t)
	auth := NewAPIKeyAuthenticator(store, nil, nil)

	// Malformed ahk_ key
	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer ahk_invalid")
	_, err := auth.Auth(req)
	if errors.Is(err, ErrNotApplicable) {
		t.Error("malformed ahk_ should NOT be ErrNotApplicable (terminal failure)")
	}
	if err == nil {
		t.Error("malformed ahk_ should return error")
	}

	// Nonexistent key ID
	req.Header.Set("Authorization", "Bearer ahk_"+strings.Repeat("A", 16)+"_"+strings.Repeat("B", 43))
	_, err = auth.Auth(req)
	if errors.Is(err, ErrNotApplicable) {
		t.Error("unknown key should NOT be ErrNotApplicable (terminal failure)")
	}
}

func TestAPIKeyAuthenticatorValidKey(t *testing.T) {
	store, _ := newTestKeyStore(t)
	key := createTestKey(t, store, "local:alice", "alice@example.com", "Alice", apikeys.ScopeFull, 30)

	auth := NewAPIKeyAuthenticator(store, nil, nil)
	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer "+key.Key)

	id, err := auth.Auth(req)
	if err != nil {
		t.Fatalf("Auth: %v", err)
	}
	if id.Subject != "local:alice" {
		t.Errorf("Subject = %q, want %q", id.Subject, "local:alice")
	}
	if id.Via != "api-key" {
		t.Errorf("Via = %q, want %q", id.Via, "api-key")
	}
	if id.APIKeyScope != "full" {
		t.Errorf("APIKeyScope = %q, want %q", id.APIKeyScope, "full")
	}
}

func TestAPIKeyAuthenticatorRoleLocal(t *testing.T) {
	store, _ := newTestKeyStore(t)

	// Fake local auth that resolves alice as admin
	fakeLocal := &fakeLocalAuth{
		role:  "admin",
		known: true,
	}
	auth := NewAPIKeyAuthenticator(store, fakeLocal, nil)

	key := createTestKey(t, store, "local:alice", "", "", apikeys.ScopeFull, 30)
	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer "+key.Key)

	id, err := auth.Auth(req)
	if err != nil {
		t.Fatalf("Auth: %v", err)
	}
	if id.Role != "admin" {
		t.Errorf("Role = %q, want %q", id.Role, "admin")
	}
}

func TestAPIKeyAuthenticatorRoleProxy(t *testing.T) {
	store, _ := newTestKeyStore(t)
	auth := NewAPIKeyAuthenticator(store, nil, []string{"local:admin"})

	// Non-admin user
	key := createTestKey(t, store, "local:bob", "", "", apikeys.ScopeFull, 30)
	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer "+key.Key)

	id, err := auth.Auth(req)
	if err != nil {
		t.Fatalf("Auth: %v", err)
	}
	if id.Role != "user" {
		t.Errorf("Role = %q, want %q", id.Role, "user")
	}

	// Admin user
	key2 := createTestKey(t, store, "local:admin", "", "", apikeys.ScopeFull, 30)
	req.Header.Set("Authorization", "Bearer "+key2.Key)

	id2, err := auth.Auth(req)
	if err != nil {
		t.Fatalf("Auth admin: %v", err)
	}
	if id2.Role != "admin" {
		t.Errorf("Admin Role = %q, want %q", id2.Role, "admin")
	}
}

func TestAPIKeyAuthenticatorUnknownOwner(t *testing.T) {
	store, _ := newTestKeyStore(t)

	// Local auth that says owner is unknown
	fakeLocal := &fakeLocalAuth{
		role:  "",
		known: false,
	}
	auth := NewAPIKeyAuthenticator(store, fakeLocal, nil)

	key := createTestKey(t, store, "local:deleted", "", "", apikeys.ScopeFull, 30)
	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer "+key.Key)

	_, err := auth.Auth(req)
	if err == nil {
		t.Error("should fail for unknown owner")
	}
}

func TestAuthenticatorChainWithAPIKey(t *testing.T) {
	store, _ := newTestKeyStore(t)
	key := createTestKey(t, store, "local:alice", "", "", apikeys.ScopeFull, 30)

	keyAuth := NewAPIKeyAuthenticator(store, nil, nil)
	fakeAuth := &fakeAuthenticator{
		id: Identity{Subject: "fallback:", Via: "fallback"},
	}

	chain := &AuthenticatorChain{
		authenticators: []Authenticator{keyAuth, fakeAuth},
	}

	// Valid API key should authenticate
	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer "+key.Key)
	id, err := chain.Auth(req)
	if err != nil {
		t.Fatalf("chain.Auth with valid key: %v", err)
	}
	if id.Subject != "local:alice" {
		t.Errorf("Subject = %q, want %q", id.Subject, "local:alice")
	}
	if id.Via != "api-key" {
		t.Errorf("Via = %q, want %q", id.Via, "api-key")
	}

	// Invalid API key should NOT fall back to next authenticator
	req2 := httptest.NewRequest("GET", "/test", nil)
	req2.Header.Set("Authorization", "Bearer ahk_invalid")
	_, err = chain.Auth(req2)
	if err == nil {
		t.Error("chain.Auth with invalid key should return error, not fall back")
	}

	// No API key should fall back to next authenticator
	req3 := httptest.NewRequest("GET", "/test", nil)
	id3, err := chain.Auth(req3)
	if err != nil {
		t.Fatalf("chain.Auth without key: %v", err)
	}
	if id3.Subject != "fallback:" {
		t.Errorf("Subject = %q, want %q", id3.Subject, "fallback:")
	}
}

func TestScopeEnforcementFullScope(t *testing.T) {
	// Full scope should always pass
	id := Identity{Via: "api-key", APIKeyScope: "full"}

	req := httptest.NewRequest("POST", "/api/instances", nil)
	if !scopeEnforcement(req, id, "POST /api/instances") {
		t.Error("full scope should allow POST")
	}

	req = httptest.NewRequest("GET", "/api/instances/x/terminal/", nil)
	if !scopeEnforcement(req, id, "GET /api/instances/{id}/terminal/") {
		t.Error("full scope should allow terminal")
	}
}

func TestScopeEnforcementReadOnlyDeny(t *testing.T) {
	id := Identity{Via: "api-key", APIKeyScope: "read-only"}

	// Deny POST
	req := httptest.NewRequest("POST", "/api/instances", nil)
	if scopeEnforcement(req, id, "POST /api/instances") {
		t.Error("read-only should deny POST")
	}

	// Deny DELETE
	req = httptest.NewRequest("DELETE", "/api/instances/x", nil)
	if scopeEnforcement(req, id, "DELETE /api/instances/{id}") {
		t.Error("read-only should deny DELETE")
	}

	// Deny terminal
	req = httptest.NewRequest("GET", "/api/instances/x/terminal/", nil)
	if scopeEnforcement(req, id, "GET /api/instances/{id}/terminal/") {
		t.Error("read-only should deny terminal")
	}

	// Deny browser
	req = httptest.NewRequest("GET", "/api/instances/x/browser/", nil)
	if scopeEnforcement(req, id, "GET /api/instances/{id}/browser/") {
		t.Error("read-only should deny browser")
	}

	// Deny password
	req = httptest.NewRequest("GET", "/api/instances/x/password", nil)
	if scopeEnforcement(req, id, "GET /api/instances/{id}/password") {
		t.Error("read-only should deny password")
	}

	// Deny shell
	req = httptest.NewRequest("GET", "/api/instances/x/shell", nil)
	if scopeEnforcement(req, id, "GET /api/instances/{id}/shell") {
		t.Error("read-only should deny shell")
	}

	// Deny logs
	req = httptest.NewRequest("GET", "/api/instances/x/logs", nil)
	if scopeEnforcement(req, id, "GET /api/instances/{id}/logs") {
		t.Error("read-only should deny logs")
	}

	// Deny details
	req = httptest.NewRequest("GET", "/api/instances/x/details", nil)
	if scopeEnforcement(req, id, "GET /api/instances/{id}/details") {
		t.Error("read-only should deny details")
	}

	// Deny edit-session shell
	req = httptest.NewRequest("GET", "/api/saved-configs/x/edit-session/shell", nil)
	if scopeEnforcement(req, id, "GET /api/saved-configs/{id}/edit-session/shell") {
		t.Error("read-only should deny edit-session shell")
	}

	// Deny WebSocket
	req = httptest.NewRequest("GET", "/api/instances/x/terminal/ws", nil)
	req.Header.Set("Connection", "upgrade")
	req.Header.Set("Upgrade", "websocket")
	if scopeEnforcement(req, id, "GET /api/instances/{id}/terminal/") {
		t.Error("read-only should deny WebSocket")
	}
}

func TestScopeEnforcementReadOnlyAllow(t *testing.T) {
	id := Identity{Via: "api-key", APIKeyScope: "read-only"}

	// Allow safe GETs
	safePaths := []string{
		"/api/auth/me",
		"/api/instances",
		"/api/instances/x",
		"/api/saved-configs",
		"/api/credentials",
		"/api/custom-skills",
		"/api/custom-skills/myskill",
		"/api/repositories",
		"/api/agent-defaults",
		"/api/agent-resource-defaults",
		"/api/runtime-classes",
		"/api/settings/harness-tool-images",
		"/api/settings/domain",
		"/api/settings/llm-endpoints",
	}

	for _, path := range safePaths {
		req := httptest.NewRequest("GET", path, nil)
		if !scopeEnforcement(req, id, "GET "+path) {
			t.Errorf("read-only should allow GET %s", path)
		}
	}
}

func TestIsReadOnlyDeniedPath(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"/api/instances/x/terminal/", true},
		{"/api/instances/x/terminal/ws", true},
		{"/api/instances/x/browser/", true},
		{"/api/instances/x/browser/app/ui.js", true},
		{"/api/instances/x/password", true},
		{"/api/instances/x/shell", true},
		{"/api/instances/x/logs", true},
		{"/api/instances/x/details", true},
		{"/api/saved-configs/x/edit-session/shell", true},
		{"/api/instances/x", false},
		{"/api/auth/me", false},
		{"/api/settings/domain", false},
		{"/api/instances/my-password-instance", false}, // instance name containing "password"
	}

	for _, tt := range tests {
		got := isReadOnlyDeniedPath(tt.path, "")
		if got != tt.want {
			t.Errorf("isReadOnlyDeniedPath(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
}

// fakeLocalAuth implements subjectRoleResolver for tests.
type fakeLocalAuth struct {
	role  string
	known bool
}

func (f *fakeLocalAuth) RoleForSubject(string) (string, bool) {
	return f.role, f.known
}

func TestKeyAbsenceInLogs(t *testing.T) {
	// Run a key-authenticated request through the full Server handler
	// and assert the generated key value (and its hash) appears nowhere
	// in the captured request log or audit output.
	store, _ := newTestKeyStore(t)
	fakeLocal := &fakeLocalAuth{role: "admin", known: true}
	key := createTestKey(t, store, "local:alice", "", "", apikeys.ScopeFull, 30)

	// Build a test server with captured audit output
	var auditBuf strings.Builder
	s := newAuthTestServer()
	s.authMode = AuthModeLocal
	s.authenticator = &AuthenticatorChain{
		authenticators: []Authenticator{
			NewAPIKeyAuthenticator(store, fakeLocal, nil),
			&fakeAuthenticator{id: Identity{Subject: "local:alice", Via: "local", Role: "admin"}},
		},
	}
	s.auditLogger = NewAuditLogger(&auditBuf)
	s.apiKeyStore = store

	// Register a simple handler
	var capturedID Identity
	s.route("GET /api/auth/me", user, func(w http.ResponseWriter, r *http.Request) {
		capturedID = identityFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	})

	req := httptest.NewRequest("GET", "/api/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+key.Key)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	// Check that the key value does not appear in audit output
	auditOutput := auditBuf.String()
	if strings.Contains(auditOutput, key.Key) {
		t.Error("key value appears in audit output")
	}

	// Check that the key's hash does not appear in audit output
	digest := apikeys.HashSecret(key.Key)
	if digest != nil {
		digestHex := strings.ToLower(fmt.Sprintf("%x", digest))
		if strings.Contains(auditOutput, digestHex) {
			t.Error("key hash appears in audit output")
		}
	}

	// Verify the identity was set correctly
	if capturedID.Via != "api-key" {
		t.Errorf("Via = %q, want %q", capturedID.Via, "api-key")
	}
}

func TestKeyManagementRequiresNonKeyIdentity(t *testing.T) {
	store, _ := newTestKeyStore(t)
	fakeLocal := &fakeLocalAuth{role: "admin", known: true}
	key := createTestKey(t, store, "local:alice", "", "", apikeys.ScopeFull, 30)

	s := newAuthTestServer()
	s.authMode = AuthModeLocal
	s.apiKeyStore = store
	s.authenticator = &AuthenticatorChain{
		authenticators: []Authenticator{
			NewAPIKeyAuthenticator(store, fakeLocal, nil),
			&fakeAuthenticator{id: Identity{Subject: "local:alice", Via: "local", Role: "admin"}},
		},
	}

	// Register the key management routes directly
	s.route("POST /api/auth/keys", user, s.handleCreateAPIKey)
	s.route("DELETE /api/auth/keys/{id}", user, s.handleRevokeAPIKey)

	// POST /api/auth/keys with API key identity should get 403
	req := httptest.NewRequest("POST", "/api/auth/keys", strings.NewReader(`{"name":"test","scope":"full"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key.Key)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("POST /api/auth/keys with API key: status = %d, want 403", rec.Code)
	}

	// DELETE /api/auth/keys/{id} with API key identity should get 403
	_, id, _ := apikeys.ParseKey(key.Key)
	req2 := httptest.NewRequest("DELETE", "/api/auth/keys/"+id, nil)
	req2.Header.Set("Authorization", "Bearer "+key.Key)
	rec2 := httptest.NewRecorder()
	s.mux.ServeHTTP(rec2, req2)

	if rec2.Code != http.StatusForbidden {
		t.Errorf("DELETE /api/auth/keys with API key: status = %d, want 403", rec2.Code)
	}
}

func TestKeyAuthNoneMode404(t *testing.T) {
	s := newAuthTestServer()
	s.authMode = AuthModeNone
	s.authenticator = &NoneAuthenticator{}
	// apiKeyStore is nil in none mode

	// GET /api/auth/keys should return 404
	req := httptest.NewRequest("GET", "/api/auth/keys", nil)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("GET /api/auth/keys in none mode: status = %d, want 404", rec.Code)
	}
}
