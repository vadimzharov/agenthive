package instances

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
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
	k8sAwareness := seededCapability(t, "k8s-awareness")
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
		{"k8s-awareness has no agent surfaces", StoredSpec{AgentType: AgentClaude, Mode: "persistent"}, claude, map[string]v1alpha1.AgentCapability{"k8s-awareness": k8sAwareness}, []int32{7681}},
		{"k8s-awareness with code-server and browser", StoredSpec{AgentType: AgentOpenCode, Mode: "persistent"}, opencode, map[string]v1alpha1.AgentCapability{"k8s-awareness": k8sAwareness, "code-server": codeServer, "browser": {}}, []int32{4096, 5800, 8080}},
		{"all surfaces sorted and unique", StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", OpencodeTerminalEnabled: true}, opencode, all, []int32{4096, 5800, 7681, 8080, 8081}},
		{"task has no persistent service", StoredSpec{AgentType: AgentOpenCode, Mode: "task", OpencodeTerminalEnabled: true}, opencode, all, nil},
		{"custom unusual port", StoredSpec{AgentType: AgentClaude, Mode: "persistent"}, claude, map[string]v1alpha1.AgentCapability{"custom": {Spec: v1alpha1.AgentCapabilitySpec{Agent: &v1alpha1.AgentSpec{Surfaces: []v1alpha1.SurfaceSpec{{Key: "custom", Port: 9999}}}}}}, []int32{7681, 9999}},
		{"custom capability without agent section", StoredSpec{AgentType: AgentClaude, Mode: "persistent"}, claude, map[string]v1alpha1.AgentCapability{"custom": {}}, []int32{7681}},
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
	k8sAwareness := seededCapability(t, "k8s-awareness")
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	capabilityClient := ctrlfake.NewClientBuilder().WithScheme(scheme).WithObjects(&k8sAwareness).Build()
	p.extensionRenderer = NewExtensionRenderer(capabilityClient, "agenthive")
	for _, tc := range []struct {
		name string
		spec StoredSpec
		want []int32
	}{
		{"agent", StoredSpec{Name: "agent", Namespace: "hive-agent", AgentType: AgentOpenCode, Mode: "persistent", Capabilities: map[string]json.RawMessage{"browser": json.RawMessage(`{"enabled":true}`)}}, []int32{4096, 5800}},
		{"k8s-awareness agent", StoredSpec{Name: "k8s-agent", Namespace: "hive-k8s", AgentType: AgentClaude, Mode: "persistent", Capabilities: map[string]json.RawMessage{"k8s-awareness": json.RawMessage(`{"enabled":true}`)}}, []int32{7681}},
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
			if tc.spec.Mode == "task" && len(policy.Spec.Ingress) != 0 {
				t.Fatalf("task policy unexpectedly has ingress rules: %+v", policy.Spec.Ingress)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("policy ports %v, want %v", got, tc.want)
				}
			}
		})
	}
}

func TestRestrictedAndCiliumPoliciesUseComputedPorts(t *testing.T) {
	p, client := newTestProvisionerNP(t, "local", "restricted-cilium", "true", true)
	ctx := context.Background()
	p.networkPolicySetting.Store(&NetworkPolicySetting{Mode: "restricted-cilium"})
	if err := p.ensureNetworkPoliciesRestrictedPorts(ctx, "hive-custom", "agent", []int32{7681, 9999}); err != nil {
		t.Fatal(err)
	}
	np, err := client.NetworkingV1().NetworkPolicies("hive-custom").Get(ctx, "allow-exposed-ports", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range np.Spec.Ingress {
		if len(rule.Ports) != 2 || rule.Ports[0].Port.IntVal != 7681 || rule.Ports[1].Port.IntVal != 9999 {
			t.Fatalf("restricted ingress ports: %+v", rule.Ports)
		}
	}
	obj, err := p.dyn.Resource(ciliumNetworkPolicyGVR).Namespace("hive-custom").Get(ctx, "allow-gateway-ingress", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ingress, found, err := unstructured.NestedSlice(obj.Object, "spec", "ingress")
	if err != nil || !found || len(ingress) != 1 {
		t.Fatalf("Cilium ingress = %v, found %v, err %v", ingress, found, err)
	}
	rule := ingress[0].(map[string]interface{})
	toPorts, found, err := unstructured.NestedSlice(rule, "toPorts")
	if err != nil || !found || len(toPorts) != 1 {
		t.Fatalf("Cilium toPorts = %v, found %v, err %v", toPorts, found, err)
	}
	ciliumPorts, found, err := unstructured.NestedSlice(toPorts[0].(map[string]interface{}), "ports")
	if err != nil || !found || len(ciliumPorts) != 2 {
		t.Fatalf("Cilium ports = %v, found %v, err %v", ciliumPorts, found, err)
	}
	for i, want := range []string{"7681", "9999"} {
		port, _, _ := unstructured.NestedString(ciliumPorts[i].(map[string]interface{}), "port")
		if port != want {
			t.Fatalf("Cilium port[%d] = %q, want %q", i, port, want)
		}
	}
}

// Custom definitions aren't in the static agentProfiles registry; their
// terminal port follows the definition, as the chart's agent container does.
func TestComputeExposedPortsCustomDefinitions(t *testing.T) {
	terminalOnly := seededAgentDefinition(t, "claude").DeepCopy()
	terminalOnly.Name = "custom-tui"
	spec := StoredSpec{AgentType: "custom-tui", Mode: "persistent"}
	if got := computeExposedPorts(spec, terminalOnly, nil); !equalPorts(got, []int32{7681}) {
		t.Fatalf("custom terminal-only ports = %v, want [7681]", got)
	}

	web := seededAgentDefinition(t, "opencode").DeepCopy()
	web.Name = "custom-web"
	web.Spec.Interactive.Web.Port = 9999
	spec = StoredSpec{AgentType: "custom-web", Mode: "persistent"}
	if got := computeExposedPorts(spec, web, nil); !equalPorts(got, []int32{9999}) {
		t.Fatalf("custom web ports = %v, want [9999]", got)
	}
	spec.OpencodeTerminalEnabled = true
	if got := computeExposedPorts(spec, web, nil); !equalPorts(got, []int32{7681, 9999}) {
		t.Fatalf("custom web + terminal ports = %v, want [7681 9999]", got)
	}
}

func TestPiDefinitionExposesTerminalPort(t *testing.T) {
	p := seededDefinitions(t)
	definition, err := p.agentDefinition(context.Background(), AgentType("pi"))
	if err != nil {
		t.Fatal(err)
	}
	got := computeExposedPorts(StoredSpec{AgentType: "pi", Mode: "persistent"}, definition, nil)
	if !equalPorts(got, []int32{7681}) {
		t.Fatalf("pi ports = %v, want [7681]", got)
	}
}

func equalPorts(a, b []int32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
