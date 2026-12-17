package apiserver

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/vadimzharov/agenthive/internal/backup/restore"
)

const restoreUploadLimit = 512 << 20

type restoreUpload struct {
	ID        string    `json:"id"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	CreatedAt time.Time `json:"createdAt"`
}

type restoreAPIState struct {
	mu      sync.Mutex
	upload  *restoreUpload
	cache   *restore.State
	cacheAt time.Time
	exit    func(int)
}

func (s *Server) restoreAPI() *restoreAPIState {
	s.restoreOnce.Do(func() {
		s.restores = &restoreAPIState{exit: os.Exit}
	})
	return s.restores
}

func (s *Server) handleUploadRestore(w http.ResponseWriter, r *http.Request) {
	st := s.restoreAPI()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.upload != nil {
		writeError(w, http.StatusConflict, errors.New("a restore upload already exists"))
		return
	}
	dir := filepath.Join(os.Getenv("AGENTHIVE_SAVED_CONFIGS_DIR"), ".restores")
	if err := os.MkdirAll(dir, 0700); err != nil {
		writeError(w, 500, err)
		return
	}
	f, err := os.CreateTemp(dir, "upload-*")
	if err != nil {
		writeError(w, 500, err)
		return
	}
	defer f.Close()
	_ = f.Chmod(0600)
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), http.MaxBytesReader(w, r.Body, restoreUploadLimit))
	if err != nil {
		_ = os.Remove(f.Name())
		writeError(w, http.StatusBadRequest, err)
		return
	}
	id := filepath.Base(f.Name())
	u := &restoreUpload{ID: id, Size: n, SHA256: hex.EncodeToString(h.Sum(nil)), CreatedAt: time.Now().UTC()}
	st.upload = u
	writeJSON(w, http.StatusCreated, u)
}

func (s *Server) handleRestorePreview(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotImplemented, errors.New("restore preview unavailable"))
}
func (s *Server) handleRestoreApply(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotImplemented, errors.New("restore apply unavailable"))
}
func (s *Server) handleGetRestore(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{"upload": s.restoreAPI().upload})
}
func (s *Server) handleGetCurrentRestore(w http.ResponseWriter, r *http.Request) {
	s.handleGetRestore(w, r)
}
func (s *Server) handleDeleteRestore(w http.ResponseWriter, r *http.Request) {
	st := s.restoreAPI()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.upload == nil || st.upload.ID != r.PathValue("id") {
		http.NotFound(w, r)
		return
	}
	_ = os.Remove(filepath.Join(os.Getenv("AGENTHIVE_SAVED_CONFIGS_DIR"), ".restores", st.upload.ID))
	st.upload = nil
	w.WriteHeader(http.StatusNoContent)
}
