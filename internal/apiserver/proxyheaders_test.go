package apiserver

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/vadimzharov/agenthive/internal/surfaceproxy"
)

// --- stripCallerCredentials unit tests ---

func TestStripCallerHeaders(t *testing.T) {
	h := make(http.Header)
	h.Set("Cookie", "probe=1")
	h.Set("Authorization", "Bearer token")
	h.Set("Proxy-Authorization", "Basic xyz")
	h.Set("X-Forwarded-User", "alice")
	h.Set("X-Forwarded-Email", "alice@example.com")
	h.Set("X-Forwarded-Groups", "admin")
	h.Set("X-Forwarded-Preferred-Username", "alice")
	h.Set("X-Forwarded-Access-Token", "tok")
	h.Set("Remote-User", "bob")
	h.Set("Remote-Email", "bob@example.com")
	h.Set("Remote-Groups", "users")
	h.Set("Remote-Name", "Bob")
	h.Set("Cf-Access-Jwt-Assertion", "jwt...")
	h.Set("Cf-Access-Authenticated-User-Email", "user@example.com")
	h.Set("X-Pomerium-Jwt-Assertion", "jwt...")
	h.Set("X-AgentHive-Proxy-Auth", "secret")
	// Prefix matches
	h.Set("X-Auth-Request-Token", "tok")
	h.Set("X-Auth-Request-Email", "alice@x.com")
	h.Set("Tailscale-User-Login", "alice@x.com")
	h.Set("Tailscale-User-Extra", "data")
	// Harmless headers that must survive
	h.Set("Accept", "text/html")
	h.Set("Origin", "https://example.com")
	h.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	h.Set("Sec-WebSocket-Version", "13")
	h.Set("User-Agent", "test")
	h.Set("X-Forwarded-For", "1.2.3.4")

	surfaceproxy.StripCallerCredentials(h)

	// All credential headers must be gone
	mustGone(t, h,
		"Cookie", "Authorization", "Proxy-Authorization",
		"X-Forwarded-User", "X-Forwarded-Email", "X-Forwarded-Groups",
		"X-Forwarded-Preferred-Username", "X-Forwarded-Access-Token",
		"Remote-User", "Remote-Email", "Remote-Groups", "Remote-Name",
		"Cf-Access-Jwt-Assertion", "Cf-Access-Authenticated-User-Email",
		"X-Pomerium-Jwt-Assertion", "X-AgentHive-Proxy-Auth",
		"X-Auth-Request-Token", "X-Auth-Request-Email",
		"Tailscale-User-Login", "Tailscale-User-Extra",
	)

	// Harmless headers must survive
	mustHave(t, h, "Accept", "text/html")
	mustHave(t, h, "Origin", "https://example.com")
	mustHave(t, h, "Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	mustHave(t, h, "Sec-WebSocket-Version", "13")
	mustHave(t, h, "User-Agent", "test")
	mustHave(t, h, "X-Forwarded-For", "1.2.3.4")
}

func TestStripCallerHeadersCaseInsensitive(t *testing.T) {
	h := make(http.Header)
	// http.Header canonicalizes keys, so setting lowercase produces
	// the canonical form. Verify stripping still works.
	h.Set("cookie", "probe=1")
	h.Set("x-forwarded-user", "probe")
	h.Set("cf-access-jwt-assertion", "probe")
	surfaceproxy.StripCallerCredentials(h)
	mustGone(t, h, "Cookie", "X-Forwarded-User", "Cf-Access-Jwt-Assertion")
}

// --- Terminal proxy tests ---

func TestTerminalProxyStripsCredentials(t *testing.T) {
	var receivedHeaders http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedHeaders = r.Header
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	}))
	defer upstream.Close()

	upstreamURL, _ := url.Parse(upstream.URL)
	prefix := "/api/instances/test/terminal"
	proxy := newTerminalProxy(upstreamURL, prefix, "Basic dHl0OjEyMw==")

	req := httptest.NewRequest("GET", prefix+"/", nil)
	req.Header.Set("Cookie", "probe=1")
	req.Header.Set("X-Forwarded-User", "probe")
	req.Header.Set("Cf-Access-Jwt-Assertion", "probe")
	req.Header.Set("Accept", "text/html")
	req.Header.Set("User-Agent", "test")

	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	// Credential headers must NOT reach upstream
	for _, name := range []string{"Cookie", "X-Forwarded-User", "Cf-Access-Jwt-Assertion"} {
		if v := receivedHeaders.Get(name); v != "" {
			t.Errorf("upstream received %s=%q, want empty", name, v)
		}
	}

	// Auth header must be the injected ttyd auth
	if v := receivedHeaders.Get("Authorization"); v != "Basic dHl0OjEyMw==" {
		t.Errorf("Authorization = %q, want %q", v, "Basic dHl0OjEyMw==")
	}

	// Harmless headers must survive
	if v := receivedHeaders.Get("Accept"); v != "text/html" {
		t.Errorf("Accept = %q, want %q", v, "text/html")
	}
	if v := receivedHeaders.Get("User-Agent"); v != "test" {
		t.Errorf("User-Agent = %q, want %q", v, "test")
	}
}

func TestTerminalProxyWebSocketUpgrade(t *testing.T) {
	// Upstream: a WebSocket echo server using gorilla/websocket.
	var echoUpstream *httptest.Server
	wsUpgrader := websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}
	echoUpstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Record headers before upgrade
		conn, err := wsUpgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade failed: %v", err)
			return
		}
		defer conn.Close()

		// Read and echo a message
		_, msg, err := conn.ReadMessage()
		if err != nil {
			t.Errorf("read failed: %v", err)
			return
		}
		conn.WriteMessage(websocket.TextMessage, msg)
	}))
	defer echoUpstream.Close()

	upstreamURL, _ := url.Parse(echoUpstream.URL)
	prefix := "/api/instances/test/terminal"
	proxy := newTerminalProxy(upstreamURL, prefix, "Basic dHl0OjEyMw==")

	// Start a test HTTP server that runs the proxy
	proxyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxy.ServeHTTP(w, r)
	}))
	defer proxyServer.Close()

	// Upgrade to WebSocket through the proxy
	dialURL := strings.Replace(proxyServer.URL, "http://", "ws://", 1) + prefix + "/"
	conn, resp, err := websocket.DefaultDialer.Dial(dialURL, http.Header{
		"Cookie":           {"probe=1"},
		"X-Forwarded-User": {"probe"},
	})
	if err != nil {
		t.Fatalf("dial failed (status %d): %v", resp.StatusCode, err)
	}
	defer conn.Close()

	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("expected 101, got %d", resp.StatusCode)
	}

	// Send and receive a message
	const msg = "hello"
	err = conn.WriteMessage(websocket.TextMessage, []byte(msg))
	if err != nil {
		t.Fatalf("write failed: %v", err)
	}

	_, received, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}
	if string(received) != msg {
		t.Errorf("echo = %q, want %q", string(received), msg)
	}
}

func TestTerminalProxyStripsSetCookie(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Set-Cookie", "upstream=value")
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	upstreamURL, _ := url.Parse(upstream.URL)
	proxy := newTerminalProxy(upstreamURL, "/api/instances/test/terminal", "Basic dHl0OjEyMw==")

	req := httptest.NewRequest("GET", "/api/instances/test/terminal/", nil)
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	if v := rec.Header().Get("Set-Cookie"); v != "" {
		t.Errorf("client received Set-Cookie=%q, want empty", v)
	}
}

// --- Browser proxy tests ---

func TestBrowserProxyStripsCredentials(t *testing.T) {
	var receivedHeaders http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedHeaders = r.Header
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	}))
	defer upstream.Close()

	upstreamURL, _ := url.Parse(upstream.URL)
	prefix := "/api/instances/test/browser"
	basicAuth := "session123"
	proxy := newBrowserProxy(upstreamURL, prefix, basicAuth)

	req := httptest.NewRequest("GET", prefix+"/", nil)
	req.Header.Set("Cookie", "probe=1")
	req.Header.Set("X-Forwarded-User", "probe")
	req.Header.Set("Cf-Access-Jwt-Assertion", "probe")
	req.Header.Set("Accept", "text/html")

	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	// Credential headers must NOT reach upstream
	for _, name := range []string{"X-Forwarded-User", "Cf-Access-Jwt-Assertion"} {
		if v := receivedHeaders.Get(name); v != "" {
			t.Errorf("upstream received %s=%q, want empty", name, v)
		}
	}

	// Authorization must be the Basic auth
	if v := receivedHeaders.Get("Authorization"); v != "Basic "+basicAuth {
		t.Errorf("Authorization = %q, want %q", v, "Basic "+basicAuth)
	}
}

func TestBrowserProxyStripsSetCookie(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Set-Cookie", "upstream=value")
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	upstreamURL, _ := url.Parse(upstream.URL)
	proxy := newBrowserProxy(upstreamURL, "/api/instances/test/browser", "session123")

	req := httptest.NewRequest("GET", "/api/instances/test/browser/", nil)
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	if v := rec.Header().Get("Set-Cookie"); v != "" {
		t.Errorf("client received Set-Cookie=%q, want empty", v)
	}
}

func TestBrowserProxyStripsWWWAuthenticate(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="browser"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer upstream.Close()

	upstreamURL, _ := url.Parse(upstream.URL)
	prefix := "/api/instances/test/browser"
	proxy := newBrowserProxy(upstreamURL, prefix, "dXNlcjpwYXNz")

	req := httptest.NewRequest("GET", prefix+"/", nil)
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	// WWW-Authenticate must be stripped from the response
	if v := rec.Header().Get("WWW-Authenticate"); v != "" {
		t.Errorf("client received WWW-Authenticate=%q, want empty", v)
	}
}

func TestBrowserProxyPassthroughRedirect(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "/vnc.html?autoconnect=1&resize=remote&path=websockify")
		w.WriteHeader(http.StatusFound)
	}))
	defer upstream.Close()

	upstreamURL, _ := url.Parse(upstream.URL)
	prefix := "/api/instances/test/browser"
	proxy := newBrowserProxy(upstreamURL, prefix, "dXNlcjpwYXNz")

	req := httptest.NewRequest("GET", prefix+"/", nil)
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	// resize=remote should be rewritten to resize=scale
	if loc := rec.Header().Get("Location"); loc != "/vnc.html?autoconnect=1&resize=scale&path=websockify" {
		t.Errorf("Location = %q, want resize=scale", loc)
	}
}

func TestBrowserProxyRewritesMetaRefreshResize(t *testing.T) {
	// The published image's noVNC index.html redirects with a meta refresh.
	page := `<!DOCTYPE html><html><head><meta charset="utf-8"><meta http-equiv="refresh" content="0;url=vnc.html?autoconnect=1&amp;resize=remote&amp;path=websockify"></head>` +
		`<body><a href="vnc.html?autoconnect=1&amp;resize=remote&amp;path=websockify">Connect to browser</a></body></html>`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, page)
	}))
	defer upstream.Close()

	upstreamURL, _ := url.Parse(upstream.URL)
	prefix := "/api/instances/test/browser"
	proxy := newBrowserProxy(upstreamURL, prefix, "dXNlcjpwYXNz")

	req := httptest.NewRequest("GET", prefix+"/", nil)
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	got := rec.Body.String()
	if strings.Contains(got, "resize=remote") {
		t.Errorf("body still has resize=remote: %s", got)
	}
	if strings.Count(got, "resize=scale") != 2 {
		t.Errorf("want both URLs rewritten to resize=scale, got: %s", got)
	}
	if cl := rec.Header().Get("Content-Length"); cl != "" && cl != strconv.Itoa(len(got)) {
		t.Errorf("Content-Length = %s, body is %d bytes", cl, len(got))
	}
}

// --- Helper tests for the proxy path rewrite ---

func TestBrowserProxyKeepsRemoteResizeForDynamicImage(t *testing.T) {
	// A TigerVNC image (#429) marks its index.html: resize=remote must pass
	// through untouched so noVNC resizes the remote desktop to the pane.
	page := `<!DOCTYPE html><html><head><meta charset="utf-8"><meta name="agenthive-browser-resize" content="remote"><meta http-equiv="refresh" content="0;url=vnc.html?autoconnect=1&amp;resize=remote&amp;path=websockify"></head>` +
		`<body><a href="vnc.html?autoconnect=1&amp;resize=remote&amp;path=websockify">Connect to browser</a></body></html>`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, page)
	}))
	defer upstream.Close()

	upstreamURL, _ := url.Parse(upstream.URL)
	prefix := "/api/instances/test/browser"
	proxy := newBrowserProxy(upstreamURL, prefix, "dXNlcjpwYXNz")

	req := httptest.NewRequest("GET", prefix+"/", nil)
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	got := rec.Body.String()
	if strings.Count(got, "resize=remote") != 2 || strings.Contains(got, "resize=scale") {
		t.Errorf("want both URLs to keep resize=remote for a marked image, got: %s", got)
	}
	if cl := rec.Header().Get("Content-Length"); cl != "" && cl != strconv.Itoa(len(got)) {
		t.Errorf("Content-Length = %s, body is %d bytes", cl, len(got))
	}
}

// --- Helper tests for the proxy path rewrite ---

func TestTerminalProxyPathRewrite(t *testing.T) {
	var receivedPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	upstreamURL, _ := url.Parse(upstream.URL)
	prefix := "/api/instances/test/terminal"
	proxy := newTerminalProxy(upstreamURL, prefix, "Basic dHl0OjEyMw==")

	// Test root path
	req := httptest.NewRequest("GET", prefix+"/", nil)
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)
	if receivedPath != "/" {
		t.Errorf("root path = %q, want %q", receivedPath, "/")
	}

	// Test subpath
	req = httptest.NewRequest("GET", prefix+"/ws", nil)
	rec = httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)
	if receivedPath != "/ws" {
		t.Errorf("subpath = %q, want %q", receivedPath, "/ws")
	}
}

// --- Additional edge case tests ---

func TestStripCallerHeadersDoesNotAffectEmptyHeader(t *testing.T) {
	h := make(http.Header)
	// Should not panic
	surfaceproxy.StripCallerCredentials(h)
}

func TestTerminalProxyStripsAcceptEncoding(t *testing.T) {
	// The proxy strips Accept-Encoding so it can control decompression
	// for HTML injection. The upstream should NOT see the client's
	// Accept-Encoding header.
	var receivedHeaders http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedHeaders = r.Header
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	upstreamURL, _ := url.Parse(upstream.URL)
	proxy := newTerminalProxy(upstreamURL, "/api/instances/test/terminal", "Basic dHl0OjEyMw==")

	req := httptest.NewRequest("GET", "/api/instances/test/terminal/", nil)
	req.Header.Set("Accept-Encoding", "gzip, deflate")
	req.Header.Set("Cookie", "probe=1")

	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	// Note: httputil.ReverseProxy may add its own Accept-Encoding: gzip.
	// What matters is that the client's "gzip, deflate" is not forwarded.
	ae := receivedHeaders.Get("Accept-Encoding")
	if ae == "gzip, deflate" {
		t.Errorf("Accept-Encoding = %q, client value must be stripped", ae)
	}
}

// Test that the websocket upgrade works end-to-end with credential stripping.
func TestTerminalProxyWebSocketNoCredentialsLeak(t *testing.T) {
	var upstreamHeaders http.Header
	wsUpgrader := websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}
	echoUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHeaders = r.Header.Clone()
		conn, err := wsUpgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Logf("upgrade failed: %v", err)
			return
		}
		defer conn.Close()
		// Read and echo
		_, msg, err := conn.ReadMessage()
		if err != nil {
			return
		}
		conn.WriteMessage(websocket.TextMessage, msg)
	}))
	defer echoUpstream.Close()

	upstreamURL, _ := url.Parse(echoUpstream.URL)
	prefix := "/api/instances/test/terminal"
	proxy := newTerminalProxy(upstreamURL, prefix, "Basic dHl0OjEyMw==")

	proxyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxy.ServeHTTP(w, r)
	}))
	defer proxyServer.Close()

	dialURL := strings.Replace(proxyServer.URL, "http://", "ws://", 1) + prefix + "/"
	conn, resp, err := websocket.DefaultDialer.Dial(dialURL, http.Header{
		"Cookie":                  {"leak=1"},
		"X-Forwarded-User":        {"leak"},
		"Cf-Access-Jwt-Assertion": {"leak"},
	})
	if err != nil {
		t.Fatalf("dial failed (status %d): %v", resp.StatusCode, err)
	}
	defer conn.Close()

	// Check that credential headers did NOT reach the upstream
	for _, name := range []string{"Cookie", "X-Forwarded-User", "Cf-Access-Jwt-Assertion"} {
		if v := upstreamHeaders.Get(name); v != "" {
			t.Errorf("upstream WebSocket saw %s=%q, want empty", name, v)
		}
	}

	// Verify the auth header IS present
	if v := upstreamHeaders.Get("Authorization"); v != "Basic dHl0OjEyMw==" {
		t.Errorf("Authorization = %q, want %q", v, "Basic dHl0OjEyMw==")
	}
}

// Test browser proxy with header echo to verify auth header injection.
func TestBrowserProxyCookieReplacement(t *testing.T) {
	var receivedHeaders http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedHeaders = r.Header
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	upstreamURL, _ := url.Parse(upstream.URL)
	prefix := "/api/instances/test/browser"
	proxy := newBrowserProxy(upstreamURL, prefix, "myauth123")

	proxyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxy.ServeHTTP(w, r)
	}))
	defer proxyServer.Close()

	// Client sends its own cookies
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, _ := http.NewRequest("GET", proxyServer.URL+prefix+"/", nil)
	req.Header.Set("Cookie", "session=abc; other=xyz")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	// Upstream should see the Basic auth, not client cookies
	if receivedAuth := receivedHeaders.Get("Authorization"); receivedAuth != "Basic myauth123" {
		t.Errorf("upstream Authorization = %q, want %q", receivedAuth, "Basic myauth123")
	}
}

// Test that the browser proxy strips X-Auth-Request-* and Tailscale-User-* prefixes.
func TestBrowserProxyStripsPrefixHeaders(t *testing.T) {
	var receivedHeaders http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedHeaders = r.Header.Clone()
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	upstreamURL, _ := url.Parse(upstream.URL)
	proxy := newBrowserProxy(upstreamURL, "/api/instances/test/browser", "sess")

	proxyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxy.ServeHTTP(w, r)
	}))
	defer proxyServer.Close()

	client := &http.Client{}
	req, _ := http.NewRequest("GET", proxyServer.URL+"/api/instances/test/browser/", nil)
	req.Header.Set("X-Auth-Request-Token", "probe")
	req.Header.Set("Tailscale-User-Login", "probe")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	for _, name := range []string{"X-Auth-Request-Token", "Tailscale-User-Login"} {
		if v := receivedHeaders.Get(name); v != "" {
			t.Errorf("upstream received %s=%q, want empty", name, v)
		}
	}
}

// Test browser proxy WebSocket passthrough (noVNC uses websockets).
func TestBrowserProxyWebSocketPassthrough(t *testing.T) {
	var upstreamHeaders http.Header
	wsUpgrader := websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}
	echoUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHeaders = r.Header.Clone()
		conn, err := wsUpgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
	}))
	defer echoUpstream.Close()

	upstreamURL, _ := url.Parse(echoUpstream.URL)
	prefix := "/api/instances/test/browser"
	proxy := newBrowserProxy(upstreamURL, prefix, "ws-cookie")

	proxyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxy.ServeHTTP(w, r)
	}))
	defer proxyServer.Close()

	dialURL := strings.Replace(proxyServer.URL, "http://", "ws://", 1) + prefix + "/websockify"
	conn, resp, err := websocket.DefaultDialer.Dial(dialURL, http.Header{
		"Cookie": {"leak=1"},
	})
	if err != nil {
		t.Fatalf("dial failed (status %d): %v", resp.StatusCode, err)
	}
	defer conn.Close()

	// Basic auth should be set, not the caller's cookie
	if v := upstreamHeaders.Get("Authorization"); v != "Basic ws-cookie" {
		t.Errorf("Authorization = %q, want %q", v, "Basic ws-cookie")
	}
}

// mustGone asserts that none of the given header names are present in h.
func mustGone(t *testing.T, h http.Header, names ...string) {
	t.Helper()
	for _, name := range names {
		if v := h.Values(name); len(v) > 0 {
			t.Errorf("header %s = %v, want empty", name, v)
		}
	}
}

// --- CSP header tests ---

func TestTerminalProxySetsCSPHeaders(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("<html><body>test</body></html>"))
	}))
	defer upstream.Close()

	upstreamURL, _ := url.Parse(upstream.URL)
	proxy := newTerminalProxy(upstreamURL, "/api/instances/test/terminal", "Basic dHl0OjEyMw==")

	req := httptest.NewRequest("GET", "/api/instances/test/terminal/", nil)
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	// CSP header must be set
	if v := rec.Header().Get("Content-Security-Policy"); v != proxyCSPHeader {
		t.Errorf("Content-Security-Policy = %q, want %q", v, proxyCSPHeader)
	}
	// ACAO must be set
	if v := rec.Header().Get("Access-Control-Allow-Origin"); v != "*" {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q", v, "*")
	}
	// Referrer-Policy must be set
	if v := rec.Header().Get("Referrer-Policy"); v != "no-referrer" {
		t.Errorf("Referrer-Policy = %q, want %q", v, "no-referrer")
	}
	// Upstream CSP must not survive
	if v := rec.Header().Get("X-Frame-Options"); v != "" {
		t.Errorf("X-Frame-Options = %q, want empty", v)
	}
}

func TestBrowserProxySetsCSPHeaders(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("<html><body>test</body></html>"))
	}))
	defer upstream.Close()

	upstreamURL, _ := url.Parse(upstream.URL)
	proxy := newBrowserProxy(upstreamURL, "/api/instances/test/browser", "sess")

	req := httptest.NewRequest("GET", "/api/instances/test/browser/", nil)
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	// CSP header must be AgentHive's, not upstream's
	if v := rec.Header().Get("Content-Security-Policy"); v != proxyCSPHeader {
		t.Errorf("Content-Security-Policy = %q, want %q", v, proxyCSPHeader)
	}
	// Upstream X-Frame-Options must be stripped
	if v := rec.Header().Get("X-Frame-Options"); v != "" {
		t.Errorf("X-Frame-Options = %q, want empty", v)
	}
}

func TestModifyResponseSkipsNonHTML(t *testing.T) {
	// Verify that modifyProxyResponse skips body injection for non-HTML responses.
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader("var x = 1;")),
	}
	resp.Header.Set("Content-Type", "application/javascript")

	err := modifyProxyResponse(resp, "<script>alert(1)</script>", false)
	if err != nil {
		t.Fatalf("modifyProxyResponse: %v", err)
	}

	body, _ := io.ReadAll(resp.Body)
	// Body should be unchanged
	if string(body) != "var x = 1;" {
		t.Errorf("body = %q, want %q", string(body), "var x = 1;")
	}
	// CSP headers should still be set
	if v := resp.Header.Get("Content-Security-Policy"); v != proxyCSPHeader {
		t.Errorf("Content-Security-Policy = %q, want %q", v, proxyCSPHeader)
	}
}

func TestModifyResponseSkipsNon200(t *testing.T) {
	// Verify that modifyProxyResponse skips body injection for non-200 responses
	// (e.g., 101 WebSocket upgrade).
	resp := &http.Response{
		StatusCode: http.StatusSwitchingProtocols,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader("")),
	}
	resp.Header.Set("Content-Type", "text/html")

	err := modifyProxyResponse(resp, "<script>alert(1)</script>", false)
	if err != nil {
		t.Fatalf("modifyProxyResponse: %v", err)
	}

	// CSP headers should still be set (harmless on 101).
	if v := resp.Header.Get("Content-Security-Policy"); v != proxyCSPHeader {
		t.Errorf("Content-Security-Policy = %q, want %q", v, proxyCSPHeader)
	}
}

func TestProxyDoesNotInjectOnNonHTML(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("var x = 1;"))
	}))
	defer upstream.Close()

	upstreamURL, _ := url.Parse(upstream.URL)
	proxy := newTerminalProxy(upstreamURL, "/api/instances/test/terminal", "Basic dHl0OjEyMw==")

	req := httptest.NewRequest("GET", "/api/instances/test/terminal/app/tokens", nil)
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	// Body should be unchanged
	body := rec.Body.String()
	if body != "var x = 1;" {
		t.Errorf("body = %q, want %q", body, "var x = 1;")
	}
	// CSP headers still set
	if v := rec.Header().Get("Content-Security-Policy"); v != proxyCSPHeader {
		t.Errorf("Content-Security-Policy = %q, want %q", v, proxyCSPHeader)
	}
}

func TestHTMLInjectionContainsScript(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("<html><body><div>test</div></body></html>"))
	}))
	defer upstream.Close()

	upstreamURL, _ := url.Parse(upstream.URL)
	proxy := newTerminalProxy(upstreamURL, "/api/instances/test/terminal", "Basic dHl0OjEyMw==")

	req := httptest.NewRequest("GET", "/api/instances/test/terminal/", nil)
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	body := rec.Body.String()
	// Should contain the injected script
	if !strings.Contains(body, "ah-clipboard") {
		t.Error("body should contain injected clipboard hook script")
	}
	// Should contain original content
	if !strings.Contains(body, "<div>test</div>") {
		t.Error("body should contain original content")
	}
}

func TestBrowserHTMLInjectionContainsShim(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("<html><head><script type=\"module\" src=\"app/ui.js\"></script></head><body></body></html>"))
	}))
	defer upstream.Close()

	upstreamURL, _ := url.Parse(upstream.URL)
	proxy := newBrowserProxy(upstreamURL, "/api/instances/test/browser", "sess")

	req := httptest.NewRequest("GET", "/api/instances/test/browser/", nil)
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	body := rec.Body.String()
	// Should contain the injected shim
	if !strings.Contains(body, "serviceWorker") {
		t.Error("body should contain injected noVNC shim script")
	}
}

// mustHave asserts that h.Get(name) == want.
func mustHave(t *testing.T, h http.Header, name, want string) {
	t.Helper()
	if got := h.Get(name); got != want {
		t.Errorf("%s = %q, want %q", name, got, want)
	}
}

func TestGzipHTMLInjection(t *testing.T) {
	// When the upstream returns a gzip-encoded HTML body, the proxy must
	// decompress it, inject the script, and return the uncompressed result.
	buf := new(strings.Builder)
	gw, _ := gzip.NewWriterLevel(buf, gzip.BestSpeed)
	gw.Write([]byte("<html><body><div>test</div></body></html>"))
	gw.Close()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(buf.String()))
	}))
	defer upstream.Close()

	upstreamURL, _ := url.Parse(upstream.URL)
	proxy := newTerminalProxy(upstreamURL, "/api/instances/test/terminal", "Basic dHl0OjEyMw==")

	req := httptest.NewRequest("GET", "/api/instances/test/terminal/", nil)
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	body := rec.Body.String()
	// Should contain the injected script
	if !strings.Contains(body, "ah-clipboard") {
		t.Error("body should contain injected clipboard hook script")
	}
	// Should contain original content
	if !strings.Contains(body, "<div>test</div>") {
		t.Error("body should contain original content")
	}
	// Content-Encoding must be stripped (we decompressed)
	if v := rec.Header().Get("Content-Encoding"); v != "" {
		t.Errorf("Content-Encoding = %q, want empty", v)
	}
}

func TestBrotliHTMLPassthrough(t *testing.T) {
	// When the upstream returns a brotli-encoded HTML body, the proxy
	// must pass it through unchanged (can't decode brotli).
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Content-Encoding", "br")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("fake-brotli-data"))
	}))
	defer upstream.Close()

	upstreamURL, _ := url.Parse(upstream.URL)
	proxy := newTerminalProxy(upstreamURL, "/api/instances/test/terminal", "Basic dHl0OjEyMw==")

	req := httptest.NewRequest("GET", "/api/instances/test/terminal/", nil)
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	body := rec.Body.String()
	// Body should be passed through unchanged
	if body != "fake-brotli-data" {
		t.Errorf("body = %q, want %q", body, "fake-brotli-data")
	}
	// Content-Encoding should still be br (we didn't modify it)
	if v := rec.Header().Get("Content-Encoding"); v != "br" {
		t.Errorf("Content-Encoding = %q, want %q", v, "br")
	}
}

func TestDirectorStripsAcceptEncoding(t *testing.T) {
	// The proxy Director must strip the client's Accept-Encoding so the
	// upstream returns uncompressed content (needed for HTML injection).
	// httputil.ReverseProxy may set its own "gzip" — what matters is
	// the client's value ("gzip, br") is not forwarded.
	var sawAcceptEncoding string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAcceptEncoding = r.Header.Get("Accept-Encoding")
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("<html></html>"))
	}))
	defer upstream.Close()

	upstreamURL, _ := url.Parse(upstream.URL)
	proxy := newTerminalProxy(upstreamURL, "/api/instances/test/terminal", "Basic dHl0OjEyMw==")

	req := httptest.NewRequest("GET", "/api/instances/test/terminal/", nil)
	req.Header.Set("Accept-Encoding", "gzip, br")
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	// The client's "gzip, br" must not reach the upstream.
	// httputil.ReverseProxy may add "gzip" itself, which is fine.
	if sawAcceptEncoding == "gzip, br" {
		t.Errorf("client Accept-Encoding forwarded to upstream")
	}
}

func TestDirectorStripsReferer(t *testing.T) {
	// The proxy Director must strip Referer so the upstream doesn't see
	// the AgentHive host or token in the Referer header.
	var sawReferer string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawReferer = r.Header.Get("Referer")
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("<html></html>"))
	}))
	defer upstream.Close()

	upstreamURL, _ := url.Parse(upstream.URL)
	proxy := newTerminalProxy(upstreamURL, "/api/instances/test/terminal", "Basic dHl0OjEyMw==")

	req := httptest.NewRequest("GET", "/api/instances/test/terminal/", nil)
	req.Header.Set("Referer", "https://example.com/page")
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	if sawReferer != "" {
		t.Errorf("upstream saw Referer = %q, want empty", sawReferer)
	}
}
