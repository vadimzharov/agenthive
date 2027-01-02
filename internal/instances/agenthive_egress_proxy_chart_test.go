package instances

import (
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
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
