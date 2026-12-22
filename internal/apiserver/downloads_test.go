package apiserver

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newDownloadsTestServer(t *testing.T, dir string) http.Handler {
	t.Helper()
	s := &Server{cliDir: dir}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /downloads/ah/{platform}", s.handleAHDownload)
	mux.HandleFunc("GET /downloads/ah/SHA256SUMS", s.handleAHSums)
	return mux
}

func TestAHDownloadsServeBuildsAndChecksums(t *testing.T) {
	dir := t.TempDir()
	want := map[string]string{}
	for _, p := range ahPlatforms {
		body := "binary for " + p
		if err := os.WriteFile(filepath.Join(dir, "ah-"+p), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		want[p] = body
	}
	if err := os.WriteFile(filepath.Join(dir, "secret"), []byte("no"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newDownloadsTestServer(t, dir)

	for _, p := range ahPlatforms {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/downloads/ah/"+p, nil))
		if rec.Code != http.StatusOK || rec.Body.String() != want[p] {
			t.Fatalf("%s: status %d body %q", p, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/octet-stream" {
			t.Errorf("%s: Content-Type %q", p, ct)
		}
		if cd := rec.Header().Get("Content-Disposition"); cd != fmt.Sprintf("attachment; filename=%q", "ah-"+p) {
			t.Errorf("%s: Content-Disposition %q", p, cd)
		}
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/downloads/ah/SHA256SUMS", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("SHA256SUMS status %d", rec.Code)
	}
	var lines []string
	for _, p := range ahPlatforms {
		lines = append(lines, fmt.Sprintf("%x  ah-%s", sha256.Sum256([]byte(want[p])), p))
	}
	if got := strings.TrimSpace(rec.Body.String()); got != strings.Join(lines, "\n") {
		t.Fatalf("SHA256SUMS = %q, want %q", got, strings.Join(lines, "\n"))
	}

	for _, path := range []string{"/downloads/ah/windows-amd64", "/downloads/ah/secret", "/downloads/ah/..%2fsecret", "/downloads/ah/ah-linux-amd64"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code == http.StatusOK {
			t.Errorf("%s: status 200, want not found", path)
		}
	}
}

func TestAHDownloadsMissingDirectoryIsNotFound(t *testing.T) {
	h := newDownloadsTestServer(t, filepath.Join(t.TempDir(), "absent"))
	for _, path := range []string{"/downloads/ah/linux-amd64", "/downloads/ah/SHA256SUMS"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", path, rec.Code)
		}
	}
}
