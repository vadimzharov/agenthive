package apiserver

import (
	"encoding/json"
	"fmt"
	"regexp"
)

const helperEditAgentDocs = "/docs/use/edit-agent/"
const helperAgentStartupDocs = "/docs/reference/troubleshooting/#an-agent-does-not-start-with-image-volume-delivery"

var helperAgentPageIdentifier = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

func agentPageExtraDocs(fields []helperContextField) string {
	for _, field := range fields {
		if field.Label == "State" && (field.Value == "provisioning" || field.Value == "degraded") {
			return helperAgentStartupDocs
		}
	}
	return helperEditAgentDocs
}

var helperAgentPageFields = map[string]func(string) bool{
	"Agent type":              helperAgentPageIdentifier.MatchString, // admins can add agent types
	"Mode":                    oneOfHelperValues("persistent", "task"),
	"Toolbox delivery":        oneOfHelperValues("copy", "image-volume"),
	"State":                   oneOfHelperValues("provisioning", "running", "degraded", "deleting", "updating", "stopping", "stopped", "starting", "backing-up", "restoring", "not-deployed", "unknown", "succeeded", "failed", "on-hold"),
	"Open tab":                oneOfHelperValues("output", "workspace", "status", "metrics", "network", "tasks", "terminal", "shell", "files", "browser", "ide", "extension"),
	"Child agent":             oneOfHelperValues("yes", "no"),
	"Network mode":            oneOfHelperValues("open", "restricted"),
	"Edit available":          oneOfHelperValues("yes", "no"),
	"On hold after a restore": oneOfHelperValues("yes", "no"),
	"Capabilities enabled":    validHelperAgentPageIdentifiers,
	"Network presets":         validHelperAgentPageIdentifiers,
}

func oneOfHelperValues(values ...string) func(string) bool {
	allowed := make(map[string]struct{}, len(values))
	for _, value := range values {
		allowed[value] = struct{}{}
	}
	return func(value string) bool {
		_, ok := allowed[value]
		return ok
	}
}

func validHelperAgentPageIdentifiers(value string) bool {
	var identifiers []string
	if err := json.Unmarshal([]byte(value), &identifiers); err != nil || len(identifiers) > 64 {
		return false
	}
	for _, identifier := range identifiers {
		if len(identifier) > 63 || !helperAgentPageIdentifier.MatchString(identifier) {
			return false
		}
	}
	return true
}

func validateAgentPageHelperFields(fields []helperContextField) error {
	seen := make(map[string]struct{}, len(fields))
	for _, field := range fields {
		validate, known := helperAgentPageFields[field.Label]
		if !known {
			return fmt.Errorf("unknown agent page context field %q", field.Label)
		}
		if _, duplicate := seen[field.Label]; duplicate {
			return fmt.Errorf("duplicate agent page context field %q", field.Label)
		}
		seen[field.Label] = struct{}{}
		if len(field.Value) > 2048 || !validate(field.Value) {
			return fmt.Errorf("invalid value for agent page context field %q", field.Label)
		}
	}
	if _, hasMode := seen["Network mode"]; hasMode {
		if _, hasPresets := seen["Network presets"]; !hasPresets {
			return fmt.Errorf("network presets are required when network mode is included")
		}
	}
	if _, hasPresets := seen["Network presets"]; hasPresets {
		if _, hasMode := seen["Network mode"]; !hasMode {
			return fmt.Errorf("network mode is required when network presets are included")
		}
	}
	return nil
}
