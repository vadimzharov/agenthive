package apiserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"

	"github.com/vadimzharov/agenthive/internal/backup/archive"
	"github.com/vadimzharov/agenthive/internal/instances"
)

// Agent restores (#1077): a preview from the start of a backup file, then a
// new agent from the whole file. Both are multipart: an "options" part
// with JSON first, so everything is checked before the file is read, then
// a "file" part. The passphrase is only ever in the options part.

const maxRestoreOptions = 64 << 10

// uploadHeader must be sent with a multipart upload (see makeMiddleware).
const uploadHeader = "X-AgentHive-Upload"

// agentRestoreRequest is the options part.
type agentRestoreRequest struct {
	Passphrase   string `json:"passphrase"`
	PlanChecksum string `json:"planChecksum,omitempty"`
	instances.AgentRestoreOptions
}

// readRestoreParts reads the options part and returns the file part.
func readRestoreParts(r *http.Request) (*agentRestoreRequest, *multipart.Part, error) {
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
	var req agentRestoreRequest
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

// openAgentBackup decrypts the file's start and reads the agent's settings.
func openAgentBackup(file io.Reader, passphrase string) (*archive.Reader, *instances.AgentBackup, error) {
	reader, err := archive.NewReader(file, passphrase)
	if err != nil {
		return nil, nil, err
	}
	b, err := instances.ReadAgentBackup(reader)
	if err != nil {
		return nil, nil, err
	}
	return reader, b, nil
}

// handlePreviewAgentRestore answers what a restore of the file would do,
// from at most the first MiB of it. It changes nothing.
func (s *Server) handlePreviewAgentRestore(w http.ResponseWriter, r *http.Request) {
	req, file, err := readRestoreParts(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	_, b, err := openAgentBackup(io.LimitReader(file, instances.RestorePreviewLimit), req.Passphrase)
	if err != nil {
		writeAgentRestoreError(w, err)
		return
	}
	plan, err := s.provisioner.PlanAgentRestore(r.Context(), b, req.AgentRestoreOptions)
	if err != nil {
		writeAgentRestoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

// handleRestoreNewAgent creates a new agent from a backup file. It answers
// when the agent is installed, or fails and leaves nothing behind.
func (s *Server) handleRestoreNewAgent(w http.ResponseWriter, r *http.Request) {
	req, file, err := readRestoreParts(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	reader, b, err := openAgentBackup(file, req.Passphrase)
	if err != nil {
		writeAgentRestoreError(w, err)
		return
	}
	ctx := r.Context()
	plan, err := s.provisioner.PlanAgentRestore(ctx, b, req.AgentRestoreOptions)
	if err != nil {
		writeAgentRestoreError(w, err)
		return
	}
	create, err := restoreCreateRequestFromStored(b.Spec)
	if err != nil {
		writeAgentRestoreError(w, fmt.Errorf("%w: %v", instances.ErrRestoreRefused, err))
		return
	}
	if !s.validateAndNormalizeChildren(w, r, create.Capabilities, identityFromContext(ctx).Subject) {
		return
	}
	if !s.validateBuildEgressOverride(w, r, create.Capabilities) {
		return
	}
	var transfer instances.RestoreTransfer
	if s.restoreTransfers != nil {
		var roles []string
		for _, v := range plan.Volumes {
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
	inst, err := s.provisioner.RestoreNewAgent(ctx, b, plan, req.PlanChecksum, create, reader, transfer)
	if err != nil {
		writeAgentRestoreError(w, err)
		return
	}
	s.writeInstance(w, r, http.StatusCreated, inst)
}

// restoreCreateRequestFromStored keeps labels in a backup restore. The
// template conversion intentionally drops them because templates don't
// support labels in phase 1.
func restoreCreateRequestFromStored(spec instances.StoredSpec) (instances.CreateRequest, error) {
	req, err := createRequestFromStored(spec, nil)
	if err != nil {
		return req, err
	}
	req.Labels = spec.Labels
	return req, nil
}

func writeAgentRestoreError(w http.ResponseWriter, err error) {
	var pending *instances.CreatePendingError
	switch {
	case errors.Is(err, instances.ErrRestorePlanChanged):
		writeError(w, http.StatusConflict, err)
	case errors.Is(err, instances.ErrAlreadyExists), errors.Is(err, instances.ErrNamespaceTaken),
		errors.Is(err, instances.ErrSandboxNamespaceExists), errors.Is(err, instances.ErrChildLimit),
		errors.Is(err, instances.ErrOwnerQuotaLimit), errors.Is(err, instances.ErrDeleting):
		writeError(w, http.StatusConflict, err)
	case errors.Is(err, archive.ErrWrongPassphrase), errors.Is(err, archive.ErrPassphraseTooShort),
		errors.Is(err, archive.ErrWorkFactorTooHigh), errors.Is(err, archive.ErrNotAnArchive),
		errors.Is(err, archive.ErrNewerFormat), errors.Is(err, archive.ErrNewerData),
		errors.Is(err, archive.ErrDamaged), errors.Is(err, instances.ErrRestoreRefused),
		errors.Is(err, instances.ErrRestoreEntry):
		writeError(w, http.StatusBadRequest, err)
	case errors.As(err, &pending):
		writeJSON(w, createPendingStatus(pending), map[string]any{"error": "the agent was restored and the controller is retrying; stuck: " + pending.Cause.Error(), "instanceExists": true, "retrying": true, "instance": pending.Instance})
	default:
		writeError(w, http.StatusInternalServerError, err)
	}
}
