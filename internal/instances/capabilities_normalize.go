package instances

import (
	"encoding/json"
	"fmt"
)

// registryCredentialIDsFromCapabilities adapts the public capability map to
// the credential resolver's internal field while preserving omitted vs empty.
func registryCredentialIDsFromCapabilities(capabilities map[string]json.RawMessage) ([]string, bool, error) {
	raw, ok := capabilities["buildkit"]
	if !ok {
		return nil, false, nil
	}
	var buildkit map[string]json.RawMessage
	if err := json.Unmarshal(raw, &buildkit); err != nil {
		return nil, false, fmt.Errorf("capabilities.buildkit must be an object")
	}
	credentials, ok := buildkit["registryCredentialIds"]
	if !ok {
		return nil, false, nil
	}
	var ids []string
	if err := json.Unmarshal(credentials, &ids); err != nil || ids == nil {
		return nil, false, fmt.Errorf("capabilities.buildkit.registryCredentialIds must be an array of strings")
	}
	return ids, true, nil
}

// TemplateCredentialIDs returns the credential IDs explicitly referenced by a
// create request, including the BuildKit capability's registry credentials.
func TemplateCredentialIDs(req CreateRequest) []string {
	ids := append([]string{}, req.EnvCredentialIDs...)
	ids = append(ids, req.DockerConfigCredentialIDs...)
	ids = append(ids, req.FileCredentialIDs...)
	if req.SSHCredentialID != "" {
		ids = append(ids, req.SSHCredentialID)
	}
	if registry, _, err := registryCredentialIDsFromCapabilities(req.Capabilities); err == nil {
		ids = append(ids, registry...)
	}
	return ids
}

// setRegistryCredentialIDs keeps IDs resolved from dockerConfigCredentialNames
// in the canonical buildkit capability so normalization cannot discard them.
func setRegistryCredentialIDs(capabilities map[string]json.RawMessage, ids []string) error {
	if capabilities == nil {
		return fmt.Errorf("capabilities map is required to attach buildkit credentials")
	}
	var buildkit map[string]json.RawMessage
	if raw := capabilities["buildkit"]; len(raw) != 0 {
		if err := json.Unmarshal(raw, &buildkit); err != nil || buildkit == nil {
			return fmt.Errorf("capabilities.buildkit must be an object")
		}
	} else {
		buildkit = map[string]json.RawMessage{}
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	buildkit["registryCredentialIds"] = raw
	encoded, err := json.Marshal(buildkit)
	if err != nil {
		return err
	}
	capabilities["buildkit"] = encoded
	return nil
}

// normalizeCapabilities makes the flat capability fields on spec derived
// from the capabilities map. If spec.Capabilities is nil it builds the map
// from the existing flat fields (legacy instances). Otherwise it recomputes
// the flat aliases from the map so the two views always agree.
//
// The flat fields are kept in sync for backward compatibility with clients
// and code paths that still read them directly.
func normalizeCapabilities(spec *StoredSpec) {
	// Persistence guard (#339): a surface password is write-only and is
	// never stored in spec.capabilities, whatever path built the map.
	stripSurfacePasswords(spec.Capabilities)
	stripResolvedToolboxImage(spec.Capabilities)
	if spec.Capabilities == nil {
		spec.Capabilities = buildCapabilitiesMap(spec)
		return
	}
	specFromMap(spec)
	// Claude/Codex: terminal is always-on and synthesized from ingressHost.
	// Ensure the map always contains a terminal entry derived from IngressHost.
	if isTerminalAgent(spec.AgentType) && spec.Capabilities["terminal"] == nil {
		spec.Capabilities["terminal"] = marshalSurfaceCapability("tty", spec.IngressHost)
	}
}

// stripResolvedToolboxImage removes the write-time catalog label from agent
// capabilities. Instances store only the resolved toolbox repository/tag.
func stripResolvedToolboxImage(capabilities map[string]json.RawMessage) {
	raw, ok := capabilities["toolbox"]
	if !ok {
		return
	}
	var settings map[string]json.RawMessage
	if json.Unmarshal(raw, &settings) != nil || len(settings["image"]) == 0 {
		return
	}
	delete(settings, "image")
	if clean, err := json.Marshal(settings); err == nil {
		capabilities["toolbox"] = clean
	}
}

// buildCapabilitiesMap creates a capabilities map from the flat fields.
func buildCapabilitiesMap(spec *StoredSpec) map[string]json.RawMessage {
	m := make(map[string]json.RawMessage)

	if !spec.ToolboxDisabled {
		delivery := spec.ToolsDeliveryMode
		if delivery == "" {
			delivery = "copy"
		}
		v, _ := json.Marshal(map[string]string{"delivery": delivery})
		m["toolbox"] = v
	}

	if spec.OpencodeTerminalEnabled && !isTerminalAgent(spec.AgentType) {
		m["terminal"] = marshalSurfaceCapability("tty", spec.OpencodeTerminalHost)
	}

	// Claude/Codex: terminal is always-on; emit it from ingressHost.
	if isTerminalAgent(spec.AgentType) {
		m["terminal"] = marshalSurfaceCapability("tty", spec.IngressHost)
	}

	if spec.BrowserEnabled {
		m["browser"] = marshalSurfaceCapability("web", spec.BrowserHost)
	}

	if spec.BrowserHeadlessEnabled {
		m["browser-headless"] = json.RawMessage("{}")
	}

	if spec.CodeServerEnabled {
		m["code-server"] = marshalSurfaceCapability("ide", spec.CodeServerHost)
	}

	if spec.BuildkitEnabled {
		creds := spec.DockerConfigCredentialIDs
		obj := map[string]json.RawMessage{}
		if len(creds) > 0 {
			raw, _ := json.Marshal(creds)
			obj["registryCredentialIds"] = raw
		}
		v, _ := json.Marshal(obj)
		m["buildkit"] = v
	}

	if spec.RegistryEnabled {
		m["registry"] = json.RawMessage("{}")
	}

	if spec.K8sSandboxEnabled {
		m["k8s-sandbox"] = json.RawMessage("{}")
	}

	if spec.K8sAwarenessEnabled {
		m["k8s-awareness"] = json.RawMessage("{}")
	}

	if len(m) == 0 {
		return nil
	}
	return m
}

// specFromMap recomputes flat aliases from the capabilities map.
func specFromMap(spec *StoredSpec) {
	spec.ToolboxDisabled = true
	if spec.ToolsDeliveryMode == "" {
		spec.ToolsDeliveryMode = "copy"
	}
	spec.OpencodeTerminalEnabled = false
	spec.OpencodeTerminalHost = ""
	spec.BrowserEnabled = false
	spec.BrowserHost = ""
	spec.BrowserHeadlessEnabled = false
	spec.CodeServerEnabled = false
	spec.CodeServerHost = ""
	spec.BuildkitEnabled = false
	spec.RegistryEnabled = false
	spec.K8sSandboxEnabled = false
	spec.K8sAwarenessEnabled = false

	for id, raw := range spec.Capabilities {
		var obj map[string]json.RawMessage
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &obj)
		}

		switch id {
		case "toolbox":
			spec.ToolboxDisabled = false
			if d, ok := obj["delivery"]; ok {
				var s string
				_ = json.Unmarshal(d, &s)
				if s != "" {
					spec.ToolsDeliveryMode = s
				}
			}
		case "terminal":
			if isTerminalAgent(spec.AgentType) {
				// Explicitly reset opencode-only fields so a stale value
				// can never reach opencodeTerminalCapability.Validate.
				spec.OpencodeTerminalEnabled = false
				spec.OpencodeTerminalHost = ""
				if surface, ok := obj["tty"]; ok {
					var tty struct {
						External bool   `json:"external"`
						Host     string `json:"host"`
					}
					if json.Unmarshal(surface, &tty) == nil {
						if !tty.External {
							spec.IngressHost = ""
						} else if tty.Host != "" {
							spec.IngressHost = tty.Host
						}
					}
				}
			} else {
				spec.OpencodeTerminalEnabled = true
				if surface, ok := obj["tty"]; ok {
					spec.OpencodeTerminalHost = surfaceHostFromCapability(surface)
				}
			}
		case "browser":
			spec.BrowserEnabled = true
			if surface, ok := obj["web"]; ok {
				spec.BrowserHost = surfaceHostFromCapability(surface)
			}
		case "browser-headless":
			spec.BrowserHeadlessEnabled = true
		case "code-server":
			spec.CodeServerEnabled = true
			if surface, ok := obj["ide"]; ok {
				spec.CodeServerHost = surfaceHostFromCapability(surface)
			}
		case "buildkit":
			spec.BuildkitEnabled = true
			if c, ok := obj["registryCredentialIds"]; ok {
				_ = json.Unmarshal(c, &spec.DockerConfigCredentialIDs)
			}
		case "registry":
			spec.RegistryEnabled = true
		case "k8s-sandbox":
			spec.K8sSandboxEnabled = true
		case "k8s-awareness":
			spec.K8sAwarenessEnabled = true
		}
	}
}

func marshalSurfaceCapability(key, host string, previous ...json.RawMessage) json.RawMessage {
	surface := map[string]interface{}{"external": host != ""}
	if host != "" {
		surface["host"] = host
	}
	if len(previous) > 0 {
		var capability map[string]json.RawMessage
		var oldSurface map[string]json.RawMessage
		var auth string
		if json.Unmarshal(previous[0], &capability) == nil && json.Unmarshal(capability[key], &oldSurface) == nil && json.Unmarshal(oldSurface["auth"], &auth) == nil && (auth == "agenthive" || auth == "password") {
			surface["auth"] = auth
		}
	}
	value, _ := json.Marshal(map[string]interface{}{key: surface})
	return value
}

func surfaceHostFromCapability(raw json.RawMessage) string {
	var surface struct {
		External bool   `json:"external"`
		Host     string `json:"host"`
	}
	if err := json.Unmarshal(raw, &surface); err != nil {
		return ""
	}
	if !surface.External {
		return ""
	}
	return surface.Host
}

func capabilityToolboxDelivery(capabilities map[string]json.RawMessage) string {
	var toolbox struct {
		Delivery string `json:"delivery"`
	}
	_ = json.Unmarshal(capabilities["toolbox"], &toolbox)
	return toolbox.Delivery
}
