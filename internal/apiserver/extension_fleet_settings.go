package apiserver

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/instances"
)

// Fleet settings of extensions come from their AgentCapability definition
// (schema) and are stored under capability.<id>.<key> in the settings
// ConfigMap, with nested values (image, resources) flattened to dotted keys
// (capability.code-server.image.tag). This is the generic path the design
// note describes; core capabilities keep their own handlers.

// extensionFleetValues returns an extension's effective fleet values: the
// stored ones, nested by key path, over the schema's defaults.
func (s *Server) extensionFleetValues(ctx context.Context, cap *v1alpha1.AgentCapability) (map[string]interface{}, error) {
	values := make(map[string]interface{})
	for _, setting := range cap.Spec.FleetSettings {
		if len(setting.Default.Raw) == 0 {
			continue
		}
		var v interface{}
		if err := json.Unmarshal(setting.Default.Raw, &v); err == nil {
			// Seeds write object defaults as JSON inside a YAML string
			// (default: '{"repository": ...}'); decode those to objects.
			if str, ok := v.(string); ok && strings.HasPrefix(strings.TrimSpace(str), "{") {
				var obj map[string]interface{}
				if json.Unmarshal([]byte(str), &obj) == nil {
					v = obj
				}
			}
			values[setting.Key] = v
		}
	}
	stored, err := s.agentSettings.GetExtensionFleetSettings(ctx, cap.Name)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(stored))
	for k := range stored {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		setNestedFleetValue(values, strings.Split(k, "."), stored[k])
	}
	return values, nil
}

func setNestedFleetValue(m map[string]interface{}, path []string, value string) {
	if len(path) == 1 {
		m[path[0]] = value
		return
	}
	next, ok := m[path[0]].(map[string]interface{})
	if !ok {
		next = make(map[string]interface{})
		m[path[0]] = next
	}
	setNestedFleetValue(next, path[1:], value)
}

// setExtensionFleetValues merges values into an extension's stored fleet
// settings. Only keys the definition declares are accepted.
func (s *Server) setExtensionFleetValues(ctx context.Context, cap *v1alpha1.AgentCapability, values map[string]interface{}) error {
	known := make(map[string]struct{}, len(cap.Spec.FleetSettings))
	for _, setting := range cap.Spec.FleetSettings {
		known[setting.Key] = struct{}{}
	}
	flat := make(map[string]string)
	removals := make([]string, 0)
	stored, err := s.agentSettings.GetExtensionFleetSettings(ctx, cap.Name)
	if err != nil {
		return err
	}
	for key, value := range values {
		if _, ok := known[key]; !ok {
			return fleetValidationError(cap.Name, key, "unknown fleet setting")
		}
		if image, ok := value.(map[string]interface{}); ok {
			if id, ok := image["pullCredential"].(string); ok {
				if id != stored[key+".pullCredential"] {
					if err := s.adminOwnedPullCredential(ctx, id); err != nil {
						return fleetValidationError(cap.Name, key+".pullCredential", err.Error())
					}
				}
			}
		}
		flattenFleetValue(flat, &removals, key, value)
	}
	if err := s.agentSettings.SetExtensionFleetSettings(ctx, cap.Name, flat, removals); err != nil {
		return err
	}
	return nil
}

func flattenFleetValue(out map[string]string, removals *[]string, prefix string, value interface{}) {
	switch v := value.(type) {
	case map[string]interface{}:
		for k, sub := range v {
			flattenFleetValue(out, removals, prefix+"."+k, sub)
		}
	case string:
		out[prefix] = v
	case nil:
		*removals = append(*removals, prefix)
	default:
		b, _ := json.Marshal(v)
		out[prefix] = string(b)
	}
}

// extensionFleetSettingsResponse is GET /api/capabilities/{id}/fleet-settings
// for an extension.
func (s *Server) extensionFleetSettingsResponse(ctx context.Context, cap *v1alpha1.AgentCapability) (instances.FleetSettingsResponse, error) {
	values, err := s.extensionFleetValues(ctx, cap)
	if err != nil {
		return instances.FleetSettingsResponse{}, err
	}
	overrides, err := s.agentSettings.GetExtensionFleetSettings(ctx, cap.Name)
	if err != nil {
		return instances.FleetSettingsResponse{}, err
	}
	keys := make([]string, 0, len(overrides))
	for key := range overrides {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return instances.FleetSettingsResponse{Schema: instances.ExtensionFleetSchema(cap), Values: values, Overridden: keys}, nil
}
