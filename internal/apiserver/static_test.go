package apiserver

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

// Issue #252: SPA fallback must not mutate the original request's URL,
// otherwise downstream logging/auditing sees "/" instead of the actual path.
func TestSPAFallbackNoMutate(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>SPA</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newOwnershipTestServer(t)
	s.webDir = dir

	path := "/agents/x/terminal"
	req := httptest.NewRequest("GET", path, nil)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	if req.URL.Path != path {
		t.Errorf("request URL mutated to %q, want %q", req.URL.Path, path)
	}
}

// Issue #252: SPA fallback — unknown page paths return index.html,
// but /api/… and /assets/… still return 404.
func TestSPAFallback(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>SPA</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newOwnershipTestServer(t)
	s.webDir = dir

	cases := []struct {
		path    string
		status  int
		isHTML  bool // response body should be the index.html content
		notHTML bool // response body should NOT be index.html
	}{
		// Known SPA routes → index.html
		{"/agents", http.StatusOK, true, false},
		{"/agents/x/terminal", http.StatusOK, true, false},
		{"/agents/abc-123/shell", http.StatusOK, true, false},
		{"/agents/abc-123/browser", http.StatusOK, true, false},
		{"/agents/abc-123/status", http.StatusOK, true, false},
		{"/agents/abc-123/output", http.StatusOK, true, false},
		{"/settings", http.StatusOK, true, false},
		{"/credentials", http.StatusOK, true, false},
		{"/api-keys", http.StatusOK, true, false},
		{"/repositories", http.StatusOK, true, false},
		{"/saved-configs", http.StatusOK, true, false},
		{"/saved-configs/my-config/files", http.StatusOK, true, false},
		{"/harness", http.StatusOK, true, false},
		{"/login", http.StatusOK, true, false},
		// Unknown path → index.html (SPA fallback)
		{"/unknown", http.StatusOK, true, false},
		{"/foo/bar/baz", http.StatusOK, true, false},
		// /api/… → NOT index.html (404 from API handler, not HTML)
		{"/api/unknown", http.StatusNotFound, false, true},
		// /assets/missing → 404, not index.html
		{"/assets/missing.js", http.StatusNotFound, false, true},
		// A missing file-like path → 404, not the page with a 200
		{"/favicon.ico", http.StatusNotFound, false, true},
		{"/robots.txt", http.StatusNotFound, false, true},
		{"/agents/x/report.json", http.StatusNotFound, false, true},
	}

	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			s.mux.ServeHTTP(rec, httptest.NewRequest("GET", tc.path, nil))
			if rec.Code != tc.status {
				t.Errorf("status %d, want %d", rec.Code, tc.status)
			}
			body := rec.Body.String()
			if tc.isHTML && !strings.Contains(body, "SPA") {
				t.Errorf("expected index.html body, got %q", body)
			}
			if tc.notHTML && strings.Contains(body, "SPA") {
				t.Errorf("expected NOT index.html, got %q", body)
			}
			if tc.status == http.StatusNotFound {
				if got := rec.Header().Get("Cache-Control"); got != "no-store" {
					t.Errorf("Cache-Control %q on a 404, want no-store", got)
				}
			}
			// SPA fallback pages get no-cache with ETag.
			if tc.isHTML {
				if rec.Header().Get("Cache-Control") != "no-cache" {
					t.Errorf("Cache-Control %q, want no-cache", rec.Header().Get("Cache-Control"))
				}
				if rec.Header().Get("ETag") == "" {
					t.Error("expected ETag on SPA fallback")
				}
			}
		})
	}
}
