package instances

import (
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

// TestAgentDefinitionChangeMarksAgentBehind: a definition change that reaches
// the pod adds an "agent definition changed" update reason; a catalog-only
// change (display name, summary) doesn't.
func TestAgentDefinitionChangeMarksAgentBehind(t *testing.T) {
	seed := *builtInSeedSpec(AgentClaude)
	current := seed
	lookup := func(at AgentType) *v1alpha1.AgentDefinitionSpec {
		if at == AgentClaude {
			s := current
			return &s
		}
		return nil
	}
	definitionLookup.Store(&lookup)
	t.Cleanup(func() { definitionLookup.Store(nil) })

	spec := StoredSpec{AgentType: AgentClaude, Mode: "persistent"}
	rendered := computeRenderedWith(spec, renderInputs{})
	if rendered.HarnessHashes["agentDefinition"] == "" {
		t.Fatal("no agentDefinition hash recorded")
	}
	reasons := func() []string {
		return ComputeUpdateReasons(rendered, rendered.ChartHash, computeRenderedWith(spec, renderInputs{}).HarnessHashes)
	}
	current.DisplayName, current.Summary = "Renamed", "Another summary"
	if got := reasons(); len(got) != 0 {
		t.Fatalf("catalog-only change marked the agent behind: %v", got)
	}
	current.Interactive.Wake = &v1alpha1.AgentInteractiveWakeSpec{SessionEnv: "CLAUDE_CODE_SESSION_ID", Check: []string{"check"}, Resume: []string{"resume"}}
	if got := reasons(); len(got) != 0 {
		t.Fatalf("wake policy marked an agent without Chat behind: %v", got)
	}
	current.Install = v1alpha1.AgentInstallSpec{Image: "node:24-alpine"}
	if got := reasons(); len(got) != 1 || got[0] != "agent definition changed" {
		t.Fatalf("install change reasons = %v, want [agent definition changed]", got)
	}
}
