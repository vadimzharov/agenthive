package egressrequirements

import (
	"net/netip"
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
)

func TestForCapabilitySeedRequirements(t *testing.T) {
	for _, seed := range capabilityseeds.Seeds() {
		t.Run(seed.ID, func(t *testing.T) {
			var def v1alpha1.AgentCapability
			if err := yaml.Unmarshal([]byte(seed.YAML), &def); err != nil {
				t.Fatal(err)
			}
			ctx := AgentContext{CapabilityNamespaces: map[string]string{"registry": "hive-test-registry", "sandbox": "hive-test-sandbox"}}
			got, err := ForCapability(&def, ctx)
			if err != nil {
				t.Fatal(err)
			}
			want := expectedSeedRequirements(seed.ID)
			if !reflect.DeepEqual(canonical(got), canonical(want)) {
				t.Fatalf("requirements = %#v, want %#v", got, want)
			}
		})
	}
}

func expectedSeedRequirements(id string) []Requirement {
	capability := id
	if id == "registry" {
		capability = "registry"
	}
	switch id {
	case "registry":
		target := Target{Kind: SelectorTarget, NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "hive-test-registry"}}}
		return []Requirement{
			{Capability: capability, Workload: AgentWorkload, Target: target, Ports: []Port{{Protocol: corev1.ProtocolTCP, Port: 5000}}},
			{Capability: capability, Workload: BuildkitWorkload, Target: target, Ports: []Port{{Protocol: corev1.ProtocolTCP, Port: 5000}}},
		}
	case "k8s-sandbox":
		return []Requirement{
			{Capability: "sandbox", Workload: AgentWorkload, Target: Target{Kind: SelectorTarget, NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "hive-test-sandbox"}}}},
			{Capability: "sandbox", Workload: AgentWorkload, Target: Target{Kind: KubeAPIServerTarget}, Ports: []Port{{Protocol: corev1.ProtocolTCP, Port: 6443}}},
		}
	case "code-server":
		return []Requirement{
			{Capability: "ide", Workload: AgentWorkload, Target: Target{Kind: HostTarget, Host: "open-vsx.org"}, Ports: []Port{{Protocol: corev1.ProtocolTCP, Port: 443}}},
			{Capability: "ide", Workload: AgentWorkload, Target: Target{Kind: HostTarget, Host: "marketplace.visualstudio.com"}, Ports: []Port{{Protocol: corev1.ProtocolTCP, Port: 443}}},
			{Capability: "ide", Workload: AgentWorkload, Target: Target{Kind: HostTarget, Host: "*.gallerycdn.vsassets.io"}, Ports: []Port{{Protocol: corev1.ProtocolTCP, Port: 443}}},
		}
	case "telegram":
		prefixes := []string{"91.108.56.0/22", "91.108.4.0/22", "91.108.8.0/22", "91.108.16.0/22", "91.108.12.0/22", "149.154.160.0/20", "91.105.192.0/23", "91.108.20.0/22", "185.76.151.0/24", "2001:b28:f23d::/48", "2001:b28:f23f::/48", "2001:67c:4e8::/48", "2001:b28:f23c::/48", "2a0a:f280::/32"}
		out := make([]Requirement, 0, len(prefixes))
		for _, prefix := range prefixes {
			out = append(out, Requirement{Capability: "telegram", Workload: AgentWorkload, Target: Target{Kind: CIDRTarget, CIDR: ptrPrefix(prefix)}, Ports: []Port{{Protocol: corev1.ProtocolTCP, Port: 443}}})
		}
		out = append(out, Requirement{Capability: "telegram", Workload: AgentWorkload, Target: Target{Kind: HostTarget, Host: "api.telegram.org"}, Ports: []Port{{Protocol: corev1.ProtocolTCP, Port: 443}}})
		return out
	}
	return nil
}

func ptrPrefix(value string) *netip.Prefix { p := netip.MustParsePrefix(value); return &p }

func canonical(in []Requirement) []Requirement {
	out, err := normalizeRequirements(in)
	if err != nil {
		panic(err)
	}
	return out
}
