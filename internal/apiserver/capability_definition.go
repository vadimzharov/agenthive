package apiserver

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// capabilityDefinitionResponse is the response for GET /api/capabilities/{id}/definition
// and POST /api/capabilities/{id}/reset.
type capabilityDefinitionResponse struct {
	ID      string                             `json:"id"`
	Spec    *v1alpha1.AgentCapabilitySpec      `json:"spec"`
	BuiltIn *v1alpha1.AgentCapabilitySpec      `json:"builtIn"`
	Status  capabilityDefinitionStatusResponse `json:"status"`
}

type capabilityDefinitionStatusResponse struct {
	Valid                 bool   `json:"valid"`
	Reason                string `json:"reason,omitempty"`
	Message               string `json:"message,omitempty"`
	Modified              bool   `json:"modified"`
	NewerBuiltInAvailable bool   `json:"newerBuiltInAvailable"`
	InUse                 bool   `json:"inUse"`
}

// handleGetCapabilityDefinition returns the full definition and status for
// a seeded extension capability. Admin-only.
func (s *Server) handleGetCapabilityDefinition(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, errors.New("capability id is required"))
		return
	}

	// Core capabilities and unknown ids: 404.
	if !capabilityseeds.IsSeed(id) {
		writeError(w, http.StatusNotFound, fmt.Errorf("capability %q not found", id))
		return
	}

	cap := s.lookupCapability(r.Context(), id)
	if cap == nil {
		writeError(w, http.StatusNotFound, fmt.Errorf("capability %q not found", id))
		return
	}

	resp := buildCapabilityDefinition(cap)
	writeJSON(w, http.StatusOK, resp)
}

// handleResetCapability replaces the capability spec with the embedded seed.
// Admin-only.
func (s *Server) handleResetCapability(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, errors.New("capability id is required"))
		return
	}

	if !capabilityseeds.IsSeed(id) {
		writeError(w, http.StatusNotFound, fmt.Errorf("capability %q is not a seeded built-in", id))
		return
	}

	ns := s.agentSettings.Namespace()
	result, err := capabilityseeds.Reset(r.Context(), s.capabilityClient, ns, id)
	if err != nil {
		if client.IgnoreNotFound(err) != nil {
			writeError(w, http.StatusInternalServerError, err)
		} else {
			writeError(w, http.StatusNotFound, fmt.Errorf("capability %q not found", id))
		}
		return
	}

	// Validate the reset spec.
	var all v1alpha1.AgentCapabilityList
	if err := s.capabilityClient.List(r.Context(), &all, client.InNamespace(ns)); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	condition := capabilityseeds.ValidateCapability(result, all.Items)
	if condition.Status == "False" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("%s: %s", condition.Reason, condition.Message))
		return
	}

	resp := buildCapabilityDefinition(result)
	writeJSON(w, http.StatusOK, resp)
}

func buildCapabilityDefinition(cap *v1alpha1.AgentCapability) capabilityDefinitionResponse {
	modified, newerBuiltInAvailable, inUse := capabilityseeds.DefinitionStatus(cap)

	resp := capabilityDefinitionResponse{
		ID:   cap.Name,
		Spec: &cap.Spec,
		Status: capabilityDefinitionStatusResponse{
			Modified:              modified,
			NewerBuiltInAvailable: newerBuiltInAvailable,
			InUse:                 inUse,
		},
	}

	if capabilityseeds.IsSeed(cap.Name) {
		resp.BuiltIn = capabilityseeds.BuiltInSpec(cap.Name)
	}

	cond := apiMeta.FindStatusCondition(cap.Status.Conditions, "Valid")
	if cond != nil {
		resp.Status.Valid = cond.Status == "True"
		resp.Status.Reason = cond.Reason
		resp.Status.Message = cond.Message
	} else {
		resp.Status.Valid = false
		resp.Status.Reason = "Unknown"
		resp.Status.Message = "no Valid condition"
	}

	return resp
}
