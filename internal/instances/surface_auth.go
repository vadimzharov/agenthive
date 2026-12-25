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
	External   bool
	Host       string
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
	if spec == nil || spec.Capabilities == nil {
		return
	}
	copied := false
	for _, capability := range []struct{ id, key string }{{"terminal", "tty"}, {"browser", "web"}} {
		var settings map[string]json.RawMessage
		if json.Unmarshal(spec.Capabilities[capability.id], &settings) != nil {
			continue
		}
		var surface map[string]json.RawMessage
		if json.Unmarshal(settings[capability.key], &surface) != nil {
			continue
		}
		var external bool
		if json.Unmarshal(surface["external"], &external) != nil || !external {
			continue
		}
		if len(surface["auth"]) == 0 {
			if !copied {
				spec.Capabilities = maps.Clone(spec.Capabilities)
				copied = true
			}
			surface["auth"] = json.RawMessage(`"password"`)
			settings[capability.key], _ = json.Marshal(surface)
			spec.Capabilities[capability.id], _ = json.Marshal(settings)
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
			if !((capability == "terminal" && key == "tty") || (capability == "browser" && key == "web")) {
				continue
			}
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
	return !isTerminalAgent(spec.AgentType) || !hasAgentHiveProtectedSurface(spec, "terminal", "tty")
}
