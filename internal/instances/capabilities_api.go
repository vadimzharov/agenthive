package instances

import (
	"encoding/json"
	"fmt"
	"k8s.io/apimachinery/pkg/api/resource"
	"maps"
	"slices"
)

// syncTerminalTTYIngressHost applies the terminal capability's public host
// setting to ingressHost for Claude and Codex, whose terminal is built in.
// It also reports when external:true needs a generated default host.
func syncTerminalTTYIngressHost(agentType AgentType, ingressHost **string, capabilities map[string]json.RawMessage, requestedIngressHost *string) (bool, error) {
	if !isTerminalAgent(agentType) {
		return false, nil
	}
	raw, ok := capabilities["terminal"]
	if !ok || len(raw) == 0 || string(raw) == "null" {
		return false, nil
	}
	var terminal struct {
		TTY json.RawMessage `json:"tty"`
	}
	if err := json.Unmarshal(raw, &terminal); err != nil || len(terminal.TTY) == 0 {
		return false, nil
	}
	var surface struct {
		External bool   `json:"external"`
		Host     string `json:"host"`
	}
	if err := json.Unmarshal(terminal.TTY, &surface); err != nil {
		return false, nil
	}
	if requestedIngressHost != nil && surface.External && surface.Host != "" && *requestedIngressHost != surface.Host {
		return false, fmt.Errorf("ingressHost conflicts with capabilities.terminal.tty.host")
	}
	if requestedIngressHost != nil && *requestedIngressHost == "" && surface.External {
		return false, fmt.Errorf("ingressHost conflicts with capabilities.terminal.tty.external")
	}
	if ingressHost == nil {
		return surface.External && surface.Host == "", nil
	}
	if !surface.External {
		empty := ""
		*ingressHost = &empty
	} else if surface.Host != "" {
		host := surface.Host
		*ingressHost = &host
	} else {
		return true, nil
	}
	return false, nil
}

// translateCreateFlatToCapabilities now handles only the capabilities map;
// the former flat request aliases are rejected by strict JSON decoding.
func translateCreateFlatToCapabilities(req *CreateRequest, spec *StoredSpec, extensionSets ...[]CapabilityInfo) (bool, map[string]map[string]string, error) {
	if req.Capabilities == nil {
		return false, nil, nil
	}
	if err := validateCapabilitiesMapTypes(req.Capabilities, extensionSets...); err != nil {
		return false, nil, err
	}
	passwords, err := takeSurfacePasswords(req.Capabilities)
	if err != nil {
		return false, nil, err
	}
	capMap := make(map[string]json.RawMessage, len(req.Capabilities))
	for k, v := range req.Capabilities {
		capMap[k] = v
	}
	spec.Capabilities = capMap
	ext := make(map[string]map[string]string)
	for id, surfaces := range passwords {
		if len(surfaces) > 0 {
			ext[id] = surfaces
		}
	}
	return false, ext, nil
}

// translateUpdateFlatToCapabilities merges map updates and extracts
// write-only surface passwords before persistence.
func translateUpdateFlatToCapabilities(req *UpdateRequest, spec *StoredSpec, extensionSets ...[]CapabilityInfo) (bool, bool, map[string]map[string]string, error) {
	if spec.Capabilities == nil {
		spec.Capabilities = map[string]json.RawMessage{}
	}
	if req.Capabilities == nil {
		return false, false, nil, nil
	}
	if err := validateCapabilitiesMapTypes(req.Capabilities, extensionSets...); err != nil {
		return false, false, nil, err
	}
	passwords, err := takeSurfacePasswords(req.Capabilities)
	if err != nil {
		return false, false, nil, err
	}
	if err := mergeBuiltInTerminal(req, spec); err != nil {
		return false, false, nil, err
	}
	wantDefault, err := syncTerminalTTYIngressHost(spec.AgentType, &req.IngressHost, req.Capabilities, req.IngressHost)
	if err != nil {
		return false, false, nil, err
	}
	if req.IngressHost != nil {
		spec.IngressHost = *req.IngressHost
	}
	for _, id := range slices.Sorted(maps.Keys(req.Capabilities)) {
		raw := req.Capabilities[id]
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return false, false, nil, fmt.Errorf("capabilities.%s: invalid JSON", id)
		}
		if v == nil {
			if id == "terminal" && isTerminalAgent(spec.AgentType) {
				return false, false, nil, fmt.Errorf("capabilities.terminal: the terminal is built in for %s and can't be removed", spec.AgentType)
			}
			delete(spec.Capabilities, id)
		} else if err := mergeCapabilitySettings(spec.Capabilities, id, raw); err != nil {
			return false, false, nil, err
		}
	}
	ext := make(map[string]map[string]string)
	for id, surfaces := range passwords {
		if len(surfaces) > 0 {
			ext[id] = surfaces
		}
	}
	return false, wantDefault, ext, nil
}

// mergeBuiltInTerminal completes a partial terminal update of an agent whose
// terminal is built in with the stored settings. The host is synced with
// ingressHost from the request alone, so without this {"tty":{"auth":...}}
// would remove the URL, and {"tty":{"external":true,"host":...}} would drop
// auth: "agenthive" and turn the URL into a password one.
func mergeBuiltInTerminal(req *UpdateRequest, spec *StoredSpec) error {
	raw := req.Capabilities["terminal"]
	stored := spec.Capabilities["terminal"]
	if !isTerminalAgent(spec.AgentType) || len(raw) == 0 || string(raw) == "null" || len(stored) == 0 {
		return nil
	}
	if req.IngressHost != nil {
		stored = marshalSurfaceCapability("tty", *req.IngressHost, stored)
	}
	merged := map[string]json.RawMessage{"terminal": stored}
	if err := mergeCapabilitySettings(merged, "terminal", raw); err != nil {
		return err
	}
	req.Capabilities["terminal"] = merged["terminal"]
	return nil
}

func mergeCapabilitySettings(capMap map[string]json.RawMessage, id string, raw json.RawMessage) error {
	old, ok := capMap[id]
	if !ok {
		capMap[id] = raw
		return nil
	}
	var a, b map[string]any
	if err := json.Unmarshal(old, &a); err != nil {
		return fmt.Errorf("capabilities.%s: invalid existing JSON", id)
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		return fmt.Errorf("capabilities.%s: invalid JSON", id)
	}
	if a == nil {
		a = map[string]any{}
	}
	deepMergeSettings(a, b)
	merged, err := json.Marshal(a)
	if err != nil {
		return err
	}
	capMap[id] = merged
	return nil
}

// findCapabilityInfo looks up a capability by id in the hard-coded catalog
// first, then in the provided extension entries. Returns nil if not found.
func findCapabilityInfo(id string, extensions []CapabilityInfo) *CapabilityInfo {
	if cap := FindCatalogCapability(id); cap != nil {
		info := cap.DescribeForCatalog(true, UserFieldGatingSettings{}, HarnessCapabilityLabels{}, nil)
		return &info
	}
	for i := range extensions {
		if extensions[i].ID == id {
			return &extensions[i]
		}
	}
	return nil
}

// deepMergeSettings merges incoming into existing (#324 update semantics):
// nested objects merge key by key, so {"web":{"external":false}} keeps the
// stored host; a null value deletes that key; anything else replaces it.
func deepMergeSettings(existing, incoming map[string]any) {
	for k, v := range incoming {
		if v == nil {
			delete(existing, k)
			continue
		}
		in, inIsObj := v.(map[string]any)
		cur, curIsObj := existing[k].(map[string]any)
		if inIsObj && curIsObj {
			deepMergeSettings(cur, in)
			continue
		}
		existing[k] = v
	}
}

// validateCapabilitiesMapTypes validates that every entry in the capabilities
// map is valid JSON and references a known capability ID. null values are
// allowed (used in updates to remove a capability).
func validateCapabilitiesMapTypes(capMap map[string]json.RawMessage, extensionSets ...[]CapabilityInfo) error {
	var extensions []CapabilityInfo
	if len(extensionSets) > 0 {
		extensions = extensionSets[0]
	}
	for _, id := range slices.Sorted(maps.Keys(capMap)) {
		raw := capMap[id]
		info := findCapabilityInfo(id, extensions)
		if info == nil {
			return fmt.Errorf("capabilities.%s: unknown capability id", id)
		}
		var v interface{}
		if err := json.Unmarshal(raw, &v); err != nil {
			return fmt.Errorf("capabilities.%s: invalid JSON", id)
		}
		if v == nil {
			// null is allowed in updates to remove a capability.
			continue
		}
		obj, ok := v.(map[string]interface{})
		if !ok {
			return fmt.Errorf("capabilities.%s: must be an object", id)
		}
		// Validate settings keys against schema.
		schemaByKey := make(map[string]SettingSchema)
		for _, s := range info.Settings {
			schemaByKey[s.Key] = s
		}
		for _, key := range slices.Sorted(maps.Keys(obj)) {
			if _, known := schemaByKey[key]; !known {
				if id == "k8s-sandbox" && key == "permissionSets" {
					if obj[key] == nil {
						continue
					}
					names, ok := obj[key].([]interface{})
					if !ok {
						return fmt.Errorf("capabilities.%s.permissionSets: must be an array of names", id)
					}
					for _, n := range names {
						if _, ok := n.(string); !ok {
							return fmt.Errorf("capabilities.%s.permissionSets: names must be strings", id)
						}
					}
					continue
				}
				return fmt.Errorf("capabilities.%s.%s: unknown setting key", id, key)
			}
		}
	}
	return nil
}

// validateCapabilitiesMap validates every entry in the capabilities map
// against the catalog. It checks:
// - unknown capability IDs
// - unknown setting keys
// - wrong types
// - compatibility (agent type/mode)
// - requires.toolbox
// - terminal settings and compatibility
func validateCapabilitiesMap(spec *StoredSpec, agentType AgentType, mode string, extensionSets ...[]CapabilityInfo) error {
	var extensions []CapabilityInfo
	if len(extensionSets) > 0 {
		extensions = extensionSets[0]
	}
	return validateCapabilitiesMapWithPrevious(spec, agentType, mode, extensions, nil)
}

func validateCapabilitiesMapWithPrevious(spec *StoredSpec, agentType AgentType, mode string, extensions []CapabilityInfo, previous map[string]json.RawMessage) error {
	if spec.Capabilities == nil {
		return nil
	}

	for _, id := range slices.Sorted(maps.Keys(spec.Capabilities)) {
		raw := spec.Capabilities[id]
		info := findCapabilityInfo(id, extensions)
		if info == nil {
			return fmt.Errorf("capabilities.%s: unknown capability id", id)
		}

		// Validate settings against schema.
		if err := validateCapabilitySettingsFromInfoWithPrevious(id, raw, info, previous[id]); err != nil {
			return err
		}

		// Check compatibility from catalog info.
		if info.Compatibility != nil {
			if !containsSlice(info.Compatibility.AgentTypes, "*") && !containsSlice(info.Compatibility.AgentTypes, string(agentType)) {
				return fmt.Errorf("capabilities.%s: not compatible with agent type %s", id, agentType)
			}
			if mode != "" && len(info.Compatibility.Modes) > 0 && !containsSlice(info.Compatibility.Modes, mode) {
				return fmt.Errorf("capabilities.%s: not compatible with mode %s", id, mode)
			}
			for _, conflictingID := range info.Compatibility.ConflictsWith {
				if _, selected := spec.Capabilities[conflictingID]; selected {
					return fmt.Errorf("capabilities.%s: conflicts with capabilities.%s", id, conflictingID)
				}
			}
		}

		// Check requires.toolbox on the map (not spec.ToolboxDisabled).
		if info.Requires != nil && info.Requires.Toolbox {
			if _, hasToolbox := spec.Capabilities["toolbox"]; !hasToolbox {
				return fmt.Errorf("capabilities.%s: requires capabilities.toolbox", id)
			}
		}
	}

	return nil
}

// validateCapabilitySettings validates the settings in a capability entry
// against its catalog schema (hard-coded catalog only).
func validateCapabilitySettings(id string, raw json.RawMessage, cap *CatalogCapability) error {
	info := cap.DescribeForCatalog(true, UserFieldGatingSettings{}, HarnessCapabilityLabels{}, nil)
	return validateCapabilitySettingsFromInfo(id, raw, &info)
}

// validateCapabilitySettingsFromInfo validates the settings in a capability
// entry against a CapabilityInfo (works for both hard-coded and extension entries).
func validateCapabilitySettingsFromInfo(id string, raw json.RawMessage, info *CapabilityInfo) error {
	return validateCapabilitySettingsFromInfoWithPrevious(id, raw, info, nil)
}

func validateCapabilitySettingsFromInfoWithPrevious(id string, raw json.RawMessage, info *CapabilityInfo, previous json.RawMessage) error {
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(raw, &settings); err != nil {
		return fmt.Errorf("capabilities.%s: invalid JSON", id)
	}

	schemaByKey := make(map[string]SettingSchema)
	for _, s := range info.Settings {
		schemaByKey[s.Key] = s
	}

	for _, key := range slices.Sorted(maps.Keys(settings)) {
		val := settings[key]
		schema, ok := schemaByKey[key]
		if !ok {
			if id == "k8s-sandbox" && key == "permissionSets" {
				if string(val) == "null" {
					continue
				}
				var names []string
				if err := json.Unmarshal(val, &names); err != nil {
					return fmt.Errorf("capabilities.%s.permissionSets: must be an array of names", id)
				}
				continue
			}
			return fmt.Errorf("capabilities.%s.%s: unknown setting key", id, key)
		}

		if err := validateSettingValue(schema, val); err != nil {
			return fmt.Errorf("capabilities.%s.%s: %s", id, key, err.Error())
		}
		if schema.Type == "surface" {
			var surface map[string]json.RawMessage
			if json.Unmarshal(val, &surface) == nil && len(surface["auth"]) > 0 {
				var auth string
				if json.Unmarshal(surface["auth"], &auth) == nil && auth == "agenthive" && !slices.Contains(schema.AuthModes, "agenthive") && !storedSurfaceAuthUnchanged(previous, key, surface["auth"]) {
					return fmt.Errorf("capabilities.%s.%s.auth: AgentHive sign-in is not supported for this surface", id, key)
				}
			}
		}
	}

	return nil
}

func storedSurfaceAuthUnchanged(previous json.RawMessage, key string, auth json.RawMessage) bool {
	var settings map[string]json.RawMessage
	if len(previous) == 0 || json.Unmarshal(previous, &settings) != nil {
		return false
	}
	var surface map[string]json.RawMessage
	if json.Unmarshal(settings[key], &surface) != nil {
		return false
	}
	var oldAuth, newAuth string
	return json.Unmarshal(surface["auth"], &oldAuth) == nil && oldAuth == "agenthive" && json.Unmarshal(auth, &newAuth) == nil && newAuth == oldAuth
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
	case "stringArray":
		var names []string
		if string(raw) == "null" {
			return fmt.Errorf("must be an array of strings")
		}
		return json.Unmarshal(raw, &names)
	case "surface":
		var surface map[string]interface{}
		if err := json.Unmarshal(raw, &surface); err != nil {
			return err
		}
		for _, k := range slices.Sorted(maps.Keys(surface)) {
			switch k {
			case "external", "host", "password":
			case "auth":
				auth, ok := surface[k].(string)
				if !ok {
					return fmt.Errorf("must be a string")
				}
				if auth != "password" && auth != "agenthive" {
					return fmt.Errorf("must be password or agenthive")
				}
			default:
				return fmt.Errorf("unknown surface key %q", k)
			}
		}
		return nil
	case "quantity":
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return err
		}
		if s == "" {
			return nil
		}
		q, err := resource.ParseQuantity(s)
		if err != nil {
			return fmt.Errorf("must be a Kubernetes quantity like 5Gi")
		}
		if q.Sign() <= 0 {
			return fmt.Errorf("must be greater than zero")
		}
		if schema.Key == "volumeSize" && q.Cmp(resource.MustParse("1Gi")) < 0 {
			return fmt.Errorf("must be at least 1Gi")
		}
		return nil
	case "int", "image", "resources", "secret", "quota":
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
