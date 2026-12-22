package apiserver

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
)

var ahPlatforms = []string{"linux-amd64", "darwin-amd64", "darwin-arm64"}

func (s *Server) handleAHDownload(w http.ResponseWriter, r *http.Request) {
	platform := r.PathValue("platform")
	if !validAHPlatform(platform) {
		http.NotFound(w, r)
		return
	}
	name := "ah-" + platform
	path := filepath.Join(s.cliDir, name)
	if _, err := os.Stat(path); err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	http.ServeFile(w, r, path)
}
func (s *Server) handleAHSums(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	for _, platform := range ahPlatforms {
		name := "ah-" + platform
		data, err := os.ReadFile(filepath.Join(s.cliDir, name))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, "%x  %s\n", sha256.Sum256(data), name)
	}
}
func validAHPlatform(p string) bool {
	for _, v := range ahPlatforms {
		if p == v {
			return true
		}
	}
	return false
}

func cliDirectory() string {
	if v := os.Getenv("CLI_DIR"); v != "" {
		return v
	}
	return "/app/cli"
}
