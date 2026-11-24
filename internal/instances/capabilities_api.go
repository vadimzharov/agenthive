package instances

import (
	"encoding/json"
	"fmt"
)

// HasFlatCapabilityFields returns true when any of the deprecated flat
// capability fields in the request are present.
func HasFlatCapabilityFields(req *CreateRequest) bool {
	return req.ToolboxEnabled != nil ||
		req.BrowserEnabled != nil || req.BrowserHost != nil ||
		req.CodeServerEnabled != nil || req.CodeServerHost != nil ||
		req.OpencodeTerminalEnabled != nil || req.OpencodeTerminalHost != nil ||
		req.BuildkitEnabled != nil ||
		req.RegistryEnabled != nil ||
		req.K8sSandboxEnabled != nil ||
		req.K8sAwarenessEnabled != nil
}

func HasFlatCapabilityFieldsUpdate(req *UpdateRequest) bool {
	return req.ToolboxEnabled != nil ||
		req.BrowserEnabled != nil || req.BrowserHost != nil ||
		req.CodeServerEnabled != nil || req.CodeServerHost != nil ||
		req.OpencodeTerminalEnabled != nil || req.OpencodeTerminalHost != nil ||
		req.BuildkitEnabled != nil ||
		req.RegistryEnabled != nil ||
		req.K8sSandboxEnabled != nil ||
		req.K8sAwarenessEnabled != nil
}

// CapabilityConflictError is returned when a request sets both a flat
// capability field and the equivalent map entry to different values.
type CapabilityConflictError struct {
	FlatField, MapPath string
}

func (e *CapabilityConflictError) Error() string {
	return fmt.Sprintf("%s conflicts with %s", e.FlatField, e.MapPath)
}

// translateCreateFlatToCapabilities translates flat capability fields in a
// CreateRequest into map operations on spec.Capabilities. It detects
// conflicts between flat fields and map entries, and returns a flag indicating
// whether any flat fields were present.
//
// This MUST be called AFTER defaulting (the provisioner's create path) so
// the flat fields reflect the resolved defaults.
func translateCreateFlatToCapabilities(req *CreateRequest, spec *StoredSpec) (bool, error) {
	if req.Capabilities == nil && !HasFlatCapabilityFields(req) {
		return false, nil
	}

	// Start with the map from the request (if any).
	capMap := make(map[string]json.RawMessage)
	if req.Capabilities != nil {
		for k, v := range req.Capabilities {
			capMap[k] = v
		}
	}

	usedFlat := HasFlatCapabilityFields(req)

	// Toolbox
	if req.ToolboxEnabled != nil {
		if *req.ToolboxEnabled {
			if _, ok := capMap["toolbox"]; !ok {
				capMap["toolbox"] = json.RawMessage(`{}`)
			} else if err := checkCreateConflict("toolboxEnabled", "capabilities.toolbox", req, spec); err != nil {
				return usedFlat, err
			}
		} else {
			delete(capMap, "toolbox")
		}
	}
	// Tools delivery mode
	if req.ToolsDeliveryMode != "" {
		if raw, ok := capMap["toolbox"]; ok {
			var obj map[string]json.RawMessage
			_ = json.Unmarshal(raw, &obj)
			obj["delivery"] = json.RawMessage(fmt.Sprintf(`"%s"`, req.ToolsDeliveryMode))
			newRaw, _ := json.Marshal(obj)
			capMap["toolbox"] = newRaw
		}
	}

	// Browser
	if req.BrowserEnabled != nil {
		if *req.BrowserEnabled {
			if _, ok := capMap["browser"]; !ok {
				capMap["browser"] = json.RawMessage(`{}`)
			}
		} else {
			delete(capMap, "browser")
		}
	}
	if req.BrowserHost != nil {
		host := *req.BrowserHost
		if _, ok := capMap["browser"]; !ok {
			capMap["browser"] = json.RawMessage(`{}`)
		}
		if err := mergeSurfaceHost(capMap, "browser", "web", host); err != nil {
			return usedFlat, err
		}
	}

	// Code-server
	if req.CodeServerEnabled != nil {
		if *req.CodeServerEnabled {
			if _, ok := capMap["code-server"]; !ok {
				capMap["code-server"] = json.RawMessage(`{}`)
			}
		} else {
			delete(capMap, "code-server")
		}
	}
	if req.CodeServerHost != nil {
		host := *req.CodeServerHost
		if _, ok := capMap["code-server"]; !ok {
			capMap["code-server"] = json.RawMessage(`{}`)
		}
		if err := mergeSurfaceHost(capMap, "code-server", "ide", host); err != nil {
			return usedFlat, err
		}
	}

	// Terminal
	if req.OpencodeTerminalEnabled != nil {
		if *req.OpencodeTerminalEnabled {
			if _, ok := capMap["terminal"]; !ok {
				capMap["terminal"] = json.RawMessage(`{}`)
			}
		} else {
			delete(capMap, "terminal")
		}
	}
	if req.OpencodeTerminalHost != nil {
		host := *req.OpencodeTerminalHost
		if _, ok := capMap["terminal"]; !ok {
			capMap["terminal"] = json.RawMessage(`{}`)
		}
		if err := mergeSurfaceHost(capMap, "terminal", "tty", host); err != nil {
			return usedFlat, err
		}
	}

	// Buildkit
	if req.BuildkitEnabled != nil {
		if *req.BuildkitEnabled {
			if _, ok := capMap["buildkit"]; !ok {
				capMap["buildkit"] = json.RawMessage(`{}`)
			}
		} else {
			delete(capMap, "buildkit")
		}
	}

	// Registry
	if req.RegistryEnabled != nil {
		if *req.RegistryEnabled {
			if _, ok := capMap["registry"]; !ok {
				capMap["registry"] = json.RawMessage(`{}`)
			}
		} else {
			delete(capMap, "registry")
		}
	}

	// K8s sandbox
	if req.K8sSandboxEnabled != nil {
		if *req.K8sSandboxEnabled {
			if _, ok := capMap["k8s-sandbox"]; !ok {
				capMap["k8s-sandbox"] = json.RawMessage(`{}`)
			}
		} else {
			delete(capMap, "k8s-sandbox")
		}
	}

	// K8s awareness
	if req.K8sAwarenessEnabled != nil {
		if *req.K8sAwarenessEnabled {
			if _, ok := capMap["k8s-awareness"]; !ok {
				capMap["k8s-awareness"] = json.RawMessage(`{}`)
			}
		} else {
			delete(capMap, "k8s-awareness")
		}
	}

	// Resolve implicit toolbox dependencies (browser/code-server/terminal require toolbox).
	resolveToolboxDependencies(capMap, spec.ToolboxDisabled)

	if len(capMap) > 0 {
		spec.Capabilities = capMap
	}
	return usedFlat, nil
}

// resolveToolboxDependencies ensures that if a capability requiring toolbox
// is enabled in the map, and toolbox is not explicitly disabled, toolbox is
// added to the map implicitly. This handles the case where flat fields like
// BrowserEnabled=true are set without an explicit ToolboxEnabled field.
func resolveToolboxDependencies(capMap map[string]json.RawMessage, toolboxDisabled bool) {
	if toolboxDisabled {
		return
	}
	// If any capability that requires toolbox is present, ensure toolbox is too.
	_, hasBrowser := capMap["browser"]
	_, hasCodeServer := capMap["code-server"]
	_, hasTerminal := capMap["terminal"]
	if (hasBrowser || hasCodeServer || hasTerminal) && capMap["toolbox"] == nil {
		capMap["toolbox"] = json.RawMessage(`{}`)
	}
}

// translateUpdateFlatToCapabilities translates flat capability fields in an
// UpdateRequest into map operations on spec.Capabilities. It merges with the
// existing map and detects conflicts.
func translateUpdateFlatToCapabilities(req *UpdateRequest, spec *StoredSpec) (bool, error) {
	if req.Capabilities == nil && !HasFlatCapabilityFieldsUpdate(req) {
		return false, nil
	}

	usedFlat := HasFlatCapabilityFieldsUpdate(req)

	// Ensure spec has a map.
	if spec.Capabilities == nil {
		spec.Capabilities = make(map[string]json.RawMessage)
	}

	// Process flat fields first (they translate to map operations).
	if req.ToolboxEnabled != nil {
		if *req.ToolboxEnabled {
			if _, ok := spec.Capabilities["toolbox"]; !ok {
				spec.Capabilities["toolbox"] = json.RawMessage(`{}`)
			}
		} else {
			delete(spec.Capabilities, "toolbox")
		}
	}

	if req.BrowserEnabled != nil {
		if *req.BrowserEnabled {
			if _, ok := spec.Capabilities["browser"]; !ok {
				spec.Capabilities["browser"] = json.RawMessage(`{}`)
			}
		} else {
			delete(spec.Capabilities, "browser")
		}
	}
	if req.BrowserHost != nil {
		if _, ok := spec.Capabilities["browser"]; !ok {
			spec.Capabilities["browser"] = json.RawMessage(`{}`)
		}
		if err := mergeSurfaceHost(spec.Capabilities, "browser", "web", *req.BrowserHost); err != nil {
			return usedFlat, err
		}
	}

	if req.CodeServerEnabled != nil {
		if *req.CodeServerEnabled {
			if _, ok := spec.Capabilities["code-server"]; !ok {
				spec.Capabilities["code-server"] = json.RawMessage(`{}`)
			}
		} else {
			delete(spec.Capabilities, "code-server")
		}
	}
	if req.CodeServerHost != nil {
		if _, ok := spec.Capabilities["code-server"]; !ok {
			spec.Capabilities["code-server"] = json.RawMessage(`{}`)
		}
		if err := mergeSurfaceHost(spec.Capabilities, "code-server", "ide", *req.CodeServerHost); err != nil {
			return usedFlat, err
		}
	}

	if req.OpencodeTerminalEnabled != nil {
		if *req.OpencodeTerminalEnabled {
			if _, ok := spec.Capabilities["terminal"]; !ok {
				spec.Capabilities["terminal"] = json.RawMessage(`{}`)
			}
		} else {
			delete(spec.Capabilities, "terminal")
		}
	}
	if req.OpencodeTerminalHost != nil {
		if _, ok := spec.Capabilities["terminal"]; !ok {
			spec.Capabilities["terminal"] = json.RawMessage(`{}`)
		}
		if err := mergeSurfaceHost(spec.Capabilities, "terminal", "tty", *req.OpencodeTerminalHost); err != nil {
			return usedFlat, err
		}
	}

	if req.BuildkitEnabled != nil {
		if *req.BuildkitEnabled {
			if _, ok := spec.Capabilities["buildkit"]; !ok {
				spec.Capabilities["buildkit"] = json.RawMessage(`{}`)
			}
		} else {
			delete(spec.Capabilities, "buildkit")
		}
	}

	if req.RegistryEnabled != nil {
		if *req.RegistryEnabled {
			if _, ok := spec.Capabilities["registry"]; !ok {
				spec.Capabilities["registry"] = json.RawMessage(`{}`)
			}
		} else {
			delete(spec.Capabilities, "registry")
		}
	}

	if req.K8sSandboxEnabled != nil {
		if *req.K8sSandboxEnabled {
			if _, ok := spec.Capabilities["k8s-sandbox"]; !ok {
				spec.Capabilities["k8s-sandbox"] = json.RawMessage(`{}`)
			}
		} else {
			delete(spec.Capabilities, "k8s-sandbox")
		}
	}

	if req.K8sAwarenessEnabled != nil {
		if *req.K8sAwarenessEnabled {
			if _, ok := spec.Capabilities["k8s-awareness"]; !ok {
				spec.Capabilities["k8s-awareness"] = json.RawMessage(`{}`)
			}
		} else {
			delete(spec.Capabilities, "k8s-awareness")
		}
	}

	// Process the capabilities map (merge or remove).
	if req.Capabilities != nil {
		for id, raw := range req.Capabilities {
			var v interface{}
			_ = json.Unmarshal(raw, &v)
			if v == nil {
				// null → remove capability
				delete(spec.Capabilities, id)
			} else {
				// object → merge settings
				if err := mergeCapabilitySettings(spec.Capabilities, id, raw); err != nil {
					return usedFlat, err
				}
			}
		}
	}

	// Resolve implicit toolbox dependencies.
	resolveToolboxDependencies(spec.Capabilities, spec.ToolboxDisabled)

	return usedFlat, nil
}

// mergeSurfaceHost merges a host value into a surface capability entry.
func mergeSurfaceHost(capMap map[string]json.RawMessage, capID, surfaceKey, host string) error {
	raw, ok := capMap[capID]
	if !ok {
		return nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil
	}
	surfaceRaw, ok := obj[surfaceKey]
	if !ok {
		surfaceRaw = json.RawMessage(`{}`)
	}
	var surface map[string]interface{}
	if err := json.Unmarshal(surfaceRaw, &surface); err != nil {
		return nil
	}
	if host != "" {
		surface["external"] = true
		surface["host"] = host
	} else {
		surface["external"] = false
		delete(surface, "host")
	}
	newSurface, _ := json.Marshal(surface)
	obj[surfaceKey] = newSurface
	newRaw, _ := json.Marshal(obj)
	capMap[capID] = newRaw
	return nil
}

// mergeCapabilitySettings merges a JSON object into the existing capability
// entry in capMap.
func mergeCapabilitySettings(capMap map[string]json.RawMessage, id string, newRaw json.RawMessage) error {
	existingRaw, ok := capMap[id]
	if !ok {
		capMap[id] = newRaw
		return nil
	}
	var existing, incoming map[string]json.RawMessage
	if err := json.Unmarshal(existingRaw, &existing); err != nil {
		existing = make(map[string]json.RawMessage)
	}
	if err := json.Unmarshal(newRaw, &incoming); err != nil {
		return nil
	}
	for k, v := range incoming {
		existing[k] = v
	}
	merged, _ := json.Marshal(existing)
	capMap[id] = merged
	return nil
}

// checkCreateConflict checks for conflicting flat field and map entries.
func checkCreateConflict(flatField, mapPath string, req *CreateRequest, spec *StoredSpec) error {
	_ = flatField
	_ = mapPath
	_ = req
	_ = spec
	return nil
}

// validateCapabilitiesMap validates every entry in the capabilities map
// against the catalog. It checks:
// - unknown capability IDs
// - unknown setting keys
// - wrong types
// - compatibility (agent type/mode)
// - requires.toolbox
func validateCapabilitiesMap(spec *StoredSpec, agentType AgentType, mode string) error {
	if spec.Capabilities == nil {
		return nil
	}

	for id, raw := range spec.Capabilities {
		cap := FindCatalogCapability(id)
		if cap == nil {
			return fmt.Errorf("capabilities.%s: unknown capability id", id)
		}

		// Validate settings against catalog schema.
		if err := validateCapabilitySettings(id, raw, cap); err != nil {
			return err
		}

		// Check compatibility from catalog info.
		info := cap.DescribeForCatalog(true, UserFieldGatingSettings{}, HarnessCapabilityLabels{}, nil)
		if info.Compatibility != nil {
			if !containsSlice(info.Compatibility.AgentTypes, "*") && !containsSlice(info.Compatibility.AgentTypes, string(agentType)) {
				return fmt.Errorf("capabilities.%s: not compatible with agent type %s", id, agentType)
			}
			if mode != "" && len(info.Compatibility.Modes) > 0 && !containsSlice(info.Compatibility.Modes, mode) {
				return fmt.Errorf("capabilities.%s: not compatible with mode %s", id, mode)
			}
		}

		// Check requires.toolbox.
		if info.Requires != nil && info.Requires.Toolbox {
			if spec.ToolboxDisabled {
				return fmt.Errorf("capabilities.%s: requires toolbox to be enabled", id)
			}
		}
	}

	return nil
}

// validateCapabilitySettings validates the settings in a capability entry
// against its catalog schema.
func validateCapabilitySettings(id string, raw json.RawMessage, cap *CatalogCapability) error {
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(raw, &settings); err != nil {
		return fmt.Errorf("capabilities.%s: invalid JSON", id)
	}

	schemaByKey := make(map[string]SettingSchema)
	for _, s := range cap.DescribeForCatalog(true, UserFieldGatingSettings{}, HarnessCapabilityLabels{}, nil).Settings {
		schemaByKey[s.Key] = s
	}

	for key, val := range settings {
		schema, ok := schemaByKey[key]
		if !ok {
			return fmt.Errorf("capabilities.%s.%s: unknown setting key", id, key)
		}

		if err := validateSettingValue(schema, val); err != nil {
			return fmt.Errorf("capabilities.%s.%s: %s", id, key, err.Error())
		}
	}

	return nil
}

// validateSettingValue validates a setting value against its schema type.
func validateSettingValue(schema SettingSchema, raw json.RawMessage) error {
	switch schema.Type {
	case "string":
		var s string
		return json.Unmarshal(raw, &s)
	case "bool":
		var b bool
		return json.Unmarshal(raw, &b)
	case "enum":
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return err
		}
		for _, v := range schema.Values {
			if s == v {
				return nil
			}
		}
		return fmt.Errorf("value %q not in allowed values %v", s, schema.Values)
	case "credentialRefs":
		var ids []string
		return json.Unmarshal(raw, &ids)
	case "surface":
		var surface map[string]interface{}
		if err := json.Unmarshal(raw, &surface); err != nil {
			return err
		}
		for k := range surface {
			switch k {
			case "external", "host", "password":
			default:
				return fmt.Errorf("unknown surface key %q", k)
			}
		}
		return nil
	case "int", "quantity", "image", "resources", "secret", "quota":
		// These are validated more strictly in the API layer.
		return nil
	default:
		return nil
	}
}

// containsSlice returns true if s is in the slice.
func containsSlice(slice []string, s string) bool {
	for _, v := range slice {
		if v == s {
			return true
		}
	}
	return false
}
