package egresspolicy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"testing"

	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	"github.com/vadimzharov/agenthive/internal/egressproxyapi"
	"github.com/vadimzharov/agenthive/internal/egressrequirements"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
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

func TestUnproxiedPoliciesMatchMainSnapshots(t *testing.T) {
	protocol := corev1.ProtocolTCP
	port := intstr.FromInt32(443)
	hostPort := networkingv1.NetworkPolicyPort{Protocol: &protocol, Port: &port}
	preset := []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0", Except: []string{"10.0.0.0/8"}}}}}}
	want := map[bool]string{
		false: "9014deef8d16e34b90e9715012b46571495a42a567be166489f49996690d1881",
		true:  "0b679738d06f7a1c6fcde71786bd1358dd6c58f2c732afaa55bafb26fc33989f",
	}
	for _, cilium := range []bool{false, true} {
		input := Input{
			Namespace: "hive-test", SandboxNamespace: "hive-test-sandbox", BuildNamespace: "hive-test-build",
			Presets:      map[string][]networkingv1.NetworkPolicyEgressRule{"internet": preset, "github": nil, "private": {{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8"}}}}}},
			PresetHosts:  map[string][]v1alpha1.EgressPresetHost{"github": {{Names: []string{"github.com"}, Ports: []networkingv1.NetworkPolicyPort{hostPort}}}},
			BuildPresets: map[string][]networkingv1.NetworkPolicyEgressRule{"registry": {{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "10.20.0.0/16"}}}}}},
			Capabilities: []egressrequirements.Requirement{
				{Capability: "github", Workload: egressrequirements.AgentWorkload, Target: egressrequirements.Target{Kind: egressrequirements.HostTarget, Host: "github.com"}, Ports: []egressrequirements.Port{{Protocol: corev1.ProtocolTCP, Port: 443}}},
				{Capability: "registry", Workload: egressrequirements.BuildkitWorkload, Target: egressrequirements.Target{Kind: egressrequirements.CIDRTarget, CIDR: func() *netip.Prefix { p := netip.MustParsePrefix("10.30.0.0/16"); return &p }()}, Ports: []egressrequirements.Port{{Protocol: corev1.ProtocolTCP, Port: 5000}}},
			},
			DNSNamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"}},
			DNSPodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}},
			KubeAPIServerIPs:     []netip.Prefix{netip.MustParsePrefix("10.96.0.1/32")},
			Cilium:               cilium, ProxyEnabled: false,
		}
		policies, cnps, err := BuildObjects(input)
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(struct {
			NP  any
			CNP any
		}{policies, cnps})
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		if got := hex.EncodeToString(sum[:]); got != want[cilium] {
			t.Errorf("cilium=%v policy snapshot %s differs from main snapshot %s", cilium, got, want[cilium])
		}
	}
}

func TestProxyPolicyIsScopedToProxyPodsInAllNamespaces(t *testing.T) {
	policies, err := Build(Input{Namespace: "agent", SandboxNamespace: "agent-sandbox", BuildNamespace: "agent-build", ProxyEnabled: true, ProxyNamespace: "agenthive"})
	if err != nil {
		t.Fatal(err)
	}
	for _, namespace := range []string{"agent", "agent-sandbox", "agent-build"} {
		var found *networkingv1.NetworkPolicy
		for _, candidate := range policies {
			if candidate.Namespace == namespace && candidate.Name == "allow-egress-proxy" {
				found = candidate
				break
			}
		}
		if found == nil || len(found.Spec.Egress) != 1 || len(found.Spec.Egress[0].To) != 1 {
			t.Fatalf("proxy policy missing or malformed in %s: %#v", namespace, found)
		}
		peer := found.Spec.Egress[0].To[0]
		if peer.NamespaceSelector == nil || peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "agenthive" || peer.PodSelector == nil || peer.PodSelector.MatchLabels["app"] != egressproxyapi.Name {
			t.Errorf("proxy policy in %s has broad or wrong target: %#v", namespace, peer)
		}
		if len(found.Spec.Egress[0].Ports) != 1 || found.Spec.Egress[0].Ports[0].Port == nil || found.Spec.Egress[0].Ports[0].Port.IntValue() != egressproxyapi.ProxyPort {
			t.Errorf("proxy policy in %s has wrong port: %#v", namespace, found.Spec.Egress[0].Ports)
		}
	}
}

func TestHostPresetBuildsCiliumFQDNPolicy(t *testing.T) {
	protocol := corev1.ProtocolTCP
	value := intstr.FromInt(443)
	port := networkingv1.NetworkPolicyPort{Protocol: &protocol, Port: &value}
	_, policies, err := BuildObjects(Input{Namespace: "hive-test", Cilium: true, Presets: map[string][]networkingv1.NetworkPolicyEgressRule{"github": nil}, PresetHosts: map[string][]v1alpha1.EgressPresetHost{"github": {{Names: []string{"github.com", "*.githubusercontent.com"}, Ports: []networkingv1.NetworkPolicyPort{port}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(policies) != 1 {
		t.Fatalf("got %d Cilium policies", len(policies))
	}
	c := policies[0]
	if c.GetName() != "allow-egress-preset-github-hosts" || c.GetLabels()[PresetLabel] != "github" {
		t.Fatalf("metadata = %#v", c.Object["metadata"])
	}
	egress, _, _ := unstructured.NestedSlice(c.Object, "spec", "egress")
	if len(egress) != 2 {
		t.Fatalf("egress entries = %d", len(egress))
	}
	entries := egress[1].(map[string]any)
	fqdns, _, _ := unstructured.NestedSlice(entries, "toFQDNs")
	if _, ok := fqdns[0].(map[string]any)["matchName"]; !ok {
		t.Fatalf("exact name = %#v", fqdns[0])
	}
	if _, ok := fqdns[1].(map[string]any)["matchPattern"]; !ok {
		t.Fatalf("wildcard = %#v", fqdns[1])
	}
	ports, _, _ := unstructured.NestedSlice(entries, "toPorts")
	if len(ports) != 1 {
		t.Fatalf("ports = %#v", ports)
	}
	dnsRules, _, _ := unstructured.NestedSlice(egress[0].(map[string]any), "toPorts")
	_ = dnsRules // DNS proxy rule is kept in the first egress entry.
}

func TestCapabilityHostCiliumPolicyIncludesDNSProxy(t *testing.T) {
	req := egressrequirements.Requirement{Capability: "telegram", Workload: egressrequirements.AgentWorkload, Target: egressrequirements.Target{Kind: egressrequirements.HostTarget, Host: "api.telegram.org"}, Ports: []egressrequirements.Port{{Protocol: corev1.ProtocolTCP, Port: 443}}}
	cidr := egressrequirements.Requirement{Capability: "telegram", Workload: egressrequirements.AgentWorkload, Target: egressrequirements.Target{Kind: egressrequirements.CIDRTarget, CIDR: func() *netip.Prefix { p := netip.MustParsePrefix("192.0.2.1/32"); return &p }()}, Ports: []egressrequirements.Port{{Protocol: corev1.ProtocolTCP, Port: 443}}}
	_, policies, err := BuildObjects(Input{Namespace: "hive-test", Cilium: true, Capabilities: []egressrequirements.Requirement{req, cidr}})
	if err != nil {
		t.Fatal(err)
	}
	if len(policies) != 1 {
		t.Fatalf("Cilium policies = %d", len(policies))
	}
	egress, _, err := unstructured.NestedSlice(policies[0].Object, "spec", "egress")
	if err != nil || len(egress) != 2 {
		t.Fatalf("egress = %#v, err=%v", egress, err)
	}
	dns := egress[0].(map[string]any)
	toPorts, _, _ := unstructured.NestedSlice(dns, "toPorts")
	rules := toPorts[0].(map[string]any)["rules"].(map[string]any)
	dnsRules := rules["dns"].([]any)
	if dnsRules[0].(map[string]any)["matchPattern"] != "*" {
		t.Fatalf("DNS rule = %#v", dnsRules)
	}
	host := egress[1].(map[string]any)
	fqdns, _, _ := unstructured.NestedSlice(host, "toFQDNs")
	if fqdns[0].(map[string]any)["matchName"] != "api.telegram.org" {
		t.Fatalf("host rule = %#v", host)
	}
}

func TestRestrictedAgentCapabilitySeedPolicies(t *testing.T) {
	ctx := egressrequirements.AgentContext{CapabilityNamespaces: map[string]string{
		"sandbox": "hive-test-sandbox", "registry": "hive-test-registry",
	}}
	var requirements []egressrequirements.Requirement
	seeds := map[string]capabilityseeds.Seed{}
	for _, seed := range capabilityseeds.Seeds() {
		seeds[seed.ID] = seed
	}
	for _, id := range []string{"k8s-sandbox", "registry", "telegram"} {
		seed, ok := seeds[id]
		if !ok {
			t.Fatalf("missing capability seed %q", id)
		}
		var def v1alpha1.AgentCapability
		if err := yaml.Unmarshal([]byte(seed.YAML), &def); err != nil {
			t.Fatal(err)
		}
		items, err := egressrequirements.ForCapability(&def, ctx)
		if err != nil {
			t.Fatalf("%s requirements: %v", id, err)
		}
		requirements = append(requirements, items...)
	}
	policies, cnps, err := BuildObjects(Input{Namespace: "hive-test", Capabilities: requirements, KubeAPIServerIPs: []netip.Prefix{netip.MustParsePrefix("192.0.2.10/32")}})
	if err != nil {
		t.Fatal(err)
	}
	if len(cnps) != 0 {
		t.Fatalf("Cilium off produced Cilium policies: %d", len(cnps))
	}
	byName := map[string]*networkingv1.NetworkPolicy{}
	for _, policy := range policies {
		if byName[policy.Name] != nil {
			t.Fatalf("duplicate policy name %q", policy.Name)
		}
		byName[policy.Name] = policy
	}
	for _, name := range []string{"allow-egress-cap-sandbox", "allow-egress-cap-registry", "allow-egress-cap-telegram"} {
		if byName[name] == nil {
			t.Fatalf("missing policy %q", name)
		}
	}
	sandbox := byName["allow-egress-cap-sandbox"]
	hasSandbox, hasAPI := false, false
	for _, rule := range sandbox.Spec.Egress {
		for _, peer := range rule.To {
			if peer.NamespaceSelector != nil && peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] == "hive-test-sandbox" {
				hasSandbox = true
			}
			if peer.IPBlock != nil && peer.IPBlock.CIDR == "192.0.2.10/32" {
				hasAPI = true
			}
		}
	}
	if !hasSandbox || !hasAPI {
		t.Fatalf("unexpected sandbox peers: %#v", sandbox.Spec.Egress)
	}
	registry := byName["allow-egress-cap-registry"]
	if len(registry.Spec.Egress) != 1 || registry.Spec.Egress[0].To[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "hive-test-registry" {
		t.Fatalf("unexpected registry peers: %#v", registry.Spec.Egress)
	}
	telegram := byName["allow-egress-cap-telegram"]
	if len(telegram.Spec.Egress) != 14 || telegram.Spec.Egress[0].To[0].IPBlock == nil {
		t.Fatalf("unexpected telegram CIDR rules: %d", len(telegram.Spec.Egress))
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

func TestBuildNamespaceUsesOnlyBuildPresets(t *testing.T) {
	policies, err := Build(Input{Namespace: "hive-test", BuildNamespace: "hive-test-build", DNSNamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"}}, DNSPodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}}, Presets: map[string][]networkingv1.NetworkPolicyEgressRule{"agent-only": {{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "192.0.2.0/24"}}}}}}, BuildPresets: map[string][]networkingv1.NetworkPolicyEgressRule{"build-only": {{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "198.51.100.0/24"}}}}}}, Capabilities: []egressrequirements.Requirement{{Capability: "registry", Workload: egressrequirements.BuildkitWorkload, Target: egressrequirements.Target{Kind: egressrequirements.CIDRTarget, CIDR: func() *netip.Prefix { p := netip.MustParsePrefix("203.0.113.0/24"); return &p }()}, Ports: []egressrequirements.Port{{Protocol: corev1.ProtocolTCP, Port: 443}}}}})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*networkingv1.NetworkPolicy{}
	for _, p := range policies {
		if p.Namespace == "hive-test-build" {
			byName[p.Name] = p
		}
	}
	for _, name := range []string{"default-deny-egress", "allow-egress-base", "allow-egress-preset-build-only", "allow-egress-cap-registry"} {
		if byName[name] == nil {
			t.Errorf("missing build policy %s", name)
		}
	}
	if byName["allow-egress-preset-agent-only"] != nil || byName["allow-egress-same-namespace"] != nil {
		t.Fatal("agent-only policy leaked into build namespace")
	}
}

func TestBuildNamespaceHostPresetEgressBuildsCiliumPolicy(t *testing.T) {
	_, policies, err := BuildObjects(Input{
		Namespace:        "hive-test",
		BuildNamespace:   "hive-test-build",
		Cilium:           true,
		BuildPresets:     map[string][]networkingv1.NetworkPolicyEgressRule{"docker-hub": nil},
		BuildPresetHosts: map[string][]v1alpha1.EgressPresetHost{"docker-hub": {{Names: []string{"registry-1.docker.io"}, Ports: []networkingv1.NetworkPolicyPort{{Protocol: func() *corev1.Protocol { p := corev1.ProtocolTCP; return &p }(), Port: func() *intstr.IntOrString { p := intstr.FromInt(443); return &p }()}}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(policies) != 1 {
		t.Fatalf("Cilium policies = %d, want 1", len(policies))
	}
	got := policies[0]
	if got.GetNamespace() != "hive-test-build" || got.GetName() != "allow-egress-preset-docker-hub-hosts" || got.GetLabels()[PresetLabel] != "docker-hub" {
		t.Fatalf("metadata = %#v", got.Object["metadata"])
	}
	egress, found, err := unstructured.NestedSlice(got.Object, "spec", "egress")
	if err != nil || !found || len(egress) != 2 {
		t.Fatalf("egress = %#v, found=%v, err=%v", egress, found, err)
	}
	fqdns, found, err := unstructured.NestedSlice(egress[1].(map[string]any), "toFQDNs")
	if err != nil || !found || fqdns[0].(map[string]any)["matchName"] != "registry-1.docker.io" {
		t.Fatalf("toFQDNs = %#v, found=%v, err=%v", fqdns, found, err)
	}
	ports, found, err := unstructured.NestedSlice(egress[1].(map[string]any), "toPorts")
	if err != nil || !found || len(ports) != 1 {
		t.Fatalf("toPorts = %#v, found=%v, err=%v", ports, found, err)
	}
}
