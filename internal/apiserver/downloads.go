package apiserver

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// ahPlatforms are the `ah` builds the image ships under the CLI directory
// as ah-<platform> (Dockerfile, #1184). Only these names are ever served.
var ahPlatforms = []string{"linux-amd64", "darwin-amd64", "darwin-arm64"}

// handleAHDownload serves GET /downloads/ah/{platform}: a public route, since
// the binaries are builds of this public repository.
func (s *Server) handleAHDownload(w http.ResponseWriter, r *http.Request) {
	platform := r.PathValue("platform")
	if !validAHPlatform(platform) {
		http.NotFound(w, r)
		return
	}
	name := "ah-" + platform
	f, err := os.Open(filepath.Join(s.cliDir, name))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	http.ServeContent(w, r, name, info.ModTime(), f)
}

// handleAHSums serves GET /downloads/ah/SHA256SUMS in sha256sum format. The
// sums are computed once, on the first request that finds every build.
func (s *Server) handleAHSums(w http.ResponseWriter, r *http.Request) {
	sums, err := s.ahSums()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, sums)
}

func (s *Server) ahSums() (string, error) {
	s.cliSumsMu.Lock()
	defer s.cliSumsMu.Unlock()
	if s.cliSums != "" {
		return s.cliSums, nil
	}
	var b strings.Builder
	for _, platform := range ahPlatforms {
		name := "ah-" + platform
		f, err := os.Open(filepath.Join(s.cliDir, name))
		if err != nil {
			return "", err
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "%x  %s\n", h.Sum(nil), name)
	}
	s.cliSums = b.String()
	return s.cliSums, nil
}

func validAHPlatform(p string) bool {
	for _, v := range ahPlatforms {
		if p == v {
			return true
		}
	}
	return false
}

// cliDirectory is where the image keeps the `ah` builds; CLI_DIR overrides
// it (e.g. for `go run` from a checkout, where it usually doesn't exist and
// the routes answer 404).
func cliDirectory() string {
	if v := os.Getenv("CLI_DIR"); v != "" {
		return v
	}
	return "/app/cli"
}
