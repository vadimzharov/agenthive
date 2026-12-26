package netdiagram

import (
	"net/netip"
	"testing"

	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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
	if got[3].State != StateBlocked {
		t.Fatalf("cluster state = %s", got[3].State)
	}
}

func TestAnalyzeIngressEmptyNamespaceSelectorAllowsAllNamespaces(t *testing.T) {
	policy := &networkingv1.NetworkPolicy{Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, Ingress: []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{}}}}}}}
	got := AnalyzeIngress("agent", "restricted", []*networkingv1.NetworkPolicy{policy}, false, true)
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
	for _, line := range AnalyzeIngress("task", "open", nil, false, false) {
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

func ptrInt(v int) *intstr.IntOrString { value := intstr.FromInt(v); return &value }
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
