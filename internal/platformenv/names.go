// Package platformenv defines environment variable names owned by AgentHive.
package platformenv

var names = map[string]struct{}{
	"AGENTHIVE_AGENT_NAME":                     {},
	"AGENTHIVE_AGENT_TYPE":                     {},
	"AGENTHIVE_UPLOADS_DIR":                    {},
	"AGENTHIVE_URL":                            {},
	"AGENTHIVE_API_KEY":                        {},
	"AGENTHIVE_INSTANCE_ID":                    {},
	"AGENTHIVE_CA_FILE":                        {},
	"AGENTHIVE_PATH":                           {},
	"AGENTHIVE_BUILDKIT_ENABLED":               {},
	"AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS": {},
}

// IsManaged reports whether name is reserved for AgentHive's platform env.
func IsManaged(name string) bool {
	_, ok := names[name]
	return ok
}

// Names returns the platform-managed variable names in stable order.
func Names() []string {
	return []string{
		"AGENTHIVE_AGENT_NAME", "AGENTHIVE_AGENT_TYPE", "AGENTHIVE_UPLOADS_DIR",
		"AGENTHIVE_URL", "AGENTHIVE_API_KEY", "AGENTHIVE_INSTANCE_ID",
		"AGENTHIVE_CA_FILE", "AGENTHIVE_PATH", "AGENTHIVE_BUILDKIT_ENABLED",
		"AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS",
	}
}
