package instances

import (
	"fmt"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

// Adapter renders files whose content is maintained by agent-specific legacy
// configuration logic.
type Adapter interface {
	RenderFiles(spec StoredSpec, files []v1alpha1.AgentFileSpec) (map[string]string, error)
}

type taskOutputAdapter interface {
	TaskOutput() string
}

type opencodeAdapter struct{}

func (opencodeAdapter) TaskOutput() string { return openCodeProjectAwk }

func (opencodeAdapter) RenderFiles(spec StoredSpec, files []v1alpha1.AgentFileSpec) (map[string]string, error) {
	content, _, err := mergeOpencodeConfig(spec)
	if err != nil {
		return nil, fmt.Errorf("building opencode.json: %w", err)
	}
	out := make(map[string]string, len(files))
	for _, file := range files {
		out[file.Path] = content
	}
	return out, nil
}

func adapterFor(name string) Adapter {
	if name == "opencode" {
		return opencodeAdapter{}
	}
	return nil
}
