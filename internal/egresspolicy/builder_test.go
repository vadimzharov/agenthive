package egresspolicy

import (
	"net/netip"
	"testing"

	"github.com/vadimzharov/agenthive/internal/egressrequirements"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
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
	for _, name := range []string{"default-deny-egress", "allow-egress-same-namespace", "allow-egress-base", "allow-egress-cap-agenthive-access", "allow-egress-preset-internet"} {
		if byName[name] == nil {
			t.Fatalf("missing policy %q", name)
		}
		if byName[name].Labels[ManagedLabel] != ManagedValue {
			t.Errorf("%s missing management label", name)
		}
	}
	if got := byName["default-deny-egress"].Spec.Egress; len(got) != 0 {
		t.Fatalf("deny egress = %#v", got)
	}
	if got := byName["allow-egress-base"].Spec.Egress[0].Ports; len(got) != 2 || got[0].Port.IntVal != 53 || got[1].Port.IntVal != 53 {
		t.Fatalf("DNS ports = %#v", got)
	}
	if got := byName["allow-egress-cap-agenthive-access"].Spec.Egress[0].Ports[0].Port.IntVal; got != 8080 {
		t.Fatalf("capability port = %d", got)
	}
	if got := byName["allow-egress-preset-internet"].Spec.Egress[0].To[0].IPBlock.Except; len(got) != 1 || got[0] != "10.0.0.0/8" {
		t.Fatalf("preset rule lost: %#v", got)
	}
}

func TestBuildKubeAPIServerPairing(t *testing.T) {
	req := egressrequirements.Requirement{Capability: "k8s-sandbox", Workload: egressrequirements.AgentWorkload, Target: egressrequirements.Target{Kind: egressrequirements.KubeAPIServerTarget}, Ports: []egressrequirements.Port{{Protocol: corev1.ProtocolTCP, Port: 6443}}}
	in := Input{Namespace: "hive-test", KubeAPIServerIPs: []netip.Prefix{netip.MustParsePrefix("192.0.2.7/32"), netip.MustParsePrefix("2001:db8::7/128")}, Capabilities: []egressrequirements.Requirement{req}}
	policies, cnps, err := BuildObjects(in)
	if err != nil {
		t.Fatal(err)
	}
	var np *networkingv1.NetworkPolicy
	for _, p := range policies {
		if p.Name == "allow-egress-cap-k8s-sandbox" {
			np = p
		}
	}
	if np == nil || len(np.Spec.Egress[0].To) != 2 || np.Spec.Egress[0].Ports[0].Port.IntVal != 6443 {
		t.Fatalf("unexpected standard policy: %#v", np)
	}
	if len(cnps) != 0 {
		t.Fatalf("Cilium off produced policies: %#v", cnps)
	}
	in.Cilium = true
	_, cnps, err = BuildObjects(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(cnps) != 1 {
		t.Fatalf("got %d Cilium policies", len(cnps))
	}
	c := cnps[0]
	if c.GetName() != "allow-egress-cap-k8s-sandbox" || c.GetLabels()[CapabilityLabel] != "k8s-sandbox" {
		t.Fatalf("unexpected CNP identity: %#v", c.Object)
	}
	egress, found, err := unstructured.NestedSlice(c.Object, "spec", "egress")
	if err != nil || !found || len(egress) != 1 {
		t.Fatalf("egress=%v found=%v err=%v", egress, found, err)
	}
	entry := egress[0].(map[string]any)
	got, found, err := unstructured.NestedStringSlice(entry, "toEntities")
	if err != nil || !found || len(got) != 1 || got[0] != "kube-apiserver" {
		t.Fatalf("toEntities=%v found=%v err=%v", got, found, err)
	}
	toPorts, found, err := unstructured.NestedSlice(entry, "toPorts")
	if err != nil || !found || len(toPorts) != 1 {
		t.Fatalf("toPorts=%v found=%v err=%v", toPorts, found, err)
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
