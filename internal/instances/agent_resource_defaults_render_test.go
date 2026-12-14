package instances

import (
	"context"
	"testing"

	k8sfake "k8s.io/client-go/kubernetes/fake"
)

func TestAgentResourceDefaultsMergeAtRenderTime(t *testing.T) {
	p := seededDefinitions(t)
	settings := NewAgentSettingsStore(k8sfake.NewSimpleClientset(), "agenthive")
	settings.SetDefinitionClient(p.definitionClient)
	p.agentSettings = settings
	ctx := context.Background()
	if err := settings.SetDefinitionResourceDefaults(ctx, AgentOpenCode, AgentDefinitionResources{RequestsCPU: "500m", LimitsCPU: "2"}); err != nil {
		t.Fatal(err)
	}

	values, err := p.buildAgentValues(ctx, StoredSpec{AgentType: AgentOpenCode, ResourceRequestsCPU: "750m", ResourceRequestsMemory: "1Gi", ResourceLimitsMemory: "3Gi"})
	if err != nil {
		t.Fatal(err)
	}
	resources := values["resources"].(map[string]interface{})
	requests := resources["requests"].(map[string]interface{})
	limits := resources["limits"].(map[string]interface{})
	for field, want := range map[string]string{"cpu": "750m", "memory": "1Gi"} {
		if requests[field] != want {
			t.Errorf("requests.%s=%q, want %q", field, requests[field], want)
		}
	}
	for field, want := range map[string]string{"cpu": "2", "memory": "3Gi"} {
		if limits[field] != want {
			t.Errorf("limits.%s=%q, want %q", field, limits[field], want)
		}
	}

	values, err = p.buildAgentValues(ctx, StoredSpec{AgentType: AgentOpenCode})
	if err != nil {
		t.Fatal(err)
	}
	limits = values["resources"].(map[string]interface{})["limits"].(map[string]interface{})
	if _, ok := limits["cpu"]; !ok {
		t.Fatal("CPU limit should be supplied by fleet settings")
	}
	if err := settings.SetDefinitionResourceDefaults(ctx, AgentClaude, AgentDefinitionResources{}); err != nil {
		t.Fatal(err)
	}
	values, err = p.buildAgentValues(ctx, StoredSpec{AgentType: AgentClaude})
	if err != nil {
		t.Fatal(err)
	}
	limits = values["resources"].(map[string]interface{})["limits"].(map[string]interface{})
	if _, ok := limits["cpu"]; ok {
		t.Fatal("unset CPU limit must stay absent")
	}
}

func TestAgentResourceFingerprintTracksEffectiveValues(t *testing.T) {
	settingsA := map[string]AgentDefinitionSettings{}
	settingsB := map[string]AgentDefinitionSettings{"opencode": {Resources: AgentDefinitionResources{RequestsCPU: "500m"}}}
	base := renderHashes(StoredSpec{AgentType: AgentOpenCode}, renderInputs{agentDefinitionSettings: settingsA})
	changed := renderHashes(StoredSpec{AgentType: AgentOpenCode}, renderInputs{agentDefinitionSettings: settingsB})
	if base["agentResources"] == changed["agentResources"] {
		t.Fatal("fleet resource change did not change the definition's effective resource fingerprint")
	}
	if reasons := ComputeUpdateReasons(&RenderedWith{HarnessHashes: base}, "chart", changed); len(reasons) != 1 || reasons[0] != "agent resources" {
		t.Fatalf("recorded effective resource change reasons = %v", reasons)
	}
	preFingerprint := make(map[string]string, len(base))
	for key, value := range base {
		if key != "agentResources" {
			preFingerprint[key] = value
		}
	}
	if reasons := ComputeUpdateReasons(&RenderedWith{HarnessHashes: preFingerprint}, "chart", changed); len(reasons) != 0 {
		t.Fatalf("pre-fingerprint agent reasons = %v", reasons)
	}

	unrelated := renderHashes(StoredSpec{AgentType: AgentClaude}, renderInputs{agentDefinitionSettings: settingsA})
	unrelatedChanged := renderHashes(StoredSpec{AgentType: AgentClaude}, renderInputs{agentDefinitionSettings: settingsB})
	if unrelated["agentResources"] != unrelatedChanged["agentResources"] {
		t.Fatal("another definition's resource setting changed this agent's fingerprint")
	}

	overridden := StoredSpec{AgentType: AgentOpenCode, ResourceRequestsCPU: "500m", ResourceRequestsMemory: "512Mi", ResourceLimitsMemory: "2Gi"}
	withSetting := renderHashes(overridden, renderInputs{agentDefinitionSettings: settingsB})
	withoutSetting := renderHashes(overridden, renderInputs{agentDefinitionSettings: settingsA})
	if withSetting["agentResources"] != withoutSetting["agentResources"] {
		t.Fatal("fleet setting changed an agent that overrides every effective resource field")
	}
	if reasons := ComputeUpdateReasons(&RenderedWith{HarnessHashes: withoutSetting}, "chart", withSetting); len(reasons) != 0 {
		t.Fatalf("fleet setting changed update reasons for agent with explicit overrides: %v", reasons)
	}
}
