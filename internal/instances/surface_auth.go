package instances

import (
	"encoding/json"
)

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
