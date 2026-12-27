package instances

import (
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	appsv1 "k8s.io/api/apps/v1"
	"sigs.k8s.io/yaml"
)

// renderWithPreV052Defaults renders charts/agenthive the way
// `helm upgrade --reuse-values` does when the previous release is v0.5.1 or
// older: Helm replaces the new chart's values.yaml with the *old* chart's
// defaults, which have no `auth` or `networkPolicy` maps. Only the values the
// user passes (vals) exist under those keys. v0.5.2-rc.1 failed here with
// "nil pointer evaluating interface {}.exposedPorts".
func renderWithPreV052Defaults(t *testing.T, vals map[string]any) map[string]string {
	t.Helper()
	chart, err := loader.LoadDir("../../charts/agenthive")
	if err != nil {
		t.Fatal(err)
	}
	delete(chart.Values, "auth")
	delete(chart.Values, "networkPolicy")
	values, err := chartutil.ToRenderValues(chart, vals, chartutil.ReleaseOptions{Name: "agenthive", Namespace: "agenthive"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := engine.Render(chart, values)
	if err != nil {
		t.Fatalf("render with pre-v0.5.2 defaults: %v", err)
	}
	return out
}

func renderedDeploymentEnv(t *testing.T, out map[string]string) map[string]string {
	t.Helper()
	for name, doc := range out {
		if !strings.HasSuffix(name, "/deployment.yaml") {
			continue
		}
		var d appsv1.Deployment
		if err := yaml.Unmarshal([]byte(doc), &d); err != nil {
			t.Fatal(err)
		}
		env := map[string]string{}
		for _, e := range d.Spec.Template.Spec.Containers[0].Env {
			env[e.Name] = e.Value
		}
		return env
	}
	t.Fatal("deployment.yaml not rendered")
	return nil
}

func TestAgentHiveChartReuseValuesFromPreV052(t *testing.T) {
	cases := []struct {
		name       string
		vals       map[string]any
		wantEnv    map[string]string
		wantCilium bool
	}{
		{
			name: "none",
			vals: map[string]any{"auth": map[string]any{"mode": "none"}},
			wantEnv: map[string]string{
				"AGENTHIVE_AUTH_MODE":                   "none",
				"AGENTHIVE_NETWORK_POLICY_INGRESS_FROM": "[]",
			},
			wantCilium: true,
		},
		{
			name: "local",
			vals: map[string]any{"auth": map[string]any{"mode": "local"}},
			wantEnv: map[string]string{
				"AGENTHIVE_AUTH_MODE":          "local",
				"AGENTHIVE_LOCAL_USERS_SECRET": "agenthive-local-users",
				"AGENTHIVE_LOCAL_ADMIN_USERS":  "admin",
			},
			wantCilium: true,
		},
		{
			name: "proxy jwt",
			vals: map[string]any{"auth": map[string]any{"mode": "proxy", "proxy": map[string]any{
				"trust":      "jwt",
				"jwt":        map[string]any{"issuerURL": "https://issuer.example.com", "audience": "agenthive"},
				"adminUsers": []any{"admin@example.com"},
			}}},
			wantEnv: map[string]string{
				"AGENTHIVE_AUTH_MODE":                "proxy",
				"AGENTHIVE_PROXY_TRUST":              "jwt",
				"AGENTHIVE_PROXY_JWT_HEADER":         "Authorization",
				"AGENTHIVE_PROXY_JWT_CLAIMS_SUBJECT": "sub",
				"AGENTHIVE_PROXY_ADMIN_USERS":        "admin@example.com",
				"AGENTHIVE_PROXY_ADMIN_GROUPS":       "",
			},
			wantCilium: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := renderWithPreV052Defaults(t, tc.vals)
			env := renderedDeploymentEnv(t, out)
			for k, want := range tc.wantEnv {
				got, ok := env[k]
				if !ok {
					t.Errorf("%s not set", k)
				} else if got != want {
					t.Errorf("%s = %q, want %q", k, got, want)
				}
			}
			if got := hasCiliumRule(renderedClusterRole(t, out)); got != tc.wantCilium {
				t.Errorf("cilium.io rule present = %v, want %v", got, tc.wantCilium)
			}
		})
	}
}

// The `default "auto"` idiom turns `false` into "auto"; the helper must not.

// TestAgentHiveChartReuseValuesFromV076 renders the way `helm upgrade
// --reuse-values` does from v0.7.6 or earlier (v0.5.2+): the previous chart's
// values.yaml, with the removed networkPolicy keys at their defaults,
// replaces this chart's. The upgrade must not fail on them (#683).
func TestAgentHiveChartReuseValuesFromV076(t *testing.T) {
	chart, err := loader.LoadDir("../../charts/agenthive")
	if err != nil {
		t.Fatal(err)
	}
	chart.Values["networkPolicy"] = map[string]any{"mode": "", "exposedPorts": "open", "ingressFrom": []any{}, "ciliumGatewayIngress": "auto"}
	values, err := chartutil.ToRenderValues(chart, map[string]any{"auth": map[string]any{"mode": "none"}}, chartutil.ReleaseOptions{Name: "agenthive", Namespace: "agenthive"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := engine.Render(chart, values)
	if err != nil {
		t.Fatalf("render with v0.7.6 defaults: %v", err)
	}
	env := renderedDeploymentEnv(t, out)
	for _, name := range []string{"AGENTHIVE_NETWORK_POLICY_EXPOSED_PORTS", "AGENTHIVE_NETWORK_POLICY_CILIUM_GATEWAY_INGRESS"} {
		if _, ok := env[name]; ok {
			t.Errorf("removed env var %s is rendered", name)
		}
	}
}

func TestAgentHiveChartReuseValuesBackupServiceAccount(t *testing.T) {
	chart, err := loader.LoadDir("../../charts/agenthive")
	if err != nil {
		t.Fatal(err)
	}
	delete(chart.Values, "backup")

	render := func(vals map[string]any) map[string]string {
		t.Helper()
		values, err := chartutil.ToRenderValues(chart, vals, chartutil.ReleaseOptions{Name: "agenthive", Namespace: "agenthive"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		out, err := engine.Render(chart, values)
		if err != nil {
			t.Fatalf("render chart: %v", err)
		}
		return out
	}

	for _, tc := range []struct {
		name       string
		vals       map[string]any
		wantBackup bool
	}{
		{
			name: "missing backup values",
			vals: map[string]any{"auth": map[string]any{"mode": "none"}},
		},
		{
			name: "backup service account enabled",
			vals: map[string]any{
				"auth":   map[string]any{"mode": "none"},
				"backup": map[string]any{"serviceAccount": map[string]any{"create": true}},
			},
			wantBackup: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := render(tc.vals)
			found := false
			for _, doc := range out {
				if strings.Contains(doc, "kind: ServiceAccount") && strings.Contains(doc, "name: agenthive-backup") {
					found = true
				}
			}
			if found != tc.wantBackup {
				t.Errorf("agenthive-backup ServiceAccount rendered = %v, want %v", found, tc.wantBackup)
			}
		})
	}
}

func TestAgentHiveChartToolsDeliveryDefault(t *testing.T) {
	for _, tc := range []struct {
		name string
		vals map[string]any
		want string
		bad  bool
	}{
		{name: "default", want: "copy"},
		{name: "image volume", vals: map[string]any{"instanceDefaults": map[string]any{"toolsDeliveryMode": "image-volume"}}, want: "image-volume"},
		{name: "invalid", vals: map[string]any{"instanceDefaults": map[string]any{"toolsDeliveryMode": "other"}}, bad: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chart, err := loader.LoadDir("../../charts/agenthive")
			if err != nil {
				t.Fatal(err)
			}
			vals := map[string]any{"auth": map[string]any{"mode": "none"}}
			for key, value := range tc.vals {
				vals[key] = value
			}
			values, err := chartutil.ToRenderValues(chart, vals, chartutil.ReleaseOptions{Name: "agenthive", Namespace: "agenthive"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			out, err := engine.Render(chart, values)
			if tc.bad {
				if err == nil || !strings.Contains(err.Error(), "instanceDefaults.toolsDeliveryMode must be copy or image-volume") {
					t.Fatalf("invalid mode render error = %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := renderedDeploymentEnv(t, out)["AGENTHIVE_DEFAULT_TOOLS_DELIVERY_MODE"]; got != tc.want {
				t.Fatalf("delivery mode env = %q, want %q", got, tc.want)
			}
		})
	}
}
