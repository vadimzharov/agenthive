package apiserver

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// maintainRestoreUploads finds an upload left from before a restart and
// deletes uploads older than 24 hours, at startup and then hourly.
func (s *Server) maintainRestoreUploads() {
	st := s.restoreAPI()
	sweep := func() {
		if err := sweepRestoreUploads(st, time.Now()); err != nil {
			log.Printf("restore: sweeping uploads: %v", err)
		}
	}
	sweep()
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for range t.C {
			sweep()
		}
	}()
}

func sweepRestoreUploads(st *restoreAPIState, now time.Time) error {
	dir, err := restoreUploadDir()
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	st.mu.Lock()
	applying := st.applying
	known := st.upload
	st.mu.Unlock()
	var newest *restoreUpload
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		full := filepath.Join(dir, entry.Name())
		if now.Sub(info.ModTime()) > restoreUploadMaxAge {
			if !applying || known == nil || known.ID != entry.Name() {
				_ = os.Remove(full)
			}
			continue
		}
		if !strings.HasPrefix(entry.Name(), "upload-") || (newest != nil && !info.ModTime().After(newest.CreatedAt)) {
			continue
		}
		if known != nil && known.ID == entry.Name() {
			newest = known
			continue
		}
		sum, size, err := hashFile(full)
		if err != nil {
			continue
		}
		newest = &restoreUpload{ID: entry.Name(), Size: size, SHA256: sum, CreatedAt: info.ModTime().UTC()}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.uploading || st.applying {
		return nil // a request owns the slot; the next sweep sees the result
	}
	if st.upload != nil {
		if _, err := os.Stat(filepath.Join(dir, st.upload.ID)); err == nil && now.Sub(st.upload.CreatedAt) <= restoreUploadMaxAge {
			return nil
		}
	}
	st.upload = newest
	return nil
}

func hashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// handleUploadRestore stores the encrypted backup file. One upload at a
// time: discard it (DELETE) to upload another.
func (s *Server) handleUploadRestore(w http.ResponseWriter, r *http.Request) {
	if s.rejectRestoreCaller(w, r) {
		return
	}
	dir, err := restoreUploadDir()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	st := s.restoreAPI()
	st.mu.Lock()
	if st.upload != nil || st.uploading {
		st.mu.Unlock()
		writeError(w, http.StatusConflict, errors.New("a restore upload already exists: discard it first"))
		return
	}
	st.uploading = true
	st.mu.Unlock()
	var upload *restoreUpload
	defer func() {
		st.mu.Lock()
		st.uploading = false
		if upload != nil {
			st.upload = upload
		}
		st.mu.Unlock()
	}()

	if err := os.MkdirAll(dir, 0o700); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	f, err := os.CreateTemp(dir, "upload-*")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	keep := false
	defer func() {
		_ = f.Close()
		if !keep {
			_ = os.Remove(f.Name())
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), http.MaxBytesReader(w, r.Body, restoreUploadLimit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, errors.New("the file is larger than 512 MiB"))
			return
		}
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if n == 0 {
		writeError(w, http.StatusBadRequest, errors.New("the upload is empty"))
		return
	}
	if err := f.Sync(); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	keep = true
	upload = &restoreUpload{ID: filepath.Base(f.Name()), Size: n, SHA256: hex.EncodeToString(h.Sum(nil)), CreatedAt: time.Now().UTC()}
	writeJSON(w, http.StatusCreated, upload)
}
