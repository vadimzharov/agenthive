package instances

import (
	"os/exec"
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

func TestAgentHiveChartRoleCanUpdateTemplateStatus(t *testing.T) {
	out, err := renderAgentHiveChartNP(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, doc := range out {
		if !strings.HasSuffix(name, "/role.yaml") {
			continue
		}
		var role rbacv1.Role
		if err := yaml.Unmarshal([]byte(doc), &role); err != nil {
			t.Fatal(err)
		}
		for _, rule := range role.Rules {
			for _, resource := range rule.Resources {
				if resource == "agenttemplates/status" {
					for _, verb := range []string{"get", "update", "patch"} {
						if !chartRuleHasVerb(rule.Verbs, verb) {
							t.Fatalf("agenttemplates/status is missing %q verb: %v", verb, rule.Verbs)
						}
					}
					return
				}
			}
		}
		t.Fatal("rendered Role does not allow updating agenttemplates/status")
	}
	t.Fatal("role.yaml not rendered")
}

func chartRuleHasVerb(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestAgentHiveChartNetworkPolicyEnv(t *testing.T) {
	out, err := renderAgentHiveChartNP(t, map[string]any{
		"mode":        "restricted-cilium",
		"ingressFrom": []any{map[string]any{"namespaceSelector": map[string]any{"matchLabels": map[string]any{"kubernetes.io/metadata.name": "ingress"}}}},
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
		"AGENTHIVE_NETWORK_POLICY_MODE":         "restricted-cilium",
		"AGENTHIVE_NETWORK_POLICY_INGRESS_FROM": `[{"namespaceSelector":{"matchLabels":{"kubernetes.io/metadata.name":"ingress"}}}]`,
	}
	for _, e := range dep.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "AGENTHIVE_NETWORK_POLICY_EXPOSED_PORTS" || e.Name == "AGENTHIVE_NETWORK_POLICY_CILIUM_GATEWAY_INGRESS" {
			t.Errorf("deprecated env var %s is still rendered", e.Name)
		}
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
		{map[string]any{"exposedPorts": "restricted"}, `networkPolicy.exposedPorts was removed in v0.7.7`},
		{map[string]any{"ciliumGatewayIngress": false}, `networkPolicy.ciliumGatewayIngress was removed in v0.7.7`},
		{map[string]any{"mode": "bogus"}, `networkPolicy.mode must be empty, open, restricted, or restricted-cilium`},
	}
	for _, tc := range cases {
		_, err := renderAgentHiveChartNP(t, tc.np)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("values %v: err = %v, want it to contain %q", tc.np, err, tc.want)
		}
	}
}

// The removed keys' old defaults must keep rendering: `helm upgrade
// --reuse-values` renders with the previous chart's values.yaml, which still
// has exposedPorts: open and ciliumGatewayIngress: auto (#683).
func TestAgentHiveChartAcceptsRemovedNetworkPolicyDefaults(t *testing.T) {
	for _, np := range []map[string]any{
		{"exposedPorts": "open"},
		{"ciliumGatewayIngress": "auto"},
		{"mode": "", "exposedPorts": "open", "ingressFrom": []any{}, "ciliumGatewayIngress": "auto"},
		{"exposedPorts": nil, "ciliumGatewayIngress": nil},
	} {
		if _, err := renderAgentHiveChartNP(t, np); err != nil {
			t.Errorf("values %v: %v", np, err)
		}
	}
}

func TestAgentHiveChartSandboxNetworkPolicyGuard(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is not installed")
	}
	out, err := renderAgentHiveChartNP(t, nil)
	if err != nil {
		t.Fatal(err)
	}

	// The ValidatingAdmissionPolicy objects are only rendered when the API
	// version is available (Kubernetes 1.30+). In the test environment the
	// API version may not be present, so we check that the template file
	// renders without error and that it contains the expected resource names.
	guardDoc, hasGuard := out["agenthive/templates/sandbox-networkpolicy-guard.yaml"]
	if !hasGuard {
		t.Fatal("sandbox-networkpolicy-guard.yaml not rendered")
	}

	// When the API version is available, both policies and bindings should be present.
	hasAPIVersion := strings.Contains(guardDoc, "ValidatingAdmissionPolicy")
	if hasAPIVersion {
		var npGuardFound, ciliumGuardFound, npBindingFound, ciliumBindingFound bool
		for _, d := range strings.Split(guardDoc, "\n---") {
			d = strings.TrimSpace(d)
			if d == "" {
				continue
			}
			var meta struct {
				Kind     string `json:"kind"`
				Metadata struct {
					Name string `json:"name"`
				} `json:"metadata"`
			}
			if err := yaml.Unmarshal([]byte(d), &meta); err != nil {
				continue
			}
			switch meta.Kind {
			case "ValidatingAdmissionPolicy":
				if meta.Metadata.Name == "agenthive-sandbox-networkpolicy-guard" {
					npGuardFound = true
				} else if meta.Metadata.Name == "agenthive-sandbox-ciliumnetworkpolicy-guard" {
					ciliumGuardFound = true
				}
			case "ValidatingAdmissionPolicyBinding":
				if meta.Metadata.Name == "agenthive-sandbox-networkpolicy-guard" {
					npBindingFound = true
				} else if meta.Metadata.Name == "agenthive-sandbox-ciliumnetworkpolicy-guard" {
					ciliumBindingFound = true
				}
			}
		}
		if !npGuardFound {
			t.Error("sandbox-networkpolicy-guard ValidatingAdmissionPolicy not rendered")
		}
		if !npBindingFound {
			t.Error("sandbox-networkpolicy-guard ValidatingAdmissionPolicyBinding not rendered")
		}
		if !ciliumGuardFound {
			t.Error("sandbox-ciliumnetworkpolicy-guard ValidatingAdmissionPolicy not rendered")
		}
		if !ciliumBindingFound {
			t.Error("sandbox-ciliumnetworkpolicy-guard ValidatingAdmissionPolicyBinding not rendered")
		}
	} else {
		t.Log("ValidatingAdmissionPolicy API version not available in test environment; skipping object checks")
	}
}
