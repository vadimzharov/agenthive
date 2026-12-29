package apiserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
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

// Restore through the API (#995): upload the encrypted file, preview the
// plan, apply it, then AgentHive exits and restarts. The file stays
// encrypted on the saved-configs volume; the passphrase is never stored.

const (
	restoreUploadLimit   = 512 << 20
	restoreUploadMaxAge  = 24 * time.Hour
	restoreUploadsSubdir = ".restores"
	restoreCurrentID     = "current"
	restoreStateCacheTTL = 3 * time.Second
	restoreRetryAfter    = "30"
)

var errRestoreUploadNotFound = errors.New("no restore upload with this ID")

type restoreUpload struct {
	ID        string    `json:"id"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	CreatedAt time.Time `json:"createdAt"`
}

// restoreAPIState is the in-memory side of a restore. mu guards the upload
// and the flags only and is never held across I/O; kdf lets one key
// derivation (64 MiB) run at a time; the 503 check has its own cache lock.
type restoreAPIState struct {
	mu        sync.Mutex
	upload    *restoreUpload
	uploading bool
	applying  bool
	applyErr  string

	kdf sync.Mutex

	cacheMu  sync.Mutex
	cache    *restore.State
	cacheErr error
	cacheAt  time.Time

	exit         func(int)
	restartDelay time.Duration
}

func (s *Server) restoreAPI() *restoreAPIState {
	s.restoreOnce.Do(func() {
		s.restores = &restoreAPIState{exit: os.Exit, restartDelay: 3 * time.Second}
	})
	return s.restores
}

// restoreUploadDir is the hidden directory for uploads on the saved-configs
// volume. Backups never include it (backup.AddSavedConfigs).
func restoreUploadDir() (string, error) {
	root := os.Getenv("AGENTHIVE_SAVED_CONFIGS_DIR")
	if root == "" {
		return "", errors.New("the saved-configs volume isn't configured")
	}
	return filepath.Join(root, restoreUploadsSubdir), nil
}

func (st *restoreAPIState) currentUpload(id string) (restoreUpload, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.upload == nil || st.upload.ID != id {
		return restoreUpload{}, errRestoreUploadNotFound
	}
	return *st.upload, nil
}

func (st *restoreAPIState) invalidateCache() {
	st.cacheMu.Lock()
	st.cacheAt = time.Time{}
	st.cacheMu.Unlock()
}

type restoreStatusResponse struct {
	Upload       *restoreUpload `json:"upload"`
	Restore      *restore.State `json:"restore"`
	Applying     bool           `json:"applying"`
	Error        string         `json:"error,omitempty"`
	InstallEmpty bool           `json:"installEmpty"`
	Found        []string       `json:"found"`
}

// handleGetRestore returns an upload and the restore state.
// GET /api/restores/current answers with or without an upload.
func (s *Server) handleGetRestore(w http.ResponseWriter, r *http.Request) {
	if s.rejectRestoreCaller(w, r) {
		return
	}
	id := r.PathValue("id")
	if id == "" {
		id = restoreCurrentID
	}
	st := s.restoreAPI()
	st.mu.Lock()
	resp := restoreStatusResponse{Applying: st.applying, Error: st.applyErr}
	if st.upload != nil && (id == restoreCurrentID || id == st.upload.ID) {
		u := *st.upload
		resp.Upload = &u
	}
	st.mu.Unlock()
	if id != restoreCurrentID && resp.Upload == nil {
		writeError(w, http.StatusNotFound, errRestoreUploadNotFound)
		return
	}
	state, err := restore.ReadState(r.Context(), s.provisioner.KubernetesClient(), s.agentSettings.Namespace())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	resp.Restore = state
	cluster, cerr := s.restoreCluster()
	if cerr == nil {
		found, ferr := restore.CurrentUserObjects(r.Context(), cluster)
		if ferr == nil {
			resp.Found = found
			resp.InstallEmpty = len(found) == 0
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleGetCurrentRestore(w http.ResponseWriter, r *http.Request) {
	s.handleGetRestore(w, r)
}

// handleRestoreStatus returns a lightweight restore status for every
// signed-in caller (not just admins). Used by the UI banner to poll
// whether a restore is active. Only counts and phase, no object names.
func (s *Server) handleRestoreStatus(w http.ResponseWriter, r *http.Request) {
	// Accept any authenticated caller; refuse instance-scoped API keys.
	// The route layer also blocks them (GET /api/restore-status is not in
	// instanceAllowedPatterns), but the handler checks explicitly in case
	// it's called directly.
	id := identityFromContext(r.Context())
	if id.Via == "api-key" && id.APIKeyScope == "instance" {
		writeError(w, http.StatusForbidden, errors.New("instance keys can't access this"))
		return
	}
	st := s.restoreAPI()
	st.mu.Lock()
	applying := st.applying
	st.mu.Unlock()
	state, err := restore.ReadState(r.Context(), s.provisioner.KubernetesClient(), s.agentSettings.Namespace())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if state == nil && !applying {
		writeJSON(w, http.StatusOK, map[string]any{"active": false})
		return
	}
	written, total := restoreCounts(state)
	resp := map[string]any{
		"active":  state != nil && state.Active() || applying,
		"written": written,
		"total":   total,
	}
	if state != nil {
		resp["phase"] = state.Phase
		resp["startedAt"] = state.StartedAt
	}
	writeJSON(w, http.StatusOK, resp)
}

func restoreCounts(state *restore.State) (written, total int) {
	if state == nil || state.Counts == nil {
		return 0, 0
	}
	for _, results := range state.Counts {
		for res, n := range results {
			total += n
			if res == restore.ResultCreated || res == restore.ResultReplaced || res == restore.ResultUnchanged {
				written += n
			}
		}
	}
	return written, total
}

// handleDeleteRestore discards an upload (DELETE /api/restores/{id}) or
// dismisses a finished restore's report (DELETE /api/restores/current).
func (s *Server) handleDeleteRestore(w http.ResponseWriter, r *http.Request) {
	if s.rejectRestoreCaller(w, r) {
		return
	}
	id := r.PathValue("id")
	st := s.restoreAPI()
	if id != restoreCurrentID {
		st.mu.Lock()
		defer st.mu.Unlock()
		if st.upload == nil || st.upload.ID != id {
			writeError(w, http.StatusNotFound, errRestoreUploadNotFound)
			return
		}
		if st.applying {
			writeError(w, http.StatusConflict, errors.New("this upload is being restored"))
			return
		}
		dir, err := restoreUploadDir()
		if err == nil {
			err = os.Remove(filepath.Join(dir, st.upload.ID))
		}
		if err != nil && !os.IsNotExist(err) {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		st.upload = nil
		w.WriteHeader(http.StatusNoContent)
		return
	}
	kube, ns := s.provisioner.KubernetesClient(), s.agentSettings.Namespace()
	state, err := restore.ReadState(r.Context(), kube, ns)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if state == nil {
		writeError(w, http.StatusNotFound, errors.New("there is no restore report"))
		return
	}
	if state.Active() {
		writeError(w, http.StatusConflict, fmt.Errorf("the restore isn't finished (%s); it can't be dismissed", state.Phase))
		return
	}
	if err := kube.CoreV1().ConfigMaps(ns).Delete(r.Context(), restore.StateConfigMap, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	st.mu.Lock()
	st.applyErr = ""
	st.mu.Unlock()
	st.invalidateCache()
	w.WriteHeader(http.StatusNoContent)
}

type restoreChoice struct {
	LeaveOutAPIKeys          bool              `json:"leaveOutApiKeys"`
	StorageClassReplacements map[string]string `json:"storageClassReplacements"`
}

func (c restoreChoice) options() restore.Options {
	return restore.Options{LeaveOutAPIKeys: c.LeaveOutAPIKeys, StorageClassReplacements: c.StorageClassReplacements}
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

// restoreFileError is a file that can't be read: a wrong passphrase, a
// damaged or crafted file. The message never contains object contents.
type restoreFileError struct{ err error }

func (e *restoreFileError) Error() string { return e.err.Error() }
func (e *restoreFileError) Unwrap() error { return e.err }

func (s *Server) restoreCluster() (restore.Cluster, error) {
	dyn, err := s.provisioner.DynamicClient()
	if err != nil {
		return restore.Cluster{}, err
	}
	return restore.Cluster{
		Kubernetes: s.provisioner.KubernetesClient(), Dynamic: dyn,
		Namespace: s.agentSettings.Namespace(), Service: "agenthive", AuthMode: string(s.authMode),
		LocalUsersSecret: os.Getenv("AGENTHIVE_LOCAL_USERS_SECRET"),
	}, nil
}

// loadRestore reads the whole upload with the passphrase and plans the
// restore. It changes nothing.
func (s *Server) loadRestore(ctx context.Context, id, passphrase string, choice restoreChoice) (*restore.Backup, *restore.Plan, restoreUpload, error) {
	if err := archive.CheckPassphrase(passphrase); err != nil {
		return nil, nil, restoreUpload{}, &restoreFileError{err}
	}
	st := s.restoreAPI()
	upload, err := st.currentUpload(id)
	if err != nil {
		return nil, nil, upload, err
	}
	dir, err := restoreUploadDir()
	if err != nil {
		return nil, nil, upload, err
	}
	f, err := os.Open(filepath.Join(dir, upload.ID))
	if os.IsNotExist(err) {
		return nil, nil, upload, errRestoreUploadNotFound
	}
	if err != nil {
		return nil, nil, upload, err
	}
	defer f.Close()
	st.kdf.Lock()
	b, err := restore.Load(f, passphrase, restore.DefaultLimits)
	st.kdf.Unlock()
	if err != nil {
		return nil, nil, upload, &restoreFileError{err}
	}
	cluster, err := s.restoreCluster()
	if err != nil {
		return nil, nil, upload, err
	}
	plan, err := b.Plan(ctx, cluster, choice.options())
	if err != nil {
		return nil, nil, upload, err
	}
	return b, plan, upload, nil
}

// planChecksum identifies a preview, so that apply can tell whether the
// cluster changed in between. The plan has no time-dependent fields.
func planChecksum(p *restore.Plan) string {
	raw, _ := json.Marshal(p)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func writeRestoreError(w http.ResponseWriter, err error) {
	var fileErr *restoreFileError
	switch {
	case errors.Is(err, errRestoreUploadNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.As(err, &fileErr):
		writeError(w, http.StatusBadRequest, err)
	case errors.Is(err, restore.ErrNotEmpty), errors.Is(err, restore.ErrOtherRestore),
		errors.Is(err, restore.ErrRestoreWritten), errors.Is(err, restore.ErrStorageClass):
		writeError(w, http.StatusConflict, err)
	default:
		writeError(w, http.StatusInternalServerError, err)
	}
}

type restorePreviewResponse struct {
	Upload       restoreUpload         `json:"upload"`
	Plan         *restore.Plan         `json:"plan"`
	PlanChecksum string                `json:"planChecksum"`
	SavedConfigs []restore.SavedConfig `json:"savedConfigs"`
}

func (s *Server) handleRestorePreview(w http.ResponseWriter, r *http.Request) {
	if s.rejectRestoreCaller(w, r) {
		return
	}
	var req restorePreviewRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	b, plan, upload, err := s.loadRestore(r.Context(), r.PathValue("id"), req.Passphrase, req.restoreChoice)
	if err != nil {
		writeRestoreError(w, err)
		return
	}
	saved := append([]restore.SavedConfig{}, b.SavedConfigs...)
	writeJSON(w, http.StatusOK, restorePreviewResponse{Upload: upload, Plan: plan, PlanChecksum: planChecksum(plan), SavedConfigs: saved})
}

// handleRestoreApply checks everything that can be checked quickly, answers
// 202, and writes the backup in the background: saved configs first (they
// never replace a file, so a retry is harmless), then the objects. When
// the objects are written, AgentHive exits so that Kubernetes restarts it
// and the normal startup migrates the restored data.
func (s *Server) handleRestoreApply(w http.ResponseWriter, r *http.Request) {
	if s.rejectRestoreCaller(w, r) {
		return
	}
	var req restoreApplyRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.PlanChecksum == "" {
		writeError(w, http.StatusBadRequest, errors.New("planChecksum is required: preview the restore first"))
		return
	}
	st := s.restoreAPI()
	st.mu.Lock()
	if st.applying {
		st.mu.Unlock()
		writeError(w, http.StatusConflict, errors.New("a restore is being written"))
		return
	}
	st.applying = true
	st.applyErr = ""
	st.mu.Unlock()
	started := false
	defer func() {
		if !started {
			st.mu.Lock()
			st.applying = false
			st.mu.Unlock()
		}
	}()

	b, plan, upload, err := s.loadRestore(r.Context(), r.PathValue("id"), req.Passphrase, req.restoreChoice)
	if err != nil {
		writeRestoreError(w, err)
		return
	}
	if planChecksum(plan) != req.PlanChecksum {
		writeError(w, http.StatusConflict, errors.New("the cluster or the choices changed since the preview: preview again"))
		return
	}
	if err := s.checkRestoreCanStart(r.Context(), plan, upload); err != nil {
		writeRestoreError(w, err)
		return
	}
	started = true
	st.invalidateCache()
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "writing"})
	go s.runRestore(b, upload, req)
}

// checkRestoreCanStart mirrors Write's refusals, so that they come back
// in the response instead of only in the report.
func (s *Server) checkRestoreCanStart(ctx context.Context, plan *restore.Plan, upload restoreUpload) error {
	state, err := restore.ReadState(ctx, s.provisioner.KubernetesClient(), s.agentSettings.Namespace())
	if err != nil {
		return err
	}
	resume := false
	if state != nil {
		switch state.Phase {
		case restore.PhaseRestart, restore.PhaseConnecting:
			return restore.ErrRestoreWritten
		case restore.PhaseWriting, restore.PhaseIncomplete:
			if state.Checksum != upload.SHA256 {
				return restore.ErrOtherRestore
			}
			resume = true
		}
	}
	if !resume && !plan.Empty {
		return fmt.Errorf("%w: %s", restore.ErrNotEmpty, strings.Join(plan.Found, ", "))
	}
	if len(plan.UnresolvedStorageClasses) > 0 {
		return fmt.Errorf("%w: %s", restore.ErrStorageClass, strings.Join(plan.UnresolvedStorageClasses, ", "))
	}
	return nil
}

func (s *Server) runRestore(b *restore.Backup, upload restoreUpload, req restoreApplyRequest) {
	st := s.restoreAPI()
	fail := func(step string, err error) {
		log.Printf("restore: %s failed: %v", step, err)
		st.mu.Lock()
		st.applying = false
		st.applyErr = step + ": " + err.Error()
		st.mu.Unlock()
		st.invalidateCache()
	}
	ctx := context.Background()
	dir, err := restoreUploadDir()
	if err != nil {
		fail("finding the upload", err)
		return
	}
	var kept []string
	if len(b.SavedConfigs) > 0 {
		f, err := os.Open(filepath.Join(dir, upload.ID))
		if err != nil {
			fail("copying saved configs", err)
			return
		}
		st.kdf.Lock()
		kept, err = restore.WriteSavedConfigs(f, req.Passphrase, os.Getenv("AGENTHIVE_SAVED_CONFIGS_DIR"))
		st.kdf.Unlock()
		_ = f.Close()
		if err != nil {
			fail("copying saved configs", err)
			return
		}
		log.Printf("restore: copied %d saved-config files, kept %d existing", len(b.SavedConfigs)-len(kept), len(kept))
	}
	cluster, err := s.restoreCluster()
	if err != nil {
		fail("writing the objects", err)
		return
	}
	res, err := b.Write(ctx, cluster, restore.WriteOptions{Options: req.options(), Checksum: upload.SHA256, SavedConfigsKept: kept, ChatUnavailable: b.Manifest.Includes != nil && b.Manifest.Includes.Chat && s.chat == nil})
	if err != nil {
		fail("writing the objects", err)
		return
	}
	if len(b.ChatExport) > 0 && s.chat != nil {
		if err := s.chat.Import(ctx, bytes.NewReader(b.ChatExport)); err != nil {
			fail("restoring chat history", err)
			return
		}
	}
	if err := os.Remove(filepath.Join(dir, upload.ID)); err != nil && !os.IsNotExist(err) {
		log.Printf("restore: deleting the upload: %v", err)
	}
	st.mu.Lock()
	st.upload = nil
	st.mu.Unlock()
	st.invalidateCache()
	if res == nil || !res.RestartNeeded {
		st.mu.Lock()
		st.applying = false
		st.mu.Unlock()
		return
	}
	log.Printf("restore: the objects are written; AgentHive exits so that Kubernetes restarts it")
	time.Sleep(st.restartDelay)
	st.exit(0)
}

// restoreBlocked reports whether a restore blocks changing requests and
// webhook deliveries, and why. The state is read at most every few seconds;
// if it can't be read, requests are refused rather than risk writing
// during a restore.
func (s *Server) restoreBlocked(ctx context.Context) (bool, string) {
	if s.provisioner == nil || s.agentSettings == nil {
		return false, ""
	}
	st := s.restoreAPI()
	st.cacheMu.Lock()
	fresh := !st.cacheAt.IsZero() && time.Since(st.cacheAt) < restoreStateCacheTTL
	state, stateErr := st.cache, st.cacheErr
	st.cacheMu.Unlock()
	if !fresh {
		state, stateErr = restore.ReadState(ctx, s.provisioner.KubernetesClient(), s.agentSettings.Namespace())
		st.cacheMu.Lock()
		st.cache, st.cacheErr, st.cacheAt = state, stateErr, time.Now()
		st.cacheMu.Unlock()
	}
	if stateErr != nil {
		return true, "the restore state can't be read; try again shortly"
	}
	st.mu.Lock()
	applying := st.applying
	st.mu.Unlock()
	if applying && (state == nil || !state.Active()) {
		return true, "a restore is starting"
	}
	if state.Active() {
		return true, state.Reason()
	}
	return false, ""
}

func writeRestoreBlocked(w http.ResponseWriter, reason string) {
	w.Header().Set("Retry-After", restoreRetryAfter)
	writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": reason})
}

// rejectRestoreCaller allows admins signed in (or auth.mode none) only:
// every API key is refused, whatever its scope.
func (s *Server) rejectRestoreCaller(w http.ResponseWriter, r *http.Request) bool {
	id := identityFromContext(r.Context())
	if id.Via == "api-key" {
		writeError(w, http.StatusForbidden, errors.New("API keys can't restore AgentHive: sign in as an admin"))
		return true
	}
	if roleFor(id, s.authMode) != "admin" {
		writeError(w, http.StatusForbidden, errors.New("only admins can restore AgentHive"))
		return true
	}
	return false
}
