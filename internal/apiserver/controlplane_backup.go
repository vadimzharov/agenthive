package apiserver

import (
	"archive/tar"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/vadimzharov/agenthive/internal/backup"
	"github.com/vadimzharov/agenthive/internal/backup/archive"
	"github.com/vadimzharov/agenthive/internal/version"
	"k8s.io/client-go/metadata"
)

const controlPlaneBackupPrefix = "/api/backups/"

type controlPlaneBackupRequest struct {
	Passphrase          string `json:"passphrase"`
	IncludeSecretValues bool   `json:"includeSecretValues"`
	IncludeSavedConfigs bool   `json:"includeSavedConfigs"`
	IncludeChat         bool   `json:"includeChat"`
}

type controlPlaneBackupToken struct {
	subject, passphrase                       string
	includeSecrets, includeSaved, includeChat bool
	expiresAt                                 time.Time
}

type controlPlaneBackupTokenStore struct {
	mu     sync.Mutex
	tokens map[string]controlPlaneBackupToken
}

func newControlPlaneBackupTokenStore() *controlPlaneBackupTokenStore {
	return &controlPlaneBackupTokenStore{tokens: map[string]controlPlaneBackupToken{}}
}
func (s *controlPlaneBackupTokenStore) Issue(subject, passphrase string, secrets, saved bool, now time.Time) (string, time.Time, error) {
	return s.IssueWithChat(subject, passphrase, secrets, saved, false, now)
}
func (s *controlPlaneBackupTokenStore) IssueWithChat(subject, passphrase string, secrets, saved, chat bool, now time.Time) (string, time.Time, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", time.Time{}, err
	}
	token, expires := hex.EncodeToString(raw[:]), now.Add(time.Minute)
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.tokens {
		if !now.Before(v.expiresAt) {
			delete(s.tokens, k)
		}
	}
	s.tokens[token] = controlPlaneBackupToken{subject: subject, passphrase: passphrase, includeSecrets: secrets, includeSaved: saved, includeChat: chat, expiresAt: expires}
	time.AfterFunc(time.Until(expires), func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.tokens, token)
	})
	return token, expires, nil
}
func (s *controlPlaneBackupTokenStore) Consume(token, subject string, now time.Time) (controlPlaneBackupToken, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.tokens[token]
	if !ok || !now.Before(entry.expiresAt) {
		delete(s.tokens, token)
		return controlPlaneBackupToken{}, false
	}
	if entry.subject != subject {
		return controlPlaneBackupToken{}, false
	}
	delete(s.tokens, token)
	return entry, true
}

// handleCreateControlPlaneBackup creates a short lived, single-use download capability.
func (s *Server) handleCreateControlPlaneBackup(w http.ResponseWriter, r *http.Request) {
	if !s.controlPlaneBackupAdmin(w, r) {
		return
	}
	var req controlPlaneBackupRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := archive.CheckPassphrase(req.Passphrase); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.IncludeChat && s.chat == nil {
		writeError(w, http.StatusBadRequest, errors.New("chat service is unavailable"))
		return
	}
	if req.IncludeSecretValues && (s.authMode == AuthModeNone || os.Getenv("AGENTHIVE_BACKUP_UI_SECRET_VALUES") == "false") {
		writeError(w, http.StatusBadRequest, errors.New("including secret values is disabled"))
		return
	}
	id := identityFromContext(r.Context())
	token, expiresAt, err := s.controlPlaneBackupTokens.IssueWithChat(id.Subject, req.Passphrase, req.IncludeSecretValues, req.IncludeSavedConfigs, req.IncludeChat, time.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"downloadUrl": controlPlaneBackupPrefix + token + "/download", "expiresAt": expiresAt.UTC()})
}

func (s *Server) handleDownloadControlPlaneBackup(w http.ResponseWriter, r *http.Request) {
	if !s.controlPlaneBackupAdmin(w, r) {
		return
	}
	id := identityFromContext(r.Context())
	entry, ok := s.controlPlaneBackupTokens.Consume(r.PathValue("id"), id.Subject, time.Now())
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("download link is unknown, used or expired"))
		return
	}
	ctx := r.Context()
	kube := s.provisioner.KubernetesClient()
	dyn, err := s.provisioner.DynamicClient()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	config, err := s.provisioner.RESTConfig()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	meta, err := metadata.NewForConfig(config)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ns := s.agentSettings.Namespace()
	chartSecrets, err := backup.ChartSecretNames(ctx, kube, ns, "agenthive")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	usersSecret, err := backup.ChartLocalUsersSecret(ctx, kube, ns, "agenthive")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	collection, err := backup.Collect(ctx, kube, dyn, backup.KubernetesSecretMetadataLister{Client: meta}, backup.CollectOptions{Namespace: ns, IncludeSecretValues: entry.includeSecrets, ChartSecretNames: chartSecrets, LocalUsersSecret: usersSecret})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	authMode, err := backup.ChartAuthMode(ctx, kube, ns, "agenthive")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	manifest := archive.Manifest{Kind: archive.KindControlPlane, AgentHiveVersion: version.Version, Namespace: ns, Service: "agenthive", AuthMode: authMode, LocalUsersSecret: usersSecret, Includes: &archive.Includes{SecretValues: entry.includeSecrets, SavedConfigs: entry.includeSaved, Chat: entry.includeChat}, Counts: collection.Counts, Warnings: collection.Warnings}
	filename := "agenthive-backup-" + time.Now().UTC().Format("2006-01-02T1504Z") + ".tar.gz.age"
	out := &controlPlaneBackupResponseWriter{w: w, filename: filename}
	archiveWriter, err := archive.NewWriter(out, entry.passphrase, manifest)
	if err == nil {
		for _, obj := range collection.Objects {
			if err = archiveWriter.AddJSON("objects/"+obj.GetKind()+"/"+obj.GetName()+".json", obj.Object); err != nil {
				break
			}
		}
	}
	if err == nil && entry.includeChat {
		f, e := os.CreateTemp("", "agenthive-chat-export-*.jsonl")
		if e != nil {
			err = e
		} else {
			name := f.Name()
			defer os.Remove(name)
			err = s.chat.Export(ctx, f)
			if err == nil {
				_, err = f.Seek(0, io.SeekStart)
			}
			if err == nil {
				info, e := f.Stat()
				if e != nil {
					err = e
				} else {
					err = archiveWriter.AddFile(&tar.Header{Name: "chat/questions.jsonl", Mode: 0600, Size: info.Size(), Typeflag: tar.TypeReg, ModTime: time.Now().UTC()}, f)
				}
			}
			if e := f.Close(); err == nil {
				err = e
			}
		}
	}
	if err == nil && entry.includeSaved {
		root := os.Getenv("AGENTHIVE_SAVED_CONFIGS_DIR")
		if root == "" {
			err = errors.New("saved configs directory is not configured")
		} else {
			err = backup.AddSavedConfigs(archiveWriter, root)
		}
	}
	if err == nil {
		err = archiveWriter.Close()
	}
	if err == nil {
		return
	}
	controlPlaneBackupStreamError(w, out, err)
}

func controlPlaneBackupStreamError(w http.ResponseWriter, out *controlPlaneBackupResponseWriter, err error) {
	if !out.started {
		log.Printf("backup: failed: %v", err)
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	// Abort the connection, so that the client sees an incomplete download
	// rather than a complete file.
	log.Printf("backup: failed after the download started, aborting it: %v", err)
	panic(http.ErrAbortHandler)
}

// handleBackupOptions returns whether secret values can be included in a
// control-plane backup, and why not if they can't. The UI uses it to decide
// whether to enable the "Include secret values" checkbox.
func (s *Server) handleBackupOptions(w http.ResponseWriter, r *http.Request) {
	if !s.controlPlaneBackupAdmin(w, r) {
		return
	}
	reason := ""
	allowSecrets := true
	if s.authMode == AuthModeNone {
		allowSecrets = false
		reason = "authModeNone"
	} else if os.Getenv("AGENTHIVE_BACKUP_UI_SECRET_VALUES") == "false" {
		allowSecrets = false
		reason = "turnedOffByChart"
	}
	writeJSON(w, http.StatusOK, map[string]any{"secretValues": allowSecrets, "reason": reason, "chat": s.chat != nil})
}

func (s *Server) controlPlaneBackupAdmin(w http.ResponseWriter, r *http.Request) bool {
	id := identityFromContext(r.Context())
	if id.Via == "api-key" || roleFor(id, s.authMode) != "admin" {
		writeError(w, http.StatusForbidden, errors.New("admin sign-in required; API keys are not allowed"))
		return false
	}
	return true
}

type controlPlaneBackupResponseWriter struct {
	w        http.ResponseWriter
	filename string
	started  bool
}

func (w *controlPlaneBackupResponseWriter) Write(p []byte) (int, error) {
	if !w.started {
		w.started = true
		w.w.Header().Set("Content-Type", "application/octet-stream")
		w.w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", w.filename))
		w.w.Header().Set("Cache-Control", "no-store")
		w.w.WriteHeader(http.StatusOK)
		w.Flush()
	}
	return w.w.Write(p)
}
func (w *controlPlaneBackupResponseWriter) Flush() {
	if f, ok := w.w.(http.Flusher); ok {
		f.Flush()
	}
}
