package apiserver

import (
	"context"
	"errors"
	"net/http"

	"github.com/vadimzharov/agenthive/internal/instances"
)

type moveToolboxImageRequest struct {
	IDs     []string `json:"ids"`
	Image   string   `json:"image"`
	Restart bool     `json:"restart"`
}

type moveToolboxImageResult struct {
	UpdateAllResult
	Restarted bool `json:"restarted"`
}

type moveToolboxImageResponse struct {
	Results []moveToolboxImageResult `json:"results"`
	Updated int                      `json:"updated"`
	Skipped int                      `json:"skipped"`
	Errors  int                      `json:"errors"`
}

func (s *Server) handleMoveToolboxImage(w http.ResponseWriter, r *http.Request) {
	var req moveToolboxImageRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if len(req.IDs) == 0 {
		writeError(w, http.StatusBadRequest, errors.New("ids must not be empty"))
		return
	}
	images, err := s.agentSettings.GetHarnessToolImages(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	var target *instances.HarnessToolImage
	for i := range images {
		if images[i].Name == req.Image {
			target = &images[i]
			break
		}
	}
	if target == nil {
		writeError(w, http.StatusBadRequest, errors.New("unknown toolbox image"))
		return
	}
	defaultRepository, defaultTag, err := s.agentSettings.GetToolsImage(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := detachedContext(r, mutatingHandlerTimeout)
	defer cancel()
	response := runMoveToolboxImage(ctx, req.IDs, *target, req.Restart, defaultRepository, defaultTag,
		s.provisioner.GetStoredSpecByID,
		func(ctx context.Context, spec *instances.StoredSpec, target instances.HarnessToolImage) (*instances.Instance, error) {
			return s.provisioner.Update(ctx, spec.ID, instances.UpdateRequest{ToolsImageRepository: target.Repository, ToolsImageTag: target.Tag}, true)
		}, s.provisioner.Restart)
	if s.auditLogger != nil {
		identity := identityFromContext(ctx)
		for _, result := range response.Results {
			record := AuditRecord{RequestID: requestIDFromContext(ctx), Client: r.RemoteAddr, Action: "move-toolbox-image", Status: http.StatusOK}
			record.Actor.Subject, record.Actor.Role, record.Actor.Via = identity.Subject, identity.Role, identity.Via
			record.Target.Kind, record.Target.Name, record.Target.ID = "instance", result.Name, result.ID
			if result.Error != "" {
				record.Status = http.StatusInternalServerError
				record.Reason = result.Error
			}
			if result.Skipped {
				record.Reason = result.Reason
			}
			s.auditLogger.Log(record)
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func runMoveToolboxImage(ctx context.Context, ids []string, target instances.HarnessToolImage, restart bool,
	defaultRepository, defaultTag string,
	read func(context.Context, string) (*instances.StoredSpec, error),
	update func(context.Context, *instances.StoredSpec, instances.HarnessToolImage) (*instances.Instance, error),
	restartAgent func(context.Context, string) (*instances.Instance, error),
) moveToolboxImageResponse {
	response := moveToolboxImageResponse{Results: make([]moveToolboxImageResult, 0, len(ids))}
	for _, id := range ids {
		spec, err := read(ctx, id)
		if err != nil {
			response.Errors++
			response.Results = append(response.Results, moveToolboxImageResult{UpdateAllResult: UpdateAllResult{ID: id, Error: err.Error()}})
			continue
		}
		result := moveToolboxImageResult{UpdateAllResult: UpdateAllResult{ID: id, Name: spec.Name}}
		reason := ""
		switch {
		case spec.Mode == "task":
			reason = "task mode"
		case spec.Provisioning:
			reason = "provisioning"
		case spec.Deleting:
			reason = "deleting"
		case spec.Restored == "not-deployed":
			reason = "restored but not deployed"
		case spec.ToolboxDisabled:
			reason = "toolbox off"
		case effectiveToolboxImage(spec, defaultRepository, defaultTag) == target.Repository+":"+target.Tag:
			reason = "already on image"
		}
		if reason != "" {
			response.Skipped++
			result.Skipped, result.Reason = true, reason
			response.Results = append(response.Results, result)
			continue
		}
		updated, err := update(ctx, spec, target)
		if err != nil {
			response.Errors++
			result.Error = err.Error()
			response.Results = append(response.Results, result)
			continue
		}
		result.Updated = true
		result.Name = updated.Spec.Name
		if restart && !spec.Stopped {
			if _, err := restartAgent(ctx, id); err != nil {
				response.Errors++
				result.Error = err.Error()
			} else {
				result.Restarted = true
			}
		}
		response.Updated++
		response.Results = append(response.Results, result)
	}
	return response
}

func effectiveToolboxImage(spec *instances.StoredSpec, defaultRepository, defaultTag string) string {
	repository, tag := spec.ToolsImageRepository, spec.ToolsImageTag
	if repository == "" {
		repository = defaultRepository
	}
	if tag == "" {
		tag = defaultTag
	}
	return repository + ":" + tag
}
