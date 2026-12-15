package apiserver

import (
	"encoding/json"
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
	if name == "" {
		name = "test-key"
	}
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
	auth.SetAuthMode(AuthModeLocal)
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

func TestAPIKeyAuthenticatorProxyAdminGroupOnlyDoesNotGrantAdmin(t *testing.T) {
	store, _ := newTestKeyStore(t)
	key := createTestKey(t, store, "jwt:https://idp.example.com#subject-1", "user@example.com", "User", apikeys.ScopeFull, 30)
	auth := NewAPIKeyAuthenticator(store, nil, []string{"admin@example.com"})
	auth.SetAuthMode(AuthModeProxy)
	auth.SetProxyConfig("jwt", "https://idp.example.com")
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("Authorization", "Bearer "+key.Key)
	id, err := auth.Auth(req)
	if err != nil {
		t.Fatal(err)
	}
	if id.Role != "user" {
		t.Fatalf("role = %q, want user when owner only has an admin group", id.Role)
	}
}

func TestAPIKeyAuthenticatorProxyWithoutAdminUsers(t *testing.T) {
	store, _ := newTestKeyStore(t)
	key := createTestKey(t, store, "header:alice", "admin@example.com", "Alice", apikeys.ScopeFull, 30)
	auth := NewAPIKeyAuthenticator(store, nil, nil)
	auth.SetAuthMode(AuthModeProxy)
	auth.SetProxyConfig("sharedSecret", "")
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("Authorization", "Bearer "+key.Key)
	id, err := auth.Auth(req)
	if err != nil || id.Role != "user" {
		t.Fatalf("Auth role = %q, err = %v, want user", id.Role, err)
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
	auth.SetAuthMode(AuthModeLocal)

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
	auth := NewAPIKeyAuthenticator(store, nil, []string{"admin@example.invalid", "alice"})
	auth.SetAuthMode(AuthModeProxy)
	auth.SetProxyConfig("sharedSecret", "")

	// Non-admin user
	key := createTestKey(t, store, "header:bob", "bob@example.invalid", "", apikeys.ScopeFull, 30)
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
	key2 := createTestKey(t, store, "header:alice", "admin@example.invalid", "", apikeys.ScopeFull, 30)
	auth.SetAuthMode(AuthModeProxy)
	req.Header.Set("Authorization", "Bearer "+key2.Key)

	id2, err := auth.Auth(req)
	if err != nil {
		t.Fatalf("Auth admin: %v", err)
	}
	if id2.Role != "admin" {
		t.Errorf("Admin Role = %q, want %q", id2.Role, "admin")
	}

	key3 := createTestKey(t, store, "jwt:https://idp.example.com#sub-123", "jwt-admin@example.invalid", "", apikeys.ScopeFull, 30)
	auth.SetProxyConfig("jwt", "https://idp.example.com")
	auth.adminUsers = []string{"sub-123"}
	req.Header.Set("Authorization", "Bearer "+key3.Key)
	id3, err := auth.Auth(req)
	if err != nil || id3.Role != "admin" {
		t.Errorf("JWT proxy bare subject role = %q, err=%v, want admin", id3.Role, err)
	}
	auth.adminUsers = []string{"jwt-admin@example.invalid"}
	id3, err = auth.Auth(req)
	if err != nil || id3.Role != "admin" {
		t.Errorf("JWT proxy email role = %q, err=%v, want admin", id3.Role, err)
	}
}

func TestAPIKeyAuthenticatorOIDCAdminEmailRequiresVerifiedAtCreation(t *testing.T) {
	store, _ := newTestKeyStore(t)
	issuer := "https://issuer.example.invalid"
	owner := "jwt:" + issuer + "#subject-1"
	auth := NewAPIKeyAuthenticator(store, nil, []string{"alice@example.com"})
	auth.SetAuthMode(AuthModeOIDC)
	auth.SetProxyConfig("jwt", issuer)

	newKey := func(name string, verified bool, legacy bool) *apikeys.Key {
		t.Helper()
		if legacy {
			return createTestKey(t, store, owner, "alice@example.com", name, apikeys.ScopeFull, 30)
		}
		key, err := store.CreateWithEmailVerification(nil, owner, "alice@example.com", verified, "Alice", apikeys.ScopeFull, time.Now().UTC().Add(30*24*time.Hour), name)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}

	for _, test := range []struct {
		name     string
		verified bool
		legacy   bool
		wantRole string
	}{
		{name: "verified email key", verified: true, wantRole: "admin"},
		{name: "unverified email key", wantRole: "user"},
		{name: "legacy key without marker", legacy: true, wantRole: "user"},
	} {
		t.Run(test.name, func(t *testing.T) {
			key := newKey(test.name, test.verified, test.legacy)
			req := httptest.NewRequest(http.MethodGet, "/test", nil)
			req.Header.Set("Authorization", "Bearer "+key.Key)
			id, err := auth.Auth(req)
			if err != nil || id.Role != test.wantRole {
				t.Fatalf("Auth role = %q, err = %v; want %q", id.Role, err, test.wantRole)
			}
		})
	}
}

func TestOwnerValidForModeFailClosed(t *testing.T) {
	// Empty mode: reject everything
	if ownerValidForMode("local:alice", "", "", "") {
		t.Error("empty mode should reject")
	}

	// Unknown mode: reject
	if ownerValidForMode("local:alice", AuthMode("bogus"), "", "") {
		t.Error("unknown mode should reject")
	}

	// Proxy with empty trust: reject
	if ownerValidForMode("header:alice", AuthModeProxy, "", "") {
		t.Error("proxy with empty trust should reject")
	}

	// Proxy with unknown trust: reject
	if ownerValidForMode("header:alice", AuthModeProxy, "unknown", "") {
		t.Error("proxy with unknown trust should reject")
	}

	// Proxy jwt with empty issuer: reject
	if ownerValidForMode("jwt:https://idp.example.com#alice", AuthModeProxy, "jwt", "") {
		t.Error("proxy jwt with empty issuer should reject")
	}

	// Valid cases should still work
	if !ownerValidForMode("local:alice", AuthModeLocal, "", "") {
		t.Error("local mode should accept local: owner")
	}
	if !ownerValidForMode("header:alice", AuthModeProxy, "sharedSecret", "") {
		t.Error("proxy sharedSecret should accept header: owner")
	}
	if !ownerValidForMode("jwt:https://idp.example.com#alice", AuthModeProxy, "jwt", "https://idp.example.com") {
		t.Error("proxy jwt should accept matching issuer")
	}
}

func TestAPIKeyAuthenticatorCombinedOwnerPrefixes(t *testing.T) {
	issuer := "https://idp.example"
	auth := &APIKeyAuthenticator{
		roleRes:      &fakeLocalAuth{role: "admin", known: true},
		authMode:     AuthModeOIDC,
		proxyIssuer:  issuer,
		localAndOIDC: true,
		adminUsers:   []string{"admin@example.com"},
	}
	for _, owner := range []string{"local:alice", "jwt:" + issuer + "#alice"} {
		if !auth.ownerValidForMode(owner) {
			t.Errorf("combined auth rejected owner %q", owner)
		}
	}
	if auth.ownerValidForMode("jwt:https://other.example#alice") {
		t.Fatal("combined auth accepted an OIDC owner from another issuer")
	}
	role, known := auth.resolveRole(&apikeys.Key{Owner: "local:alice"})
	if !known || role != "admin" {
		t.Fatalf("local API key role = %q, known %v; want admin/known", role, known)
	}
	role, known = auth.resolveRole(&apikeys.Key{Owner: "jwt:" + issuer + "#alice", OwnerEmail: "admin@example.com", OwnerEmailVerified: true})
	if !known || role != "admin" {
		t.Fatalf("OIDC API key role = %q, known %v; want admin/known", role, known)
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
	auth.SetAuthMode(AuthModeLocal)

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
	keyAuth.SetAuthMode(AuthModeLocal)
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
	if !scopeEnforcement(req, id, true) {
		t.Error("full scope should allow POST")
	}

	req = httptest.NewRequest("GET", "/api/instances/x/terminal/", nil)
	if !scopeEnforcement(req, id, true) {
		t.Error("full scope should allow terminal")
	}
}

func TestScopeEnforcementInstanceScope(t *testing.T) {
	id := Identity{Via: "api-key", APIKeyScope: "instance"}
	if !scopeEnforcement(httptest.NewRequest("POST", "/api/instances", nil), id, false, true) {
		t.Fatal("instance scope should allow an explicitly allowlisted create route")
	}
	if scopeEnforcement(httptest.NewRequest("POST", "/api/instances", nil), id, false, false) {
		t.Fatal("instance scope should deny a route outside its allowlist")
	}
	r := httptest.NewRequest("POST", "/api/instances", nil)
	r.Header.Set("Connection", "Upgrade")
	r.Header.Set("Upgrade", "websocket")
	if scopeEnforcement(r, id, false, true) {
		t.Fatal("instance scope should deny WebSocket upgrades")
	}
}

func TestScopeEnforcementReadOnlyDeny(t *testing.T) {
	id := Identity{Via: "api-key", APIKeyScope: "read-only"}
	for _, path := range []string{"/api/images/recipes", "/api/images/recipes/extend-default-toolbox"} {
		req := httptest.NewRequest("GET", path, nil)
		if scopeEnforcement(req, id, false) {
			t.Errorf("read-only should deny admin-only GET %s", path)
		}
	}

	// Deny POST, including both update endpoints.
	for _, path := range []string{"/api/instances", "/api/instances/x/update", "/api/instances/update-all"} {
		req := httptest.NewRequest("POST", path, nil)
		if scopeEnforcement(req, id, false) {
			t.Errorf("read-only should deny POST %s", path)
		}
	}

	// Deny DELETE
	req := httptest.NewRequest("DELETE", "/api/instances/x", nil)
	if scopeEnforcement(req, id, false) {
		t.Error("read-only should deny DELETE")
	}

	// Deny terminal
	req = httptest.NewRequest("GET", "/api/instances/x/terminal/", nil)
	if scopeEnforcement(req, id, false) {
		t.Error("read-only should deny terminal")
	}
	req = httptest.NewRequest("GET", "/api/instances/x/terminal-history", nil)
	if scopeEnforcement(req, id, false) {
		t.Error("read-only should deny terminal history")
	}

	// Deny browser
	req = httptest.NewRequest("GET", "/api/instances/x/browser/", nil)
	if scopeEnforcement(req, id, false) {
		t.Error("read-only should deny browser")
	}

	// Deny password
	req = httptest.NewRequest("GET", "/api/instances/x/password", nil)
	if scopeEnforcement(req, id, false) {
		t.Error("read-only should deny password")
	}

	// Deny shell
	req = httptest.NewRequest("GET", "/api/instances/x/shell", nil)
	if scopeEnforcement(req, id, false) {
		t.Error("read-only should deny shell")
	}

	// Deny logs
	req = httptest.NewRequest("GET", "/api/instances/x/logs", nil)
	if scopeEnforcement(req, id, false) {
		t.Error("read-only should deny logs")
	}

	// Deny details
	req = httptest.NewRequest("GET", "/api/instances/x/details", nil)
	if scopeEnforcement(req, id, false) {
		t.Error("read-only should deny details")
	}

	// Deny edit-session shell
	req = httptest.NewRequest("GET", "/api/saved-configs/x/edit-session/shell", nil)
	if scopeEnforcement(req, id, false) {
		t.Error("read-only should deny edit-session shell")
	}

	// Deny WebSocket
	req = httptest.NewRequest("GET", "/api/instances/x/terminal/ws", nil)
	req.Header.Set("Connection", "upgrade")
	req.Header.Set("Upgrade", "websocket")
	if scopeEnforcement(req, id, true) {
		t.Error("read-only should deny WebSocket")
	}
}

func TestScopeEnforcementReadOnlyAllow(t *testing.T) {
	id := Identity{Via: "api-key", APIKeyScope: "read-only"}

	// Allow safe GETs
	safePaths := []string{
		"/api/auth/me",
		"/api/auth/keys",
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
		pattern := "GET " + path
		if path == "/api/instances/x" {
			pattern = "GET /api/instances/{id}"
		} else if path == "/api/custom-skills/myskill" {
			pattern = "GET /api/custom-skills/{name}"
		}
		allowed, classified := readOnlyAllowedPatterns[pattern]
		if !classified || !allowed {
			t.Errorf("GET %s should be explicitly allowlisted", path)
			continue
		}
		if !scopeEnforcement(req, id, allowed) {
			t.Errorf("read-only should allow GET %s", path)
		}
	}
}

func TestReadOnlyScopeDeniesUnclassifiedGET(t *testing.T) {
	id := Identity{Via: "api-key", APIKeyScope: "read-only"}
	req := httptest.NewRequest("GET", "/api/new-route", nil)
	if scopeEnforcement(req, id, false) {
		t.Fatal("unclassified GET route should be denied")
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

func TestAPIKeyAuditIncludesKeyIDOnScopeDenial(t *testing.T) {
	store, _ := newTestKeyStore(t)
	key := createTestKey(t, store, "local:alice", "", "", apikeys.ScopeReadOnly, 30)
	var output strings.Builder
	s := newAuthTestServer()
	s.authMode = AuthModeLocal
	keyAuth := NewAPIKeyAuthenticator(store, &fakeLocalAuth{role: "user", known: true}, nil)
	keyAuth.SetAuthMode(AuthModeLocal)
	s.authenticator = &AuthenticatorChain{authenticators: []Authenticator{keyAuth}}
	s.auditLogger = NewAuditLogger(&output)
	s.route("POST /api/instances", user, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	req := httptest.NewRequest("POST", "/api/instances", nil)
	req.Header.Set("Authorization", "Bearer "+key.Key)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	var audit map[string]interface{}
	if err := json.Unmarshal([]byte(strings.TrimSpace(output.String())), &audit); err != nil {
		t.Fatal(err)
	}
	actor, ok := audit["actor"].(map[string]interface{})
	if !ok || actor["authKeyId"] != key.ID {
		t.Fatalf("audit actor authKeyId = %v, want %q", actor, key.ID)
	}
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
	keyAuth := NewAPIKeyAuthenticator(store, fakeLocal, nil)
	keyAuth.SetAuthMode(AuthModeLocal)
	s.authenticator = &AuthenticatorChain{
		authenticators: []Authenticator{
			keyAuth,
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
	keyAuth := NewAPIKeyAuthenticator(store, fakeLocal, nil)
	keyAuth.SetAuthMode(AuthModeLocal)
	s.authenticator = &AuthenticatorChain{
		authenticators: []Authenticator{
			keyAuth,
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
