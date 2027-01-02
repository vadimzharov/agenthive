package instances

import (
	"net/netip"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	networkingv1 "k8s.io/api/networking/v1"
	"sigs.k8s.io/yaml"
)

func renderAgentHiveProxyChart(t *testing.T, overrides map[string]any) map[string]string {
	t.Helper()
	chart, err := loader.LoadDir("../../charts/agenthive")
	if err != nil {
		t.Fatal(err)
	}
	values, err := chartutil.ToRenderValues(chart, overrides, chartutil.ReleaseOptions{Name: "agenthive", Namespace: "agenthive"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := engine.Render(chart, values)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAgentHiveEgressProxyPolicyAddressRanges(t *testing.T) {
	out := renderAgentHiveProxyChart(t, map[string]any{
		"auth":        map[string]any{"mode": "none"},
		"egressProxy": map[string]any{"enabled": true, "blockedCIDRs": []any{"203.0.113.0/24", "2001:db8:1234::/48"}},
	})
	var policies []*networkingv1.NetworkPolicy
	for name, doc := range out {
		if !strings.Contains(name, "egress-proxy.yaml") || strings.TrimSpace(doc) == "" {
			continue
		}
		for _, part := range strings.Split(doc, "\n---\n") {
			var candidate networkingv1.NetworkPolicy
			if err := yaml.Unmarshal([]byte(part), &candidate); err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(candidate.Name, "agenthive-egress-proxy") && candidate.Kind == "NetworkPolicy" {
				policies = append(policies, &candidate)
			}
		}
	}
	if len(policies) != 2 {
		t.Fatal("proxy NetworkPolicy was not rendered")
	}
	allowedByPolicy := func(address string) bool {
		ip := netip.MustParseAddr(address)
		for _, policy := range policies {
			for _, rule := range policy.Spec.Egress {
				for _, peer := range rule.To {
					if peer.IPBlock == nil {
						continue
					}
					prefix := netip.MustParsePrefix(peer.IPBlock.CIDR)
					if !prefix.Contains(ip) {
						continue
					}
					blocked := false
					for _, except := range peer.IPBlock.Except {
						blocked = blocked || netip.MustParsePrefix(except).Contains(ip)
					}
					if !blocked {
						return true
					}
				}
			}
		}
		return false
	}
	for _, tc := range []struct {
		address string
		allow   bool
	}{
		{"8.8.8.8", true}, {"10.0.0.1", false}, {"100.64.0.1", false},
		{"127.0.0.1", false}, {"169.254.169.254", false}, {"203.0.113.12", false},
		{"2001:4860:4860::8888", true}, {"fc00::1", false}, {"fe80::1", false},
		{"::ffff:8.8.8.8", false}, {"2001:db8:1234::1", false},
	} {
		if got := allowedByPolicy(tc.address); got != tc.allow {
			t.Errorf("egress policy allows %s = %t, want %t", tc.address, got, tc.allow)
		}
	}
	policy := policies[0]
	if len(policy.Spec.Ingress) != 2 || len(policy.Spec.Ingress[0].Ports) != 1 || len(policy.Spec.Ingress[1].Ports) != 1 {
		t.Fatalf("unexpected proxy ingress rules: %#v", policy.Spec.Ingress)
	}
	if policy.Spec.Ingress[0].Ports[0].Port == nil || policy.Spec.Ingress[0].Ports[0].Port.IntValue() != 3128 || policy.Spec.Ingress[0].From[0].NamespaceSelector == nil {
		t.Fatalf("agent ingress must be namespace selected on port 3128: %#v", policy.Spec.Ingress[0])
	}
	if policy.Spec.Ingress[1].Ports[0].Port == nil || policy.Spec.Ingress[1].Ports[0].Port.IntValue() != 8444 || policy.Spec.Ingress[1].From[0].PodSelector == nil {
		t.Fatalf("control ingress must be pod selected on port 8444: %#v", policy.Spec.Ingress[1])
	}
}

func TestAgentHiveEgressProxyChartDisabledAndEnabled(t *testing.T) {
	disabled := renderAgentHiveProxyChart(t, map[string]any{"auth": map[string]any{"mode": "none"}})
	for name, doc := range disabled {
		if strings.Contains(name, "egress-proxy") && strings.TrimSpace(doc) != "" {
			t.Fatalf("disabled proxy rendered in %s", name)
		}
	}
	enabled := renderAgentHiveProxyChart(t, map[string]any{
		"auth":        map[string]any{"mode": "none"},
		"egressProxy": map[string]any{"enabled": true, "blockedCIDRs": []any{"203.0.113.0/24"}},
	})
	combined := strings.Join(mapValues(enabled), "\n")
	for _, want := range []string{
		"name: agenthive-egress-proxy", "containerPort: 3128", "containerPort: 8444",
		"maxUnavailable: 0", "terminationGracePeriodSeconds: 630",
		"AGENTHIVE_EGRESS_PROXY_ENABLED", "203.0.113.0/24", "agenthive.io/instance-id",
		"readOnlyRootFilesystem: true", "runAsNonRoot: true",
	} {
		if !strings.Contains(combined, want) {
			t.Errorf("enabled proxy render is missing %q", want)
		}
	}
}

func mapValues(m map[string]string) []string {
	values := make([]string, 0, len(m))
	for _, value := range m {
		values = append(values, value)
	}
	return values
}
