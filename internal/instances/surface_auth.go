package instances

import (
	"encoding/json"
)

// agentMainHostRouteEnabled keeps the direct route for agents whose main URL
// is a web UI. For terminal-first agents, AgentHive owns the host route when
// the terminal capability uses AgentHive sign-in.
func agentMainHostRouteEnabled(spec StoredSpec) bool {
	return !isTerminalAgent(spec.AgentType) || !surfaceUsesAgentHiveAuth(spec, "terminal", "tty")
}

func surfaceUsesAgentHiveAuth(spec StoredSpec, capability, key string) bool {
	raw, ok := spec.Capabilities[capability]
	if !ok {
		return false
	}
	var settings map[string]map[string]json.RawMessage
	if json.Unmarshal(raw, &settings) != nil {
		return false
	}
	var part struct {
		Auth string `json:"auth"`
	}
	if json.Unmarshal(settings[key]["auth"], &part.Auth) != nil {
		return false
	}
	return part.Auth == "agenthive"
}
