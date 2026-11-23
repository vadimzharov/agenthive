package instances

import (
	"os"
	"slices"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"

	"github.com/vadimzharov/agenthive/charts"
)

// kindToResource maps a Kubernetes kind (from a rendered instance-chart
// manifest) to the (apiGroup, resource) pair used in the ClusterRole rules.
// If a rendered kind is not in this map the test fails, so every new chart
// template kind must add an entry here (and the matching ClusterRole rule).
var kindToResource = map[string]struct {
	apiGroup string
	resource string
}{
	"ConfigMap":             {"", "configmaps"},
	"Deployment":            {"apps", "deployments"},
	"ServiceAccount":        {"", "serviceaccounts"},
	"Secret":                {"", "secrets"},
	"Service":               {"", "services"},
	"StatefulSet":           {"apps", "statefulsets"},
	"Job":                   {"batch", "jobs"},
	"PersistentVolumeClaim": {"", "persistentvolumeclaims"},
	"NetworkPolicy":         {"networking.k8s.io", "networkpolicies"},
	"Ingress":               {"networking.k8s.io", "ingresses"},
	"HTTPRoute":             {"gateway.networking.k8s.io", "httproutes"},
}

// requiredVerbs are the verbs every Helm-managed kind must have in the
// ClusterRole so Helm's upgrade path works (get, create, patch for the
// 3-way merge, delete for dropped resources).
var requiredVerbs = []string{"get", "create", "patch", "delete"}

// renderAgentHiveChartClusterRole renders charts/agenthive and returns the
// rendered clusterrole.yaml manifest. The ciliumGatewayIngress value
// ("auto", "false") controls whether the CiliumNetworkPolicy rule is
// included; both variants are tested.
func renderAgentHiveChartClusterRole(t *testing.T, ciliumGatewayIngress string) rbacv1.ClusterRole {
	t.Helper()
	chart, err := loader.LoadDir("../../charts/agenthive")
	if err != nil {
		t.Fatal(err)
	}
	values, err := chartutil.ToRenderValues(
		chart,
		map[string]interface{}{
			"auth": map[string]interface{}{"mode": "none"},
			"networkPolicy": map[string]interface{}{
				"ciliumGatewayIngress": ciliumGatewayIngress,
			},
		},
		chartutil.ReleaseOptions{Name: "agenthive", Namespace: "agenthive"},
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, values)
	if err != nil {
		t.Fatal(err)
	}
	var cr rbacv1.ClusterRole
	for name, manifest := range rendered {
		if !strings.Contains(name, "clusterrole.yaml") || manifest == "" {
			continue
		}
		if err := yaml.Unmarshal([]byte(manifest), &cr); err != nil {
			t.Fatalf("unmarshal ClusterRole: %v", err)
		}
	}
	return cr
}

// renderInstanceChartKinds renders the agenthive-instance chart with the
// given values and returns the set of rendered kinds.
func renderInstanceChartKinds(t *testing.T, values map[string]interface{}) map[string]struct{} {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}
	chart, err := loader.LoadDir(dir + "/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	renderedValues, err := chartutil.ToRenderValues(chart, values, chartutil.ReleaseOptions{Name: "test", Namespace: "default"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, renderedValues)
	if err != nil {
		t.Fatal(err)
	}
	kinds := make(map[string]struct{})
	for _, manifest := range rendered {
		for _, doc := range strings.Split(manifest, "---") {
			doc = strings.TrimSpace(doc)
			if doc == "" {
				continue
			}
			// Parse just enough to extract the kind.
			var meta struct {
				Kind string `yaml:"kind"`
			}
			if err := yaml.Unmarshal([]byte(doc), &meta); err != nil {
				continue
			}
			if meta.Kind != "" {
				kinds[meta.Kind] = struct{}{}
			}
		}
	}
	return kinds
}

// allInstanceChartKinds returns the union of rendered kinds across multiple
// render variants (ingress, HTTPRoute, persistent, task mode, each with all
// capabilities on).
func allInstanceChartKinds(t *testing.T) map[string]struct{} {
	t.Helper()
	variants := []struct {
		name   string
		values map[string]interface{}
	}{
		// Persistent mode, all features on, ingress routing.
		{
			name: "persistent+ingress+all",
			values: map[string]interface{}{
				"agentType":    "opencode",
				"mode":         "persistent",
				"runtimeImage": map[string]interface{}{"repository": "example/runtime", "tag": "test"},
				"toolsImage":   map[string]interface{}{"repository": "example/tools", "tag": "test"},
				"toolbox":      map[string]interface{}{"enabled": true},
				"buildkit": map[string]interface{}{
					"enabled":   true,
					"namespace": "test-build",
				},
				"browser": map[string]interface{}{
					"enabled":   true,
					"image":     map[string]interface{}{"repository": "jlesage/chromium", "tag": "v26.10.1"},
					"resources": map[string]interface{}{},
					"shmSize":   "512Mi",
				},
				"codeServer": map[string]interface{}{
					"enabled":   true,
					"image":     map[string]interface{}{"repository": "codercom/code-server", "tag": "4.140.0"},
					"resources": map[string]interface{}{},
				},
				"ingress": map[string]interface{}{
					"enabled":   true,
					"host":      "test.example.com",
					"className": "nginx",
					"tls":       map[string]interface{}{"secretName": "test-tls"},
				},
				"cloneRepo": map[string]interface{}{
					"enabled": true,
					"repos":   []interface{}{map[string]interface{}{"url": "https://github.com/test/repo"}},
				},
				"k8sSandbox": map[string]interface{}{"enabled": true, "namespace": "test-sandbox"},
				"registry": map[string]interface{}{
					"enabled":     true,
					"persistence": map[string]interface{}{"size": "1Gi"},
					"image":       map[string]interface{}{"repository": "registry", "tag": "2"},
					"resources":   map[string]interface{}{},
				},
			},
		},
		// Persistent mode, HTTPRoute routing, all features on.
		{
			name: "persistent+httproute+all",
			values: map[string]interface{}{
				"agentType":    "opencode",
				"mode":         "persistent",
				"runtimeImage": map[string]interface{}{"repository": "example/runtime", "tag": "test"},
				"toolsImage":   map[string]interface{}{"repository": "example/tools", "tag": "test"},
				"toolbox":      map[string]interface{}{"enabled": true},
				"buildkit": map[string]interface{}{
					"enabled":   true,
					"namespace": "test-build",
				},
				"browser": map[string]interface{}{
					"enabled":   true,
					"image":     map[string]interface{}{"repository": "jlesage/chromium", "tag": "v26.10.1"},
					"resources": map[string]interface{}{},
					"shmSize":   "512Mi",
				},
				"codeServer": map[string]interface{}{
					"enabled":   true,
					"image":     map[string]interface{}{"repository": "codercom/code-server", "tag": "4.140.0"},
					"resources": map[string]interface{}{},
				},
				"ingress": map[string]interface{}{"enabled": false},
				"httpRoute": map[string]interface{}{
					"enabled":    true,
					"host":       "test.example.com",
					"parentRefs": []interface{}{map[string]interface{}{"name": "gw", "kind": "Gateway"}},
				},
				"cloneRepo": map[string]interface{}{
					"enabled": true,
					"repos":   []interface{}{map[string]interface{}{"url": "https://github.com/test/repo"}},
				},
				"k8sSandbox": map[string]interface{}{"enabled": true, "namespace": "test-sandbox"},
				"registry": map[string]interface{}{
					"enabled":     true,
					"persistence": map[string]interface{}{"size": "1Gi"},
					"image":       map[string]interface{}{"repository": "registry", "tag": "2"},
					"resources":   map[string]interface{}{},
				},
			},
		},
		// Task mode, all features on, HTTPRoute routing.
		{
			name: "task+httproute+all",
			values: map[string]interface{}{
				"agentType":    "opencode",
				"mode":         "task",
				"task":         map[string]interface{}{"instructions": "test"},
				"runtimeImage": map[string]interface{}{"repository": "example/runtime", "tag": "test"},
				"toolsImage":   map[string]interface{}{"repository": "example/tools", "tag": "test"},
				"toolbox":      map[string]interface{}{"enabled": true},
				"buildkit": map[string]interface{}{
					"enabled":   true,
					"namespace": "test-build",
				},
				"browser": map[string]interface{}{
					"enabled":   true,
					"image":     map[string]interface{}{"repository": "jlesage/chromium", "tag": "v26.10.1"},
					"resources": map[string]interface{}{},
					"shmSize":   "512Mi",
				},
				"codeServer": map[string]interface{}{
					"enabled":   true,
					"image":     map[string]interface{}{"repository": "codercom/code-server", "tag": "4.140.0"},
					"resources": map[string]interface{}{},
				},
				"ingress": map[string]interface{}{"enabled": false},
				"httpRoute": map[string]interface{}{
					"enabled":    true,
					"host":       "test.example.com",
					"parentRefs": []interface{}{map[string]interface{}{"name": "gw", "kind": "Gateway"}},
				},
				"cloneRepo": map[string]interface{}{
					"enabled": true,
					"repos":   []interface{}{map[string]interface{}{"url": "https://github.com/test/repo"}},
				},
				"k8sSandbox": map[string]interface{}{"enabled": true, "namespace": "test-sandbox"},
				"registry": map[string]interface{}{
					"enabled":     true,
					"persistence": map[string]interface{}{"size": "1Gi"},
					"image":       map[string]interface{}{"repository": "registry", "tag": "2"},
					"resources":   map[string]interface{}{},
				},
			},
		},
	}

	union := make(map[string]struct{})
	for _, v := range variants {
		kinds := renderInstanceChartKinds(t, v.values)
		for k := range kinds {
			union[k] = struct{}{}
		}
	}
	return union
}

// TestClusterRoleCoversInstanceChartKinds renders the agenthive-instance
// chart with every feature on across multiple variants (ingress, HTTPRoute,
// persistent, task mode), collects the set of rendered kinds, and asserts
// that the ClusterRole grants the required verbs (get, create, patch, delete)
// for each kind. Also asserts the reverse: every kind in the mapping table
// appears in the union of rendered kinds, so a feature that stops rendering
// a kind is caught.
func TestClusterRoleCoversInstanceChartKinds(t *testing.T) {
	renderedKinds := allInstanceChartKinds(t)

	// Check every mapped kind appears in rendered output (catches silent
	// template conditionals that stop rendering a kind).
	for kind := range kindToResource {
		if _, ok := renderedKinds[kind]; !ok {
			t.Errorf("mapped kind %q is never rendered by any instance chart variant — check the template and consider removing it from kindToResource", kind)
		}
	}

	// Check every rendered kind is mapped (catches new template kinds
	// that slipped in without a ClusterRole rule).
	for kind := range renderedKinds {
		if _, ok := kindToResource[kind]; !ok {
			t.Errorf("rendered kind %q is not in kindToResource — add it to the mapping table and ensure the ClusterRole has a rule for it", kind)
		}
	}

	// Render the ClusterRole with both Cilium Gateway settings.
	for _, ciliumVal := range []string{"auto", "false"} {
		cr := renderAgentHiveChartClusterRole(t, ciliumVal)

		for kind, res := range kindToResource {
			verbs := findRuleVerbs(t, &cr, res.apiGroup, res.resource)
			for _, verb := range requiredVerbs {
				if !slices.Contains(verbs, verb) {
					t.Errorf("ciliumGatewayIngress=%s: kind %q (%s/%s) is missing verb %q in ClusterRole (has: %v) — add it to charts/agenthive/templates/clusterrole.yaml",
						ciliumVal, kind, res.apiGroup, res.resource, verb, verbs)
				}
			}
		}
	}
}

// findRuleVerbs returns the verbs granted for a given (apiGroup, resource)
// in the ClusterRole. resourceNames-restricted rules are excluded (they
// only apply to named objects, not all objects of that kind).
func findRuleVerbs(t *testing.T, cr *rbacv1.ClusterRole, apiGroup, resource string) []string {
	t.Helper()
	var verbs []string
	for _, rule := range cr.Rules {
		if len(rule.ResourceNames) > 0 {
			// resourceNames-restricted rules don't count — they only
			// apply to specific named objects.
			continue
		}
		groupMatch := len(rule.APIGroups) == 0 && apiGroup == "" ||
			slices.Contains(rule.APIGroups, apiGroup)
		if !groupMatch {
			continue
		}
		if !slices.Contains(rule.Resources, resource) {
			continue
		}
		verbs = append(verbs, rule.Verbs...)
	}
	return verbs
}
