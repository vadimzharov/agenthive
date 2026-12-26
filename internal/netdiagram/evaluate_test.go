package netdiagram

import (
	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/egresspolicy"
	"github.com/vadimzharov/agenthive/internal/egresspresetseeds"
	"net/netip"
	"testing"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestAnalyzeEgressOpenAndRestrictedPolicies(t *testing.T) {
	open := AnalyzeEgress(EgressInput{})
	if len(open) != 8 || open[0].ID != "internet" || open[0].State != StateAllowed {
		t.Fatalf("open diagram = %#v", open)
	}
	policy := &networkingv1.NetworkPolicy{Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, Egress: []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0"}}}}}}}
	got := AnalyzeEgress(EgressInput{Policies: []*networkingv1.NetworkPolicy{policy}})
	if got[0].State != StatePartly || got[1].State != StatePartly || got[2].State != StatePartly {
		t.Fatalf("IPv4-only policy states = %s, %s, %s", got[0].State, got[1].State, got[2].State)
	}
	if got[3].State != StatePartly {
		t.Fatalf("IPv4-only cluster state = %s", got[3].State)
	}
}

func TestAnalyzeIngressEmptyNamespaceSelectorAllowsAllNamespaces(t *testing.T) {
	policy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "allow-exposed-ports"}, Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, Ingress: []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{}}}}}}}
	got := AnalyzeIngress("agent", "agenthive", "restricted", []*networkingv1.NetworkPolicy{policy}, false, true)
	for _, id := range []string{"agents", "cluster", "others"} {
		var state State
		for _, line := range got {
			if line.ID == id {
				state = line.State
			}
		}
		if state != StateAllowed {
			t.Fatalf("%s state = %s", id, state)
		}
	}
}

func TestAnalyzeIngressTaskHasNoReachablePorts(t *testing.T) {
	for _, line := range AnalyzeIngress("task", "agenthive", "open", nil, false, false) {
		if line.State != StateBlocked || line.Reason != "no-ports" {
			t.Fatalf("line = %#v", line)
		}
	}
}

func TestAddressStateExceptionsPortsAndUnionCoverage(t *testing.T) {
	policy := &networkingv1.NetworkPolicy{Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, Egress: []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8", Except: []string{"10.0.0.0/9"}}}}}}}}
	state, _ := addressState(parsePrefixes("10.0.0.0/8"), []*networkingv1.NetworkPolicy{policy})
	if state != StatePartly {
		t.Fatalf("excepted half state = %s", state)
	}
	policy.Spec.Egress[0].To[0].IPBlock.Except = nil
	policy.Spec.Egress[0].Ports = []networkingv1.NetworkPolicyPort{{Port: ptrInt(443)}}
	state, places := addressState(parsePrefixes("10.0.0.0/8"), []*networkingv1.NetworkPolicy{policy})
	if state != StatePartly || len(places) == 0 || len(places[0].Ports) != 1 {
		t.Fatalf("port-limited state = %s, places=%v", state, places)
	}
	prefixes := parsePrefixes("2001:db8::/33", "2001:db8:8000::/33")
	if !prefixCovered(mustPrefix("2001:db8::/32"), prefixes) {
		t.Fatal("overlapping IPv6 prefixes did not cover target")
	}
}

func ptrProtocol(v corev1.Protocol) *corev1.Protocol { return &v }
func ptrInt(v int) *intstr.IntOrString               { value := intstr.FromInt(v); return &value }
func mustPrefix(value string) netip.Prefix {
	prefix, err := netip.ParsePrefix(value)
	if err != nil {
		panic(err)
	}
	return prefix
}

func TestPodCIDRIPBlockOpensClusterOnlyWithoutCilium(t *testing.T) {
	policy := &networkingv1.NetworkPolicy{Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, Egress: []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8"}}}}}}}
	cidrs := parsePrefixes("10.0.0.0/8")
	plain := AnalyzeEgress(EgressInput{Policies: []*networkingv1.NetworkPolicy{policy}, PodCIDRs: cidrs})
	if plain[3].State != StateAllowed {
		t.Fatalf("plain cluster state=%s", plain[3].State)
	}
	cilium := AnalyzeEgress(EgressInput{Policies: []*networkingv1.NetworkPolicy{policy}, PodCIDRs: cidrs, HasCilium: true})
	if cilium[3].State != StateBlocked {
		t.Fatalf("Cilium cluster state=%s", cilium[3].State)
	}
}

func TestAnalyzeIngressPeerStates(t *testing.T) {
	policy := func(from ...networkingv1.NetworkPolicyPeer) []*networkingv1.NetworkPolicy {
		return []*networkingv1.NetworkPolicy{{ObjectMeta: metav1.ObjectMeta{Name: "allow-exposed-ports"}, Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, Ingress: []networkingv1.NetworkPolicyIngressRule{{From: from}}}}}
	}
	cases := []struct {
		name                   string
		mode                   string
		from                   []networkingv1.NetworkPolicyPeer
		gateway                bool
		wantPublic, wantAgents State
	}{
		{"no peer problem", "restricted", nil, false, StateProblem, StateBlocked},
		{"one namespace", "restricted", []networkingv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "ingress"}}}}, false, StatePartly, StatePartly},
		{"all namespaces", "restricted", []networkingv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{}}}, false, StatePartly, StateAllowed},
		{"ip block", "restricted", []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "203.0.113.0/24"}}}, false, StatePartly, StatePartly},
		{"gateway only", "restricted-cilium", nil, true, StatePartly, StateBlocked},
		{"auth none effective open", "open", nil, false, StateAllowed, StateAllowed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := AnalyzeIngress("agent", "hive-control", tc.mode, policy(tc.from...), tc.gateway, true)
			states := map[string]State{}
			for _, line := range got {
				states[line.ID] = line.State
			}
			if states["public"] != tc.wantPublic || states["agents"] != tc.wantAgents {
				t.Fatalf("public=%s agents=%s", states["public"], states["agents"])
			}
		})
	}
}

func TestBuiltInInternetOnlyMatchesPolicyClasses(t *testing.T) {
	preset := egresspresetseeds.Builtins("agenthive")[0]
	policies, _, err := egresspolicy.BuildObjects(egresspolicy.Input{Namespace: "agent", Presets: map[string][]networkingv1.NetworkPolicyEgressRule{preset.Name: preset.Spec.Egress}})
	if err != nil {
		t.Fatal(err)
	}
	lines := AnalyzeEgress(EgressInput{Policies: policies})
	states := map[string]State{}
	for _, line := range lines {
		states[line.ID] = line.State
	}
	if states["internet"] != StateAllowed || states["private"] != StateBlocked || states["metadata"] != StateBlocked {
		t.Fatalf("internet-only states: %#v", states)
	}
	for _, line := range lines {
		if line.ID == "internet" {
			if len(line.Presets) == 0 || line.Presets[0] != "internet-only" || len(line.Rules) == 0 {
				t.Fatalf("internet provenance=%+v", line)
			}
		}
	}
}

func TestBuiltInUnrestrictedOpensClusterOnlyWithoutCilium(t *testing.T) {
	preset := egresspresetseeds.Builtins("agenthive")[1]
	policies, _, err := egresspolicy.BuildObjects(egresspolicy.Input{Namespace: "agent", Presets: map[string][]networkingv1.NetworkPolicyEgressRule{preset.Name: preset.Spec.Egress}})
	if err != nil {
		t.Fatal(err)
	}
	lines := AnalyzeEgress(EgressInput{Policies: policies})
	if lines[3].State != StateAllowed {
		t.Fatalf("cluster without Cilium=%s", lines[3].State)
	}
	lines = AnalyzeEgress(EgressInput{Policies: policies, HasCilium: true})
	if lines[3].State != StateBlocked {
		t.Fatalf("cluster with Cilium=%s", lines[3].State)
	}
}

func TestBuiltInPresetMatrixUsesGeneratedPolicies(t *testing.T) {
	builtins := egresspresetseeds.Builtins("agenthive")
	cases := []struct {
		name        string
		selected    []*v1alpha1.EgressPreset
		wantPrivate State
	}{
		{"internet only", []*v1alpha1.EgressPreset{builtins[0]}, StateBlocked},
		{"unrestricted", []*v1alpha1.EgressPreset{builtins[1]}, StateAllowed},
		{"both", builtins, StateAllowed},
	}
	for _, tc := range cases {
		for _, cilium := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{false: "-standard", true: "-cilium"}[cilium], func(t *testing.T) {
				selected := map[string][]networkingv1.NetworkPolicyEgressRule{}
				for _, preset := range tc.selected {
					selected[preset.Name] = preset.Spec.Egress
				}
				policies, cnps, err := egresspolicy.BuildObjects(egresspolicy.Input{Namespace: "agent", SandboxNamespace: "agent-sandbox", BuildNamespace: "agent-build", Presets: selected, BuildPresets: selected, Cilium: cilium})
				if err != nil {
					t.Fatal(err)
				}
				for _, namespace := range []string{"agent", "agent-sandbox", "agent-build"} {
					nsPolicies := []*networkingv1.NetworkPolicy{}
					for _, p := range policies {
						if p.Namespace == namespace {
							nsPolicies = append(nsPolicies, p)
						}
					}
					nsCNP := []*unstructured.Unstructured{}
					for _, p := range cnps {
						if p.GetNamespace() == namespace {
							nsCNP = append(nsCNP, p)
						}
					}
					lines := AnalyzeEgress(EgressInput{Namespace: namespace, Policies: nsPolicies, Cilium: nsCNP, HasCilium: cilium})
					states := map[string]State{}
					for _, line := range lines {
						states[line.ID] = line.State
					}
					if states["private"] != tc.wantPrivate {
						t.Errorf("%s private=%s want %s", namespace, states["private"], tc.wantPrivate)
					}
					wantCluster := StateBlocked
					if tc.wantPrivate == StateAllowed {
						wantCluster = StateAllowed
					}
					if cilium && tc.name != "internet only" {
						wantCluster = StateBlocked
					}
					if states["cluster"] != wantCluster {
						t.Errorf("%s cluster=%s want %s", namespace, states["cluster"], wantCluster)
					}
				}
			})
		}
	}
}

func TestHostPresetAppearsOnlyInCiliumPolicyOutput(t *testing.T) {
	host := &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Name: "github"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional", Hosts: []v1alpha1.EgressPresetHost{{Names: []string{"github.com"}, Ports: []networkingv1.NetworkPolicyPort{{Protocol: ptrProtocol(corev1.ProtocolTCP), Port: ptrInt(443)}}}}}}
	for _, cilium := range []bool{false, true} {
		selectedHosts := map[string][]v1alpha1.EgressPresetHost{}
		if cilium {
			selectedHosts[host.Name] = host.Spec.Hosts
		}
		policies, cnps, err := egresspolicy.BuildObjects(egresspolicy.Input{Namespace: "agent", Presets: map[string][]networkingv1.NetworkPolicyEgressRule{host.Name: host.Spec.Egress}, PresetHosts: selectedHosts, Cilium: cilium})
		if err != nil {
			t.Fatal(err)
		}
		lines := AnalyzeEgress(EgressInput{Policies: policies, Cilium: cnps, HasCilium: cilium})
		var internet Line
		for _, line := range lines {
			if line.ID == "internet" {
				internet = line
			}
		}
		if cilium && (internet.State != StatePartly || len(internet.Places) == 0 || internet.Places[0].Value != "github.com") {
			t.Fatalf("Cilium host line=%+v", internet)
		}
		if !cilium && internet.State != StateBlocked {
			t.Fatalf("host without Cilium internet=%s", internet.State)
		}
	}
}
