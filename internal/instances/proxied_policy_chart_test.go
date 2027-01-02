package instances

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	"github.com/vadimzharov/agenthive/internal/egresspolicy"
	"github.com/vadimzharov/agenthive/internal/egressrequirements"
	"github.com/vadimzharov/agenthive/internal/netdiagram"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

func TestProxiedPolicySetBlocksDirectPublicAccessIncludingInstanceChart(t *testing.T) {
	privateCIDR := netip.MustParsePrefix("10.20.0.0/16")
	publicCIDR := netip.MustParsePrefix("8.8.8.0/24")
	requirements := proxiedEgressRequirements([]egressrequirements.Requirement{
		{Capability: "external-host", Workload: egressrequirements.AgentWorkload, Target: egressrequirements.Target{Kind: egressrequirements.HostTarget, Host: "example.org"}, Ports: []egressrequirements.Port{{Protocol: corev1.ProtocolTCP, Port: 443}}},
		{Capability: "public-range", Workload: egressrequirements.AgentWorkload, Target: egressrequirements.Target{Kind: egressrequirements.CIDRTarget, CIDR: &publicCIDR}, Ports: []egressrequirements.Port{{Protocol: corev1.ProtocolTCP, Port: 443}}},
		{Capability: "public-build-range", Workload: egressrequirements.BuildkitWorkload, Target: egressrequirements.Target{Kind: egressrequirements.CIDRTarget, CIDR: &publicCIDR}, Ports: []egressrequirements.Port{{Protocol: corev1.ProtocolTCP, Port: 443}}},
		{Capability: "internal-range", Workload: egressrequirements.AgentWorkload, Target: egressrequirements.Target{Kind: egressrequirements.CIDRTarget, CIDR: &privateCIDR}, Ports: []egressrequirements.Port{{Protocol: corev1.ProtocolTCP, Port: 443}}},
		{Capability: "internal-selector", Workload: egressrequirements.AgentWorkload, Target: egressrequirements.Target{Kind: egressrequirements.SelectorTarget, NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "registry"}}, PodSelector: &metav1.LabelSelector{}}},
		{Capability: "internal-api", Workload: egressrequirements.AgentWorkload, Target: egressrequirements.Target{Kind: egressrequirements.KubeAPIServerTarget}, Ports: []egressrequirements.Port{{Protocol: corev1.ProtocolTCP, Port: 443}}},
	})
	policies, err := egresspolicy.Build(egresspolicy.Input{
		Namespace: "agent", SandboxNamespace: "agent-sandbox", BuildNamespace: "agent-build",
		ProxyEnabled: true, ProxyNamespace: "agenthive",
		Capabilities: requirements, KubeAPIServerIPs: []netip.Prefix{privateCIDR},
		DNSNamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"}},
		DNSPodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, policy := range policies {
		if strings.Contains(policy.Name, "external-host") || strings.Contains(policy.Name, "public-range") {
			t.Errorf("public capability egress remained direct: %s", policy.Name)
		}
	}
	for _, expected := range []string{"allow-egress-cap-internal-range", "allow-egress-cap-internal-selector", "allow-egress-cap-internal-api"} {
		found := false
		for _, policy := range policies {
			found = found || policy.Name == expected
		}
		if !found {
			t.Errorf("internal capability policy %s was removed", expected)
		}
	}
	chartPolicies := renderProxiedInstanceChartPolicies(t)
	policies = append(policies, chartPolicies...)
	for _, namespace := range []string{"agent", "agent-sandbox", "agent-build"} {
		var inNamespace []*networkingv1.NetworkPolicy
		for _, policy := range policies {
			if policy.Namespace == namespace {
				inNamespace = append(inNamespace, policy)
			}
		}
		lines := netdiagram.AnalyzeEgress(netdiagram.EgressInput{Namespace: namespace, Policies: inNamespace})
		for _, line := range lines {
			if line.ID == "internet" && line.State != netdiagram.StateBlocked {
				t.Errorf("%s has direct public egress: %+v", namespace, line)
			}
		}
	}
}

func TestAllShippedCapabilitiesCannotOpenPublicEgressForProxiedAgent(t *testing.T) {
	seeds := capabilityseeds.Seeds()
	definitions := make([]v1alpha1.AgentCapability, 0, len(seeds))
	ctx := egressrequirements.AgentContext{AgentNamespace: "agent", BuildNamespace: "agent-build", CapabilityNamespaces: map[string]string{}}
	for _, seed := range seeds {
		var definition v1alpha1.AgentCapability
		if err := yaml.Unmarshal([]byte(seed.YAML), &definition); err != nil {
			t.Fatalf("parse shipped capability %s: %v", seed.ID, err)
		}
		if definition.Spec.ShortName == "" {
			definition.Spec.ShortName = definition.Name
		}
		ctx.CapabilityNamespaces[definition.Spec.ShortName] = "agent-" + definition.Spec.ShortName
		definitions = append(definitions, definition)
	}
	var requirements []egressrequirements.Requirement
	for i := range definitions {
		got, err := egressrequirements.ForCapability(&definitions[i], ctx)
		if err != nil {
			t.Fatalf("resolve shipped capability %s: %v", definitions[i].Name, err)
		}
		requirements = append(requirements, got...)
	}
	requirements = proxiedEgressRequirements(requirements)
	apiIP := netip.MustParsePrefix("10.0.0.1/32")
	policies, err := egresspolicy.Build(egresspolicy.Input{
		Namespace: "agent", SandboxNamespace: "agent-sandbox", BuildNamespace: "agent-build",
		ProxyEnabled: true, ProxyNamespace: "agenthive", Capabilities: requirements,
		KubeAPIServerIPs:     []netip.Prefix{apiIP},
		DNSNamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"}},
		DNSPodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, namespace := range []string{"agent", "agent-sandbox", "agent-build"} {
		local := []*networkingv1.NetworkPolicy{}
		for _, policy := range policies {
			if policy.Namespace == namespace {
				local = append(local, policy)
			}
		}
		for _, line := range netdiagram.AnalyzeEgress(netdiagram.EgressInput{Namespace: namespace, Policies: local}) {
			if line.ID == "internet" && line.State != netdiagram.StateBlocked {
				t.Errorf("%s has public egress through shipped capabilities: %+v", namespace, line)
			}
		}
	}
}

func renderProxiedInstanceChartPolicies(t *testing.T) []*networkingv1.NetworkPolicy {
	t.Helper()
	chart, err := loader.LoadDir("../../charts/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	rawValues := map[string]interface{}{
		"agentType": "opencode", "mode": "persistent",
		"runtimeImage": map[string]interface{}{"repository": "example/runtime", "tag": "test"},
		"buildkit":     map[string]interface{}{"enabled": true, "namespace": "agent-build"},
	}
	values, err := chartutil.ToRenderValues(chart, withAgentValues(rawValues), chartutil.ReleaseOptions{Name: "agent", Namespace: "agent"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, values)
	if err != nil {
		t.Fatal(err)
	}
	var policies []*networkingv1.NetworkPolicy
	for name, manifest := range rendered {
		if !strings.Contains(manifest, "kind: NetworkPolicy") {
			continue
		}
		var policy networkingv1.NetworkPolicy
		if err := yaml.Unmarshal([]byte(manifest), &policy); err != nil {
			t.Fatalf("parse rendered policy %s: %v", name, err)
		}
		policies = append(policies, &policy)
	}
	return policies
}
