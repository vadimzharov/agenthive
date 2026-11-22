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

	// index.html revalidates by content: a browser holding a page from a
	// build whose file is *newer* than this one's (If-Modified-Since in
	// the future) still gets the current page, not a 304.
	get := func(hdr, val string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/", nil)
		if hdr != "" {
			req.Header.Set(hdr, val)
		}
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		return rec
	}
	if rec := get("If-Modified-Since", "Fri, 01 Jan 2100 00:00:00 GMT"); rec.Code != http.StatusOK {
		t.Fatalf("If-Modified-Since in the future: status %d, want 200", rec.Code)
	}
	etag := get("", "").Header().Get("ETag")
	if etag == "" {
		t.Fatal("no ETag on /")
	}
	if rec := get("If-None-Match", etag); rec.Code != http.StatusNotModified {
		t.Fatalf("matching If-None-Match: status %d, want 304", rec.Code)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>new build</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rec := get("If-None-Match", etag); rec.Code != http.StatusOK || rec.Body.String() != "<html>new build</html>" {
		t.Fatalf("after a new build: status %d body %q, want 200 with the new page", rec.Code, rec.Body.String())
	}
}
