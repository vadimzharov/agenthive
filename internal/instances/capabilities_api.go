package instances

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"k8s.io/apimachinery/pkg/api/resource"
)

// HasFlatCapabilityFields returns true when any of the deprecated flat
// capability fields in the request are present.
func HasFlatCapabilityFields(req *CreateRequest) bool {
	return req.ToolboxEnabled != nil || req.ToolsDeliveryMode != "" ||
		req.BrowserEnabled != nil || req.BrowserHost != nil ||
		req.BrowserHeadlessEnabled != nil ||
		req.CodeServerEnabled != nil || req.CodeServerHost != nil ||
		req.OpencodeTerminalEnabled != nil || req.OpencodeTerminalHost != nil ||
		req.BuildkitEnabled != nil ||
		req.RegistryEnabled != nil ||
		req.K8sSandboxEnabled != nil ||
		req.K8sAwarenessEnabled != nil
}

func HasFlatCapabilityFieldsUpdate(req *UpdateRequest) bool {
	return req.ToolboxEnabled != nil || req.ToolsDeliveryMode != "" ||
		req.BrowserEnabled != nil || req.BrowserHost != nil ||
		req.BrowserHeadlessEnabled != nil ||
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

// syncTerminalTTYIngressHost syncs capabilities.terminal.tty with the flat
// ingressHost for claude/codex. Returns an error on conflict, and a boolean
// indicating whether the caller should request a default host (when
// external:true with no explicit host).
func syncTerminalTTYIngressHost(agentType AgentType, ingressHost **string, capabilities map[string]json.RawMessage, flatIngressHost *string) (bool, error) {
	if agentType != AgentClaude && agentType != AgentCodex {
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
	if flatIngressHost != nil && surface.External && surface.Host != "" && *flatIngressHost != surface.Host {
		return false, &CapabilityConflictError{FlatField: "ingressHost", MapPath: "capabilities.terminal.tty.host"}
	}
	// ingressHost: "" (explicitly empty) + tty.external: true is a conflict:
	// the flat field says "don't expose" while the map says "expose it".
	if flatIngressHost != nil && *flatIngressHost == "" && surface.External {
		return false, &CapabilityConflictError{FlatField: "ingressHost", MapPath: "capabilities.terminal.tty.external"}
	}
	if ingressHost == nil {
		// Check if caller should request a default host.
		return surface.External && surface.Host == "", nil
	}
	if !surface.External {
		empty := ""
		*ingressHost = &empty
	} else if surface.Host != "" && flatIngressHost == nil {
		host := surface.Host
		*ingressHost = &host
	} else if surface.External && surface.Host == "" && flatIngressHost == nil {
		// external:true with no host: signal caller to request default.
		return true, nil
	}
	return false, nil
}

// translateCreateFlatToCapabilities translates flat capability fields in a
// CreateRequest into map operations on spec.Capabilities.
//
// When req.Capabilities is nil (flat fields only), spec.Capabilities is left
// nil so normalizeCapabilities builds the map from the defaulted flat spec.
// When req.Capabilities is non-nil, flat fields are merged strictly with
// conflict detection.
// Returns: usedFlat, extensionSurfacePasswords, error.
func translateCreateFlatToCapabilities(req *CreateRequest, spec *StoredSpec, extensionSets ...[]CapabilityInfo) (bool, map[string]map[string]string, error) {
	var extensions []CapabilityInfo
	if len(extensionSets) > 0 {
		extensions = extensionSets[0]
	}
	usedFlat := HasFlatCapabilityFields(req)

	if req.Capabilities == nil && !usedFlat {
		return false, nil, nil
	}

	// No map in request: leave spec.Capabilities nil so normalizeCapabilities
	// builds the map from the defaulted flat fields.
	if req.Capabilities == nil {
		return usedFlat, nil, nil
	}

	// Validate the map's types before any merging.
	if err := validateCapabilitiesMapTypes(req.Capabilities, extensions); err != nil {
		return usedFlat, nil, err
	}

	// Passwords are write-only: route them to the instance Secret path and
	// never keep them in the map (#339).
	pws, err := takeSurfacePasswords(req.Capabilities)
	if err != nil {
		return usedFlat, nil, err
	}
	if err := routeSurfacePassword(&req.BrowserPassword, "browserPassword", "capabilities.browser.web.password", pws["browser"]["web"]); err != nil {
		return usedFlat, nil, err
	}

	// Collect extension surface passwords (non-hardcoded capabilities).
	extPasswords := make(map[string]map[string]string)
	for id, surfaces := range pws {
		if isHardcodedCatalogID(id) {
			continue
		}
		if len(surfaces) > 0 {
			extPasswords[id] = surfaces
		}
	}
	// The flat codeServerPassword field routes into the generic extension
	// surface password store (deprecated, removed in #328).
	if req.CodeServerPassword != "" {
		if pws["code-server"]["ide"] != "" && req.CodeServerPassword != pws["code-server"]["ide"] {
			return usedFlat, nil, &CapabilityConflictError{FlatField: "codeServerPassword", MapPath: "capabilities.code-server.ide.password"}
		}
		if extPasswords["code-server"] == nil {
			extPasswords["code-server"] = map[string]string{}
		}
		extPasswords["code-server"]["ide"] = req.CodeServerPassword
	}

	if _, err := syncTerminalTTYIngressHost(AgentType(req.AgentType), nil, req.Capabilities, req.IngressHost); err != nil {
		return usedFlat, nil, err
	}

	// Start with the map from the request.
	capMap := make(map[string]json.RawMessage)
	for k, v := range req.Capabilities {
		capMap[k] = v
	}

	// Apply flat fields strictly against the map.
	if err := applyCreateFlatFieldsStrict(req, capMap); err != nil {
		return usedFlat, nil, err
	}

	spec.Capabilities = capMap
	return usedFlat, extPasswords, nil
}

// applyCreateFlatFieldsStrict applies flat fields to a capabilities map with
// strict conflict detection.
func applyCreateFlatFieldsStrict(req *CreateRequest, capMap map[string]json.RawMessage) error {
	// Toolbox
	if req.ToolboxEnabled != nil {
		if *req.ToolboxEnabled {
			if _, ok := capMap["toolbox"]; !ok {
				capMap["toolbox"] = json.RawMessage(`{}`)
			}
		} else {
			if _, ok := capMap["toolbox"]; ok {
				return &CapabilityConflictError{FlatField: "toolboxEnabled", MapPath: "capabilities.toolbox"}
			}
			delete(capMap, "toolbox")
		}
	}
	if req.ToolsDeliveryMode != "" {
		if raw, ok := capMap["toolbox"]; ok {
			var obj map[string]json.RawMessage
			if err := json.Unmarshal(raw, &obj); err != nil {
				return fmt.Errorf("capabilities.toolbox: invalid JSON")
			}
			if d, exists := obj["delivery"]; exists {
				var s string
				if err := json.Unmarshal(d, &s); err == nil && s != req.ToolsDeliveryMode {
					return &CapabilityConflictError{FlatField: "toolsDeliveryMode", MapPath: "capabilities.toolbox.delivery"}
				}
			}
			obj["delivery"] = json.RawMessage(fmt.Sprintf(`"%s"`, req.ToolsDeliveryMode))
			newRaw, _ := json.Marshal(obj)
			capMap["toolbox"] = newRaw
		} else {
			capMap["toolbox"] = json.RawMessage(fmt.Sprintf(`{"delivery":"%s"}`, req.ToolsDeliveryMode))
		}
	}

	// Browser
	if req.BrowserEnabled != nil {
		if *req.BrowserEnabled {
			if _, ok := capMap["browser"]; !ok {
				capMap["browser"] = json.RawMessage(`{}`)
			}
		} else {
			if _, ok := capMap["browser"]; ok {
				return &CapabilityConflictError{FlatField: "browserEnabled", MapPath: "capabilities.browser"}
			}
			delete(capMap, "browser")
		}
	}
	if req.BrowserHost != nil {
		host := *req.BrowserHost
		if err := mergeSurfaceHostStrict(capMap, "browser", "web", host); err != nil {
			return err
		}
	}

	// Browser headless (CDP only)
	if req.BrowserHeadlessEnabled != nil {
		if *req.BrowserHeadlessEnabled {
			if _, ok := capMap["browser-headless"]; !ok {
				capMap["browser-headless"] = json.RawMessage(`{}`)
			}
		} else {
			if _, ok := capMap["browser-headless"]; ok {
				return &CapabilityConflictError{FlatField: "browserHeadlessEnabled", MapPath: "capabilities.browser-headless"}
			}
			delete(capMap, "browser-headless")
		}
	}

	// Code-server
	if req.CodeServerEnabled != nil {
		if *req.CodeServerEnabled {
			if _, ok := capMap["code-server"]; !ok {
				capMap["code-server"] = json.RawMessage(`{}`)
			}
		} else {
			if _, ok := capMap["code-server"]; ok {
				return &CapabilityConflictError{FlatField: "codeServerEnabled", MapPath: "capabilities.code-server"}
			}
			delete(capMap, "code-server")
		}
	}
	if req.CodeServerHost != nil {
		host := *req.CodeServerHost
		if err := mergeSurfaceHostStrict(capMap, "code-server", "ide", host); err != nil {
			return err
		}
	}

	// Terminal
	if req.OpencodeTerminalEnabled != nil {
		if *req.OpencodeTerminalEnabled {
			if _, ok := capMap["terminal"]; !ok {
				capMap["terminal"] = json.RawMessage(`{}`)
			}
		} else {
			if _, ok := capMap["terminal"]; ok {
				return &CapabilityConflictError{FlatField: "opencodeTerminalEnabled", MapPath: "capabilities.terminal"}
			}
			delete(capMap, "terminal")
		}
	}
	if req.OpencodeTerminalHost != nil {
		host := *req.OpencodeTerminalHost
		if err := mergeSurfaceHostStrict(capMap, "terminal", "tty", host); err != nil {
			return err
		}
	}

	// Buildkit
	if req.BuildkitEnabled != nil {
		if *req.BuildkitEnabled {
			if _, ok := capMap["buildkit"]; !ok {
				capMap["buildkit"] = json.RawMessage(`{}`)
			}
		} else {
			if _, ok := capMap["buildkit"]; ok {
				return &CapabilityConflictError{FlatField: "buildkitEnabled", MapPath: "capabilities.buildkit"}
			}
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
			if _, ok := capMap["registry"]; ok {
				return &CapabilityConflictError{FlatField: "registryEnabled", MapPath: "capabilities.registry"}
			}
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
			if _, ok := capMap["k8s-sandbox"]; ok {
				return &CapabilityConflictError{FlatField: "k8sSandboxEnabled", MapPath: "capabilities.k8s-sandbox"}
			}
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
			if _, ok := capMap["k8s-awareness"]; ok {
				return &CapabilityConflictError{FlatField: "k8sAwarenessEnabled", MapPath: "capabilities.k8s-awareness"}
			}
			delete(capMap, "k8s-awareness")
		}
	}

	return nil
}

// mergeSurfaceHostStrict merges a host value into a surface capability entry
// with strict conflict detection. Returns 400 on conflict.
func mergeSurfaceHostStrict(capMap map[string]json.RawMessage, capID, surfaceKey, host string) error {
	if raw, ok := capMap[capID]; ok {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			return fmt.Errorf("capabilities.%s: invalid JSON", capID)
		}
		if surfaceRaw, exists := obj[surfaceKey]; exists {
			var surface map[string]interface{}
			if err := json.Unmarshal(surfaceRaw, &surface); err != nil {
				return fmt.Errorf("capabilities.%s.%s: invalid JSON", capID, surfaceKey)
			}
			if existingHost, ok := surface["host"].(string); ok && existingHost != "" && existingHost != host {
				return &CapabilityConflictError{
					FlatField: flatFieldForSurface(capID, surfaceKey, "host"),
					MapPath:   fmt.Sprintf("capabilities.%s.%s.host", capID, surfaceKey),
				}
			}
			if host != "" {
				surface["external"] = true
				surface["host"] = host
			} else {
				if existingExternal, ok := surface["external"].(bool); ok && existingExternal {
					return &CapabilityConflictError{
						FlatField: flatFieldForSurface(capID, surfaceKey, "host"),
						MapPath:   fmt.Sprintf("capabilities.%s.%s.external", capID, surfaceKey),
					}
				}
				surface["external"] = false
				delete(surface, "host")
			}
			newSurface, _ := json.Marshal(surface)
			obj[surfaceKey] = newSurface
		} else {
			surface := map[string]interface{}{"external": host != ""}
			if host != "" {
				surface["host"] = host
			}
			v, _ := json.Marshal(surface)
			obj[surfaceKey] = v
		}
		newRaw, _ := json.Marshal(obj)
		capMap[capID] = newRaw
	} else {
		capMap[capID] = json.RawMessage(`{}`)
		surface := map[string]interface{}{"external": host != ""}
		if host != "" {
			surface["host"] = host
		}
		obj, _ := json.Marshal(map[string]interface{}{surfaceKey: surface})
		capMap[capID] = obj
	}
	return nil
}

// flatFieldForSurface returns the flat field name for a surface host.
func flatFieldForSurface(capID, surfaceKey, field string) string {
	switch capID {
	case "browser":
		return "browserHost"
	case "code-server":
		return "codeServerHost"
	case "terminal":
		return "opencodeTerminalHost"
	}
	return field
}

// translateUpdateFlatToCapabilities translates flat capability fields in an
// UpdateRequest into map operations on spec.Capabilities. It merges with the
// existing map and detects conflicts.
// Returns: usedFlat, wantDefaultTerminal, extensionSurfacePasswords, error.
func translateUpdateFlatToCapabilities(req *UpdateRequest, spec *StoredSpec, extensionSets ...[]CapabilityInfo) (bool, bool, map[string]map[string]string, error) {
	var extensions []CapabilityInfo
	if len(extensionSets) > 0 {
		extensions = extensionSets[0]
	}
	usedFlat := HasFlatCapabilityFieldsUpdate(req)

	if req.Capabilities == nil && !usedFlat {
		return false, false, nil, nil
	}

	// Ensure spec has a map.
	if spec.Capabilities == nil {
		spec.Capabilities = make(map[string]json.RawMessage)
	}

	// Validate the map's types before any merging.
	if req.Capabilities != nil {
		if err := validateCapabilitiesMapTypes(req.Capabilities, extensions); err != nil {
			return usedFlat, false, nil, err
		}
	}

	// Passwords are write-only: route them to the instance Secret path and
	// never merge them into the stored map (#339).
	var pws map[string]map[string]string
	if req.Capabilities != nil {
		var err error
		pws, err = takeSurfacePasswords(req.Capabilities)
		if err != nil {
			return usedFlat, false, nil, err
		}
		if err := routeSurfacePassword(&req.BrowserPassword, "browserPassword", "capabilities.browser.web.password", pws["browser"]["web"]); err != nil {
			return usedFlat, false, nil, err
		}
	}

	// Collect extension surface passwords (non-hardcoded capabilities).
	extPasswords := make(map[string]map[string]string)
	for id, surfaces := range pws {
		if isHardcodedCatalogID(id) {
			continue
		}
		if len(surfaces) > 0 {
			extPasswords[id] = surfaces
		}
	}
	// The flat codeServerPassword field routes into the generic extension
	// surface password store (deprecated, removed in #328).
	if req.CodeServerPassword != "" {
		if pws != nil && pws["code-server"]["ide"] != "" && req.CodeServerPassword != pws["code-server"]["ide"] {
			return usedFlat, false, nil, &CapabilityConflictError{FlatField: "codeServerPassword", MapPath: "capabilities.code-server.ide.password"}
		}
		if extPasswords["code-server"] == nil {
			extPasswords["code-server"] = map[string]string{}
		}
		extPasswords["code-server"]["ide"] = req.CodeServerPassword
	}

	var wantDefaultTerminal bool
	var err error
	if req.Capabilities != nil {
		wantDefaultTerminal, err = syncTerminalTTYIngressHost(spec.AgentType, &req.IngressHost, req.Capabilities, req.IngressHost)
		if err != nil {
			return usedFlat, false, nil, err
		}
		if req.IngressHost != nil {
			spec.IngressHost = *req.IngressHost
		}
	}

	// Process the capabilities map first (merge or remove).
	if req.Capabilities != nil {
		for _, id := range slices.Sorted(maps.Keys(req.Capabilities)) {
			raw := req.Capabilities[id]
			var v interface{}
			if err := json.Unmarshal(raw, &v); err != nil {
				return usedFlat, false, nil, fmt.Errorf("capabilities.%s: invalid JSON", id)
			}
			if v == nil {
				// Built-in capabilities cannot be removed.
				if id == "terminal" && (spec.AgentType == AgentClaude || spec.AgentType == AgentCodex) {
					return usedFlat, false, nil, fmt.Errorf("capabilities.terminal: the terminal is built in for %s and can't be removed", spec.AgentType)
				}
				delete(spec.Capabilities, id)
			} else {
				if err := mergeCapabilitySettings(spec.Capabilities, id, raw); err != nil {
					return usedFlat, false, nil, err
				}
			}
		}
	}

	// Apply flat fields strictly against the merged map.
	if err := applyUpdateFlatFieldsStrict(req, spec.Capabilities); err != nil {
		return usedFlat, false, nil, err
	}

	return usedFlat, wantDefaultTerminal, extPasswords, nil
}

// applyUpdateFlatFieldsStrict applies flat fields to a capabilities map with
// strict conflict detection for updates.
func applyUpdateFlatFieldsStrict(req *UpdateRequest, capMap map[string]json.RawMessage) error {
	// Toolbox
	if req.ToolboxEnabled != nil {
		if *req.ToolboxEnabled {
			if _, ok := capMap["toolbox"]; !ok {
				capMap["toolbox"] = json.RawMessage(`{}`)
			}
		} else {
			if _, ok := capMap["toolbox"]; ok {
				return &CapabilityConflictError{FlatField: "toolboxEnabled", MapPath: "capabilities.toolbox"}
			}
			delete(capMap, "toolbox")
		}
	}

	// Browser
	if req.BrowserEnabled != nil {
		if *req.BrowserEnabled {
			if _, ok := capMap["browser"]; !ok {
				capMap["browser"] = json.RawMessage(`{}`)
			}
		} else {
			if _, ok := capMap["browser"]; ok {
				return &CapabilityConflictError{FlatField: "browserEnabled", MapPath: "capabilities.browser"}
			}
			delete(capMap, "browser")
		}
	}
	if req.BrowserHost != nil {
		host := *req.BrowserHost
		if err := mergeSurfaceHostStrict(capMap, "browser", "web", host); err != nil {
			return err
		}
	}

	// Browser headless (CDP only)
	if req.BrowserHeadlessEnabled != nil {
		if *req.BrowserHeadlessEnabled {
			if _, ok := capMap["browser-headless"]; !ok {
				capMap["browser-headless"] = json.RawMessage(`{}`)
			}
		} else {
			if _, ok := capMap["browser-headless"]; ok {
				return &CapabilityConflictError{FlatField: "browserHeadlessEnabled", MapPath: "capabilities.browser-headless"}
			}
			delete(capMap, "browser-headless")
		}
	}

	// Code-server
	if req.CodeServerEnabled != nil {
		if *req.CodeServerEnabled {
			if _, ok := capMap["code-server"]; !ok {
				capMap["code-server"] = json.RawMessage(`{}`)
			}
		} else {
			if _, ok := capMap["code-server"]; ok {
				return &CapabilityConflictError{FlatField: "codeServerEnabled", MapPath: "capabilities.code-server"}
			}
			delete(capMap, "code-server")
		}
	}
	if req.CodeServerHost != nil {
		host := *req.CodeServerHost
		if err := mergeSurfaceHostStrict(capMap, "code-server", "ide", host); err != nil {
			return err
		}
	}

	// Terminal
	if req.OpencodeTerminalEnabled != nil {
		if *req.OpencodeTerminalEnabled {
			if _, ok := capMap["terminal"]; !ok {
				capMap["terminal"] = json.RawMessage(`{}`)
			}
		} else {
			if _, ok := capMap["terminal"]; ok {
				return &CapabilityConflictError{FlatField: "opencodeTerminalEnabled", MapPath: "capabilities.terminal"}
			}
			delete(capMap, "terminal")
		}
	}
	if req.OpencodeTerminalHost != nil {
		host := *req.OpencodeTerminalHost
		if err := mergeSurfaceHostStrict(capMap, "terminal", "tty", host); err != nil {
			return err
		}
	}

	// Buildkit
	if req.BuildkitEnabled != nil {
		if *req.BuildkitEnabled {
			if _, ok := capMap["buildkit"]; !ok {
				capMap["buildkit"] = json.RawMessage(`{}`)
			}
		} else {
			if _, ok := capMap["buildkit"]; ok {
				return &CapabilityConflictError{FlatField: "buildkitEnabled", MapPath: "capabilities.buildkit"}
			}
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
			if _, ok := capMap["registry"]; ok {
				return &CapabilityConflictError{FlatField: "registryEnabled", MapPath: "capabilities.registry"}
			}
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
			if _, ok := capMap["k8s-sandbox"]; ok {
				return &CapabilityConflictError{FlatField: "k8sSandboxEnabled", MapPath: "capabilities.k8s-sandbox"}
			}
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
			if _, ok := capMap["k8s-awareness"]; ok {
				return &CapabilityConflictError{FlatField: "k8sAwarenessEnabled", MapPath: "capabilities.k8s-awareness"}
			}
			delete(capMap, "k8s-awareness")
		}
	}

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
	var existing, incoming map[string]any
	if err := json.Unmarshal(existingRaw, &existing); err != nil {
		return fmt.Errorf("capabilities.%s: invalid existing JSON", id)
	}
	if err := json.Unmarshal(newRaw, &incoming); err != nil {
		return fmt.Errorf("capabilities.%s: invalid JSON", id)
	}
	if existing == nil {
		existing = map[string]any{}
	}
	deepMergeSettings(existing, incoming)
	merged, err := json.Marshal(existing)
	if err != nil {
		return fmt.Errorf("capabilities.%s: %w", id, err)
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
		if err := validateCapabilitySettingsFromInfo(id, raw, info); err != nil {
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
		for _, k := range slices.Sorted(maps.Keys(surface)) {
			switch k {
			case "external", "host", "password":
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
