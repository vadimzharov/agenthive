package apiserver

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestOwnPagesCanOnlyBeFramedByAgentHive(t *testing.T) {
	webDir, docsDir := t.TempDir(), t.TempDir()
	for _, dir := range []string{webDir, docsDir} {
		if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>page</html>"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := &Server{webDir: webDir, docsDir: docsDir}
	for _, tc := range []struct {
		path    string
		handler http.HandlerFunc
	}{
		{"/", s.handleStatic},
		{"/login", s.handleStatic},
		{"/agents/abc123/terminal", s.handleStatic},
		{"/docs/", s.handleDocs},
	} {
		first := httptest.NewRecorder()
		tc.handler(first, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if first.Code != http.StatusOK {
			t.Fatalf("%s = %d, want 200", tc.path, first.Code)
		}
		// A browser that has the page cached gets a 304: it needs the policy too.
		again := httptest.NewRequest(http.MethodGet, tc.path, nil)
		again.Header.Set("If-None-Match", first.Header().Get("ETag"))
		cached := httptest.NewRecorder()
		tc.handler(cached, again)
		if cached.Code != http.StatusNotModified {
			t.Fatalf("%s with the current ETag = %d, want 304", tc.path, cached.Code)
		}
		for _, rec := range []*httptest.ResponseRecorder{first, cached} {
			if got := rec.Header().Values("Content-Security-Policy"); len(got) != 1 || got[0] != "frame-ancestors 'self'" {
				t.Errorf("%s (%d) Content-Security-Policy = %q", tc.path, rec.Code, got)
			}
		}
	}
}
