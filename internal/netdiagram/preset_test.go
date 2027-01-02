package netdiagram

import (
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/egresspolicy"
	"github.com/vadimzharov/agenthive/internal/egresspresetseeds"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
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
		{"ipv4 only", allow("0.0.0.0/0"), true},
		{"ipv6 only", allow("::/0"), true},
		{"ipv6 global range", allow("2000::/3"), true},
		{"ipv4 with tcp port", withPort("0.0.0.0/0", "TCP"), true},
		{"no destination with port", &v1alpha1.EgressPreset{Spec: v1alpha1.EgressPresetSpec{Egress: []networkingv1.NetworkPolicyEgressRule{{Ports: []networkingv1.NetworkPolicyPort{{}}}}}}, true},
		{"ipv4 except public address", withExcept("0.0.0.0/0", "8.0.0.0/8"), true},
		{"two ipv4 halves", allow("0.0.0.0/1"), true},
		{"other ipv4 half", allow("128.0.0.0/1"), true},
		{"wide ipv4 quarter", allow("64.0.0.0/2"), true},
		{"private ipv4", allow("10.0.0.0/8"), false},
		{"private ipv6", allow("fc00::/7"), false},
		{"narrow public ipv4", allow("8.0.0.0/8"), false},
		{"telegram range", allow("149.154.160.0/20"), false},
		{"narrow public ipv6", allow("2600:1f00::/24"), false},
		{"wildcard host", &v1alpha1.EgressPreset{Spec: v1alpha1.EgressPresetSpec{Hosts: []v1alpha1.EgressPresetHost{{Names: []string{"*"}}}}}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := PresetOpensInternetDirectly(tc.preset); got != tc.want {
				t.Fatalf("PresetOpensInternetDirectly()=%v, want %v", got, tc.want)
			}
		})
	}
}

func withPort(cidr, protocol string) *v1alpha1.EgressPreset {
	p := intstr.FromInt(443)
	proto := corev1.Protocol(protocol)
	return &v1alpha1.EgressPreset{Spec: v1alpha1.EgressPresetSpec{Egress: []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: cidr}}}, Ports: []networkingv1.NetworkPolicyPort{{Protocol: &proto, Port: &p}}}}}}
}

func TestProxyDiagramMarksPathAndDirectPresetException(t *testing.T) {
	preset := egresspresetseeds.Builtins("agenthive")[1]
	policies, _, err := egresspolicy.BuildObjects(egresspolicy.Input{Namespace: "agent", Presets: map[string][]networkingv1.NetworkPolicyEgressRule{preset.Name: preset.Spec.Egress}, ProxyEnabled: true, ProxyNamespace: "agenthive"})
	if err != nil {
		t.Fatal(err)
	}
	lines := AnalyzeEgress(EgressInput{Namespace: "agent", Policies: policies, Proxied: true, PresetsNotApplied: []string{"internet-only"}})
	viaProxy, aroundProxy, notApplied := false, false, false
	for _, line := range lines {
		if line.ID == "internet" && line.Via == "proxy" && line.State == StateAllowed {
			viaProxy = true
		}
		if line.ID == "internet-direct" && line.Reason == "around-proxy" && len(line.Presets) == 1 && line.Presets[0] == preset.Name {
			aroundProxy = true
		}
		if line.ID == "internet" && len(line.NotApplied) == 1 && line.NotApplied[0] == "internet-only" {
			notApplied = true
		}
	}
	if !viaProxy || !aroundProxy || !notApplied {
		t.Fatalf("proxy diagram omitted a path: %+v", lines)
	}
}
