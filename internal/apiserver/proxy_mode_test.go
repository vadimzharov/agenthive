package apiserver

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// In proxy mode the #242 path token carries the caller's role ("r"),
// frozen for a 1 h lifetime; the authenticator can't resolve it per request.
func TestProxyModeTokenRoleInMiddleware(t *testing.T) {
	s := &Server{
		mux:           http.NewServeMux(),
		authMode:      AuthModeProxy,
		authenticator: &rejectingAuthenticator{},
		proxyTokenKey: []byte("test-key-must-be-32-bytes-long!!"),
		browserAuth:   map[string]browserAuthEntry{},
	}
	var got Identity
	var gotRole string // the effective role the middleware decided on
	s.routeSensitive("GET /api/instances/{id}/terminal/", owner, func(w http.ResponseWriter, r *http.Request) {
		got = identityFromContext(r.Context())
		gotRole = roleFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	})
	do := func(tok string) int {
		got, gotRole = Identity{}, ""
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/instances/x/terminal/t/"+tok+"/", nil))
		return rec.Code
	}
	sub := "jwt:https://idp#u1"

	admin := mintTokenForSurface(s.proxyTokenKey, "proxy", "inst", sub, "admin", false, "terminal")
	if c := do(admin); c != http.StatusOK || got.Role != "admin" || got.Via != "proxy-token" {
		t.Fatalf("admin token: status %d identity %+v, want 200 admin via proxy-token", c, got)
	}
	// 1 h lifetime in proxy mode.
	claims, err := ValidateProxyToken(s.proxyTokenKey, admin)
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Until(time.Unix(claims.Expiry, 0)); d > time.Hour || d < 59*time.Minute {
		t.Fatalf("proxy-mode token lifetime %s, want 1h", d)
	}
	// Owner routes pass through at middleware; ownership is checked in handler.
	// The role must still be "user": a 200 alone doesn't tell user from admin.
	if c := do(mintTokenForSurface(s.proxyTokenKey, "proxy", "inst", sub, "user", false, "terminal")); c != http.StatusOK || gotRole != "user" {
		t.Fatalf("user token: status %d role %q, want 200 user", c, gotRole)
	}
	// No "r" claim: fail closed to "user", passes middleware (handler checks ownership).
	if c := do(mintProxyToken(s.proxyTokenKey, "inst", sub, "", ProxyTokenLifetime, "terminal")); c != http.StatusOK || gotRole != "user" {
		t.Fatalf("token without r: status %d role %q, want 200 user (fail closed)", c, gotRole)
	}
	// Tampered "r": the MAC no longer matches.
	userTok := mintTokenForSurface(s.proxyTokenKey, "proxy", "inst", sub, "user", false, "terminal")
	dot := strings.IndexByte(userTok, '.')
	raw, _ := base64.RawURLEncoding.DecodeString(userTok[:dot])
	var c map[string]any
	json.Unmarshal(raw, &c)
	c["r"] = "admin"
	forged, _ := json.Marshal(c)
	if code := do(base64.RawURLEncoding.EncodeToString(forged) + userTok[dot:]); code != http.StatusUnauthorized {
		t.Fatalf("tampered r: status %d, want 401", code)
	}
}

// The configured proxy-auth header names (jwt.header, sharedSecret headers)
// must not reach agent pods through the terminal/browser proxies.
func TestConfiguredProxyHeadersStrippedByProxies(t *testing.T) {
	ss := NewSharedSecretAuthenticator([]byte("s3cret"), "X-Custom-Proxy-Auth", "X-Custom-User", "X-Custom-Email", "X-Custom-Groups", nil, []string{"a"})
	jwt := &JWTAuthenticator{strippedHeader: "x-custom-jwt"}
	SetStripExtraHeaders(append(ss.GetStrippedHeaders(), jwt.GetStrippedHeaders()...))
	t.Cleanup(func() { SetStripExtraHeaders(nil) })

	var got http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	custom := []string{"X-Custom-Proxy-Auth", "X-Custom-User", "X-Custom-Email", "X-Custom-Groups", "X-Custom-Jwt"}

	for name, h := range map[string]http.Handler{
		"terminal": newTerminalProxy(u, "/api/instances/test/terminal", "Basic dHl0OjEyMw=="),
		"browser":  newBrowserProxy(u, "/api/instances/test/browser", "session123"),
	} {
		got = nil
		req := httptest.NewRequest("GET", "/api/instances/test/"+name+"/", nil)
		for _, hd := range custom {
			req.Header.Set(hd, "probe")
		}
		req.Header.Set("Accept", "text/html")
		h.ServeHTTP(httptest.NewRecorder(), req)
		if got == nil {
			t.Fatalf("%s: upstream not reached", name)
		}
		for _, hd := range custom {
			if v := got.Get(hd); v != "" {
				t.Errorf("%s proxy forwarded %s=%q", name, hd, v)
			}
		}
		if got.Get("Accept") != "text/html" {
			t.Errorf("%s proxy dropped a harmless header", name)
		}
	}
}
