package netdiagram

import (
	"testing"

	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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
