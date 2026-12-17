package apiserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/vadimzharov/agenthive/internal/backup/archive"
	"github.com/vadimzharov/agenthive/internal/backup/restore"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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
	cacheMu sync.Mutex
	upload  *restoreUpload
	cache   *restore.State
	cacheAt time.Time
	exit    func(int)
}

func (s *Server) maintainRestoreUploads() {
	st := s.restoreAPI()
	_ = sweepRestoreUploads(os.Getenv("AGENTHIVE_SAVED_CONFIGS_DIR"), st)
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for range t.C {
			_ = sweepRestoreUploads(os.Getenv("AGENTHIVE_SAVED_CONFIGS_DIR"), st)
		}
	}()
}

func sweepRestoreUploads(root string, st *restoreAPIState) error {
	if root == "" {
		return nil
	}
	dir := filepath.Join(root, ".restores")
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var newest *restoreUpload
	cutoff := time.Now().Add(-24 * time.Hour)
	for _, entry := range entries {
		info, e := entry.Info()
		if e != nil || !info.Mode().IsRegular() {
			continue
		}
		full := filepath.Join(dir, entry.Name())
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(full)
			continue
		}
		if !strings.HasPrefix(entry.Name(), "upload-") {
			continue
		}
		f, e := os.Open(full)
		if e != nil {
			continue
		}
		h := sha256.New()
		n, e := io.Copy(h, f)
		_ = f.Close()
		if e != nil {
			continue
		}
		u := &restoreUpload{ID: entry.Name(), Size: n, SHA256: hex.EncodeToString(h.Sum(nil)), CreatedAt: info.ModTime().UTC()}
		if newest == nil || u.CreatedAt.After(newest.CreatedAt) {
			newest = u
		}
	}
	st.mu.Lock()
	st.upload = newest
	st.mu.Unlock()
	return nil
}

func (s *Server) restoreAPI() *restoreAPIState {
	s.restoreOnce.Do(func() {
		s.restores = &restoreAPIState{exit: os.Exit}
	})
	return s.restores
}

func (s *Server) handleUploadRestore(w http.ResponseWriter, r *http.Request) {
	if s.rejectRestoreCaller(w, r) {
		return
	}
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

func (s *Server) handleGetRestore(w http.ResponseWriter, r *http.Request) {
	if s.rejectRestoreCaller(w, r) {
		return
	}
	s.writeRestoreStatus(w, r.PathValue("id"))
}
func (s *Server) handleGetCurrentRestore(w http.ResponseWriter, r *http.Request) {
	if s.rejectRestoreCaller(w, r) {
		return
	}
	s.writeRestoreStatus(w, "")
}
func (s *Server) writeRestoreStatus(w http.ResponseWriter, id string) {
	st := s.restoreAPI()
	st.mu.Lock()
	defer st.mu.Unlock()
	var upload *restoreUpload
	if st.upload != nil && (id == "" || id == st.upload.ID) {
		copy := *st.upload
		upload = &copy
	}
	state, err := restore.ReadState(context.Background(), s.provisioner.KubernetesClient(), s.agentSettings.Namespace())
	if err != nil {
		writeError(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"upload": upload, "restore": state})
}
func (s *Server) handleDeleteRestore(w http.ResponseWriter, r *http.Request) {
	if s.rejectRestoreCaller(w, r) {
		return
	}
	st := s.restoreAPI()
	st.mu.Lock()
	defer st.mu.Unlock()
	id := r.PathValue("id")
	if st.upload != nil && st.upload.ID == id {
		_ = os.Remove(filepath.Join(os.Getenv("AGENTHIVE_SAVED_CONFIGS_DIR"), ".restores", st.upload.ID))
		st.upload = nil
		w.WriteHeader(http.StatusNoContent)
		return
	}
	state, err := restore.ReadState(r.Context(), s.provisioner.KubernetesClient(), s.agentSettings.Namespace())
	if err != nil {
		writeError(w, 500, err)
		return
	}
	if state == nil || state.Phase != restore.PhaseDone {
		http.NotFound(w, r)
		return
	}
	if err := s.provisioner.KubernetesClient().CoreV1().ConfigMaps(s.agentSettings.Namespace()).Delete(r.Context(), restore.StateConfigMap, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		writeError(w, 500, err)
		return
	}
	st.cache = nil
	st.cacheAt = time.Time{}
	w.WriteHeader(http.StatusNoContent)
}

type restoreChoice struct {
	LeaveOutAPIKeys          bool              `json:"leaveOutApiKeys"`
	StorageClassReplacements map[string]string `json:"storageClassReplacements"`
}
type restorePreviewRequest struct {
	Passphrase string `json:"passphrase"`
	restoreChoice
}
type restoreApplyRequest struct {
	Passphrase   string `json:"passphrase"`
	PlanChecksum string `json:"planChecksum"`
	restoreChoice
}

func (s *Server) restoreInput(ctx context.Context, id, pass string, choice restoreChoice) (*restore.Backup, *restore.Plan, error) {
	if err := archive.CheckPassphrase(pass); err != nil {
		return nil, nil, err
	}
	st := s.restoreAPI()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.upload == nil || st.upload.ID != id {
		return nil, nil, os.ErrNotExist
	}
	f, err := os.Open(filepath.Join(os.Getenv("AGENTHIVE_SAVED_CONFIGS_DIR"), ".restores", id))
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	b, err := restore.Load(f, pass, restore.DefaultLimits)
	if err != nil {
		return nil, nil, err
	}
	dyn, err := s.provisioner.DynamicClient()
	if err != nil {
		return nil, nil, err
	}
	cl := restore.Cluster{Kubernetes: s.provisioner.KubernetesClient(), Dynamic: dyn, Namespace: s.agentSettings.Namespace()}
	p, err := b.Plan(ctx, cl, restore.Options{LeaveOutAPIKeys: choice.LeaveOutAPIKeys, StorageClassReplacements: choice.StorageClassReplacements})
	return b, p, err
}
func planDigest(p *restore.Plan) string {
	raw, _ := json.Marshal(p)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func (s *Server) handleRestorePreview(w http.ResponseWriter, r *http.Request) {
	if s.rejectRestoreCaller(w, r) {
		return
	}
	var req restorePreviewRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, err)
		return
	}
	_, p, err := s.restoreInput(r.Context(), r.PathValue("id"), req.Passphrase, req.restoreChoice)
	if err != nil {
		writeError(w, 400, err)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"plan": p, "planChecksum": planDigest(p)})
}
func (s *Server) handleRestoreApply(w http.ResponseWriter, r *http.Request) {
	if s.rejectRestoreCaller(w, r) {
		return
	}
	var req restoreApplyRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, err)
		return
	}
	b, p, err := s.restoreInput(r.Context(), r.PathValue("id"), req.Passphrase, req.restoreChoice)
	if err != nil {
		writeError(w, 400, err)
		return
	}
	if planDigest(p) != req.PlanChecksum {
		writeError(w, 409, errors.New("the cluster changed since the preview"))
		return
	}
	st := s.restoreAPI()
	st.mu.Lock()
	checksum := st.upload.SHA256
	st.mu.Unlock()
	writeJSON(w, 202, map[string]string{"status": "applying"})
	go func() {
		dyn, err := s.provisioner.DynamicClient()
		if err != nil {
			return
		}
		cl := restore.Cluster{Kubernetes: s.provisioner.KubernetesClient(), Dynamic: dyn, Namespace: s.agentSettings.Namespace()}
		res, err := b.Write(context.Background(), cl, restore.WriteOptions{Options: restore.Options{LeaveOutAPIKeys: req.LeaveOutAPIKeys, StorageClassReplacements: req.StorageClassReplacements}, Checksum: checksum})
		if err != nil {
			return
		}
		if _, err := b.WriteSavedConfigs(os.Getenv("AGENTHIVE_SAVED_CONFIGS_DIR")); err != nil {
			return
		}
		if res != nil && res.RestartNeeded {
			time.Sleep(3 * time.Second)
			st.exit(0)
		}
	}()
}

func (s *Server) restoreBlocked(ctx context.Context) (bool, string) {
	if s.provisioner == nil || s.agentSettings == nil {
		return false, ""
	}
	st := s.restoreAPI()
	st.cacheMu.Lock()
	if time.Since(st.cacheAt) < 3*time.Second {
		cached := st.cache
		st.cacheMu.Unlock()
		if cached != nil && cached.Active() {
			return true, cached.Reason()
		}
		return false, ""
	}
	st.cacheMu.Unlock()
	state, err := restore.ReadState(ctx, s.provisioner.KubernetesClient(), s.agentSettings.Namespace())
	if err != nil {
		state = &restore.State{Phase: restore.PhaseIncomplete}
	}
	st.cacheMu.Lock()
	st.cache, st.cacheAt = state, time.Now()
	st.cacheMu.Unlock()
	if err != nil {
		return true, state.Reason()
	}
	if state != nil && state.Active() {
		return true, state.Reason()
	}
	return false, ""
}

func (s *Server) rejectRestoreCaller(w http.ResponseWriter, r *http.Request) bool {
	id := identityFromContext(r.Context())
	if id.Via == "api-key" {
		writeError(w, http.StatusForbidden, errors.New("API keys cannot use restore routes"))
		return true
	}
	if roleFor(id, s.authMode) != "admin" {
		writeError(w, http.StatusForbidden, errors.New("admin access required"))
		return true
	}
	return false
}
