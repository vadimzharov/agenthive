package apiserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"

	"github.com/vadimzharov/agenthive/internal/backup"
	"github.com/vadimzharov/agenthive/internal/backup/archive"
	"github.com/vadimzharov/agenthive/internal/instances"
)

// Rollback (#1077 PR B): a preview that binds to the agent's current
// generation, then a rollback that switches volumes and optionally
// restores settings. Both are multipart: an "options" part with JSON
// first, then a "file" part. The passphrase is only ever in the options
// part.

// rollbackRequest is the options part for rollback routes.
type rollbackRequest struct {
	Passphrase   string `json:"passphrase"`
	PlanChecksum string `json:"planChecksum,omitempty"`
	instances.AgentRollbackOptions
}

// readRollbackParts reads the options part and returns the file part.
func readRollbackParts(r *http.Request) (*rollbackRequest, *multipart.Part, error) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		return nil, nil, errors.New("send multipart/form-data: an \"options\" part, then a \"file\" part")
	}
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, nil, err
	}
	part, err := mr.NextPart()
	if err != nil || part.FormName() != "options" {
		return nil, nil, errors.New("the first part must be \"options\"")
	}
	raw, err := io.ReadAll(io.LimitReader(part, maxRestoreOptions+1))
	if err != nil {
		return nil, nil, err
	}
	if len(raw) > maxRestoreOptions {
		return nil, nil, errors.New("the options part is too large")
	}
	var req rollbackRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, nil, fmt.Errorf("the options part isn't valid JSON: %w", err)
	}
	if err := archive.CheckPassphrase(req.Passphrase); err != nil {
		return nil, nil, err
	}
	file, err := mr.NextPart()
	if err != nil || file.FormName() != "file" {
		return nil, nil, errors.New("the second part must be \"file\"")
	}
	return &req, file, nil
}

// handlePreviewRollback answers what rolling back the agent from a backup
// file would do. It changes nothing and binds to the agent's generation
// (or deployFromFile for Not deployed agents).
func (s *Server) handlePreviewRollback(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	if spec.Restored == "pending" {
		writeError(w, http.StatusConflict, errors.New("the agent is on hold: it can't be rolled back"))
		return
	}
	req, file, err := readRollbackParts(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	_, b, err := openAgentBackup(io.LimitReader(file, instances.RestorePreviewLimit), req.Passphrase)
	if err != nil {
		writeRollbackError(w, err)
		return
	}
	plan, err := s.provisioner.PlanAgentRollback(r.Context(), spec.ID, b, req.AgentRollbackOptions)
	if err != nil {
		writeRollbackError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

// handleRollback rolls back an existing agent from a backup file, or
// deploys a Not deployed agent with volumes filled from the file.
func (s *Server) handleRollback(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	if spec.Restored == "pending" {
		writeError(w, http.StatusConflict, errors.New("the agent is on hold: it can't be rolled back"))
		return
	}
	req, file, err := readRollbackParts(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	reader, b, err := openAgentBackup(file, req.Passphrase)
	if err != nil {
		writeRollbackError(w, err)
		return
	}
	plan, err := s.provisioner.PlanAgentRollback(r.Context(), spec.ID, b, req.AgentRollbackOptions)
	if err != nil {
		writeRollbackError(w, err)
		return
	}
	var transfer instances.RestoreTransfer
	if s.restoreTransfers != nil {
		var roles []string
		for _, v := range plan.RestorePlan.Volumes {
			if v.Restored {
				roles = append(roles, v.Role)
			}
		}
		t, err := s.restoreTransfers.issue(roles)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		transfer = t
	}
	var inst *instances.Instance
	if spec.Restored == backup.HoldNotDeployed {
		inst, err = s.provisioner.RestoreNotDeployed(r.Context(), spec.ID, b, plan, req.PlanChecksum, req.AgentRollbackOptions, reader, transfer)
	} else {
		inst, err = s.provisioner.RollbackAgent(r.Context(), spec.ID, b, plan, req.PlanChecksum, req.AgentRollbackOptions, reader, transfer)
	}
	if err != nil {
		writeRollbackError(w, err)
		return
	}
	s.writeInstance(w, r, http.StatusOK, inst)
}

func writeRollbackError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, instances.ErrRestorePlanChanged):
		writeError(w, http.StatusConflict, err)
	case errors.Is(err, instances.ErrBackupConflict):
		writeError(w, http.StatusConflict, err)
	case errors.Is(err, instances.ErrRollbackQuota):
		writeError(w, http.StatusConflict, err)
	case errors.Is(err, archive.ErrWrongPassphrase), errors.Is(err, archive.ErrPassphraseTooShort),
		errors.Is(err, archive.ErrWorkFactorTooHigh), errors.Is(err, archive.ErrNotAnArchive),
		errors.Is(err, archive.ErrNewerFormat), errors.Is(err, archive.ErrNewerData),
		errors.Is(err, archive.ErrDamaged), errors.Is(err, instances.ErrRestoreRefused),
		errors.Is(err, instances.ErrRestoreEntry):
		writeError(w, http.StatusBadRequest, err)
	default:
		writeError(w, http.StatusInternalServerError, err)
	}
}
