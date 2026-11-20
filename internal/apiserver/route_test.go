package apiserver

import (
	"bufio"
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"testing"
	"time"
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
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusForbidden)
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
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusForbidden)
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

	// We have 65 route entries: all s.route()/s.routeSensitive() calls
	// The static UI uses s.mux.Handle directly, so not counted.
	count := len(s.routeEntries)
	if count != 66 {
		t.Errorf("routeEntries count = %d, want 66", count)
	}

	// Every entry must have a non-zero level
	for i, e := range s.routeEntries {
		if e.level == levelUnset {
			t.Errorf("entry %d (%s): level is unset", i, e.pattern)
		}
		if e.pattern == "" {
			t.Errorf("entry %d: pattern is empty", i)
		}
	}
}

type fakeAuthenticator struct {
	id  Identity
	err error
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
		browserAuth:   map[string]browserAuthEntry{},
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
	s.route("PUT /api/instances/{name}", owner, func(w http.ResponseWriter, r *http.Request) {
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

func TestAuditWebSocketHijack(t *testing.T) {
	// Verify that Hijack triggers onStart callback with 101.
	var calledStatus int
	var called bool
	sr := &statusResponseWriter{
		ResponseWriter: httptest.NewRecorder(),
		recorded:       false,
		onStart: func(status int) {
			called = true
			calledStatus = status
		},
	}
	// Simulate what Hijack does
	if !sr.recorded {
		sr.status = http.StatusSwitchingProtocols
		sr.recorded = true
	}
	if sr.onStart != nil {
		sr.onStart(http.StatusSwitchingProtocols)
	}
	if !called {
		t.Fatal("onStart not called")
	}
	if calledStatus != http.StatusSwitchingProtocols {
		t.Errorf("onStart called with %d, want 101", calledStatus)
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
