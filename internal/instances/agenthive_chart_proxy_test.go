package instances

import (
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"
)

// renderAgentHiveChart renders charts/agenthive (the control plane's own
// chart) with the given auth values.
func renderAgentHiveChart(t *testing.T, auth map[string]any) (map[string]string, error) {
	t.Helper()
	chart, err := loader.LoadDir("../../charts/agenthive")
	if err != nil {
		t.Fatal(err)
	}
	values, err := chartutil.ToRenderValues(chart, map[string]any{"auth": auth},
		chartutil.ReleaseOptions{Name: "agenthive", Namespace: "agenthive"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return engine.Render(chart, values)
}

func proxyJWTAuth() map[string]any {
	return map[string]any{
		"mode": "proxy",
		"proxy": map[string]any{
			"trust":      "jwt",
			"jwt":        map[string]any{"issuerURL": "https://idp.example", "audience": "agenthive"},
			"adminUsers": []any{"admin@example.com"},
		},
	}
}

func TestAgentHiveChartProxyModeFails(t *testing.T) {
	cases := []struct {
		name string
		mod  func(a map[string]any)
		want string
	}{
		{"no trust", func(a map[string]any) { delete(a["proxy"].(map[string]any), "trust") }, "auth.proxy.trust is required"},
		{"jwt without issuer or jwks", func(a map[string]any) {
			a["proxy"].(map[string]any)["jwt"] = map[string]any{"audience": "agenthive"}
		}, "one of auth.proxy.jwt.issuerURL or auth.proxy.jwt.jwksURL is required"},
		{"jwt without audience", func(a map[string]any) {
			a["proxy"].(map[string]any)["jwt"] = map[string]any{"issuerURL": "https://idp.example"}
		}, "auth.proxy.jwt.audience is required"},
		{"no admins", func(a map[string]any) { delete(a["proxy"].(map[string]any), "adminUsers") }, "at least one of auth.proxy.adminGroups or auth.proxy.adminUsers"},
		{"networkPolicy with empty from", func(a map[string]any) {
			a["networkPolicy"] = map[string]any{"enabled": true, "from": []any{}}
		}, "auth.networkPolicy.from must not be empty"},
	}
	for _, tc := range cases {
		a := proxyJWTAuth()
		tc.mod(a)
		_, err := renderAgentHiveChart(t, a)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to contain %q", tc.name, err, tc.want)
		}
	}
}

func TestAgentHiveChartLocalAccountsAlongsideOIDC(t *testing.T) {
	auth := map[string]any{
		"mode":  "oidc",
		"local": map[string]any{"enabled": true, "usersSecret": "local-users"},
		"oidc":  map[string]any{"issuerURL": "https://idp.example", "clientID": "hive", "existingSecret": "oidc-secret", "redirectURL": "https://hive.example/api/auth/oidc/callback"},
	}
	out, err := renderAgentHiveChart(t, auth)
	if err != nil {
		t.Fatalf("OIDC plus local accounts without OIDC admin mapping should render: %v", err)
	}
	deployment := out["agenthive/templates/deployment.yaml"]
	var deploy appsv1.Deployment
	if err := yaml.Unmarshal([]byte(deployment), &deploy); err != nil {
		t.Fatalf("unmarshal deployment: %v", err)
	}
	envs := map[string]string{}
	for _, env := range deploy.Spec.Template.Spec.Containers[0].Env {
		envs[env.Name] = env.Value
	}
	if envs["AGENTHIVE_LOCAL_AUTH_ENABLED"] != "true" || envs["AGENTHIVE_LOCAL_USERS_SECRET"] != "local-users" {
		t.Fatalf("rendered local auth env = %#v", envs)
	}
	for _, name := range []string{"AGENTHIVE_OIDC_ISSUER_URL", "AGENTHIVE_OIDC_CLIENT_ID", "AGENTHIVE_OIDC_CLIENT_SECRET_FILE", "AGENTHIVE_OIDC_REDIRECT_URL"} {
		if envs[name] == "" {
			t.Errorf("rendered combined auth is missing %s", name)
		}
	}
	var role rbacv1.Role
	if err := yaml.Unmarshal([]byte(out["agenthive/templates/role.yaml"]), &role); err != nil {
		t.Fatalf("unmarshal Role: %v", err)
	}
	found := false
	for _, rule := range role.Rules {
		for _, name := range rule.ResourceNames {
			if len(rule.APIGroups) > 0 && len(rule.Resources) > 0 && rule.APIGroups[0] == "" && rule.Resources[0] == "secrets" && name == "local-users" && containsVerb(rule.Verbs, "watch") {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("rendered Role does not grant watch access to local-users Secret: %#v", role.Rules)
	}
}

func containsVerb(verbs []string, want string) bool {
	for _, verb := range verbs {
		if verb == want {
			return true
		}
	}
	return false
}

func TestAgentHiveChartLocalAuthSettingsByMode(t *testing.T) {
	for _, tc := range []struct {
		name       string
		auth       map[string]any
		wantLocal  bool
		wantSecret bool
	}{
		{name: "local", auth: map[string]any{"mode": "local", "local": map[string]any{"usersSecret": "local-users"}}, wantSecret: true},
		{name: "oidc only", auth: map[string]any{"mode": "oidc", "local": map[string]any{"enabled": false}, "oidc": map[string]any{"issuerURL": "https://idp.example", "clientID": "hive", "existingSecret": "oidc-secret", "redirectURL": "https://hive.example/callback"}, "adminUsers": []any{"admin"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := renderAgentHiveChart(t, tc.auth)
			if err != nil {
				t.Fatal(err)
			}
			var deploy appsv1.Deployment
			if err := yaml.Unmarshal([]byte(out["agenthive/templates/deployment.yaml"]), &deploy); err != nil {
				t.Fatal(err)
			}
			envs := map[string]string{}
			for _, env := range deploy.Spec.Template.Spec.Containers[0].Env {
				envs[env.Name] = env.Value
			}
			_, hasEnabled := envs["AGENTHIVE_LOCAL_AUTH_ENABLED"]
			_, hasUsers := envs["AGENTHIVE_LOCAL_USERS_SECRET"]
			if hasEnabled != tc.wantLocal || hasUsers != tc.wantSecret {
				t.Fatalf("local env presence enabled=%v users=%v, want %v/%v", hasEnabled, hasUsers, tc.wantLocal, tc.wantSecret)
			}
			var role rbacv1.Role
			if err := yaml.Unmarshal([]byte(out["agenthive/templates/role.yaml"]), &role); err != nil {
				t.Fatal(err)
			}
			secretRule := false
			for _, rule := range role.Rules {
				if len(rule.Resources) > 0 && rule.Resources[0] == "secrets" {
					secretRule = true
				}
			}
			if secretRule != tc.wantSecret {
				t.Fatalf("users Secret RBAC present=%v, want %v", secretRule, tc.wantSecret)
			}
		})
	}
}

func TestAgentHiveChartLocalAccountsFailRules(t *testing.T) {
	for _, mode := range []string{"none", "proxy"} {
		auth := map[string]any{"mode": mode, "local": map[string]any{"enabled": true}}
		if mode == "proxy" {
			auth["proxy"] = map[string]any{"trust": "sharedSecret", "sharedSecret": map[string]any{"existingSecret": "proxy-secret"}, "adminUsers": []any{"admin"}}
		}
		_, err := renderAgentHiveChart(t, auth)
		if err == nil || !strings.Contains(err.Error(), "auth.local.enabled can only be used") {
			t.Errorf("mode %s: err = %v, want local mode validation failure", mode, err)
		}
	}
	auth := map[string]any{"mode": "oidc", "oidc": map[string]any{"issuerURL": "https://idp.example", "clientID": "hive", "existingSecret": "oidc-secret", "redirectURL": "https://hive.example/api/auth/oidc/callback"}}
	if _, err := renderAgentHiveChart(t, auth); err == nil || !strings.Contains(err.Error(), "at least one of auth.adminGroups or auth.adminUsers") {
		t.Errorf("OIDC without local accounts: err = %v, want admin mapping failure", err)
	}
}

func TestAgentHiveChartProxyNetworkPolicy(t *testing.T) {
	a := proxyJWTAuth()
	// One peer = ingress-nginx's controller pods IN the ingress-nginx namespace (AND).
	a["networkPolicy"] = map[string]any{"enabled": true, "from": []any{map[string]any{
		"namespaceSelector": map[string]any{"matchLabels": map[string]any{"kubernetes.io/metadata.name": "ingress-nginx"}},
		"podSelector":       map[string]any{"matchLabels": map[string]any{"app.kubernetes.io/name": "ingress-nginx"}},
	}}}
	out, err := renderAgentHiveChart(t, a)
	if err != nil {
		t.Fatal(err)
	}
	var np networkingv1.NetworkPolicy
	for name, m := range out {
		if strings.HasSuffix(name, "networkpolicy.yaml") && strings.TrimSpace(m) != "" {
			if err := yaml.Unmarshal([]byte(m), &np); err != nil {
				t.Fatalf("%v\n%s", err, m)
			}
		}
	}
	if np.Name == "" {
		t.Fatal("networkpolicy.yaml not rendered")
	}
	if len(np.Spec.Ingress) != 3 || len(np.Spec.Ingress[0].From) != 1 || len(np.Spec.Ingress[2].From) != 3 {
		t.Fatalf("want ingress source and AgentHive-access rules, got %+v", np.Spec.Ingress)
	}
	if len(np.Spec.Ingress[1].Ports) != 1 || np.Spec.Ingress[1].Ports[0].Port.IntValue() != 8091 || *np.Spec.Ingress[1].Ports[0].Protocol != corev1.ProtocolTCP {
		t.Fatalf("surface listener ingress rule = %+v", np.Spec.Ingress[1])
	}
	p := np.Spec.Ingress[0].From[0]
	if p.NamespaceSelector == nil || p.PodSelector == nil {
		t.Fatalf("peer split into separate selectors (OR instead of AND): %+v", p)
	}
	if len(np.Spec.Ingress[0].Ports) != 2 || np.Spec.Ingress[0].Ports[0].Port.IntValue() != 8080 || np.Spec.Ingress[0].Ports[1].Port.IntValue() != 8443 ||
		*np.Spec.Ingress[0].Ports[0].Protocol != corev1.ProtocolTCP || *np.Spec.Ingress[0].Ports[1].Protocol != corev1.ProtocolTCP {
		t.Fatalf("ports = %+v, want 8080/TCP and 8443/TCP", np.Spec.Ingress[0].Ports)
	}
	accessPeer := np.Spec.Ingress[2].From[0]
	docsPeer := np.Spec.Ingress[2].From[1]
	if accessPeer.NamespaceSelector == nil || accessPeer.NamespaceSelector.MatchLabels["agenthive.io/agenthive-access"] != "true" ||
		docsPeer.NamespaceSelector == nil || docsPeer.NamespaceSelector.MatchLabels["agenthive.io/agenthive-docs"] != "true" ||
		len(np.Spec.Ingress[2].Ports) != 1 || np.Spec.Ingress[2].Ports[0].Port.IntValue() != 8443 {
		t.Fatalf("AgentHive capability ingress rule = %+v", np.Spec.Ingress[2])
	}
	if np.Spec.PodSelector.MatchLabels["app"] != "agenthive" {
		t.Fatalf("podSelector = %+v", np.Spec.PodSelector)
	}

	// Outside proxy mode the chart refuses the setting (#672); the
	// refusal itself is checked in TestAgentHiveChartNetworkPolicyAccessPeerIsProxyOnly.
	if _, err := renderAgentHiveChart(t, map[string]any{"mode": "none", "networkPolicy": a["networkPolicy"]}); err == nil {
		t.Fatal("auth.networkPolicy.enabled accepted in mode none")
	}
}

// auth.networkPolicy is a proxy-mode control (docs/admin/network.md,
// docs/design/agenthive-access.md): with proxy auth it admits the
// configured peers plus agenthive-access namespaces on 8443; with local or
// none auth the chart refuses it (#672).
func TestAgentHiveChartNetworkPolicyAccessPeerIsProxyOnly(t *testing.T) {
	from := []any{map[string]any{"namespaceSelector": map[string]any{"matchLabels": map[string]any{"kubernetes.io/metadata.name": "oauth2-proxy"}}}}
	render := func(a map[string]any) networkingv1.NetworkPolicy {
		t.Helper()
		out, err := renderAgentHiveChart(t, a)
		if err != nil {
			t.Fatal(err)
		}
		var np networkingv1.NetworkPolicy
		for name, m := range out {
			if strings.HasSuffix(name, "networkpolicy.yaml") && strings.TrimSpace(m) != "" {
				if err := yaml.Unmarshal([]byte(m), &np); err != nil {
					t.Fatalf("%v\n%s", err, m)
				}
			}
		}
		return np
	}
	proxy := render(map[string]any{
		"mode":          "proxy",
		"proxy":         map[string]any{"trust": "jwt", "jwt": map[string]any{"issuerURL": "https://idp.example", "audience": "agenthive"}, "adminUsers": []any{"admin@example.com"}},
		"networkPolicy": map[string]any{"enabled": true, "from": from},
	})
	if len(proxy.Spec.Ingress) != 3 || len(proxy.Spec.Ingress[2].From) != 3 || len(proxy.Spec.Ingress[2].Ports) != 1 || proxy.Spec.Ingress[2].Ports[0].Port.IntValue() != 8443 {
		t.Fatalf("proxy-mode ingress = %+v, want configured peers and capability peers on 8443", proxy.Spec.Ingress)
	}
	if got := proxy.Spec.Ingress[2].From[0].NamespaceSelector.MatchLabels["agenthive.io/agenthive-access"]; got != "true" {
		t.Fatalf("agenthive-access peer selector = %q", got)
	}
	if got := proxy.Spec.Ingress[2].From[1].NamespaceSelector.MatchLabels["agenthive.io/agenthive-docs"]; got != "true" {
		t.Fatalf("agenthive-docs peer selector = %q", got)
	}
	// Backup helper pods in agent namespaces upload over 8443 (#1076).
	transfer := proxy.Spec.Ingress[2].From[2]
	if transfer.NamespaceSelector.MatchLabels["app.kubernetes.io/managed-by"] != "agenthive" || transfer.PodSelector == nil || transfer.PodSelector.MatchLabels["agenthive.io/transfer"] != "true" {
		t.Fatalf("backup transfer peer = %+v", transfer)
	}
	// Without an authenticating proxy the setting has no meaning, so the
	// chart refuses it rather than silently ignoring it (#672).
	for _, mode := range []string{"local", "none"} {
		_, err := renderAgentHiveChart(t, map[string]any{"mode": mode, "networkPolicy": map[string]any{"enabled": true, "from": from}})
		if err == nil || !strings.Contains(err.Error(), "applies only to auth.mode=proxy") {
			t.Fatalf("auth.mode=%s with auth.networkPolicy.enabled: err = %v, want a refusal", mode, err)
		}
		if _, err := renderAgentHiveChart(t, map[string]any{"mode": mode, "networkPolicy": map[string]any{"enabled": false}}); err != nil {
			t.Fatalf("auth.mode=%s with auth.networkPolicy disabled: %v", mode, err)
		}
	}
}

func TestAgentHiveChartOIDCCABundle(t *testing.T) {
	// With caBundleKey set: env var and volume mount should be present.
	authWithBundle := map[string]any{
		"mode": "oidc",
		"oidc": map[string]any{
			"issuerURL":      "https://idp.example",
			"clientID":       "hive",
			"existingSecret": "oidc-secret",
			"redirectURL":    "https://hive.example/api/auth/oidc/callback",
			"caBundleKey":    "ca.crt",
		},
		"adminUsers": []any{"admin@example.com"},
	}
	out, err := renderAgentHiveChart(t, authWithBundle)
	if err != nil {
		t.Fatalf("OIDC with caBundleKey should render: %v", err)
	}
	deployment := out["agenthive/templates/deployment.yaml"]
	var deploy appsv1.Deployment
	if err := yaml.Unmarshal([]byte(deployment), &deploy); err != nil {
		t.Fatalf("unmarshal deployment: %v", err)
	}
	envs := map[string]string{}
	for _, env := range deploy.Spec.Template.Spec.Containers[0].Env {
		envs[env.Name] = env.Value
	}
	if envs["AGENTHIVE_OIDC_CA_BUNDLE_FILE"] != "/var/run/secrets/agenthive-oidc/caBundle" {
		t.Fatalf("CA bundle env = %q, want /var/run/secrets/agenthive-oidc/caBundle", envs["AGENTHIVE_OIDC_CA_BUNDLE_FILE"])
	}
	// Check that the volume mounts the caBundle key.
	foundCA := false
	for _, vol := range deploy.Spec.Template.Spec.Volumes {
		if vol.Name == "oidc-client-secret" && vol.Secret != nil {
			for _, item := range vol.Secret.Items {
				if item.Key == "ca.crt" && item.Path == "caBundle" {
					foundCA = true
				}
			}
		}
	}
	if !foundCA {
		t.Fatal("oidc-client-secret volume should mount ca.crt as caBundle")
	}
	// Check that no SSL_CERT_FILE or SSL_CERT_DIR env vars are set.
	for _, name := range []string{"SSL_CERT_FILE", "SSL_CERT_DIR"} {
		if _, ok := envs[name]; ok {
			t.Fatalf("should not set %s", name)
		}
	}

	// Without caBundleKey: env var and volume mount should be absent.
	authNoBundle := map[string]any{
		"mode": "oidc",
		"oidc": map[string]any{
			"issuerURL":      "https://idp.example",
			"clientID":       "hive",
			"existingSecret": "oidc-secret",
			"redirectURL":    "https://hive.example/api/auth/oidc/callback",
		},
		"adminUsers": []any{"admin@example.com"},
	}
	out2, err := renderAgentHiveChart(t, authNoBundle)
	if err != nil {
		t.Fatalf("OIDC without caBundleKey should render: %v", err)
	}
	var deploy2 appsv1.Deployment
	if err := yaml.Unmarshal([]byte(out2["agenthive/templates/deployment.yaml"]), &deploy2); err != nil {
		t.Fatalf("unmarshal deployment: %v", err)
	}
	envs2 := map[string]string{}
	for _, env := range deploy2.Spec.Template.Spec.Containers[0].Env {
		envs2[env.Name] = env.Value
	}
	if _, ok := envs2["AGENTHIVE_OIDC_CA_BUNDLE_FILE"]; ok {
		t.Fatal("CA bundle env should not be set when caBundleKey is empty")
	}
	// Check that the volume does not mount the caBundle key.
	for _, vol := range deploy2.Spec.Template.Spec.Volumes {
		if vol.Name == "oidc-client-secret" && vol.Secret != nil {
			for _, item := range vol.Secret.Items {
				if item.Path == "caBundle" {
					t.Fatal("should not mount caBundle key when caBundleKey is empty")
				}
			}
		}
	}
}
