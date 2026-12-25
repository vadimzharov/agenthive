package apiserver

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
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

func TestStripTokenFromPath_Surfaces(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{"/api/instances/abc-01/surfaces/web-share/share/t/token123/", "/api/instances/abc-01/surfaces/web-share/share/"},
		{"/api/instances/abc-01/surfaces/web-share/share/t/token123/index.html", "/api/instances/abc-01/surfaces/web-share/share/index.html"},
		{"/api/instances/abc-01/surfaces/web-share/share/t/token123/file%20with%20spaces.pdf", "/api/instances/abc-01/surfaces/web-share/share/file%20with%20spaces.pdf"},
		// Terminal and browser still work
		{"/api/instances/abc-01/terminal/t/token123/", "/api/instances/abc-01/terminal/"},
		{"/api/instances/abc-01/browser/t/token123/vnc.html", "/api/instances/abc-01/browser/vnc.html"},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			got := stripTokenFromPath(tt.path)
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
