package apiserver

import (
	"context"
	"encoding/json"
	"fmt"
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
	for key, value := range values {
		if _, ok := known[key]; !ok {
			return fleetValidationError(cap.Name, key, "unknown fleet setting")
		}
		flattenFleetValue(flat, key, value)
	}
	if err := s.agentSettings.SetExtensionFleetSettings(ctx, cap.Name, flat); err != nil {
		return err
	}
	if cap.Name == "code-server" {
		return s.dualWriteCodeServerFleet(ctx, flat)
	}
	return nil
}

func flattenFleetValue(out map[string]string, prefix string, value interface{}) {
	switch v := value.(type) {
	case map[string]interface{}:
		for k, sub := range v {
			flattenFleetValue(out, prefix+"."+k, sub)
		}
	case string:
		out[prefix] = v
	case nil:
		out[prefix] = ""
	default:
		b, _ := json.Marshal(v)
		out[prefix] = string(b)
	}
}

// dualWriteCodeServerFleet keeps the pre-#325 harness.codeServer.* settings in
// step with capability.code-server.* during the deprecation window, so a
// rollback still sees the admin's values (#325 correction 4; #328 removes it).
func (s *Server) dualWriteCodeServerFleet(ctx context.Context, flat map[string]string) error {
	images, err := s.agentSettings.GetHarnessCapabilityImages(ctx)
	if err != nil {
		return err
	}
	if v, ok := flat["image.repository"]; ok {
		images.CodeServerRepository = v
	}
	if v, ok := flat["image.tag"]; ok {
		images.CodeServerTag = v
	}
	if err := s.agentSettings.SetHarnessCapabilityImages(ctx, images); err != nil {
		return fmt.Errorf("dual-writing code-server image: %w", err)
	}
	resources, err := s.agentSettings.GetHarnessCapabilityResources(ctx)
	if err != nil {
		return err
	}
	if v, ok := flat["resources.requests.cpu"]; ok {
		resources.CodeServerRequestsCPU = v
	}
	if v, ok := flat["resources.requests.memory"]; ok {
		resources.CodeServerRequestsMemory = v
	}
	if v, ok := flat["resources.limits.memory"]; ok {
		resources.CodeServerLimitsMemory = v
	}
	if err := s.agentSettings.SetHarnessCapabilityResources(ctx, resources); err != nil {
		return fmt.Errorf("dual-writing code-server resources: %w", err)
	}
	if v, ok := flat["label"]; ok {
		labels, err := s.agentSettings.GetHarnessCapabilityLabels(ctx)
		if err != nil {
			return err
		}
		labels.CodeServerLabel = v
		if err := s.agentSettings.SetHarnessCapabilityLabels(ctx, labels); err != nil {
			return fmt.Errorf("dual-writing code-server label: %w", err)
		}
	}
	return nil
}

// extensionFleetSettingsResponse is GET /api/capabilities/{id}/fleet-settings
// for an extension.
func (s *Server) extensionFleetSettingsResponse(ctx context.Context, cap *v1alpha1.AgentCapability) (instances.FleetSettingsResponse, error) {
	values, err := s.extensionFleetValues(ctx, cap)
	if err != nil {
		return instances.FleetSettingsResponse{}, err
	}
	return instances.FleetSettingsResponse{Schema: instances.ExtensionFleetSchema(cap), Values: values}, nil
}
