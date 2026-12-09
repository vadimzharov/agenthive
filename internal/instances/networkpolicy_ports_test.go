package instances

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

func seededAgentDefinition(t *testing.T, id string) *v1alpha1.AgentDefinition {
	t.Helper()
	for _, seed := range agentseeds.Seeds() {
		if seed.ID == id {
			var d v1alpha1.AgentDefinition
			if err := yaml.Unmarshal([]byte(seed.YAML), &d); err != nil {
				t.Fatal(err)
			}
			return &d
		}
	}
	t.Fatalf("missing agent seed %q", id)
	return nil
}

func seededCapability(t *testing.T, id string) v1alpha1.AgentCapability {
	t.Helper()
	for _, seed := range capabilityseeds.Seeds() {
		if seed.ID == id {
			var c v1alpha1.AgentCapability
			if err := yaml.Unmarshal([]byte(seed.YAML), &c); err != nil {
				t.Fatal(err)
			}
			return c
		}
	}
	t.Fatalf("missing capability seed %q", id)
	return v1alpha1.AgentCapability{}
}

func TestComputeExposedPortsFromSeeds(t *testing.T) {
	opencode := seededAgentDefinition(t, "opencode")
	claude := seededAgentDefinition(t, "claude")
	codeServer := seededCapability(t, "code-server")
	webShare := seededCapability(t, "web-share")
	all := map[string]v1alpha1.AgentCapability{"code-server": codeServer, "web-share": webShare, "browser": {}}
	tests := []struct {
		name       string
		spec       StoredSpec
		definition *v1alpha1.AgentDefinition
		caps       map[string]v1alpha1.AgentCapability
		want       []int32
	}{
		{"opencode browser", StoredSpec{AgentType: AgentOpenCode, Mode: "persistent"}, opencode, map[string]v1alpha1.AgentCapability{"browser": {}}, []int32{4096, 5800}},
		{"opencode terminal browser", StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", OpencodeTerminalEnabled: true}, opencode, map[string]v1alpha1.AgentCapability{"browser": {}}, []int32{4096, 5800, 7681}},
		{"claude minimum", StoredSpec{AgentType: AgentClaude, Mode: "persistent"}, claude, nil, []int32{7681}},
		{"all surfaces sorted and unique", StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", OpencodeTerminalEnabled: true}, opencode, all, []int32{4096, 5800, 7681, 8080, 8081}},
		{"task has no persistent service", StoredSpec{AgentType: AgentOpenCode, Mode: "task", OpencodeTerminalEnabled: true}, opencode, all, nil},
		{"custom unusual port", StoredSpec{AgentType: AgentClaude, Mode: "persistent"}, claude, map[string]v1alpha1.AgentCapability{"custom": {Spec: v1alpha1.AgentCapabilitySpec{Agent: &v1alpha1.AgentSpec{Surfaces: []v1alpha1.SurfaceSpec{{Key: "custom", Port: 9999}}}}}}, []int32{7681, 9999}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := computeExposedPorts(tt.spec, tt.definition, tt.caps)
			if len(got) != len(tt.want) {
				t.Fatalf("ports %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("ports %v, want %v", got, tt.want)
				}
			}
		})
	}
}

func TestComputeExposedPortsDeduplicatesCapabilityPorts(t *testing.T) {
	cap := v1alpha1.AgentCapability{Spec: v1alpha1.AgentCapabilitySpec{Agent: &v1alpha1.AgentSpec{Surfaces: []v1alpha1.SurfaceSpec{{Key: "a", Port: 9999}, {Key: "b", Port: 9999}}}}}
	got := computeExposedPorts(StoredSpec{AgentType: AgentClaude, Mode: "persistent"}, seededAgentDefinition(t, "claude"), map[string]v1alpha1.AgentCapability{"a": cap, "b": cap})
	if len(got) != 2 || got[0] != 7681 || got[1] != 9999 {
		t.Fatalf("ports %v, want [7681 9999]", got)
	}
}

func TestOpenPolicyUsesComputedPortsAndEmptyTaskPolicy(t *testing.T) {
	p, client := newTestProvisionerNP(t, "none", "open", "false", false)
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		spec StoredSpec
		want []int32
	}{
		{"agent", StoredSpec{Name: "agent", Namespace: "hive-agent", AgentType: AgentOpenCode, Mode: "persistent", Capabilities: map[string]json.RawMessage{"browser": json.RawMessage(`{"enabled":true}`)}}, []int32{4096, 5800}},
		{"task", StoredSpec{Name: "task", Namespace: "hive-task", AgentType: AgentOpenCode, Mode: "task"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := p.ensureNetworkPoliciesForSpec(ctx, tc.spec); err != nil {
				t.Fatal(err)
			}
			policy, err := client.NetworkingV1().NetworkPolicies(tc.spec.Namespace).Get(ctx, "allow-exposed-ports", metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			var got []int32
			for _, rule := range policy.Spec.Ingress {
				for _, port := range rule.Ports {
					if port.Port != nil {
						got = append(got, port.Port.IntVal)
					}
				}
			}
			if len(got) != len(tc.want) {
				t.Fatalf("policy ports %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("policy ports %v, want %v", got, tc.want)
				}
			}
		})
	}
}
