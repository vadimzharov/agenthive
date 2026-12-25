package instances

import (
	"context"
	"encoding/json"
	"testing"

	"k8s.io/client-go/kubernetes/fake"
)

func TestHelperAgentReason(t *testing.T) {
	base := StoredSpec{AgentType: AgentOpenCode, Capabilities: map[string]json.RawMessage{"agenthive-docs": json.RawMessage(`{}`)}}
	for _, tc := range []struct {
		name string
		spec StoredSpec
		want string
	}{
		{"opencode", base, ""},
		{"claude", withAgentType(base, AgentClaude), ""},
		{"codex", withAgentType(base, AgentCodex), ""},
		{"pi", withAgentType(base, AgentType("pi")), ""},
		{"custom", withAgentType(base, AgentType("custom")), "unsupported_agent_type"},
		{"task", withMode(base, "task"), "not_persistent"},
		{"docs_missing", StoredSpec{AgentType: AgentCodex}, "agenthive_docs_required"},
		{"access", withCapability(base, "agenthive-access"), "agenthive_access_enabled"},
		{"sandbox", withSandbox(base), "kubernetes_sandbox_enabled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := HelperAgentReason(tc.spec); got != tc.want {
				t.Fatalf("reason = %q, want %q", got, tc.want)
			}
		})
	}
}

func withAgentType(spec StoredSpec, typ AgentType) StoredSpec { spec.AgentType = typ; return spec }
func withMode(spec StoredSpec, mode string) StoredSpec        { spec.Mode = mode; return spec }
func withCapability(spec StoredSpec, name string) StoredSpec {
	capabilities := make(map[string]json.RawMessage, len(spec.Capabilities)+1)
	for key, value := range spec.Capabilities {
		capabilities[key] = value
	}
	capabilities[name] = json.RawMessage(`{}`)
	spec.Capabilities = capabilities
	return spec
}
func withSandbox(spec StoredSpec) StoredSpec { spec.K8sSandboxEnabled = true; return spec }

func TestHelperAgentIDSetting(t *testing.T) {
	settings := NewAgentSettingsStore(fake.NewSimpleClientset(), "settings-test")
	ctx := context.Background()
	if got, err := settings.GetHelperAgentID(ctx); err != nil || got != "" {
		t.Fatalf("initial helper ID = %q, %v", got, err)
	}
	if err := settings.SetHelperAgentID(ctx, " agent-id "); err != nil {
		t.Fatal(err)
	}
	if got, err := settings.GetHelperAgentID(ctx); err != nil || got != "agent-id" {
		t.Fatalf("saved helper ID = %q, %v", got, err)
	}
	if err := settings.SetHelperAgentID(ctx, " "); err != nil {
		t.Fatal(err)
	}
	if got, err := settings.GetHelperAgentID(ctx); err != nil || got != "" {
		t.Fatalf("disabled helper ID = %q, %v", got, err)
	}
}
