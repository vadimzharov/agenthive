package apiserver

import (
	"fmt"
	"net/http"

	"github.com/vadimzharov/agenthive/internal/instances"
)

type AgentQuotaUsage struct {
	Limit *int `json:"limit"`
	Used  int  `json:"used"`
}

func (s *Server) ownerRoleResolver() subjectRoleResolver {
	if s.localAuth != nil && s.oidcAuth != nil {
		return combinedRoleResolver{local: s.localAuth, oidc: s.oidcAuth}
	}
	if s.localAuth != nil {
		return s.localAuth
	}
	if s.oidcAuth != nil {
		return s.oidcAuth
	}
	return nil
}

func (s *Server) handleGetAgentQuotaSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.agentSettings.GetAgentQuotaSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

func (s *Server) handleSetAgentQuotaSettings(w http.ResponseWriter, r *http.Request) {
	var settings instances.AgentQuotaSettings
	if err := decodeJSON(r, &settings); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	normalized := make(map[string]*int, len(settings.Overrides))
	for subject, limit := range settings.Overrides {
		owner := instances.EffectiveOwner(subject)
		if _, exists := normalized[owner]; exists {
			writeError(w, http.StatusBadRequest, fmt.Errorf("duplicate override owner %q after normalization", owner))
			return
		}
		normalized[owner] = limit
	}
	settings.Overrides = normalized
	if err := instances.ValidateAgentQuotaSettings(settings); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.agentSettings.SetAgentQuotaSettings(r.Context(), settings); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if target := resourceTargetFromContext(r.Context()); target != nil {
		target.kind, target.name = "settings", "agent-quota"
	}
	writeJSON(w, http.StatusOK, settings)
}

func (s *Server) handleGetQuota(w http.ResponseWriter, r *http.Request) {
	id := identityFromContext(r.Context())
	limit := (*int)(nil)
	var err error
	if roleFromContext(r.Context()) != "admin" {
		limit, err = s.agentSettings.EffectiveAgentQuota(r.Context(), id.Subject)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
	}
	used, err := s.provisioner.OwnerAgentUsage(r.Context(), id.Subject)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, AgentQuotaUsage{Limit: limit, Used: used})
}
