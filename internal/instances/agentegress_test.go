package instances

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestEgressPoliciesFailed(t *testing.T) {
	for _, tc := range []struct {
		name       string
		conditions []metav1.Condition
		want       bool
	}{
		{name: "missing", want: false},
		{name: "success", conditions: []metav1.Condition{{Type: "EgressPoliciesApplied", Status: metav1.ConditionTrue}}, want: false},
		{name: "failed", conditions: []metav1.Condition{{Type: "EgressPoliciesApplied", Status: metav1.ConditionFalse}}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := egressPoliciesFailed(tc.conditions); got != tc.want {
				t.Fatalf("got %t, want %t", got, tc.want)
			}
		})
	}
}

func TestBuildEgressSelectionRejectsRequiredPreset(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	optional := &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "agenthive", Name: "optional"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional"}}
	required := &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "agenthive", Name: "required"}, Spec: v1alpha1.EgressPresetSpec{Attach: "required"}}
	p := NewProvisioner(nil, nil, nil, nil, nil, nil, nil, nil, ProvisionerConfig{}, nil)
	p.SetDefinitionClient(fake.NewClientBuilder().WithScheme(scheme).WithObjects(optional, required).Build(), "agenthive")
	if err := p.validateBuildEgressPresetSelection(context.Background(), []string{"optional"}); err != nil {
		t.Fatalf("optional build preset rejected: %v", err)
	}
	if err := p.validateBuildEgressPresetSelection(context.Background(), []string{"required"}); err == nil {
		t.Fatal("required preset accepted for build egress")
	}
	effective := p.effectiveEgressPresetNames(context.Background(), StoredSpec{EgressPresets: []string{"optional"}})
	if len(effective) != 2 || effective[0] != "optional" || effective[1] != "required" {
		t.Fatalf("required preset not included for child agent: %v", effective)
	}
}

func TestBuildkitClientEgressRequirement(t *testing.T) {
	req := buildkitClientEgressRequirement("hive-test")
	if req.Capability != "buildkit" || req.Workload != "agent" {
		t.Fatalf("requirement source = %q/%q, want buildkit/agent", req.Capability, req.Workload)
	}
	if got := req.Target.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]; got != "hive-test-build" {
		t.Fatalf("namespace selector = %q", got)
	}
	if got := req.Target.PodSelector.MatchLabels["app"]; got != "hive-test-buildkitd" {
		t.Fatalf("pod selector = %q", got)
	}
	if len(req.Ports) != 1 || req.Ports[0].Protocol != corev1.ProtocolTCP || req.Ports[0].Port != 1234 {
		t.Fatalf("ports = %#v, want TCP/1234", req.Ports)
	}
}

func TestSelectedBuildEgressPresetsIncludesRulesAndHosts(t *testing.T) {
	preset := v1alpha1.EgressPreset{
		ObjectMeta: metav1.ObjectMeta{Name: "build-internet"},
		Spec: v1alpha1.EgressPresetSpec{
			Egress: []networkingv1.NetworkPolicyEgressRule{{}},
			Hosts:  []v1alpha1.EgressPresetHost{{Names: []string{"registry.example.test"}}},
		},
	}
	rules, hosts := selectedBuildEgressPresets([]string{"build-internet"}, []v1alpha1.EgressPreset{preset}, true)
	if len(rules["build-internet"]) != 1 || len(hosts["build-internet"]) != 1 {
		t.Fatalf("selected build preset rules/hosts = %#v / %#v", rules, hosts)
	}
	withoutCiliumRules, withoutCiliumHosts := selectedBuildEgressPresets([]string{"build-internet"}, []v1alpha1.EgressPreset{preset}, false)
	if len(withoutCiliumRules["build-internet"]) != 1 || len(withoutCiliumHosts) != 0 {
		t.Fatalf("without-Cilium build rules/hosts = %#v / %#v", withoutCiliumRules, withoutCiliumHosts)
	}
}

func TestDefaultChildEgressPresetsUsesChosenPresets(t *testing.T) {
	spec := StoredSpec{EgressPresets: []string{"chosen"}, Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{"maxChildren":3}`)}}
	defaultChildEgressPresets(&spec)
	var got struct {
		Presets []string `json:"childEgressPresets"`
	}
	if err := json.Unmarshal(spec.Capabilities["agenthive-access"], &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Presets) != 1 || got.Presets[0] != "chosen" {
		t.Fatalf("child egress defaults = %v", got.Presets)
	}
}
