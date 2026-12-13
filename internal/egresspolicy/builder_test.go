package egresspolicy

import (
	"net/netip"
	"testing"

	"github.com/vadimzharov/agenthive/internal/egressrequirements"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestBuildRestrictedPolicies(t *testing.T) {
	prefix := netip.MustParsePrefix("192.0.2.4/24")
	policies, err := Build(Input{
		Namespace:            "hive-test",
		DNSNamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"}},
		DNSPodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}},
		KubeAPIServerIPs:     []netip.Prefix{prefix},
		Presets:              map[string][]networkingv1.NetworkPolicyEgressRule{"internet": {{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0", Except: []string{"10.0.0.0/8"}}}}}}},
		Capabilities:         []egressrequirements.Requirement{{Capability: "agenthive-access", Workload: egressrequirements.AgentWorkload, Target: egressrequirements.Target{Kind: egressrequirements.SelectorTarget, NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "agenthive"}}, PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "agenthive"}}}, Ports: []egressrequirements.Port{{Protocol: corev1.ProtocolTCP, Port: 8080}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*networkingv1.NetworkPolicy{}
	for _, p := range policies {
		byName[p.Name] = p
	}
	for _, name := range []string{"egress-default-deny", "egress-allow-same-namespace", "egress-allow-dns", "egress-allow-kube-apiserver", "egress-allow-cap-agenthive-access", "egress-allow-preset-internet"} {
		if byName[name] == nil {
			t.Fatalf("missing policy %q", name)
		}
		if byName[name].Labels[ManagedLabel] != ManagedValue {
			t.Errorf("%s missing management label", name)
		}
	}
	if got := byName["egress-default-deny"].Spec.Egress; len(got) != 0 {
		t.Fatalf("deny egress = %#v", got)
	}
	if got := byName["egress-allow-dns"].Spec.Egress[0].Ports; len(got) != 2 || got[0].Port.IntVal != 53 || got[1].Port.IntVal != 53 {
		t.Fatalf("DNS ports = %#v", got)
	}
	if got := byName["egress-allow-kube-apiserver"].Spec.Egress[0].To[0].IPBlock.CIDR; got != "192.0.2.0/24" {
		t.Fatalf("kube API CIDR = %q", got)
	}
	if got := byName["egress-allow-cap-agenthive-access"].Spec.Egress[0].Ports[0].Port.IntVal; got != 8080 {
		t.Fatalf("capability port = %d", got)
	}
	if got := byName["egress-allow-preset-internet"].Spec.Egress[0].To[0].IPBlock.Except; len(got) != 1 || got[0] != "10.0.0.0/8" {
		t.Fatalf("preset rule lost: %#v", got)
	}
}

func TestBuildRequiresNamespaceAndRejectsInvalidCapabilityTarget(t *testing.T) {
	if _, err := Build(Input{}); err == nil {
		t.Fatal("Build without namespace succeeded")
	}
	_, err := Build(Input{Namespace: "hive-test", Capabilities: []egressrequirements.Requirement{{Capability: "broken", Workload: egressrequirements.AgentWorkload, Target: egressrequirements.Target{Kind: "unknown"}}}})
	if err == nil {
		t.Fatal("invalid target succeeded")
	}
}
