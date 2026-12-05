package instances

import (
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	appsv1 "k8s.io/api/apps/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"
)

func renderAgentHiveChartNP(t *testing.T, np map[string]any) (map[string]string, error) {
	t.Helper()
	chart, err := loader.LoadDir("../../charts/agenthive")
	if err != nil {
		t.Fatal(err)
	}
	vals := map[string]any{"auth": map[string]any{"mode": "none"}}
	if np != nil {
		vals["networkPolicy"] = np
	}
	values, err := chartutil.ToRenderValues(chart, vals, chartutil.ReleaseOptions{Name: "agenthive", Namespace: "agenthive"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return engine.Render(chart, values)
}

func renderedClusterRole(t *testing.T, out map[string]string) rbacv1.ClusterRole {
	t.Helper()
	for name, doc := range out {
		if !strings.HasSuffix(name, "/clusterrole.yaml") {
			continue
		}
		var cr rbacv1.ClusterRole
		if err := yaml.Unmarshal([]byte(doc), &cr); err != nil {
			t.Fatal(err)
		}
		return cr
	}
	t.Fatal("clusterrole.yaml not rendered")
	return rbacv1.ClusterRole{}
}

func hasCiliumRule(cr rbacv1.ClusterRole) bool {
	for _, r := range cr.Rules {
		for _, g := range r.APIGroups {
			if g == "cilium.io" {
				return true
			}
		}
	}
	return false
}

func TestAgentHiveChartCiliumRBAC(t *testing.T) {
	cases := []struct {
		name string
		np   map[string]any
		want bool
	}{
		{"defaults (auto)", nil, true},
		{"auto", map[string]any{"ciliumGatewayIngress": "auto"}, true},
		{"false (bool)", map[string]any{"ciliumGatewayIngress": false}, true},
		{"false (string)", map[string]any{"ciliumGatewayIngress": "false"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := renderAgentHiveChartNP(t, tc.np)
			if err != nil {
				t.Fatal(err)
			}
			if got := hasCiliumRule(renderedClusterRole(t, out)); got != tc.want {
				t.Fatalf("cilium.io rule present = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAgentHiveChartNetworkPolicyEnv(t *testing.T) {
	out, err := renderAgentHiveChartNP(t, map[string]any{
		"mode":                 "restricted-cilium",
		"exposedPorts":         "restricted",
		"ciliumGatewayIngress": false,
		"ingressFrom":          []any{map[string]any{"namespaceSelector": map[string]any{"matchLabels": map[string]any{"kubernetes.io/metadata.name": "ingress"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var dep appsv1.Deployment
	for name, doc := range out {
		if strings.HasSuffix(name, "/deployment.yaml") {
			if err := yaml.Unmarshal([]byte(doc), &dep); err != nil {
				t.Fatal(err)
			}
		}
	}
	env := map[string]string{}
	for _, e := range dep.Spec.Template.Spec.Containers[0].Env {
		env[e.Name] = e.Value
	}
	want := map[string]string{
		"AGENTHIVE_NETWORK_POLICY_MODE":                   "restricted-cilium",
		"AGENTHIVE_NETWORK_POLICY_EXPOSED_PORTS":          "restricted",
		"AGENTHIVE_NETWORK_POLICY_CILIUM_GATEWAY_INGRESS": "false",
		"AGENTHIVE_NETWORK_POLICY_INGRESS_FROM":           `[{"namespaceSelector":{"matchLabels":{"kubernetes.io/metadata.name":"ingress"}}}]`,
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("%s = %q, want %q", k, env[k], v)
		}
	}
}

func TestAgentHiveChartNetworkPolicyFails(t *testing.T) {
	cases := []struct {
		np   map[string]any
		want string
	}{
		{map[string]any{"exposedPorts": "closed"}, `networkPolicy.exposedPorts must be "open" or "restricted"`},
		{map[string]any{"ciliumGatewayIngress": "on"}, `networkPolicy.ciliumGatewayIngress must be "auto" or false`},
		{map[string]any{"ciliumGatewayIngress": true}, `networkPolicy.ciliumGatewayIngress must be "auto" or false`},
		{map[string]any{"mode": "bogus"}, `networkPolicy.mode must be empty, open, restricted, or restricted-cilium`},
	}
	for _, tc := range cases {
		_, err := renderAgentHiveChartNP(t, tc.np)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("values %v: err = %v, want it to contain %q", tc.np, err, tc.want)
		}
	}
}
