package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/vadimzharov/agenthive/internal/instances"
)

type helperSettingResponse struct {
	AgentID string `json:"agentId"`
	Enabled bool   `json:"enabled"`
	Valid   bool   `json:"valid"`
	Reason  string `json:"reason,omitempty"`
}

func (s *Server) helperSetting(ctx context.Context, id string) (helperSettingResponse, error) {
	result := helperSettingResponse{AgentID: id, Enabled: id != "", Valid: id == ""}
	if id == "" {
		return result, nil
	}
	spec, err := s.provisioner.GetStoredSpecByID(ctx, id)
	if err != nil {
		result.Reason = "agent_not_found"
		return result, nil
	}
	result.Reason = instances.HelperAgentReason(*spec)
	result.Valid = result.Reason == ""
	return result, nil
}

func (s *Server) handleGetHelperSettings(w http.ResponseWriter, r *http.Request) {
	id, err := s.agentSettings.GetHelperAgentID(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := s.helperSetting(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleSetHelperSettings(w http.ResponseWriter, r *http.Request) {
	var request struct {
		AgentID string `json:"agentId"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	request.AgentID = strings.TrimSpace(request.AgentID)
	if request.AgentID != "" {
		result, err := s.helperSetting(r.Context(), request.AgentID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		if !result.Valid {
			writeJSON(w, http.StatusBadRequest, result)
			return
		}
	}
	if err := s.agentSettings.SetHelperAgentID(r.Context(), request.AgentID); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, _ := s.helperSetting(r.Context(), request.AgentID)
	writeJSON(w, http.StatusOK, result)
}
