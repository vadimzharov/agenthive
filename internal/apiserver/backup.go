package apiserver

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/internal/backup/archive"
	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/version"
)

// backupDownloadPrefix is the path of a backup download, before its token.
const backupDownloadPrefix = "/api/instance-backups/"

// createBackupRequest is the body of POST /api/instances/{id}/backups.
type createBackupRequest struct {
	Passphrase string `json:"passphrase"`
	// Volumes lists the roles to copy; absent means every volume the
	// agent has.
	Volumes []string `json:"volumes,omitempty"`
}

// CreateBackupResponse is the one-time download link for an agent backup.
type CreateBackupResponse struct {
	DownloadURL string                            `json:"downloadUrl"`
	ExpiresAt   time.Time                         `json:"expiresAt"`
	Volumes     map[string]instances.BackupVolume `json:"volumes"`
	LeftOut     []string                          `json:"leftOut"`
}

// handleCreateBackup checks that the agent can be backed up and returns a
// download link that works once, for the same caller, within a minute.
// Nothing is stopped yet: the download does that.
func (s *Server) handleCreateBackup(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	var req createBackupRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := archive.CheckPassphrase(req.Passphrase); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	plan, err := s.provisioner.PlanBackup(r.Context(), spec.ID, req.Volumes)
	if err != nil {
		writeBackupError(w, err)
		return
	}
	id := identityFromContext(r.Context())
	token, expiresAt, err := s.backupTokens.Issue(id.Subject, req.Passphrase, plan, time.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	resp := CreateBackupResponse{
		DownloadURL: backupDownloadPrefix + token,
		ExpiresAt:   expiresAt.UTC(),
		Volumes:     map[string]instances.BackupVolume{},
		LeftOut:     append([]string{}, plan.LeftOut...),
	}
	for _, volume := range plan.Volumes {
		resp.Volumes[volume.Role] = volume
	}
	writeJSON(w, http.StatusCreated, resp)
}

// handleDownloadBackup stops the agent, streams its encrypted backup and
// starts it again. A failure after the first byte aborts the connection,
// so a cut-off file is never saved as a complete one.
func (s *Server) handleDownloadBackup(w http.ResponseWriter, r *http.Request) {
	id := identityFromContext(r.Context())
	entry, ok := s.backupTokens.Consume(r.PathValue("token"), id.Subject, time.Now())
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("the download link is unknown, already used or expired: make a new one"))
		return
	}
	if target := resourceTargetFromContext(r.Context()); target != nil {
		target.kind, target.id, target.name = "instance", entry.plan.InstanceID, entry.plan.Name
	}
	out := &backupResponseWriter{w: w, filename: backupFilename(entry.plan.Name, time.Now())}
	// The helper pod uploads over the in-cluster HTTPS port when it can;
	// StreamBackup falls back to the Kubernetes API otherwise.
	var transfer instances.BackupTransfer
	if s.backupTransfers != nil {
		t, err := s.backupTransfers.issue()
		if err != nil {
			writeBackupError(w, err)
			return
		}
		transfer = t
	}
	err := s.provisioner.StreamBackup(r.Context(), entry.plan, entry.passphrase, version.Version, out, transfer)
	if err == nil {
		return
	}
	if !out.started {
		writeBackupError(w, err)
		return
	}
	// The status line is gone: only a broken connection tells the client.
	panic(http.ErrAbortHandler)
}

// backupResponseWriter sends the download headers with the first byte, so
// a failure before it can still answer with a JSON error.
type backupResponseWriter struct {
	w        http.ResponseWriter
	filename string
	started  bool
}

func (b *backupResponseWriter) Write(p []byte) (int, error) {
	if !b.started {
		b.started = true
		header := b.w.Header()
		header.Set("Content-Type", "application/octet-stream")
		header.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", b.filename))
		header.Set("Cache-Control", "no-store")
		b.w.WriteHeader(http.StatusOK)
	}
	return b.w.Write(p)
}

// backupFilename names the file after the agent and the time.
func backupFilename(name string, now time.Time) string {
	safe := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		}
		return '-'
	}, name)
	return safe + "-" + now.UTC().Format("2006-01-02T1504Z") + ".agent.tar.gz.age"
}

func writeBackupError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, instances.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, instances.ErrBackupTaskMode), errors.Is(err, instances.ErrBackupVolume):
		writeError(w, http.StatusBadRequest, err)
	case errors.Is(err, instances.ErrBackupConflict):
		writeError(w, http.StatusConflict, err)
	case errors.Is(err, instances.ErrBackupLimit):
		writeError(w, http.StatusTooManyRequests, err)
	default:
		writeError(w, http.StatusInternalServerError, err)
	}
}
