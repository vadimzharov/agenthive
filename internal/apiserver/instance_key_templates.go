package apiserver

import (
	"net/http"

	"github.com/vadimzharov/agenthive/internal/instances"
)

func (s *Server) instanceTemplateAllowed(r *http.Request, templateID string) (bool, bool) {
	id := identityFromContext(r.Context())
	if id.Via != "api-key" || id.APIKeyScope != "instance" || s.instanceKeyResolver == nil {
		return false, false
	}
	resolved, err := s.instanceKeyResolver.ResolveInstanceKey(r.Context(), id.Instance)
	if err != nil || !resolved.Exists || !resolved.Enabled || resolved.ChildrenSource != "templates" {
		return false, false
	}
	return containsString(resolved.ChildTemplates, templateID), true
}

func (s *Server) checkInstanceKeyTemplateCreate(w http.ResponseWriter, r *http.Request, req instances.CreateRequest) bool {
	allowed, restricted := s.instanceTemplateAllowed(r, req.TemplateID)
	if !restricted {
		return true
	}
	if !allowed {
		writeError(w, http.StatusForbidden, errorsNewTemplateRestriction())
		return false
	}
	return true
}

func errorsNewTemplateRestriction() error {
	return &httpError{status: http.StatusForbidden, msg: "this orchestrator can create children only from its listed templates"}
}
