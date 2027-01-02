package netdiagram

import (
	"slices"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/egresspolicy"
	"github.com/vadimzharov/agenthive/internal/egresspresetseeds"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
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
		{"wildcard host", &v1alpha1.EgressPreset{Spec: v1alpha1.EgressPresetSpec{Hosts: []v1alpha1.EgressPresetHost{{Names: []string{"*.com"}}}}}, true},
		{"wildcard below a domain", &v1alpha1.EgressPreset{Spec: v1alpha1.EgressPresetSpec{Hosts: []v1alpha1.EgressPresetHost{{Names: []string{"*.github.com", "github.com", "localhost"}}}}}, false},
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

// The rule that opens the proxy is no access to AgentHive's API or to other apps.
func TestProxiedDiagramLeavesOutTheProxyRule(t *testing.T) {
	policies, _, err := egresspolicy.BuildObjects(egresspolicy.Input{Namespace: "agent", ProxyEnabled: true, ProxyNamespace: "agenthive"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(policies, func(policy *networkingv1.NetworkPolicy) bool { return policy.Name == egresspolicy.ProxyPolicyName }) {
		t.Fatal("the agent has no rule for the proxy")
	}
	for _, line := range AnalyzeEgress(EgressInput{Namespace: "agent", AgentHiveNamespace: "agenthive", Policies: policies, Proxied: true}) {
		if line.ID == "agenthive" || line.ID == "cluster" && (line.State != StateBlocked || len(line.Places) != 0) {
			t.Errorf("line for the proxy's own rule: %+v", line)
		}
	}
}

// Everything that the policies open to the internet without the proxy must be
// visible, also what a Cilium host name rule opens.
func TestProxiedDiagramShowsEveryDirectRoute(t *testing.T) {
	preset := func(name string, cidrs ...string) *networkingv1.NetworkPolicy {
		rule := networkingv1.NetworkPolicyEgressRule{}
		for _, cidr := range cidrs {
			rule.To = append(rule.To, networkingv1.NetworkPolicyPeer{IPBlock: &networkingv1.IPBlock{CIDR: cidr}})
		}
		return &networkingv1.NetworkPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: "allow-egress-preset-" + name, Namespace: "agent", Labels: map[string]string{egresspolicy.PresetLabel: name}},
			Spec:       networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, Egress: []networkingv1.NetworkPolicyEgressRule{rule}},
		}
	}
	hosts := func(name, field, value string) *unstructured.Unstructured {
		policy := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"egress": []any{map[string]any{"toFQDNs": []any{map[string]any{field: value}}}}}}}
		policy.SetName("allow-egress-preset-" + name)
		policy.SetLabels(map[string]string{egresspolicy.PresetLabel: name})
		return policy
	}
	tests := []struct {
		name    string
		in      EgressInput
		state   State // of the line around the proxy; empty: no such line
		presets []string
		places  int
	}{
		{"nothing direct", EgressInput{Policies: []*networkingv1.NetworkPolicy{preset("lan", "10.20.0.0/16")}}, "", nil, 0},
		{"a few public addresses", EgressInput{Policies: []*networkingv1.NetworkPolicy{preset("partner", "149.154.160.0/20")}}, StatePartly, []string{"partner"}, 1},
		{"the whole internet", EgressInput{Policies: []*networkingv1.NetworkPolicy{preset("internet-only", "0.0.0.0/0"), preset("partner", "149.154.160.0/20")}}, StateProblem, []string{"internet-only"}, 0},
		{"a host name", EgressInput{HasCilium: true, Policies: []*networkingv1.NetworkPolicy{preset("lan", "10.20.0.0/16")}, Cilium: []*unstructured.Unstructured{hosts("github", "matchName", "github.com")}}, StatePartly, []string{"github"}, 1},
		{"a top-level domain", EgressInput{HasCilium: true, Policies: []*networkingv1.NetworkPolicy{preset("lan", "10.20.0.0/16")}, Cilium: []*unstructured.Unstructured{hosts("com", "matchPattern", "*.com")}}, StateProblem, []string{"com"}, 0},
		{"no policies yet", EgressInput{}, StateProblem, nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.in.Namespace, tt.in.Proxied = "agent", true
			lines := AnalyzeEgress(tt.in)
			at := slices.IndexFunc(lines, func(line Line) bool { return line.ID == "internet" })
			if at < 0 || lines[at].State != StateAllowed || lines[at].Via != "proxy" || len(lines[at].Places) != 0 || len(lines[at].Presets) != 0 {
				t.Fatalf("internet line = %+v", lines)
			}
			direct := slices.IndexFunc(lines, func(line Line) bool { return line.ID == "internet-direct" })
			if tt.state == "" {
				if direct >= 0 {
					t.Fatalf("unexpected direct line %+v", lines[direct])
				}
				return
			}
			if direct != at+1 {
				t.Fatalf("direct line at %d, internet at %d", direct, at)
			}
			line := lines[direct]
			if line.State != tt.state || !slices.Equal(line.Presets, tt.presets) || len(line.Places) != tt.places {
				t.Errorf("direct line = %+v", line)
			}
		})
	}
}
