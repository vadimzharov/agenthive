package apiserver

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/instances"
)

func TestExtractProxyTokenPath_Surfaces(t *testing.T) {
	tests := []struct {
		path      string
		wantPart  string
		wantToken string
		wantSub   string
		wantOK    bool
	}{
		{"/api/instances/abc-01/surfaces/web-share/share/t/token123/", "surfaces:web-share:share", "token123", "/", true},
		{"/api/instances/abc-01/surfaces/web-share/share/t/token123/index.html", "surfaces:web-share:share", "token123", "/index.html", true},
		{"/api/instances/abc-01/surfaces/web-share/share/t/token123/file%20with%20spaces.pdf", "surfaces:web-share:share", "token123", "/file%20with%20spaces.pdf", true},
		// File path named "terminal" must not be confused with the terminal proxy
		{"/api/instances/abc-01/surfaces/web-share/share/t/token123/terminal.html", "surfaces:web-share:share", "token123", "/terminal.html", true},
		// Capability named "terminal" must not be confused
		{"/api/instances/abc-01/surfaces/terminal/ide/t/token123/", "surfaces:terminal:ide", "token123", "/", true},
		// Bare path without token — not a tokenized path
		{"/api/instances/abc-01/surfaces/web-share/share/", "", "", "", false},
		// Terminal proxy path — still works
		{"/api/instances/abc-01/terminal/t/token123/", "terminal", "token123", "/", true},
		// Browser proxy path — still works
		{"/api/instances/abc-01/browser/t/token123/", "browser", "token123", "/", true},
		// A file path named "t" in a non-proxy route — not matched
		{"/api/instances/abc-01/surfaces/web-share/share/t/", "", "", "", false},
		// Path with encoded slash in file name
		{"/api/instances/abc-01/surfaces/web-share/share/t/token123/folder/file%2Fwith%2Fslashes.txt", "surfaces:web-share:share", "token123", "/folder/file%2Fwith%2Fslashes.txt", true},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			part, token, sub, ok := extractProxyTokenPath(tt.path)
			if ok != tt.wantOK {
				t.Errorf("ok = %v, want %v", ok, tt.wantOK)
			}
			if part != tt.wantPart {
				t.Errorf("part = %q, want %q", part, tt.wantPart)
			}
			if token != tt.wantToken {
				t.Errorf("token = %q, want %q", token, tt.wantToken)
			}
			if sub != tt.wantSub {
				t.Errorf("subpath = %q, want %q", sub, tt.wantSub)
			}
		})
	}
}

func TestProxyTokenRedirectPath_Surfaces(t *testing.T) {
	tests := []struct {
		barePath string
		token    string
		want     string
	}{
		{"/api/instances/abc-01/surfaces/web-share/share/", "tok1", "/api/instances/abc-01/surfaces/web-share/share/t/tok1/"},
		{"/api/instances/abc-01/surfaces/code-server/ide/", "tok2", "/api/instances/abc-01/surfaces/code-server/ide/t/tok2/"},
		// Terminal and browser still work
		{"/api/instances/abc-01/terminal/", "tok3", "/api/instances/abc-01/terminal/t/tok3/"},
		{"/api/instances/abc-01/browser/", "tok4", "/api/instances/abc-01/browser/t/tok4/"},
		// Random path
		{"/api/settings/domain", "tok5", ""},
	}

	for _, tt := range tests {
		t.Run(tt.barePath, func(t *testing.T) {
			got := ProxyTokenRedirectPath(tt.barePath, tt.token)
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSurfaceCSPWriter_SetsHeader(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &surfaceCSPWriter{ResponseWriter: rec}

	w.Write([]byte("hello"))
	if got := rec.Header().Get("Content-Security-Policy"); got != surfaceProxyCSPHeader {
		t.Errorf("CSP = %q, want %q", got, surfaceProxyCSPHeader)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestSurfaceCSPWriter_SetsHeaderOnRedirect(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &surfaceCSPWriter{ResponseWriter: rec}

	http.Redirect(w, &http.Request{URL: nil}, "http://example.com", http.StatusFound)
	if got := rec.Header().Get("Content-Security-Policy"); got != surfaceProxyCSPHeader {
		t.Errorf("CSP = %q, want %q", got, surfaceProxyCSPHeader)
	}
	if rec.Code != http.StatusFound {
		t.Errorf("status = %d, want 302", rec.Code)
	}
}

func TestSurfaceCSPWriter_SetsHeaderOnError(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &surfaceCSPWriter{ResponseWriter: rec}

	writeError(w, http.StatusNotFound, errors.New("not found"))
	if got := rec.Header().Get("Content-Security-Policy"); got != surfaceProxyCSPHeader {
		t.Errorf("CSP = %q, want %q", got, surfaceProxyCSPHeader)
	}
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestIsProxySubtreePattern_IncludesSurfaces(t *testing.T) {
	if !isProxySubtreePattern("GET /api/instances/{id}/surfaces/{capability}/{key}/") {
		t.Error("expected surfaces route to be a proxy subtree pattern")
	}
	if !isProxySubtreePattern("GET /api/instances/{id}/terminal/") {
		t.Error("expected terminal route to be a proxy subtree pattern")
	}
	if !isProxySubtreePattern("GET /api/instances/{id}/browser/") {
		t.Error("expected browser route to be a proxy subtree pattern")
	}
	if isProxySubtreePattern("GET /api/instances/{id}/password") {
		t.Error("password route should not be a proxy subtree pattern")
	}
}

// --- Reviewer tests (round 1, points 1-5) ---

type rvResolver struct{}

func (rvResolver) GetStoredSpecByID(context.Context, string) (*instances.StoredSpec, error) {
	return &instances.StoredSpec{ID: "abc", Namespace: "hive-abc", Capabilities: map[string]json.RawMessage{"web-share": json.RawMessage(`{}`)}}, nil
}
func (rvResolver) GetExtensionSecrets(context.Context, string, string) (map[string]string, error) {
	return map[string]string{"surface-share-password": "pw"}, nil
}

const rvPrefix = "/api/instances/abc/surfaces/web-share/share/t/TOK"

func rvFront(t *testing.T, up http.HandlerFunc) *httptest.Server {
	t.Helper()
	u := httptest.NewServer(up)
	t.Cleanup(u.Close)
	target, err := resolveExtensionSurface(context.Background(), rvResolver{}, "abc", "web-share", "share", v1alpha1.SurfaceSpec{Key: "share", Username: "user", Proxy: true})
	if err != nil {
		t.Fatal(err)
	}
	uu, _ := url.Parse(u.URL)
	p := newSurfaceProxy(uu, rvPrefix, target.AuthHeader)
	f := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { p.ServeHTTP(&surfaceCSPWriter{ResponseWriter: w}, r) }))
	t.Cleanup(f.Close)
	return f
}

func TestSurfaceProxy_DoubledBasicAuth(t *testing.T) {
	var ok bool
	var hdr int
	f := rvFront(t, func(w http.ResponseWriter, r *http.Request) {
		u, p, o := r.BasicAuth()
		ok = o && u == "user" && p == "pw"
		hdr = strings.Count(r.Header.Get("Authorization"), "Basic ")
	})
	_, _ = http.Get(f.URL + rvPrefix + "/")
	if !ok {
		t.Errorf("upstream login refused, 'Basic ' occurs %d times", hdr)
	}
}

func TestSurfaceProxy_EncodedSlash(t *testing.T) {
	var got string
	f := rvFront(t, func(w http.ResponseWriter, r *http.Request) { got = r.URL.EscapedPath() })
	_, _ = http.Get(f.URL + rvPrefix + "/a%2Fb%20c.txt")
	if got != "/a%2Fb%20c.txt" {
		t.Errorf("upstream path = %q", got)
	}
}

func TestSurfaceProxy_RedirectAndChallenge(t *testing.T) {
	f := rvFront(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dir" {
			w.Header().Set("Location", "/dir/")
			w.WriteHeader(301)
			return
		}
		w.Header().Set("WWW-Authenticate", "Basic realm=x")
		w.WriteHeader(401)
	})
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, _ := c.Get(f.URL + rvPrefix + "/dir")
	if l := r.Header.Get("Location"); !strings.HasPrefix(l, rvPrefix) && !strings.HasPrefix(l, "dir") {
		t.Errorf("redirect leaves the tab: Location=%q", l)
	}
	r, _ = c.Get(f.URL + rvPrefix + "/x")
	if r.Header.Get("WWW-Authenticate") != "" {
		t.Errorf("upstream login challenge reaches the user")
	}
}

func TestSurfaceProxy_WebSocket(t *testing.T) {
	f := rvFront(t, func(w http.ResponseWriter, r *http.Request) {
		c, b, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer c.Close()
		fmt.Fprint(b, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
		b.Flush()
	})
	c, err := net.Dial("tcp", strings.TrimPrefix(f.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fmt.Fprintf(c, "GET %s/ws HTTP/1.1\r\nHost: x\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n", rvPrefix)
	line, _ := bufio.NewReader(c).ReadString('\n')
	if !strings.Contains(line, "101") {
		t.Errorf("upgrade answered %q", strings.TrimSpace(line))
	}
}

func TestSurfaceProxy_TokenPaths(t *testing.T) {
	if got := ProxyTokenRedirectPath("/api/instances/abc/surfaces/terminal/ide/", "TOK"); got != "/api/instances/abc/surfaces/terminal/ide/t/TOK/" {
		t.Errorf("redirect for a capability named terminal = %q", got)
	}
}

// --- Reviewer tests (round 2, points 1 and 2) ---

func TestShouldAudit_ProxySubtrees(t *testing.T) {
	for p, want := range map[string]bool{
		"/api/instances/a/surfaces/web-share/share/":                true,
		"/api/instances/a/surfaces/web-share/share/t/tok/":          true,
		"/api/instances/a/surfaces/web-share/share/t/tok/style.css": false,
		"/api/instances/a/terminal/t/tok/":                          true,
		"/api/instances/a/terminal/t/tok/app.js":                    false,
		"/api/instances/a/browser/t/tok/app/ui.js":                  false,
		"/api/instances/a/password":                                 true,
		// A folder named "terminal" in the share content must not be
		// confused with the terminal tab (route position match).
		"/api/instances/a/surfaces/web-share/share/t/tok/terminal/x.js": false,
	} {
		if got := shouldAudit(httptest.NewRequest("GET", p, nil), true, 200); got != want {
			t.Errorf("audit %s = %v, want %v", p, got, want)
		}
	}
}

func TestSurfaceProxy_Location(t *testing.T) {
	for in, want := range map[string]string{
		"/dir/":                  "/P/dir/",
		"/dir/?sort=name":        "/P/dir/?sort=name",
		"/a%2Fb/":                "/P/a%2Fb/",
		"sub/":                   "sub/",
		"https://evil.example/x": "",
		"//evil.example/x":       "",
	} {
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", in)
			w.WriteHeader(302)
		}))
		u, _ := url.Parse(up.URL)
		rec := httptest.NewRecorder()
		newSurfaceProxy(u, "/P", "").ServeHTTP(rec, httptest.NewRequest("GET", "/P/x", nil))
		if got := rec.Header().Get("Location"); got != want {
			t.Errorf("Location %q -> %q, want %q", in, got, want)
		}
		up.Close()
	}
}
