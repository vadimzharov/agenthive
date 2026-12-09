package instances

import (
	"context"
	"fmt"
)

// renderedCodexConfigTOML renders the Codex seed's /etc/codex/config.toml
// through buildAgentValues, the path the provisioner uses since #639.
func renderedCodexConfigTOML(spec StoredSpec) (string, error) {
	spec.AgentType = AgentCodex
	values, err := (&Provisioner{}).buildAgentValues(context.Background(), spec)
	if err != nil {
		return "", err
	}
	for _, f := range values["files"].([]map[string]interface{}) {
		if f["path"] == "/etc/codex/config.toml" {
			content, _ := f["content"].(string)
			return content, nil
		}
	}
	return "", fmt.Errorf("codex seed has no /etc/codex/config.toml")
}
