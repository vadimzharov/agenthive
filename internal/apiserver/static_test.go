package apiserver

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// Issue #276: index.html is revalidated on every load; hashed assets are
// cached for good; errors are never cached.
func TestStaticCacheControl(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"index.html": "<html></html>", "assets/index-abc123.js": "x", "favicon.svg": "<svg/>"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := newOwnershipTestServer(t)
	s.webDir = dir
	cases := []struct {
		path   string
		status int
		cache  string
	}{
		{"/", http.StatusOK, "no-cache"},
		{"/index.html", http.StatusMovedPermanently, "no-cache"}, // FileServer redirects to "/"
		{"/favicon.svg", http.StatusOK, "no-cache"},
		{"/assets/index-abc123.js", http.StatusOK, "public, max-age=31536000, immutable"},
		{"/assets/index-gone.js", http.StatusNotFound, "no-store"},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, httptest.NewRequest("GET", tc.path, nil))
		if rec.Code != tc.status || rec.Header().Get("Cache-Control") != tc.cache {
			t.Errorf("%s: status %d Cache-Control %q, want %d %q", tc.path, rec.Code, rec.Header().Get("Cache-Control"), tc.status, tc.cache)
		}
	}
}
