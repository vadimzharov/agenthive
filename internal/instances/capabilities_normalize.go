package instances

import (
	"encoding/json"
)

// normalizeCapabilities makes the flat capability fields on spec derived
// from the capabilities map. If spec.Capabilities is nil it builds the map
// from the existing flat fields (legacy instances). Otherwise it recomputes
// the flat aliases from the map so the two views always agree.
//
// The flat fields are kept in sync for backward compatibility with clients
// and code paths that still read them directly.
func normalizeCapabilities(spec *StoredSpec) {
	if spec.Capabilities == nil {
		spec.Capabilities = buildCapabilitiesMap(spec)
		return
	}
	specFromMap(spec)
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

	if spec.OpencodeTerminalEnabled {
		v, _ := json.Marshal(map[string]string{"host": spec.OpencodeTerminalHost})
		m["terminal"] = v
	}

	if spec.BrowserEnabled {
		v, _ := json.Marshal(map[string]string{"host": spec.BrowserHost})
		m["browser"] = v
	}

	if spec.CodeServerEnabled {
		v, _ := json.Marshal(map[string]string{"host": spec.CodeServerHost})
		m["code-server"] = v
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
	spec.OpencodeTerminalEnabled = false
	spec.BrowserEnabled = false
	spec.CodeServerEnabled = false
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
			spec.OpencodeTerminalEnabled = true
			if h, ok := obj["host"]; ok {
				_ = json.Unmarshal(h, &spec.OpencodeTerminalHost)
			}
		case "browser":
			spec.BrowserEnabled = true
			if h, ok := obj["host"]; ok {
				_ = json.Unmarshal(h, &spec.BrowserHost)
			}
		case "code-server":
			spec.CodeServerEnabled = true
			if h, ok := obj["host"]; ok {
				_ = json.Unmarshal(h, &spec.CodeServerHost)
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
