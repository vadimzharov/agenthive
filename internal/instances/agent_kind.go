package instances

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	k8syaml "sigs.k8s.io/yaml"
)

// definitionLookup resolves an agent type to its AgentDefinition spec through
// the Provisioner's definition cache (installed by SetDefinitionClient).
// Missing or invalid definitions, and code with no Provisioner (tests), fall
// back to the embedded built-in seeds -- the same rule as buildAgentValues.
var definitionLookup atomic.Pointer[func(AgentType) *v1alpha1.AgentDefinitionSpec]

var (
	seedSpecsOnce sync.Once
	seedSpecs     map[AgentType]*v1alpha1.AgentDefinitionSpec
)

func builtInSeedSpec(t AgentType) *v1alpha1.AgentDefinitionSpec {
	seedSpecsOnce.Do(func() {
		seedSpecs = map[AgentType]*v1alpha1.AgentDefinitionSpec{}
		for _, seed := range agentseeds.Seeds() {
			var d v1alpha1.AgentDefinition
			if err := k8syaml.Unmarshal([]byte(seed.YAML), &d); err == nil {
				spec := d.Spec
				seedSpecs[AgentType(seed.ID)] = &spec
			}
		}
	})
	return seedSpecs[t]
}

// agentSpecFor returns the definition spec for an agent type, or nil for an
// unknown type. An empty type is opencode (records from before agentType).
func agentSpecFor(t AgentType) *v1alpha1.AgentDefinitionSpec {
	if t == "" {
		t = AgentOpenCode
	}
	if f := definitionLookup.Load(); f != nil {
		if spec := (*f)(t); spec != nil {
			return spec
		}
	}
	return builtInSeedSpec(t)
}

// isTerminalAgent reports whether the agent's main UI is its terminal (ttyd +
// tmux, e.g. Claude Code and Codex) rather than a web UI of its own
// (opencode). The terminal capability is built in and always on for these.
func isTerminalAgent(t AgentType) bool {
	spec := agentSpecFor(t)
	return spec == nil || spec.Interactive == nil || spec.Interactive.Web == nil
}

// agentHasOptionalTerminal reports whether a web agent can also run the
// optional ttyd terminal next to its web UI (opencode's opencodeTerminal).
func agentHasOptionalTerminal(t AgentType) bool {
	spec := agentSpecFor(t)
	return spec != nil && spec.Interactive != nil && spec.Interactive.Web != nil && spec.Interactive.Web.Terminal != nil
}

func installDefinitionLookup(p *Provisioner) {
	lookup := func(t AgentType) *v1alpha1.AgentDefinitionSpec {
		if d, ok := p.validAgentDefinition(context.Background(), t); ok {
			return &d.Spec
		}
		return nil
	}
	definitionLookup.Store(&lookup)
}
