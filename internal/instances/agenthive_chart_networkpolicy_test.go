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

func renderAgentHiveChartNPWithAPI(t *testing.T, np map[string]any, apiVersions []string) (map[string]string, error) {
	t.Helper()
	chart, err := loader.LoadDir("../../charts/agenthive")
	if err != nil {
		return nil, err
	}
	vals := map[string]any{"auth": map[string]any{"mode": "none"}}
	if np != nil {
		vals["networkPolicy"] = np
	}
	caps := chartutil.DefaultCapabilities
	caps.APIVersions = nil
	for _, v := range apiVersions {
		caps.APIVersions = append(caps.APIVersions, v)
	}
	values, err := chartutil.ToRenderValues(chart, vals, chartutil.ReleaseOptions{Name: "agenthive", Namespace: "agenthive"}, caps)
	if err != nil {
		return nil, err
	}
	return engine.Render(chart, values)
}

func TestAgentHiveChartSandboxNetworkPolicyGuard(t *testing.T) {
	// Render with the API version explicitly switched on, so object checks
	// always run regardless of the local kube server version.
	outWithAPI, err := renderAgentHiveChartNPWithAPI(t, nil, []string{
		"admissionregistration.k8s.io/v1/ValidatingAdmissionPolicy",
	})
	if err != nil {
		t.Fatal(err)
	}
	guardDoc, hasGuard := outWithAPI["agenthive/templates/sandbox-networkpolicy-guard.yaml"]
	if !hasGuard {
		t.Fatal("sandbox-networkpolicy-guard.yaml not rendered")
	}
	if !strings.Contains(guardDoc, "ValidatingAdmissionPolicy") {
		t.Fatal("expected ValidatingAdmissionPolicy in rendered output with API version enabled")
	}

	// Parse all YAML documents.
	var npPolicyFound, ciliumPolicyFound, npBindingFound, ciliumBindingFound bool
	var npPolicyOps, ciliumPolicyOps []string
	type exprStruct struct{ Expression string }
	var npPolicyMatchConditions, ciliumPolicyMatchConditions []exprStruct
	var npPolicyValidations, ciliumPolicyValidations []exprStruct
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
			Spec struct {
				MatchConstraints struct {
					ResourceRules []struct {
						Operations []string `json:"operations"`
					} `json:"resourceRules"`
				} `json:"matchConstraints"`
				MatchConditions []exprStruct `json:"matchConditions"`
				Validations     []exprStruct `json:"validations"`
			} `json:"spec"`
		}
		if err := yaml.Unmarshal([]byte(d), &meta); err != nil {
			continue
		}
		switch meta.Kind {
		case "ValidatingAdmissionPolicy":
			switch meta.Metadata.Name {
			case "agenthive-sandbox-networkpolicy":
				npPolicyFound = true
				for _, rr := range meta.Spec.MatchConstraints.ResourceRules {
					npPolicyOps = append(npPolicyOps, rr.Operations...)
				}
				npPolicyMatchConditions = append(npPolicyMatchConditions, meta.Spec.MatchConditions...)
				npPolicyValidations = append(npPolicyValidations, meta.Spec.Validations...)
			case "agenthive-sandbox-ciliumnetworkpolicy":
				ciliumPolicyFound = true
				for _, rr := range meta.Spec.MatchConstraints.ResourceRules {
					ciliumPolicyOps = append(ciliumPolicyOps, rr.Operations...)
				}
				ciliumPolicyMatchConditions = append(ciliumPolicyMatchConditions, meta.Spec.MatchConditions...)
				ciliumPolicyValidations = append(ciliumPolicyValidations, meta.Spec.Validations...)
			}
		case "ValidatingAdmissionPolicyBinding":
			switch meta.Metadata.Name {
			case "agenthive-sandbox-networkpolicy":
				npBindingFound = true
			case "agenthive-sandbox-ciliumnetworkpolicy":
				ciliumBindingFound = true
			}
		}
	}
	if !npPolicyFound {
		t.Error("agenthive-sandbox-networkpolicy ValidatingAdmissionPolicy not rendered")
	}
	if !npBindingFound {
		t.Error("agenthive-sandbox-networkpolicy ValidatingAdmissionPolicyBinding not rendered")
	}
	if !ciliumPolicyFound {
		t.Error("agenthive-sandbox-ciliumnetworkpolicy ValidatingAdmissionPolicy not rendered")
	}
	if !ciliumBindingFound {
		t.Error("agenthive-sandbox-ciliumnetworkpolicy ValidatingAdmissionPolicyBinding not rendered")
	}

	// Assert operations are upper case.
	for _, op := range append(npPolicyOps, ciliumPolicyOps...) {
		for _, want := range []string{"CREATE", "UPDATE", "DELETE"} {
			if op == want {
				continue
			}
		}
		if op != "CREATE" && op != "UPDATE" && op != "DELETE" {
			t.Errorf("unexpected operation %q, want CREATE/UPDATE/DELETE", op)
		}
	}

	// Assert the requester condition uses request.userInfo.username.
	foundUsernameCond := false
	for _, mc := range npPolicyMatchConditions {
		if strings.Contains(mc.Expression, "request.userInfo.username") {
			foundUsernameCond = true
			break
		}
	}
	if !foundUsernameCond {
		t.Error("networkpolicy policy missing request.userInfo.username match condition")
	}

	// Assert every expression is a non-empty string.
	checkExpressions := func(name string, conditions, validations []exprStruct) {
		for _, mc := range conditions {
			if mc.Expression == "" {
				t.Errorf("%s: empty match condition expression", name)
			}
		}
		for _, v := range validations {
			if v.Expression == "" {
				t.Errorf("%s: empty validation expression", name)
			}
		}
	}
	checkExpressions("networkpolicy", npPolicyMatchConditions, npPolicyValidations)
	checkExpressions("ciliumnetworkpolicy", ciliumPolicyMatchConditions, ciliumPolicyValidations)

	// Render without the API version: the template should render but produce
	// no ValidatingAdmissionPolicy objects.
	outWithoutAPI, err := renderAgentHiveChartNPWithAPI(t, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	guardDocNoAPI, hasGuardNoAPI := outWithoutAPI["agenthive/templates/sandbox-networkpolicy-guard.yaml"]
	if !hasGuardNoAPI {
		t.Fatal("sandbox-networkpolicy-guard.yaml not rendered without API version")
	}
	if strings.Contains(guardDocNoAPI, "ValidatingAdmissionPolicy") {
		t.Error("expected no ValidatingAdmissionPolicy when API version is not available")
	}
}
