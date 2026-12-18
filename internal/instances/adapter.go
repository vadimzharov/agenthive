package instances

import "github.com/vadimzharov/agenthive/api/v1alpha1"

// Adapter renders files whose content is maintained by agent-specific legacy
// configuration logic.
type Adapter interface {
	RenderFiles(spec StoredSpec, files []v1alpha1.AgentFileSpec) (map[string]string, error)
}

// taskOutputAdapter turns an agent CLI's machine-readable task output into
// the readable task log (output: adapter in the definition's task block).
// TaskArgs are the CLI arguments that make it emit that format.
type taskOutputAdapter interface {
	TaskOutputCommand(sessionFile string) string
	TaskArgs() []string
}

type opencodeAdapter struct{}

func (opencodeAdapter) TaskOutputCommand(sessionFile string) string {
	return "awk -v sidfile=" + sessionFile + " " + shellQuote(openCodeProjectAwk)
}

// TaskArgs: opencode streams JSON events for the projection; the seed's own
// task command stays plain (task agents print text).
func (opencodeAdapter) TaskArgs() []string { return []string{"--format", "json"} }

func (opencodeAdapter) RenderFiles(spec StoredSpec, files []v1alpha1.AgentFileSpec) (map[string]string, error) {
	out := make(map[string]string, len(files))
	for _, file := range files {
		out[file.Path] = spec.OpencodeConfigJSON
	}
	return out, nil
}

func adapterFor(name string) Adapter {
	if name == "opencode" {
		return opencodeAdapter{}
	}
	if name == "claude" {
		return claudeAdapter{}
	}
	return nil
}
