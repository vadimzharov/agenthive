package instances

import (
	"encoding/json"
	"maps"
)

// SurfaceAuthPart describes a built-in external surface protected by
// AgentHive sign-in. Malformed sibling values do not hide a valid protected
// part in the same capability settings object.
type SurfaceAuthPart struct {
	Capability string
	Key        string
	AgentType  string
	External   bool
	Host       string
}

// SurfacePartName returns the stable route and token part for a capability
// surface. Built-in names remain unchanged for existing sessions.
func SurfacePartName(capability, key string) string {
	if capability == "terminal" && key == "tty" {
		return "terminal"
	}
	if capability == "browser" && key == "web" {
		return "browser"
	}
	if capability == "agent" && key == "web-ui" {
		return "web-ui"
	}
	return "surfaces:" + capability + ":" + key
}

// SurfaceAuthDefaultIsPassword keeps upgraded installs on Password when any
// persisted AgentHive data predates initialization of the new default.
func SurfaceAuthDefaultIsPassword(hasAgents, hasSettings, hasDefinitions bool) bool {
	return hasAgents || hasSettings || hasDefinitions
}

// DefaultSurfaceAuthModes makes the implicit Password mode explicit on API
// responses for built-in URLs, without changing stored capability settings.
// Instances from List can share their Capabilities map with concurrent
// requests, so the defaults go into a copy: writing to a shared map aborts
// the whole process (#1273).
func DefaultSurfaceAuthModes(spec *StoredSpec) {
	if spec == nil {
		return
	}
	copied := false
	if spec.IngressHost != "" && !isTerminalAgent(spec.AgentType) && spec.IngressAuth == "" {
		spec.IngressAuth = "password"
	}
	if spec.Capabilities == nil {
		return
	}
	for id, rawCapability := range spec.Capabilities {
		var settings map[string]json.RawMessage
		if json.Unmarshal(rawCapability, &settings) != nil {
			continue
		}
		changed := false
		for key, rawSurface := range settings {
			var surface map[string]json.RawMessage
			if json.Unmarshal(rawSurface, &surface) != nil {
				continue
			}
			var external bool
			if json.Unmarshal(surface["external"], &external) != nil || !external || len(surface["auth"]) > 0 {
				continue
			}
			if !copied {
				spec.Capabilities = maps.Clone(spec.Capabilities)
				copied = true
			}
			surface["auth"] = json.RawMessage(`"password"`)
			settings[key], _ = json.Marshal(surface)
			changed = true
		}
		if changed {
			spec.Capabilities[id], _ = json.Marshal(settings)
		}
	}
}

// AgentHiveProtectedSurfaces returns every readable built-in surface whose
// stored auth setting is "agenthive".
func AgentHiveProtectedSurfaces(spec StoredSpec) []SurfaceAuthPart {
	var protected []SurfaceAuthPart
	for capability, raw := range spec.Capabilities {
		var settings map[string]json.RawMessage
		if json.Unmarshal(raw, &settings) != nil {
			continue
		}
		for key, rawPart := range settings {
			var fields map[string]json.RawMessage
			if json.Unmarshal(rawPart, &fields) != nil {
				continue
			}
			var auth string
			if json.Unmarshal(fields["auth"], &auth) != nil || auth != "agenthive" {
				continue
			}
			part := SurfaceAuthPart{Capability: capability, Key: key}
			_ = json.Unmarshal(fields["external"], &part.External)
			_ = json.Unmarshal(fields["host"], &part.Host)
			protected = append(protected, part)
		}
	}
	if spec.Mode != "task" && spec.IngressHost != "" && spec.IngressAuth == "agenthive" {
		protected = append(protected, SurfaceAuthPart{Capability: "agent", Key: "web-ui", AgentType: string(spec.AgentType), External: true, Host: spec.IngressHost})
	}
	return protected
}

func hasAgentHiveProtectedSurface(spec StoredSpec, capability, key string) bool {
	for _, part := range AgentHiveProtectedSurfaces(spec) {
		if part.Capability == capability && part.Key == key {
			return true
		}
	}
	return false
}

// agentMainHostRouteEnabled keeps the direct route for agents whose main URL
// is a web UI. For terminal-first agents, AgentHive owns the host route when
// the terminal capability uses AgentHive sign-in.
func agentMainHostRouteEnabled(spec StoredSpec) bool {
	protectedWebUI := false
	for _, part := range AgentHiveProtectedSurfaces(spec) {
		if part.Capability == "agent" && part.Key == "web-ui" {
			protectedWebUI = true
			break
		}
	}
	return !protectedWebUI && (!isTerminalAgent(spec.AgentType) || !hasAgentHiveProtectedSurface(spec, "terminal", "tty"))
}
