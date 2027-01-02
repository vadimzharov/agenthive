package apiserver

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/vadimzharov/agenthive/internal/instances"
)

func (s *Server) validateBuildEgressOverride(w http.ResponseWriter, r *http.Request, caps map[string]json.RawMessage) bool {
	raw, enabled := caps["buildkit"]
	if !enabled || len(raw) == 0 {
		return true
	}
	var settings map[string]json.RawMessage
	if json.Unmarshal(raw, &settings) != nil {
		return true
	} // provisioner returns the structured validation error
	if _, specified := settings["buildEgressPresets"]; !specified {
		return true
	}
	identity := identityFromContext(r.Context())
	if roleFor(identity, s.authMode) == "admin" {
		return true
	}
	_, allowed, err := s.agentSettings.BuildEgressFleetSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return false
	}
	if !allowed {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "owners may not change build egress presets"})
		return false
	}
	return true
}

// applyChildEgressPolicy limits instance-key creates to the parent's configured
// child list. The API key identity carries the parent instance ID; resolution
// is backed by provisionerInstanceKeyResolver (instance_key_resolver.go).
func (s *Server) applyChildEgressPolicy(w http.ResponseWriter, r *http.Request, req *instances.CreateRequest) bool {
	parent, err := s.provisioner.GetStoredSpecByID(r.Context(), req.ParentID)
	if err != nil {
		writeError(w, http.StatusForbidden, err)
		return false
	}
	raw, enabled := parent.Capabilities["agenthive-access"]
	if !enabled {
		writeError(w, http.StatusForbidden, fmt.Errorf("parent agent does not have agenthive-access enabled"))
		return false
	}
	setting, _, err := s.provisioner.NetworkPolicySettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return false
	}
	proxyChild := instances.EffectiveEgressProxy(setting.EgressProxyMode, parent.EgressProxy) || parent.EgressProxyApplied
	if req.EgressProxy != nil && (parent.EgressProxy == nil || *req.EgressProxy != *parent.EgressProxy) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "an instance key cannot change egressProxy for a child"})
		return false
	}
	if parent.EgressProxy == nil {
		req.EgressProxy = nil
	} else {
		// A value that the child didn't ask for is no error under a fleet mode
		// that overrides it.
		req.SkipEgressProxyPreferenceValidation = req.EgressProxy == nil
		value := *parent.EgressProxy
		req.EgressProxy = &value
	}
	req.EgressProxyInherited = proxyChild
	var config struct {
		ChildEgressPresets []string `json:"childEgressPresets"`
	}
	_ = json.Unmarshal(raw, &config)
	allowed := config.ChildEgressPresets
	if allowed == nil {
		allowed = parent.EgressPresets
	}
	automatic := req.EgressPresets == nil
	selected, rejected := childEgressSelection(req.EgressPresets, allowed)
	if len(rejected) != 0 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "child egress presets are outside the parent's allowed list", "presets": rejected})
		return false
	}
	if automatic && proxyChild && instances.EgressProxyModeOrOff(setting.EgressProxyMode) == "required" {
		filtered, err := s.provisioner.FilterDirectInternetEgressPresets(r.Context(), *selected)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return false
		}
		selected = &filtered
	}
	req.EgressPresets = selected
	return true
}

func rejectInstanceKeyProxyUpdate(w http.ResponseWriter, r *http.Request, req instances.UpdateRequest) bool {
	identity := identityFromContext(r.Context())
	if identity.Via == "api-key" && identity.APIKeyScope == "instance" && req.EgressProxy != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "an instance key cannot change egressProxy"})
		return false
	}
	return true
}

func childEgressSelection(requested *[]string, allowed []string) (*[]string, []string) {
	if requested == nil {
		selected := append([]string(nil), allowed...)
		if selected == nil {
			selected = []string{}
		}
		return &selected, nil
	}
	allowedSet := make(map[string]bool, len(allowed))
	for _, name := range allowed {
		allowedSet[name] = true
	}
	var rejected []string
	for _, name := range *requested {
		if !allowedSet[name] {
			rejected = append(rejected, name)
		}
	}
	if len(rejected) != 0 {
		return nil, rejected
	}
	return requested, nil
}
