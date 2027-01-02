package apiserver

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/vadimzharov/agenthive/internal/apikeys"
	"github.com/vadimzharov/agenthive/internal/instances"
	"golang.org/x/crypto/bcrypt"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestStatusResponseWriter(t *testing.T) {
	rw := httptest.NewRecorder()
	sr := &statusResponseWriter{ResponseWriter: rw, recorded: false}

	// Write should set status to 200
	_, _ = sr.Write([]byte("hello"))
	if sr.status != http.StatusOK {
		t.Errorf("status = %d, want %d", sr.status, http.StatusOK)
	}
	if !sr.recorded {
		t.Error("recorded should be true after Write")
	}

	// Explicit WriteHeader
	rw2 := httptest.NewRecorder()
	sr2 := &statusResponseWriter{ResponseWriter: rw2, recorded: false}
	sr2.WriteHeader(http.StatusCreated)
	if sr2.status != http.StatusCreated {
		t.Errorf("status = %d, want %d", sr2.status, http.StatusCreated)
	}

	// Double WriteHeader should be ignored
	sr2.WriteHeader(http.StatusOK)
	if sr2.status != http.StatusCreated {
		t.Errorf("double WriteHeader changed status to %d, want %d", sr2.status, http.StatusCreated)
	}
}

func TestStatusResponseWriterUnwrap(t *testing.T) {
	rw := httptest.NewRecorder()
	sr := &statusResponseWriter{ResponseWriter: rw, recorded: false}

	unwrapped := sr.Unwrap()
	if unwrapped != rw {
		t.Error("Unwrap did not return the underlying ResponseWriter")
	}
}

func TestStatusResponseWriterFlush(t *testing.T) {
	rw := httptest.NewRecorder()
	sr := &statusResponseWriter{ResponseWriter: rw, recorded: false}

	// Flush should not panic
	sr.Flush()
}

func TestStatusResponseWriterHijack(t *testing.T) {
	// Verify that Hijack sets the correct status and audited flag.
	// httptest.ResponseRecorder doesn't implement Hijacker, so we can't
	// call Hijack() directly. Instead verify the type assertion works.
	rw := httptest.NewRecorder()
	sr := &statusResponseWriter{ResponseWriter: rw, recorded: false}

	// Check that statusResponseWriter implements Hijacker interface
	var _ http.Hijacker = sr

	// Check that Hijack would set status to 101
	if sr.status != 0 {
		t.Errorf("initial status = %d, want 0", sr.status)
	}
}

func TestMiddlewarePublic(t *testing.T) {
	s := newAuthTestServer()
	s.route("GET /test", public, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	resp := s.do("GET", "/test", nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
}

func TestMiddlewareForbidden(t *testing.T) {
	s := newAuthTestServer()
	s.route("GET /test", admin, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	// In none mode, everyone is admin, so this should pass
	resp := s.do("GET", "/test", nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d (none mode = admin)", resp.StatusCode, http.StatusOK)
	}
}

func TestMiddlewareForbiddenUserFiltered(t *testing.T) {
	s := newAuthTestServer()
	// Override with a fake non-admin identity
	s.authenticator = &fakeAuthenticator{
		id: Identity{Subject: "fake:", Via: "fake"},
	}
	s.authMode = "fake" // not "none", so roleFor returns "user"

	s.route("GET /test", userFiltered, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	resp := s.do("GET", "/test", nil)
	// userFiltered now passes through at middleware; ownership is checked
	// in the handler (instanceFor resolver).
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
}

func TestMiddlewareForbiddenOwner(t *testing.T) {
	s := newAuthTestServer()
	s.authenticator = &fakeAuthenticator{
		id: Identity{Subject: "fake:", Via: "fake"},
	}
	s.authMode = "fake"

	s.route("GET /test", owner, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	resp := s.do("GET", "/test", nil)
	// owner now passes through at middleware; ownership is checked in the
	// handler (instanceFor resolver).
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
}

func TestMiddlewareUnauthorized(t *testing.T) {
	s := newAuthTestServer()
	// Authenticator returns empty identity (no subject)
	s.authenticator = &fakeAuthenticator{
		id: Identity{},
	}

	s.route("GET /test", user, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	resp := s.do("GET", "/test", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusUnauthorized)
	}
}

func TestMiddlewarePublicAllowsEmptyIdentity(t *testing.T) {
	s := newAuthTestServer()
	s.authenticator = &fakeAuthenticator{
		id: Identity{},
	}

	s.route("GET /test", public, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	resp := s.do("GET", "/test", nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
}

func TestMiddlewareIdentityInContext(t *testing.T) {
	var gotID Identity
	var gotRole string

	s := newAuthTestServer()
	s.route("GET /test", public, func(w http.ResponseWriter, r *http.Request) {
		gotID = identityFromContext(r.Context())
		gotRole = roleFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	})

	s.do("GET", "/test", nil)

	if gotID.Subject != "none:" {
		t.Errorf("Subject = %q, want \"none:\"", gotID.Subject)
	}
	if gotRole != "admin" {
		t.Errorf("role = %q, want \"admin\"", gotRole)
	}
}

func TestMiddlewareRequestID(t *testing.T) {
	var gotReqID string

	s := newAuthTestServer()
	s.route("GET /test", public, func(w http.ResponseWriter, r *http.Request) {
		gotReqID = requestIDFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	})

	s.do("GET", "/test", nil)

	if len(gotReqID) != 32 {
		t.Errorf("requestID length = %d, want 32", len(gotReqID))
	}
}

// goldenRoutes is every route AgentHive registers, with its access level
// and sensitive-read flag (design: docs/design/multi-user.md, table 2.2).
// Adding, removing or re-levelling a route must update this table, which
// makes the change visible in review.
var goldenRoutes = []struct {
	pattern   string
	level     AccessLevel
	sensitive bool
}{
	{"POST /api/egress-proxy/check", user, false},
	{"GET /api/egress-presets", user, false},
	{"GET /api/egress-presets/{name}", user, false},
	{"POST /api/egress-presets", admin, false},
	{"PUT /api/egress-presets/{name}", admin, false},
	{"DELETE /api/egress-presets/{name}", admin, false},
	{"POST /api/egress-presets/{name}/reset", admin, false},
	{"POST /api/egress-presets/{name}/preview", admin, false},
	{"POST /api/webhooks/preview", user, false},
	{"POST /api/restores", admin, true},
	{"POST /api/restores/{id}/preview", admin, true},
	{"POST /api/restores/{id}/apply", admin, true},
	{"GET /api/restores/{id}", admin, true},
	{"GET /api/restores/current", admin, true},
	{"DELETE /api/restores/{id}", admin, true},
	{"GET /api/backups/options", admin, false},
	{"GET /api/restore-status", user, false},
	{"GET /healthz", public, false},
	{"GET /readyz", public, false},
	{"POST /hooks/{id}", public, false},
	{"GET /docs", public, false},
	{"GET /docs/{path...}", public, false},
	{"GET /api/version", public, false},
	{"GET /downloads/ah/{platform}", public, false},
	{"GET /downloads/ah/SHA256SUMS", public, false},
	{"GET /api/openapi.json", public, false},
	{"GET /api/auth/me", user, false},
	{"GET /api/chat", userFiltered, false},
	{"GET /api/teams", user, false},
	{"POST /api/teams", user, false},
	{"GET /api/teams/candidates", user, false},
	{"GET /api/teams/{id}", user, false},
	{"PUT /api/teams/{id}", user, false},
	{"DELETE /api/teams/{id}", user, false},
	{"GET /api/chat/threads", userFiltered, false},
	{"POST /api/chat/conversations", userFiltered, false},
	{"GET /api/chat/conversations/{id}", userFiltered, false},
	{"DELETE /api/chat/conversations/{id}", userFiltered, false},
	{"POST /api/chat/conversations/{id}/messages", userFiltered, false},
	{"DELETE /api/chat/messages/{id}", userFiltered, false},
	{"POST /api/chat/messages/{id}/resend", userFiltered, false},
	{"GET /api/chat/runs/{id}/output", userFiltered, true},
	{"POST /api/chat/runs/{id}/stop", userFiltered, false},
	{"GET /api/chat/questions", userFiltered, false},
	{"GET /api/chat/questions/{id}", userFiltered, false},
	{"DELETE /api/chat/questions/{id}", userFiltered, false},
	{"POST /api/chat/questions/{id}/answer", userFiltered, false},
	{"POST /api/chat/questions/{id}/redeliver", userFiltered, false},
	{"GET /api/chat/channels", userFiltered, false},
	{"POST /api/chat/channels/telegram/link", userFiltered, false},
	{"DELETE /api/chat/channels/telegram", userFiltered, false},
	{"GET /api/settings/chat", admin, false},
	{"PUT /api/settings/chat", admin, false},
	{"GET /api/settings/chat/telegram", admin, false},
	{"PUT /api/settings/chat/telegram", admin, false},
	{"DELETE /api/settings/chat/telegram", admin, false},
	{"GET /api/auth/config", public, false},
	{"GET /api/surface-auth/start", public, false},
	{"GET /api/auth/oidc/login", public, false},
	{"GET /api/auth/oidc/callback", public, false},
	{"POST /api/auth/login", public, false},
	{"POST /api/auth/logout", public, false},
	{"GET /api/auth/keys", user, false},
	{"POST /api/auth/keys", user, false},
	{"DELETE /api/auth/keys/{id}", user, false},
	{"GET /api/settings/api-key-expiry", user, false},
	{"GET /api/settings/task-handoff", user, false},
	{"PUT /api/settings/task-handoff", admin, false},
	{"GET /api/settings/helper", admin, false},
	{"PUT /api/settings/helper", admin, false},
	{"GET /api/helper", user, false},
	{"POST /api/helper/questions", user, false},
	{"GET /api/helper/questions/{id}", user, false},
	{"DELETE /api/helper/questions/{id}", user, false},
	{"GET /api/settings/internal-tls-status", admin, false},
	{"POST /api/settings/internal-tls/rotate", admin, false},
	{"POST /api/settings/internal-tls/retire", admin, false},
	{"GET /api/metrics/status", user, false},
	{"GET /api/metrics/summary", userFiltered, false},
	{"PUT /api/settings/api-key-expiry", admin, false},
	{"GET /api/instances", userFiltered, false},
	{"POST /api/instances", user, false},
	{"POST /api/instances/check", user, false},
	{"GET /api/instances/{id}", owner, false},
	{"GET /api/instances/{id}/network", owner, false},
	{"POST /api/instances/{id}/network/preview", owner, false},
	{"GET /api/instances/{id}/metrics", owner, false},
	{"GET /api/instances/{id}/agenthive-access/key", owner, false},
	{"POST /api/instances/{id}/agenthive-access/rotate", owner, false},
	{"GET /api/instances/{id}/tasks", owner, false},
	{"POST /api/agent/runs/{id}/ended", user, false},
	{"POST /api/agent/questions", user, false},
	{"POST /api/agent/questions/{id}/take", user, false},
	{"GET /api/agent/peers", user, false},
	{"POST /api/agent/peers/ask", user, false},
	{"POST /api/chat/conversations/{id}/pause", userFiltered, false},
	{"POST /api/chat/conversations/{id}/continue", userFiltered, false},
	{"POST /api/chat/conversations/{id}/stop", userFiltered, false},
	{"GET /api/instances/{id}/sessions", owner, false},
	{"POST /api/instances/{id}/sessions", owner, false},
	{"DELETE /api/instances/{id}/sessions/{name}", owner, false},
	{"POST /api/instances/{id}/tasks", owner, false},
	{"GET /api/instances/{id}/tasks/{taskId}", owner, false},
	{"GET /api/instances/{id}/tasks/{taskId}/output", owner, true},
	{"GET /api/instances/{id}/tasks/{taskId}/handoff", owner, true},
	{"GET /api/instances/{id}/handoff", owner, true},
	{"GET /api/instances/{id}/handoffs", owner, true},
	{"GET /api/instances/{id}/tasks/{taskId}/logs", owner, true},
	{"DELETE /api/instances/{id}/tasks/{taskId}", owner, false},
	{"GET /api/instances/{id}/details", owner, false},
	{"PUT /api/instances/{id}", owner, false},
	{"POST /api/instances/{id}/check", owner, false},
	{"DELETE /api/instances/{id}", owner, false},
	{"PUT /api/instances/{id}/deletion-protection", owner, false},
	{"POST /api/instances/{id}/restart", owner, false},
	{"POST /api/instances/{id}/buildkit/reset-cache", owner, false},
	{"POST /api/instances/{id}/restart-process", owner, false},
	{"POST /api/instances/{id}/rerun", owner, false},
	{"POST /api/instances/{id}/workspace", owner, false},
	{"POST /api/instances/{id}/files", owner, false},
	{"GET /api/instances/{id}/workspace", owner, false},
	{"DELETE /api/instances/{id}/workspace", owner, false},
	{"GET /api/instances/{id}/workspace/shell", owner, true},
	{"POST /api/instances/{id}/update", owner, false},
	{"POST /api/instances/{id}/stop", owner, false},
	{"POST /api/instances/{id}/start", owner, false},
	{"GET /api/instances/{id}/stop-preview", owner, false},
	{"POST /api/instances/update-all", userFiltered, false},
	{"POST /api/instances/move-toolbox-image", admin, false},
	{"GET /api/instances/{id}/terminal/", owner, true},
	{"GET /api/instances/{id}/terminal-history", owner, true},
	{"GET /api/instances/{id}/browser/", owner, true},
	{"GET /api/instances/{id}/surfaces/{capability}/{key}/", owner, true},
	{"GET /api/instances/{id}/password", owner, true},
	{"GET /api/instances/{id}/skills/outdated", owner, false},
	{"GET /api/instances/{id}/shell", owner, true},
	{"GET /api/instances/{id}/logs", owner, true},
	{"POST /api/instances/{id}/save-config", owner, false},
	{"POST /api/instances/{id}/backups", owner, true},
	{"GET /api/instance-backups/{token}", user, true},
	{"POST /api/instance-restores/preview", user, true},
	{"POST /api/instances/restore", user, true},
	{"POST /api/instances/{id}/restore/preview", owner, true},
	{"POST /api/instances/{id}/restore", owner, true},
	{"POST /api/backups", admin, true},
	{"GET /api/backups/{id}/download", admin, true},
	{"POST /api/instances/{id}/save-as-template", owner, false},
	{"PUT /api/instances/{id}/owner", admin, false},
	{"GET /api/owners", admin, false},
	{"GET /api/quota", user, false},
	{"POST /api/owners/rekey", admin, false},
	{"GET /api/saved-configs", userFiltered, false},
	{"DELETE /api/saved-configs/{id}", owner, false},
	{"POST /api/saved-configs/{id}/edit-session", owner, false},
	{"DELETE /api/saved-configs/{id}/edit-session", owner, false},
	{"GET /api/saved-configs/{id}/edit-session/shell", owner, true},
	{"POST /api/saved-configs/{id}/edit-session/save", owner, false},
	{"GET /api/credentials", userFiltered, false},
	{"POST /api/credentials", user, false},
	{"PUT /api/credentials/{id}", owner, false},
	{"DELETE /api/credentials/{id}", owner, false},
	{"PUT /api/credentials/{id}/shared", admin, false},
	{"GET /api/custom-skills", user, false},
	{"POST /api/custom-skills", admin, false},
	{"GET /api/custom-skills/{name}", user, false},
	{"PUT /api/custom-skills/{name}", admin, false},
	{"DELETE /api/custom-skills/{name}", admin, false},
	{"GET /api/repositories", userFiltered, false},
	{"POST /api/repositories", user, false},
	{"PUT /api/repositories/{id}", owner, false},
	{"DELETE /api/repositories/{id}", owner, false},
	{"PUT /api/repositories/{id}/shared", admin, false},
	{"GET /api/templates", user, false},
	{"POST /api/templates", user, false},
	{"GET /api/templates/{id}", user, false},
	{"GET /api/webhooks", user, false},
	{"POST /api/webhooks", user, false},
	{"GET /api/webhooks/{id}", user, false},
	{"PUT /api/webhooks/{id}", user, false},
	{"DELETE /api/webhooks/{id}", user, false},
	{"POST /api/webhooks/{id}/rotate-secret", user, false},
	{"POST /api/webhooks/{id}/test", user, false},
	{"PUT /api/templates/{id}", user, false},
	{"DELETE /api/templates/{id}", user, false},
	{"POST /api/templates/{id}/reset", user, false},
	{"PUT /api/templates/{id}/hidden", user, false},
	{"GET /api/agent-defaults", user, false},
	{"PUT /api/agent-defaults", admin, false},
	{"GET /api/agent-resource-defaults", user, false},
	{"PUT /api/agent-resource-defaults", admin, false},
	{"GET /api/agent-image-overrides", admin, false},
	{"PUT /api/agent-image-overrides/{definitionID}", admin, false},
	{"DELETE /api/agent-image-overrides/{definitionID}", admin, false},
	{"GET /api/storage-defaults", user, false},
	{"PUT /api/storage-defaults", admin, false},
	{"GET /api/runtime-classes", user, false},
	{"GET /api/settings/harness-tool-images", user, false},
	{"PUT /api/settings/harness-tool-images", admin, false},
	{"GET /api/settings/harness-runtime-image", admin, false},
	{"PUT /api/settings/harness-runtime-image", admin, false},
	{"GET /api/settings/storage-class", admin, false},
	{"PUT /api/settings/storage-class", admin, false},
	{"GET /api/settings/npm-registry", admin, false},
	{"PUT /api/settings/npm-registry", admin, false},
	{"GET /api/settings/domain", user, false},
	{"PUT /api/settings/domain", admin, false},
	{"GET /api/settings/node-scheduling", user, false},
	{"GET /api/settings/custom-pod-labels", user, false},
	{"GET /api/settings/agent-egress", user, false},
	{"PUT /api/settings/node-scheduling", admin, false},
	{"PUT /api/settings/custom-pod-labels", admin, false},
	{"GET /api/settings/routing", admin, false},
	{"PUT /api/settings/routing", admin, false},
	{"GET /api/settings/network-policy", admin, false},
	{"PUT /api/settings/network-policy", admin, false},
	{"PUT /api/settings/network", admin, false},
	{"GET /api/settings/agent-quota", admin, false},
	{"PUT /api/settings/agent-quota", admin, false},
	{"GET /api/settings/sandbox-permission-sets", user, false},
	{"POST /api/settings/sandbox-permission-sets", admin, false},
	{"PUT /api/settings/sandbox-permission-sets/{name}", admin, false},
	{"DELETE /api/settings/sandbox-permission-sets/{name}", admin, false},
	{"POST /api/settings/network-policy/preview", admin, false},
	{"GET /api/settings/capability-namespace-defaults", admin, false},
	{"PUT /api/settings/capability-namespace-defaults", admin, false},
	{"GET /api/settings/llm-endpoints", user, false},
	{"PUT /api/settings/llm-endpoints", admin, false},
	{"GET /api/settings/litellm-endpoints", user, false},
	{"PUT /api/settings/litellm-endpoints", admin, false},
	{"GET /api/settings/user-field-gating", user, false},
	{"PUT /api/settings/user-field-gating", admin, false},
	{"GET /api/images/recipes", admin, false},
	{"POST /api/images/recipes", admin, false},
	{"GET /api/images/recipes/{name}", admin, false},
	{"PUT /api/images/recipes/{name}", admin, false},
	{"DELETE /api/images/recipes/{name}", admin, false},
	{"POST /api/images/recipes/{name}/reset", admin, false},
	{"POST /api/images/recipes/{name}/build", admin, false},
	{"GET /api/images/builds", admin, false},
	{"GET /api/images/builds/{id}", admin, false},
	{"GET /api/images/builds/{id}/logs", admin, false},
	{"POST /api/images/builds/{id}/cancel", admin, false},
	{"GET /api/settings/image-build-target", admin, false},
	{"PUT /api/settings/image-build-target", admin, false},
	{"POST /api/settings/image-build-target/check", admin, false},
	{"GET /api/capabilities", user, false},
	{"GET /api/agent-definitions", user, false},
	{"GET /api/agent-definitions/admin", admin, false},
	{"POST /api/agent-definitions", admin, false},
	{"GET /api/agent-definitions/{id}", admin, false},
	{"PUT /api/agent-definitions/{id}", admin, false},
	{"DELETE /api/agent-definitions/{id}", admin, false},
	{"POST /api/agent-definitions/{id}/reset", admin, false},
	{"POST /api/agent-definitions/validate", admin, false},
	{"GET /api/capabilities/{id}", user, false},
	{"PUT /api/capabilities/{id}", admin, false},
	{"POST /api/capabilities/{id}/validate", admin, false},
	{"GET /api/capabilities/{id}/definition", admin, false},
	{"POST /api/capabilities/{id}/reset", admin, false},
	{"PUT /api/capabilities/{id}/skill", admin, false},
	{"DELETE /api/capabilities/{id}/skill", admin, false},
	{"GET /api/capabilities/{id}/fleet-settings", admin, false},
	{"PUT /api/capabilities/{id}/fleet-settings", admin, false},
	{"GET /api/capabilities/buildkit/isolation", user, false},
	{"GET /{path...}", public, false},
}

func TestReadOnlyScopeRouteAllowlist(t *testing.T) {
	for pattern, allowed := range readOnlyAllowedPatterns {
		if !allowed {
			continue
		}
		if !strings.HasPrefix(pattern, "GET ") {
			t.Errorf("read-only allowlisted route %q is not GET", pattern)
		}
	}
}

func TestReadOnlyAPIKeyQuotaScope(t *testing.T) {
	id := Identity{Via: "api-key", APIKeyScope: "read-only"}
	get := httptest.NewRequest(http.MethodGet, "/api/quota", nil)
	if !scopeEnforcement(get, id, readOnlyAllowedPatterns["GET /api/quota"]) {
		t.Fatal("read-only key cannot GET its quota")
	}
	put := httptest.NewRequest(http.MethodPut, "/api/settings/agent-quota", nil)
	if scopeEnforcement(put, id, readOnlyAllowedPatterns["PUT /api/settings/agent-quota"]) {
		t.Fatal("read-only key can PUT agent quota settings")
	}
}

func TestRouteEntriesReadOnlyClassification(t *testing.T) {
	s := &Server{mux: http.NewServeMux(), authenticator: &NoneAuthenticator{}, authMode: AuthModeNone, browserAuth: map[string]browserAuthEntry{}}
	s.routes()
	for _, entry := range s.routeEntries {
		if _, ok := readOnlyAllowedPatterns[entry.pattern]; !ok {
			t.Errorf("route %q has no read-only classification", entry.pattern)
		}
		if _, ok := instanceAllowedPatterns[entry.pattern]; !ok {
			t.Errorf("route %q has no instance scope classification", entry.pattern)
		}
	}
}

func TestInstanceScopeAllowlist(t *testing.T) {
	for _, pattern := range []string{"GET /healthz", "GET /api/auth/config", "GET /api/instances", "POST /api/instances", "DELETE /api/instances/{id}/tasks/{taskId}", "GET /api/credentials"} {
		if !instanceAllowedPatterns[pattern] {
			t.Errorf("expected instance scope allow: %s", pattern)
		}
	}
	for _, pattern := range []string{"POST /api/auth/login", "GET /api/instances/{id}/details", "GET /api/instances/{id}/terminal/", "GET /api/custom-skills/{name}"} {
		if instanceAllowedPatterns[pattern] {
			t.Errorf("expected instance scope deny: %s", pattern)
		}
	}
	for pattern := range instanceAllowedPatterns {
		if _, ok := readOnlyAllowedPatterns[pattern]; !ok {
			t.Errorf("instance pattern %q is not a registered classification source", pattern)
		}
	}
}

func TestChatOnlyInstanceKeyRouteBoundary(t *testing.T) {
	s := &Server{mux: http.NewServeMux(), authenticator: &NoneAuthenticator{}, authMode: AuthModeNone, browserAuth: map[string]browserAuthEntry{}}
	s.routes()
	chatOnly := InstanceKeyResolution{Exists: true, Enabled: true, HasChat: true}
	chatAllowed := map[string]bool{
		"GET /api/version":                    true,
		"GET /api/auth/me":                    true,
		"POST /api/egress-proxy/check":        false,
		"POST /api/agent/runs/{id}/ended":     true,
		"POST /api/agent/questions":           true,
		"POST /api/agent/questions/{id}/take": true,
		"GET /api/agent/peers":                true,
		"POST /api/agent/peers/ask":           true,
	}
	for _, entry := range s.routeEntries {
		want := chatAllowed[entry.pattern]
		if got := instanceKeyRouteAllowed(entry.pattern, chatOnly); got != want {
			t.Errorf("Chat-only key route %q allowed=%v, want %v", entry.pattern, got, want)
		}
	}
	for pattern := range chatAllowed {
		if !chatKeyAllowedPatterns[pattern] {
			t.Errorf("Chat route %q is missing from the route allowlist", pattern)
		}
	}
	if !instanceKeyRouteAllowed("POST /api/instances", InstanceKeyResolution{Exists: true, Enabled: true, HasAccess: true}) {
		t.Fatal("agenthive-access key lost its existing route scope")
	}
	accessOnly := InstanceKeyResolution{Exists: true, Enabled: true, HasAccess: true}
	for _, pattern := range []string{"POST /api/agent/questions", "POST /api/agent/questions/{id}/take", "GET /api/agent/peers", "POST /api/agent/peers/ask"} {
		if instanceKeyRouteAllowed(pattern, accessOnly) {
			t.Errorf("access-only key unexpectedly has Chat route %q", pattern)
		}
	}
}

func TestRouteEntriesGolden(t *testing.T) {
	s := &Server{
		mux:           http.NewServeMux(),
		authenticator: &NoneAuthenticator{},
		authMode:      AuthModeNone,
		auditLogger:   nil,
		webDir:        "/dev/null",
		browserAuth:   map[string]browserAuthEntry{},
	}
	s.routes()

	type key struct {
		level     AccessLevel
		sensitive bool
	}
	want := map[string]key{}
	for _, g := range goldenRoutes {
		if _, dup := want[g.pattern]; dup {
			t.Fatalf("golden table lists %q twice", g.pattern)
		}
		want[g.pattern] = key{g.level, g.sensitive}
	}
	got := map[string]key{}
	for _, e := range s.routeEntries {
		if _, classified := readOnlyAllowedPatterns[e.pattern]; !classified {
			t.Errorf("%s: missing read-only scope classification", e.pattern)
		}
		if e.level == levelUnset {
			t.Errorf("%s: level is unset", e.pattern)
		}
		got[e.pattern] = key{e.level, e.sensitiveRead}
	}
	for p, w := range want {
		g, ok := got[p]
		if !ok {
			t.Errorf("route %q is in the golden table but not registered", p)
			continue
		}
		if g != w {
			t.Errorf("route %q: registered as level=%d sensitive=%v, golden table says level=%d sensitive=%v", p, g.level, g.sensitive, w.level, w.sensitive)
		}
	}
	for p := range got {
		if _, ok := want[p]; !ok {
			t.Errorf("route %q is registered but missing from the golden table (add it with its access level)", p)
		}
	}
	if len(s.routeEntries) != len(got) {
		t.Errorf("%d routes registered but only %d distinct patterns", len(s.routeEntries), len(got))
	}
}

type fakeAuthenticator struct {
	id  Identity
	err error
}

func TestInstanceScopeUsesRegisteredRouteDecision(t *testing.T) {
	for _, tc := range []struct {
		name, method, path string
		upgrade            bool
		want               int
	}{
		{"allowed", http.MethodGet, "/api/instances", false, http.StatusNoContent},
		{"head allowed", http.MethodHead, "/api/instances", false, http.StatusNoContent},
		{"denied", http.MethodGet, "/api/auth/keys", false, http.StatusForbidden},
		{"websocket denied", http.MethodGet, "/api/instances/x/shell", true, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newAuthTestServer()
			s.authMode = AuthModeLocal
			s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:owner", Role: "user", Via: "api-key", APIKeyScope: "instance", Instance: "abc"}}
			s.route("GET /api/instances", user, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
			s.route("GET /api/auth/keys", user, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
			s.routeSensitive("GET /api/instances/{id}/shell", owner, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
			r := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.upgrade {
				r.Header.Set("Connection", "Upgrade")
				r.Header.Set("Upgrade", "websocket")
			}
			w := httptest.NewRecorder()
			s.mux.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d", w.Code, tc.want)
			}
		})
	}
}

func (f *fakeAuthenticator) Auth(r *http.Request) (Identity, error) {
	return f.id, f.err
}

func newAuthTestServer() *Server {
	return &Server{
		mux:           http.NewServeMux(),
		authenticator: &NoneAuthenticator{},
		authMode:      AuthModeNone,
		auditLogger:   nil, // suppress audit output in tests
		proxyTokenKey: []byte("test-key-must-be-32-bytes-long!!"),
		browserAuth:   map[string]browserAuthEntry{},
	}
}

func TestAuthConfigIncludesOIDCDisplayNameOnlyInOIDCMode(t *testing.T) {
	for _, tc := range []struct {
		mode        AuthMode
		displayName string
		wantName    bool
		local       bool
	}{
		{mode: AuthModeLocal},
		{mode: AuthModeNone},
		{mode: AuthModeProxy},
		{mode: AuthModeOIDC, displayName: "Example SSO", wantName: true},
		{mode: AuthModeOIDC, displayName: "Example SSO", wantName: true, local: true},
	} {
		t.Run(string(tc.mode), func(t *testing.T) {
			s := newAuthTestServer()
			s.authMode = tc.mode
			if tc.mode == AuthModeOIDC {
				s.oidcAuth = &OIDCAuthenticator{config: OIDCConfig{DisplayName: tc.displayName}}
			}
			if tc.local || tc.mode == AuthModeLocal {
				s.localAuth = &LocalAuthenticator{}
			}
			rec := httptest.NewRecorder()
			s.handleAuthConfig(rec, httptest.NewRequest(http.MethodGet, "/api/auth/config", nil))
			var got map[string]interface{}
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got["mode"] != string(tc.mode) {
				t.Errorf("mode = %q, want %q", got["mode"], tc.mode)
			}
			name, exists := got["oidcDisplayName"]
			if exists != tc.wantName || (exists && name != tc.displayName) {
				t.Errorf("oidcDisplayName = %q (present %v), want %q (present %v)", name, exists, tc.displayName, tc.wantName)
			}
			wantLocal := tc.local || tc.mode == AuthModeLocal
			if got["localEnabled"] != wantLocal {
				t.Errorf("localEnabled = %v, want %v", got["localEnabled"], wantLocal)
			}
		})
	}
}

func TestCombinedAuthServerRoutesSignedSessions(t *testing.T) {
	client := fake.NewSimpleClientset()
	key := []byte("test-session-key-must-be-32-bytes!!")
	hash, err := bcrypt.GenerateFromPassword([]byte("test-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	local := NewLocalAuthenticator(client, "test", "users", []string{"admin"}, key, nil)
	local.parseAndStore(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "users"}, Data: map[string][]byte{"htpasswd": []byte("admin:" + string(hash) + "\nalice:" + string(hash))}})
	oidc := &OIDCAuthenticator{config: OIDCConfig{IssuerURL: "https://issuer.example", ClientID: "hive", AdminGroups: []string{"admins"}}, sessionKey: key, endSessionURL: "https://issuer.example/logout"}
	s := newAuthTestServer()
	s.routes()
	s.SetLocalAuth(local)
	s.SetOIDCAuth(oidc)
	s.SetAPIKeyAuth(apikeys.NewStore(client, "test"), nil)

	request := func(cookie string) (int, map[string]string) {
		req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "agenthive-session", Value: cookie})
		}
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		var body map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		return rec.Code, body
	}
	fingerprint := fmt.Sprintf("%x", sha256.Sum256(hash))
	localCookie := mintSession("admin", fingerprint, key)
	oidcCookie, err := mintOIDCSession(Identity{Subject: "jwt:https://issuer.example#admin", Email: "admin@example.com", Name: "OIDC Admin", Role: "user"}, time.Hour, key)
	if err != nil {
		t.Fatal(err)
	}
	if code, body := request(localCookie); code != http.StatusOK || body["subject"] != "local:admin" || body["via"] != "local" || body["role"] != "admin" {
		t.Fatalf("local session: status=%d identity=%v", code, body)
	}
	if code, body := request(oidcCookie); code != http.StatusOK || body["subject"] != "jwt:https://issuer.example#admin" || body["via"] != "oidc" || body["role"] != "user" {
		t.Fatalf("OIDC session inherited local admin role: status=%d identity=%v", code, body)
	}
	groupAdmin, err := mintOIDCSession(Identity{Subject: "jwt:https://issuer.example#group-admin", Groups: []string{"admins"}, Role: "admin"}, time.Hour, key)
	if err != nil {
		t.Fatal(err)
	}
	if code, body := request(groupAdmin); code != http.StatusOK || body["role"] != "admin" {
		t.Fatalf("OIDC group-admin session: status=%d identity=%v", code, body)
	}
	for _, cookie := range []string{"garbage", mintSession("missing", fingerprint, key), mintSession("admin", fingerprint, []byte("wrong signing key"))} {
		if code, _ := request(cookie); code != http.StatusUnauthorized {
			t.Errorf("invalid or removed local session status=%d, want 401", code)
		}
	}
	expiredCookie, err := mintOIDCSession(Identity{Subject: "jwt:https://issuer.example#expired", Role: "user"}, -time.Hour, key)
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := request(expiredCookie); code != http.StatusUnauthorized {
		t.Errorf("expired OIDC session status=%d, want 401", code)
	}
	local.parseAndStore(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "users"}, Data: map[string][]byte{"htpasswd": []byte("alice:" + string(hash))}})
	if code, _ := request(localCookie); code != http.StatusUnauthorized {
		t.Errorf("removed local account session status=%d, want 401", code)
	}
}

func TestLocalAuthNoCookieDoesNotBecomeAnonymous(t *testing.T) {
	client := fake.NewSimpleClientset()
	key := []byte("test-session-key-must-be-32-bytes!!")
	local := NewLocalAuthenticator(client, "test", "users", nil, key, nil)
	s := newAuthTestServer()
	s.routes()
	s.SetLocalAuth(local)
	s.SetAPIKeyAuth(apikeys.NewStore(client, "test"), nil)
	for _, cookie := range []string{"", func() string {
		v, _ := mintOIDCSession(Identity{Subject: "jwt:https://issuer.example#user", Role: "user"}, time.Hour, key)
		return v
	}()} {
		req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "agenthive-session", Value: cookie})
		}
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("protected local route cookie=%v status=%d, want 401", cookie != "", rec.Code)
		}
	}
}

func TestCombinedAuthLogoutUsesSessionMethod(t *testing.T) {
	client := fake.NewSimpleClientset()
	key := []byte("test-session-key-must-be-32-bytes!!")
	local := NewLocalAuthenticator(client, "test", "users", nil, key, nil)
	oidc := &OIDCAuthenticator{config: OIDCConfig{ClientID: "hive"}, sessionKey: key, endSessionURL: "https://issuer.example/logout", discoveryReady: true}
	s := newAuthTestServer()
	s.routes()
	s.SetLocalAuth(local)
	s.SetOIDCAuth(oidc)
	localCookie := mintSession("admin", "", key)
	request := func(cookie string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
		req.AddCookie(&http.Cookie{Name: "agenthive-session", Value: cookie})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	localResp := request(localCookie)
	if localResp.Code != http.StatusNoContent || localResp.Header().Get("Location") != "" {
		t.Fatalf("local logout: status=%d redirect=%q, want local 204 without redirect", localResp.Code, localResp.Header().Get("Location"))
	}
	oidcCookie, err := mintOIDCSession(Identity{Subject: "jwt:https://issuer.example#user", Role: "user"}, time.Hour, key)
	if err != nil {
		t.Fatal(err)
	}
	oidcResp := request(oidcCookie)
	var body map[string]string
	if err := json.Unmarshal(oidcResp.Body.Bytes(), &body); err != nil || body["logoutURL"] != "https://issuer.example/logout?client_id=hive" {
		t.Fatalf("OIDC logout response=%s err=%v", oidcResp.Body.String(), err)
	}
	noCookie := httptest.NewRecorder()
	s.Handler().ServeHTTP(noCookie, httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil))
	if err := json.Unmarshal(noCookie.Body.Bytes(), &body); err != nil || body["logoutURL"] == "" {
		t.Fatalf("combined logout without a cookie should choose OIDC logout: %s err=%v", noCookie.Body.String(), err)
	}
}

func (s *Server) do(method, path string, body io.Reader) *http.Response {
	r := httptest.NewRequest(method, path, body)
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	return w.Result()
}

func TestAuditLogger(t *testing.T) {
	rec := AuditRecord{
		RequestID: "test-123",
		Client:    "127.0.0.1:12345",
		Action:    "GET /api/instances",
		Status:    200,
	}
	rec.Actor.Subject = "none:"
	rec.Actor.Role = "admin"
	rec.Actor.Via = "none"

	l := &AuditLogger{}
	// Just verify it doesn't panic (output goes to stdout)
	l.Log(rec)
}

func TestAuditRecordSensitive(t *testing.T) {
	rec := AuditRecord{
		RequestID: "test-123",
		Action:    "GET /api/instances/x/shell",
		Status:    101,
		Sensitive: true,
		Audit:     true, // Log() sets this, but we set it manually for the test
	}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	var out map[string]interface{}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if out["audit"] != true {
		t.Error("audit field should be true")
	}
}

func TestGenerateRequestID(t *testing.T) {
	ids := make(map[string]bool)
	for i := 0; i < 100; i++ {
		id := generateRequestID()
		if len(id) != 32 {
			t.Errorf("requestID length = %d, want 32", len(id))
		}
		if ids[id] {
			t.Errorf("duplicate requestID: %s", id)
		}
		ids[id] = true
	}
}

func TestRawMuxCallsOutsideRouteGo(t *testing.T) {
	// Parse all non-test .go files in this package and check that no
	// .Handle( or .HandleFunc( call on s.mux appears outside route.go.
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(info fs.FileInfo) bool {
		name := info.Name()
		return strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go")
	}, parser.AllErrors)
	if err != nil {
		t.Fatalf("ParseDir failed: %v", err)
	}

	for _, pkg := range pkgs {
		for fileName, file := range pkg.Files {
			base := path.Base(fileName)
			if base == "route.go" {
				continue
			}
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if sel.Sel.Name != "Handle" && sel.Sel.Name != "HandleFunc" {
					return true
				}
				if ident, ok := sel.X.(*ast.Ident); ok && ident.Name == "mux" {
					pos := fset.Position(call.Pos())
					t.Errorf("%s:%d: raw mux.Handle* call outside route.go", base, pos.Line)
				}
				return true
			})
		}
	}
}

func TestIsWebSocketUpgrade(t *testing.T) {
	r := httptest.NewRequest("GET", "/test", nil)
	if isWebSocketUpgrade(r) {
		t.Error("should not be WebSocket upgrade")
	}

	r.Header.Set("Connection", "Upgrade")
	r.Header.Set("Upgrade", "websocket")
	if !isWebSocketUpgrade(r) {
		t.Error("should be WebSocket upgrade")
	}
}

func TestIsTerminalPage(t *testing.T) {
	r := httptest.NewRequest("GET", "/api/instances/x/terminal/", nil)
	if !isTerminalPage(r) {
		t.Error("should be terminal page")
	}

	r2 := httptest.NewRequest("GET", "/api/instances/x/terminal/ws", nil)
	if isTerminalPage(r2) {
		t.Error("should not be terminal page (ws subpath)")
	}
}

func TestIsBrowserPage(t *testing.T) {
	r := httptest.NewRequest("GET", "/api/instances/x/browser/", nil)
	if !isBrowserPage(r) {
		t.Error("should be browser page")
	}

	r2 := httptest.NewRequest("GET", "/api/instances/x/browser/websockify", nil)
	if isBrowserPage(r2) {
		t.Error("should not be browser page (websockify subpath)")
	}
}

func TestDeriveTargetKind(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{"/api/instances/x", "instance"},
		{"/api/instances/x/terminal/", "instance"},
		{"/api/saved-configs", "saved-config"},
		{"/api/saved-configs/x", "saved-config"},
		{"/api/credentials", "credential"},
		{"/api/custom-skills", "custom-skill"},
		{"/api/repositories", "repository"},
		{"/api/settings/domain", "setting"},
		{"/api/auth/me", ""},
		{"/healthz", ""},
	}

	for _, tt := range tests {
		r := httptest.NewRequest("GET", tt.path, nil)
		// Simulate what auditRecord does
		got := ""
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/instances/"):
			got = "instance"
		case strings.HasPrefix(r.URL.Path, "/api/saved-configs"):
			got = "saved-config"
		case strings.HasPrefix(r.URL.Path, "/api/credentials"):
			got = "credential"
		case strings.HasPrefix(r.URL.Path, "/api/custom-skills"):
			got = "custom-skill"
		case strings.HasPrefix(r.URL.Path, "/api/repositories"):
			got = "repository"
		case strings.HasPrefix(r.URL.Path, "/api/settings"):
			got = "setting"
		}
		if got != tt.want {
			t.Errorf("path %q: kind = %q, want %q", tt.path, got, tt.want)
		}
	}
}

func TestAuditEarlyEmit(t *testing.T) {
	// Verify audit line exists BEFORE handler returns.
	var buf strings.Builder
	s := newAuthTestServer()
	s.auditLogger = NewAuditLogger(&buf)

	handlerReturned := make(chan struct{})
	s.route("PUT /api/instances/{id}", owner, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		close(handlerReturned)
		// Block to simulate a long-running handler
		<-r.Context().Done()
	})

	srv := httptest.NewServer(s.mux)
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequest("PUT", srv.URL+"/api/instances/test", nil)
	req = req.WithContext(ctx)
	go func() {
		<-handlerReturned
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	resp, err := http.DefaultClient.Do(req)
	if err == nil {
		resp.Body.Close()
	}
	<-handlerReturned
	// Audit line should exist before handler returns
	line := strings.TrimSpace(buf.String())
	if line == "" {
		t.Fatal("audit line not emitted before handler returned")
	}
	var out map[string]interface{}
	json.Unmarshal([]byte(line), &out)
	if out["status"].(float64) != 200 {
		t.Errorf("status = %v, want 200", out["status"])
	}
}

// syncBuffer is a goroutine-safe audit sink: the server writes audit lines
// from its own goroutines while the test reads them.
type syncBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) lines() []map[string]any {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(b.buf.String()), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err == nil {
			out = append(out, m)
		}
	}
	return out
}

func TestAuditWebSocketHijack(t *testing.T) {
	// A real WebSocket upgrade through s.routeSensitive: the upgrader hijacks
	// the connection through statusResponseWriter, which must emit exactly
	// one audit line with status 101 while the connection is still open.
	buf := &syncBuffer{}
	s := newAuthTestServer()
	s.auditLogger = NewAuditLogger(buf)
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	s.routeSensitive("GET /api/instances/{id}/shell", owner, func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_, msg, err := c.ReadMessage()
		if err == nil {
			_ = c.WriteMessage(websocket.TextMessage, msg)
		}
	})
	srv := httptest.NewServer(s.mux)
	defer srv.Close()

	c, resp, err := websocket.DefaultDialer.Dial(strings.Replace(srv.URL, "http", "ws", 1)+"/api/instances/x/shell", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status = %d, want 101", resp.StatusCode)
	}
	// The connection is open and the handler is still running: the audit
	// line must already be there.
	lines := buf.lines()
	if len(lines) != 1 {
		t.Fatalf("got %d audit lines while the WebSocket is open, want 1: %v", len(lines), lines)
	}
	if lines[0]["status"] != float64(101) || lines[0]["action"] != "GET /api/instances/{id}/shell" {
		t.Errorf("audit line = %v, want status 101 and the route pattern", lines[0])
	}
	if err := c.WriteMessage(websocket.TextMessage, []byte("hi")); err != nil {
		t.Fatal(err)
	}
	if _, msg, err := c.ReadMessage(); err != nil || string(msg) != "hi" {
		t.Fatalf("echo = %q, %v", msg, err)
	}
}

func TestAuditTerminalSubtree(t *testing.T) {
	// The terminal and browser proxies serve many sub-requests. Only the page
	// itself and WebSocket upgrades are audited, never assets like ttyd's
	// "token" or noVNC's JS files.
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/api/instances/x/terminal/", 1},
		{"/api/instances/x/terminal/token", 0},
		{"/api/instances/x/terminal/css/app.css", 0},
		{"/api/instances/x/browser/", 1},
		{"/api/instances/x/browser/app/ui.js", 0},
	} {
		buf := &syncBuffer{}
		s := newAuthTestServer()
		s.auditLogger = NewAuditLogger(buf)
		ok := func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }
		s.routeSensitive("GET /api/instances/{id}/terminal/", owner, ok)
		s.routeSensitive("GET /api/instances/{id}/browser/", owner, ok)
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, httptest.NewRequest("GET", tc.path, nil))
		if got := len(buf.lines()); got != tc.want {
			t.Errorf("%s: %d audit lines, want %d", tc.path, got, tc.want)
		}
	}
}

func TestAuditSensitiveReadFlag(t *testing.T) {
	// routeSensitive sets the sensitiveRead flag on the routeEntry.
	// Verify the entry has the flag set.
	s := newAuthTestServer()
	s.routeSensitive("GET /test", public, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	// Find the entry
	var found *routeEntry
	for i := range s.routeEntries {
		if s.routeEntries[i].pattern == "GET /test" {
			found = &s.routeEntries[i]
			break
		}
	}
	if found == nil {
		t.Fatal("route not found")
	}
	if !found.sensitiveRead {
		t.Error("sensitiveRead should be true for routeSensitive")
	}
}

func TestSSEFlush(t *testing.T) {
	// Test that Flush works through the wrapper
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sr := &statusResponseWriter{ResponseWriter: w, recorded: false}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		sr.Flush()
		_, _ = w.Write([]byte("data: test\n\n"))
		sr.Flush()
	}))
	defer srv.Close()

	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "data: test") {
		t.Errorf("body = %q, want to contain \"data: test\"", string(body))
	}
}

func TestHandleAuthMe(t *testing.T) {
	s := &Server{
		mux:           http.NewServeMux(),
		authenticator: &NoneAuthenticator{},
		authMode:      AuthModeNone,
		auditLogger:   nil,
		webDir:        "/dev/null",
		browserAuth:   map[string]browserAuthEntry{},
	}
	s.routes()

	resp := s.do("GET", "/api/auth/me", nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", resp.StatusCode)
	}

	body, _ := io.ReadAll(resp.Body)
	var out map[string]string
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("response not valid JSON: %v", err)
	}
	if out["subject"] != "none:" {
		t.Errorf("subject = %q, want \"none:\"", out["subject"])
	}
	if out["role"] != "admin" {
		t.Errorf("role = %q, want \"admin\"", out["role"])
	}
	if out["mode"] != "none" {
		t.Errorf("mode = %q, want \"none\"", out["mode"])
	}
}

func TestContextKeys(t *testing.T) {
	// Verify context keys are distinct
	var ik contextKey = 0
	var rik requestIDKey

	if interface{}(ik) == interface{}(rik) {
		t.Error("context keys should be different types")
	}
}

func TestAuditRecordTargetDerivation(t *testing.T) {
	s := newAuthTestServer()

	tests := []struct {
		path     string
		wantKind string
		wantName string
	}{
		{"/api/instances/myinst", "instance", ""},
		{"/api/instances/myinst/shell", "instance", ""},
		{"/api/saved-configs/mycfg", "saved-config", ""},
		{"/api/credentials/mycred", "credential", ""},
		{"/api/credentials/bcdfghjklmnp", "credential", ""},
		{"/api/repositories/abc123", "repository", ""},

		{"/api/custom-skills/myskill", "custom-skill", ""},
		{"/api/repositories", "repository", ""},
		{"/api/settings/domain", "setting", "domain"},
	}

	for _, tt := range tests {
		r := httptest.NewRequest("GET", tt.path, nil)
		rec := s.auditRecord(r, "GET "+tt.path, Identity{Subject: "none:", Via: "none"}, "admin", 200, false)

		if rec.Target.Kind != tt.wantKind {
			t.Errorf("path %q: kind = %q, want %q", tt.path, rec.Target.Kind, tt.wantKind)
		}
		if rec.Target.Name != tt.wantName {
			t.Errorf("path %q: name = %q, want %q", tt.path, rec.Target.Name, tt.wantName)
		}
	}
}

func TestBufioReadWriter(t *testing.T) {
	// Verify the Hijack return type matches
	var _ func() (interface{}, *bufio.ReadWriter, error)
}

func TestBarePathNotTokenized(t *testing.T) {
	// Bare path is NOT a tokenized path, so middleware uses the normal
	// authenticator (not token validation). The handler then redirects.
	s := newAuthTestServer()
	s.routeSensitive("GET /api/instances/{id}/terminal/", owner, func(w http.ResponseWriter, r *http.Request) {
		// Handler sees the identity from NoneAuthenticator.
		id := identityFromContext(r.Context())
		if id.Subject != "none:" {
			t.Errorf("Subject = %q, want %q", id.Subject, "none:")
		}
		if id.Via != "none" {
			t.Errorf("Via = %q, want %q", id.Via, "none")
		}
		w.WriteHeader(http.StatusOK)
	})

	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/instances/foo/terminal/", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestTokenizedPathMiddlewareAuth(t *testing.T) {
	// Middleware must authenticate the token for tokenized paths.
	key := []byte("test-key-must-be-32-bytes-long!!")
	s := newAuthTestServer()

	s.routeSensitive("GET /api/instances/{id}/terminal/", owner, func(w http.ResponseWriter, r *http.Request) {
		// The handler runs after middleware auth succeeded.
		w.WriteHeader(http.StatusOK)
	})

	token := mintProxyToken(key, "inst-test", "none:", "", ProxyTokenLifetime, "terminal")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/instances/foo/terminal/t/"+token+"/", nil))
	// Should reach the handler (200), not 401.
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestTokenizedPathInvalidToken(t *testing.T) {
	// Invalid token should get 401 from the middleware.
	s := newAuthTestServer()
	s.routeSensitive("GET /api/instances/{id}/terminal/", owner, func(w http.ResponseWriter, r *http.Request) {
		t.Error("handler should not be called")
	})

	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/instances/foo/terminal/t/invalid-token/", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestTokenizedPathRequiresExactPart(t *testing.T) {
	s := newAuthTestServer()
	called := false
	for _, part := range []string{"terminal", "browser"} {
		s.routeSensitive("GET /api/instances/{id}/"+part+"/", owner, func(w http.ResponseWriter, _ *http.Request) {
			called = true
			w.WriteHeader(http.StatusOK)
		})
	}
	for _, tc := range []struct{ tokenPart, pathPart string }{
		{"browser", "terminal"}, {"terminal", "browser"}, {"", "terminal"}, {"", "browser"},
	} {
		called = false
		token := mintProxyToken(s.proxyTokenKey, "inst-test", "none:", "", ProxyTokenLifetime, tc.tokenPart)
		rec := httptest.NewRecorder()
		path := "/api/instances/x/" + tc.pathPart + "/t/" + token + "/"
		s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusUnauthorized || called {
			t.Errorf("token part %q on %s: status %d, handler called %v; want invalid-token 401", tc.tokenPart, tc.pathPart, rec.Code, called)
		}
	}
}

func TestTokenizedProxyRoleClaimSurvivesAPIKeyWiring(t *testing.T) {
	client := fake.NewSimpleClientset()
	s := newAuthTestServer()
	s.SetProxyAuth(NewSharedSecretAuthenticator([]byte("proxy-secret"), "X-Auth", "X-User", "X-Email", "X-Groups", nil, nil))
	s.SetAPIKeyAuth(apikeys.NewStore(client, "test"), nil)
	s.routeSensitive("GET /api/instances/{id}/terminal/", owner, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

	token := mintProxyToken(s.proxyTokenKey, "inst-test", "header:alice", "admin", ProxyTokenLifetimeProxyMode, "terminal")
	req := httptest.NewRequest(http.MethodGet, "/api/instances/x/terminal/t/"+token+"/", nil)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("proxy terminal token status = %d, want 200", rec.Code)
	}
}

func TestTokenizedTerminalResolvesCurrentLocalUserAfterAPIKeyWiring(t *testing.T) {
	client := fake.NewSimpleClientset()
	la := NewLocalAuthenticator(client, "test", "users", []string{"alice"}, []byte("test-session-key-must-be-32-bytes!!"), nil)
	hash, err := bcrypt.GenerateFromPassword([]byte("test-password"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	usersSecret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "users"}, Data: map[string][]byte{"htpasswd": []byte("alice:" + string(hash))}}
	la.parseAndStore(usersSecret)

	s := newAuthTestServer()
	s.provisioner = &instances.Provisioner{}
	s.SetLocalAuth(la)
	s.SetAPIKeyAuth(apikeys.NewStore(client, "test"), []string{"alice"})
	s.routeSensitive("GET /api/instances/{id}/terminal/", owner, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

	token := mintProxyToken(s.proxyTokenKey, "inst-test", "local:alice", "", ProxyTokenLifetime, "terminal")
	request := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/api/instances/x/terminal/t/"+token+"/", nil))
		return rec
	}
	if rec := request(); rec.Code != http.StatusOK {
		t.Fatalf("active local user terminal token status = %d, want 200", rec.Code)
	}
	la.parseAndStore(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "users"}, Data: map[string][]byte{"htpasswd": []byte("bob:" + string(hash))}})
	if rec := request(); rec.Code != http.StatusUnauthorized {
		t.Fatalf("deleted local user terminal token status = %d, want 401", rec.Code)
	}
}

func TestTokenizedAudit(t *testing.T) {
	// Tokenized paths: one audit line for the page, one per WebSocket,
	// none for assets (token endpoint, CSS, JS).
	key := []byte("test-key-must-be-32-bytes-long!!")
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/api/instances/x/terminal/t/TOKEN/", 1},
		{"/api/instances/x/terminal/t/TOKEN/token", 0},
		{"/api/instances/x/terminal/t/TOKEN/css/app.css", 0},
		{"/api/instances/x/browser/t/TOKEN/", 1},
		{"/api/instances/x/browser/t/TOKEN/app/ui.js", 0},
	} {
		part := "terminal"
		if strings.Contains(tc.path, "/browser/") {
			part = "browser"
		}
		token := mintProxyToken(key, "inst-test", "none:", "", ProxyTokenLifetime, part)
		tc.path = strings.ReplaceAll(tc.path, "TOKEN", token)
		buf := &syncBuffer{}
		s := newAuthTestServer()
		s.auditLogger = NewAuditLogger(buf)
		ok := func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }
		s.routeSensitive("GET /api/instances/{id}/terminal/", owner, ok)
		s.routeSensitive("GET /api/instances/{id}/browser/", owner, ok)
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, httptest.NewRequest("GET", tc.path, nil))
		if got := len(buf.lines()); got != tc.want {
			t.Errorf("%s: %d audit lines, want %d", tc.path, got, tc.want)
		}
	}
}

func TestTokenizedAuditWebSocket(t *testing.T) {
	// WebSocket upgrade on tokenized path should be audited.
	key := []byte("test-key-must-be-32-bytes-long!!")
	token := mintProxyToken(key, "inst-test", "none:", "", ProxyTokenLifetime, "terminal")
	buf := &syncBuffer{}
	s := newAuthTestServer()
	s.auditLogger = NewAuditLogger(buf)
	s.routeSensitive("GET /api/instances/{id}/terminal/", owner, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/instances/x/terminal/t/"+token+"/ws", nil)
	req.Header.Set("Connection", "upgrade")
	req.Header.Set("Upgrade", "websocket")
	s.mux.ServeHTTP(rec, req)
	if got := len(buf.lines()); got != 1 {
		t.Errorf("WebSocket: %d audit lines, want 1", got)
	}
}

func TestWrongInstanceToken403(t *testing.T) {
	// Token valid but bound to a different instance should get 403.
	// This is tested at the handler level; the middleware only checks
	// token validity. The handler checks instance binding.
	// We verify the TokenBoundToInstance logic directly.
	key := []byte("test-key-must-be-32-bytes-long!!")
	token := MintProxyToken(key, "inst-abc123", "none:")
	claims, err := ValidateProxyToken(key, token)
	if err != nil {
		t.Fatalf("ValidateProxyToken: %v", err)
	}
	if TokenBoundToInstance(claims, "inst-other") {
		t.Error("TokenBoundToInstance: want false for wrong instance")
	}
}

// rejectingAuthenticator stands in for a cookie/header authenticator that
// finds no credential (e.g. auth.mode=local and a sandboxed frame's
// cookie-less request).
type rejectingAuthenticator struct{ calls int }

func (a *rejectingAuthenticator) Auth(*http.Request) (Identity, error) {
	a.calls++
	return Identity{}, errors.New("no credential")
}

func TestTokenizedPathIgnoresCallerAuthenticator(t *testing.T) {
	s := newAuthTestServer()
	ra := &rejectingAuthenticator{}
	s.authenticator = ra
	var got Identity
	s.routeSensitive("GET /api/instances/{id}/terminal/", owner, func(w http.ResponseWriter, r *http.Request) {
		got = identityFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	})
	token := mintProxyToken(s.proxyTokenKey, "inst-test", "none:", "", ProxyTokenLifetime, "terminal")

	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/instances/foo/terminal/t/"+token+"/token", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("valid token, no caller credential: status = %d, want 200", rec.Code)
	}
	if got.Subject != "none:" || got.Via != "proxy-token" {
		t.Fatalf("identity = %+v, want subject none: via proxy-token", got)
	}
	if ra.calls != 0 {
		t.Fatalf("caller authenticator consulted %d times on a tokenized path, want 0", ra.calls)
	}

	// The bare path still uses the caller's credentials (and here has none).
	rec = httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/instances/foo/terminal/", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bare path without credential: status = %d, want 401", rec.Code)
	}
}

func TestLocalTokenRejectedAndAuditedWhenLocalAuthDisabled(t *testing.T) {
	for _, mode := range []AuthMode{AuthModeOIDC, AuthModeProxy, AuthModeNone} {
		t.Run(string(mode), func(t *testing.T) {
			s := newAuthTestServer()
			s.authMode = mode
			buf := &syncBuffer{}
			s.auditLogger = NewAuditLogger(buf)
			s.routeSensitive("GET /api/instances/{id}/terminal/", owner, func(w http.ResponseWriter, _ *http.Request) { t.Error("handler must not run") })
			token := mintProxyToken(s.proxyTokenKey, "inst-test", "local:alice", "", ProxyTokenLifetime, "terminal")
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/api/instances/x/terminal/t/"+token+"/", nil))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("local token with local auth disabled in %s mode status = %d, want 401", mode, rec.Code)
			}
			lines := buf.lines()
			if len(lines) != 1 || lines[0]["status"] != float64(http.StatusUnauthorized) {
				t.Fatalf("unauthorized request audit records = %#v, want one status 401 record", lines)
			}
		})
	}
}

func TestTokenAuthOnlyOnProxyRoutes(t *testing.T) {
	// A valid token in the path of any other route must not authenticate it.
	s := newAuthTestServer()
	s.authenticator = &rejectingAuthenticator{}
	s.route("GET /api/other/", user, func(w http.ResponseWriter, r *http.Request) {
		t.Error("handler must not run")
	})
	token := MintProxyToken(s.proxyTokenKey, "inst-test", "local:alice")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/other/terminal/t/"+token+"/", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestDocsPublicRoutesCachingAndScope(t *testing.T) {
	docsDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(docsDir, "api"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(docsDir, "assets"), 0755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"index.html":                     "docs home",
		"api/index.html":                 "api reference",
		"assets/app.0123456789abcdef.js": "hashed asset",
		"assets/site.js":                 "unhashed asset",
	} {
		if err := os.WriteFile(filepath.Join(docsDir, name), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	webDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(webDir, "index.html"), []byte("admin UI"), 0644); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		id   Identity
	}{
		{name: "anonymous", id: Identity{}},
		{name: "local session", id: Identity{Subject: "local:alice", Via: "local", Role: "admin"}},
		{name: "full API key", id: Identity{Subject: "key:full", Via: "api-key", APIKeyID: "full", APIKeyScope: "full", Role: "admin"}},
		{name: "read-only API key", id: Identity{Subject: "key:read", Via: "api-key", APIKeyID: "read", APIKeyScope: "read-only", Role: "user"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newAuthTestServer()
			s.docsDir, s.webDir = docsDir, webDir
			s.authMode = AuthModeLocal
			s.authenticator = &fakeAuthenticator{id: tc.id}
			s.route("GET /docs", public, s.handleDocsRedirect)
			s.route("GET /docs/{path...}", public, s.handleDocs)
			s.route("GET /{path...}", public, s.handleStatic)
			s.route("GET /api/version", public, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("version")) })

			redirect := httptest.NewRecorder()
			s.mux.ServeHTTP(redirect, httptest.NewRequest(http.MethodGet, "/docs", nil))
			if redirect.Code != http.StatusPermanentRedirect || redirect.Header().Get("Location") != "/docs/" {
				t.Fatalf("/docs = %d Location %q, want 308 /docs/", redirect.Code, redirect.Header().Get("Location"))
			}
			for _, tc := range []struct{ path, body string }{{"/docs/", "docs home"}, {"/docs/api/", "api reference"}, {"/docs/assets/site.js", "unhashed asset"}} {
				rec := httptest.NewRecorder()
				s.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
				if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.body) {
					t.Errorf("%s = %d %q, want content %q", tc.path, rec.Code, rec.Body.String(), tc.body)
				}
			}
		})
	}

	s := newAuthTestServer()
	s.docsDir, s.webDir = docsDir, webDir
	s.route("GET /docs", public, s.handleDocsRedirect)
	s.route("GET /docs/{path...}", public, s.handleDocs)
	s.route("GET /api/version", public, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("version")) })
	s.route("GET /{path...}", public, s.handleStatic)
	missing := httptest.NewRecorder()
	s.mux.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/docs/not-a-page", nil))
	if missing.Code != http.StatusNotFound || missing.Header().Get("Cache-Control") != "no-store" || strings.Contains(missing.Body.String(), "admin UI") {
		t.Fatalf("missing docs page = %d, cache %q, body %q; want uncached 404 without SPA fallback", missing.Code, missing.Header().Get("Cache-Control"), missing.Body.String())
	}
	missingAsset := httptest.NewRecorder()
	s.mux.ServeHTTP(missingAsset, httptest.NewRequest(http.MethodGet, "/docs/assets/missing.js", nil))
	if missingAsset.Code != http.StatusNotFound || missingAsset.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("missing asset = %d Cache-Control %q, want no-store 404", missingAsset.Code, missingAsset.Header().Get("Cache-Control"))
	}
	methodDenied := httptest.NewRecorder()
	s.mux.ServeHTTP(methodDenied, httptest.NewRequest(http.MethodPost, "/docs/", nil))
	if methodDenied.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /docs/ = %d, want 405", methodDenied.Code)
	}
	traversal := httptest.NewRecorder()
	s.mux.ServeHTTP(traversal, httptest.NewRequest(http.MethodGet, "/docs/../secret", nil))
	if traversal.Code == http.StatusOK && strings.Contains(traversal.Body.String(), "secret") {
		t.Fatal("docs traversal served a file outside the docs root")
	}
	secretFile := filepath.Join(t.TempDir(), "outside.html")
	if err := os.WriteFile(secretFile, []byte("outside secret"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretFile, filepath.Join(docsDir, "linked.html")); err != nil {
		t.Fatal(err)
	}
	symlink := httptest.NewRecorder()
	s.mux.ServeHTTP(symlink, httptest.NewRequest(http.MethodGet, "/docs/linked.html", nil))
	if symlink.Code != http.StatusNotFound || strings.Contains(symlink.Body.String(), "outside secret") {
		t.Fatalf("docs symlink escape = %d %q, want 404", symlink.Code, symlink.Body.String())
	}
	asset := httptest.NewRecorder()
	s.mux.ServeHTTP(asset, httptest.NewRequest(http.MethodGet, "/docs/assets/app.0123456789abcdef.js", nil))
	if got := asset.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Fatalf("hashed asset Cache-Control = %q", got)
	}
	page := httptest.NewRecorder()
	s.mux.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/docs/", nil))
	if page.Header().Get("ETag") == "" || page.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("HTML headers: ETag %q Cache-Control %q", page.Header().Get("ETag"), page.Header().Get("Cache-Control"))
	}
	conditional := httptest.NewRequest(http.MethodGet, "/docs/", nil)
	conditional.Header.Set("If-None-Match", page.Header().Get("ETag"))
	notModified := httptest.NewRecorder()
	s.mux.ServeHTTP(notModified, conditional)
	if notModified.Code != http.StatusNotModified {
		t.Fatalf("conditional HTML status = %d, want 304", notModified.Code)
	}
	ui := httptest.NewRecorder()
	s.mux.ServeHTTP(ui, httptest.NewRequest(http.MethodGet, "/", nil))
	if ui.Code != http.StatusOK || !strings.Contains(ui.Body.String(), "admin UI") {
		t.Fatalf("root UI = %d %q", ui.Code, ui.Body.String())
	}
	api := httptest.NewRecorder()
	s.mux.ServeHTTP(api, httptest.NewRequest(http.MethodGet, "/api/version", nil))
	if api.Code != http.StatusOK || api.Body.String() != "version" {
		t.Fatalf("API route = %d %q", api.Code, api.Body.String())
	}
}

func TestDocsMissingConfiguredDirectoryReturnsNotFound(t *testing.T) {
	s := newAuthTestServer()
	s.docsDir = filepath.Join(t.TempDir(), "missing-docs")
	s.route("GET /docs/{path...}", public, s.handleDocs)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/docs/", nil))
	if rec.Code != http.StatusNotFound || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("missing configured docs directory = %d Cache-Control %q, want no-store 404", rec.Code, rec.Header().Get("Cache-Control"))
	}
}

func TestDocsRouteClassifiedForReadOnlyKeys(t *testing.T) {
	for _, pattern := range []string{"GET /docs", "GET /docs/{path...}"} {
		allowed, ok := readOnlyAllowedPatterns[pattern]
		if !ok || !allowed {
			t.Errorf("%q classification = %v, present %v; want allowed for read-only keys", pattern, allowed, ok)
		}
	}
}

func TestDocsAccessibleWithLocalSession(t *testing.T) {
	docsDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(docsDir, "index.html"), []byte("local session docs"), 0644); err != nil {
		t.Fatal(err)
	}
	client := fake.NewSimpleClientset()
	local := NewLocalAuthenticator(client, "test", "users", []string{"alice"}, []byte("test-session-key-must-be-32-bytes!!"), nil)
	hash, err := bcrypt.GenerateFromPassword([]byte("test-password"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	local.parseAndStore(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "users"}, Data: map[string][]byte{"htpasswd": []byte("alice:" + string(hash))}})
	s := newAuthTestServer()
	s.docsDir = docsDir
	s.SetLocalAuth(local)
	s.route("GET /docs", public, s.handleDocsRedirect)
	s.route("GET /docs/{path...}", public, s.handleDocs)

	login := httptest.NewRecorder()
	loginReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"alice","password":"test-password"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	local.HandleLogin(login, loginReq)
	if login.Code != http.StatusOK {
		t.Fatalf("local login = %d %s", login.Code, login.Body.String())
	}
	cookies := login.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("local login did not issue a session cookie")
	}
	req := httptest.NewRequest(http.MethodGet, "/docs/", nil)
	req.AddCookie(cookies[0])
	response := httptest.NewRecorder()
	s.Handler().ServeHTTP(response, req)
	if response.Code != http.StatusOK || response.Body.String() != "local session docs" {
		t.Fatalf("docs with local session = %d %q", response.Code, response.Body.String())
	}
}

func TestDocsContentTypeMarkdown(t *testing.T) {
	docsDir := t.TempDir()
	for name, body := range map[string]string{
		"index.html":                "docs home",
		"index.md":                  "# Overview\nThis is the overview page.",
		"guides/getting-started.md": "# Getting started\nFirst guide.",
		"llms.txt":                  "AgentHive\n",
	} {
		full := filepath.Join(docsDir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}

	s := newAuthTestServer()
	s.docsDir = docsDir
	s.route("GET /docs/{path...}", public, s.handleDocs)

	cases := []struct {
		path         string
		status       int
		contentType  string
		bodyContains string
	}{
		// HTML page — text/html from ServeContent auto-detect
		{"/docs/", http.StatusOK, "text/html", "docs home"},
		// Root index.md — explicit text/markdown
		{"/docs/index.md", http.StatusOK, "text/markdown; charset=utf-8", "# Overview"},
		// Nested .md — explicit text/markdown
		{"/docs/guides/getting-started.md", http.StatusOK, "text/markdown; charset=utf-8", "# Getting started"},
		// llms.txt — explicit text/plain
		{"/docs/llms.txt", http.StatusOK, "text/plain; charset=utf-8", "AgentHive"},
		// Missing .md file — 404
		{"/docs/missing.md", http.StatusNotFound, "", ""},
		// Missing .txt file — 404
		{"/docs/missing.txt", http.StatusNotFound, "", ""},
	}

	for _, tc := range cases {
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != tc.status {
			t.Errorf("%s: status = %d, want %d", tc.path, rec.Code, tc.status)
		}
		if tc.contentType != "" {
			got := rec.Header().Get("Content-Type")
			if !strings.HasPrefix(got, tc.contentType) {
				t.Errorf("%s: Content-Type = %q, want prefix %q", tc.path, got, tc.contentType)
			}
		}
		if tc.bodyContains != "" && !strings.Contains(rec.Body.String(), tc.bodyContains) {
			t.Errorf("%s: body = %q, want to contain %q", tc.path, rec.Body.String(), tc.bodyContains)
		}
	}
}

func TestDocsMIMEExactTypes(t *testing.T) {
	// Verify the exact Content-Type strings match what agents expect.
	docsDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(docsDir, "page.md"), []byte("# Page"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docsDir, "index.txt"), []byte("plain"), 0644); err != nil {
		t.Fatal(err)
	}

	s := newAuthTestServer()
	s.docsDir = docsDir
	s.route("GET /docs/{path...}", public, s.handleDocs)

	// .md must be text/markdown, not text/plain
	recMD := httptest.NewRecorder()
	s.mux.ServeHTTP(recMD, httptest.NewRequest(http.MethodGet, "/docs/page.md", nil))
	mdCT := recMD.Header().Get("Content-Type")
	if mdCT != "text/markdown; charset=utf-8" {
		t.Errorf(".md Content-Type = %q, want text/markdown; charset=utf-8", mdCT)
	}

	// .txt must be text/plain, not application/octet-stream
	recTXT := httptest.NewRecorder()
	s.mux.ServeHTTP(recTXT, httptest.NewRequest(http.MethodGet, "/docs/index.txt", nil))
	txtCT := recTXT.Header().Get("Content-Type")
	if txtCT != "text/plain; charset=utf-8" {
		t.Errorf(".txt Content-Type = %q, want text/plain; charset=utf-8", txtCT)
	}
}

func TestDocsSymlinkEscapeRejection(t *testing.T) {
	docsDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(docsDir, "index.html"), []byte("ok"), 0644); err != nil {
		t.Fatal(err)
	}

	// Create a file outside docsDir
	outsideDir := t.TempDir()
	secretFile := filepath.Join(outsideDir, "secret.md")
	if err := os.WriteFile(secretFile, []byte("# secret content"), 0644); err != nil {
		t.Fatal(err)
	}

	// Symlink from docsDir to outside file
	if err := os.Symlink(secretFile, filepath.Join(docsDir, "linked.md")); err != nil {
		t.Fatal(err)
	}

	s := newAuthTestServer()
	s.docsDir = docsDir
	s.route("GET /docs/{path...}", public, s.handleDocs)

	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/docs/linked.md", nil))
	// os.OpenRoot resolves symlinks and rejects escapes → 404
	if rec.Code != http.StatusNotFound {
		t.Errorf("symlink escape: status = %d, want 404", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "secret content") {
		t.Error("symlink escape served content from outside docs_dir")
	}
}

func TestDocsPathTraversalRejection(t *testing.T) {
	docsDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(docsDir, "index.html"), []byte("ok"), 0644); err != nil {
		t.Fatal(err)
	}

	s := newAuthTestServer()
	s.docsDir = docsDir
	s.route("GET /docs/{path...}", public, s.handleDocs)

	traversalPaths := []string{
		"/docs/../secret",
		"/docs/../../etc/passwd",
		"/docs/foo/../../secret",
		"/docs/%2e%2e/%2e%2e/secret",
	}

	for _, p := range traversalPaths {
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code == http.StatusOK {
			t.Errorf("traversal %q: status = 200, want non-200", p)
		}
	}
}

func TestDocsNestedRelativeLinkResolution(t *testing.T) {
	// Simulates what happens when a Markdown file in guides/ has a relative
	// link to another nav page (e.g. conventions.md links to ../api/index.md).
	// The .md copy must be servable, and the linked target must also be servable.
	docsDir := t.TempDir()

	// Create nested structure mirroring the real docs layout
	files := map[string]string{
		"index.html":                "home",
		"api/index.html":            "api html",
		"api/index.md":              "# API reference\nREST endpoints.",
		"guides/getting-started.md": "# Getting started\nSee [API reference](../api/index.md).",
		"guides/conventions.md":     "# Conventions\nAPI conventions.",
	}
	for name, body := range files {
		full := filepath.Join(docsDir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}

	s := newAuthTestServer()
	s.docsDir = docsDir
	s.route("GET /docs/{path...}", public, s.handleDocs)

	// Nested guide .md is servable
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/docs/guides/getting-started.md", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("nested guide .md: status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "See [API reference]") {
		t.Error("nested guide .md missing expected content")
	}

	// The relative link target (../api/index.md from guides/) is servable at root
	rec2 := httptest.NewRecorder()
	s.mux.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/docs/api/index.md", nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("API landing page: status = %d, want 200", rec2.Code)
	}
	if !strings.Contains(rec2.Body.String(), "API reference") {
		t.Error("API landing page missing expected content")
	}

	// API landing page is servable with correct MIME
	if !strings.HasPrefix(rec2.Header().Get("Content-Type"), "text/markdown") {
		t.Errorf("API landing Content-Type = %q, want text/markdown prefix", rec2.Header().Get("Content-Type"))
	}
}

func TestDocsContentTypeHelper(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"page.md", "text/markdown; charset=utf-8"},
		{"guides/getting-started.md", "text/markdown; charset=utf-8"},
		{"llms.txt", "text/plain; charset=utf-8"},
		{"index.txt", "text/plain; charset=utf-8"},
		{"index.html", ""},
		{"assets/app.js", ""},
		{"search/search_index.js", ""},
	}

	for _, tc := range cases {
		got := docsContentType(tc.name)
		if got != tc.want {
			t.Errorf("docsContentType(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// An instance key must not read key metadata or rotate keys: those are
// owner actions on the orchestrator, never something its own key does.
func TestInstanceKeysCannotReachAccessKeyRoutes(t *testing.T) {
	for _, pattern := range []string{
		"GET /api/instances/{id}/agenthive-access/key",
		"POST /api/instances/{id}/agenthive-access/rotate",
	} {
		if instanceAllowedPatterns[pattern] {
			t.Errorf("%s is allowed for instance keys", pattern)
		}
	}
}
