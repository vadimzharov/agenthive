package netdiagram

import (
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/egresspolicy"
	"github.com/vadimzharov/agenthive/internal/egresspresetseeds"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestPresetOpensInternetDirectly(t *testing.T) {
	allow := func(cidrs ...string) *v1alpha1.EgressPreset {
		rules := make([]networkingv1.NetworkPolicyEgressRule, 0, len(cidrs))
		for _, cidr := range cidrs {
			rules = append(rules, networkingv1.NetworkPolicyEgressRule{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: cidr}}}})
		}
		return &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Name: "test"}, Spec: v1alpha1.EgressPresetSpec{Egress: rules}}
	}
	withExcept := func(cidr, except string) *v1alpha1.EgressPreset {
		return &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Name: "test"}, Spec: v1alpha1.EgressPresetSpec{Egress: []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: cidr, Except: []string{except}}}}}}}}
	}
	cases := []struct {
		name   string
		preset *v1alpha1.EgressPreset
		want   bool
	}{
		{"nil", nil, false},
		{"internet-only built-in", egresspresetseeds.Builtins("agenthive")[0], true},
		{"unrestricted built-in", egresspresetseeds.Builtins("agenthive")[1], true},
		{"ipv4 only", allow("0.0.0.0/0"), false},
		{"ipv6 only", allow("::/0"), false},
		{"ipv4 except public address", withExcept("0.0.0.0/0", "8.0.0.0/8"), false},
		{"ipv6 except public address", withExcept("::/0", "2001::/16"), false},
		{"two ipv4 halves", allow("0.0.0.0/1", "128.0.0.0/1"), false},
		{"both families", allow("0.0.0.0/0", "::/0"), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := PresetOpensInternetDirectly(tc.preset); got != tc.want {
				t.Fatalf("PresetOpensInternetDirectly()=%v, want %v", got, tc.want)
			}
		})
	}
}

func TestProxyDiagramMarksPathAndDirectPresetException(t *testing.T) {
	preset := egresspresetseeds.Builtins("agenthive")[1]
	policies, _, err := egresspolicy.BuildObjects(egresspolicy.Input{Namespace: "agent", Presets: map[string][]networkingv1.NetworkPolicyEgressRule{preset.Name: preset.Spec.Egress}, ProxyEnabled: true, ProxyNamespace: "agenthive"})
	if err != nil {
		t.Fatal(err)
	}
	lines := AnalyzeEgress(EgressInput{Namespace: "agent", Policies: policies, ProxyEnabled: true, IgnoredPresets: map[string]string{"internet-only": "direct access is disabled by the fleet"}})
	viaProxy, aroundProxy, skipped := false, false, false
	for _, line := range lines {
		if line.ID == "internet" && line.ViaProxy && line.State == StateAllowed {
			viaProxy = true
		}
		if line.ID == "around" && line.State == StateProblem && len(line.Presets) == 1 && line.Presets[0] == preset.Name {
			aroundProxy = true
		}
		if line.ID == "preset:internet-only" && line.SkippedReason != "" {
			skipped = true
		}
	}
	if !viaProxy || !aroundProxy || !skipped {
		t.Fatalf("proxy diagram omitted a path: %+v", lines)
	}
}
