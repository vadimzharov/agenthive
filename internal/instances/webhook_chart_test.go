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
	"sigs.k8s.io/yaml"
)

func renderWebhookChart(t *testing.T, values map[string]any) (map[string]string, error) {
	t.Helper()
	chart, err := loader.LoadDir("../../charts/agenthive")
	if err != nil {
		t.Fatal(err)
	}
	base := map[string]any{"auth": map[string]any{"mode": "none"}}
	for k, v := range values {
		base[k] = v
	}
	renderValues, err := chartutil.ToRenderValues(chart, base, chartutil.ReleaseOptions{Name: "agenthive", Namespace: "agenthive"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return engine.Render(chart, renderValues)
}

func renderedBySuffix(t *testing.T, out map[string]string, suffix string, target any) {
	t.Helper()
	for name, doc := range out {
		if strings.HasSuffix(name, suffix) {
			if err := yaml.Unmarshal([]byte(doc), target); err != nil {
				t.Fatalf("parse %s: %v", suffix, err)
			}
			return
		}
	}
	t.Fatalf("rendered manifest %s not found", suffix)
}

func TestWebhookChartDisabledByDefault(t *testing.T) {
	out, err := renderWebhookChart(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, doc := range out {
		if strings.Contains(name, "webhook-") && strings.TrimSpace(doc) != "" {
			t.Errorf("unexpected webhook resource %s", name)
		}
	}
	var dep appsv1.Deployment
	renderedBySuffix(t, out, "/deployment.yaml", &dep)
	for _, port := range dep.Spec.Template.Spec.Containers[0].Ports {
		if port.ContainerPort == 8090 {
			t.Fatal("webhook listener port rendered while disabled")
		}
	}
}

func TestWebhookHTTPRouteRendersIsolatedObjects(t *testing.T) {
	out, err := renderWebhookChart(t, map[string]any{"webhooks": map[string]any{"httpRoute": map[string]any{
		"enabled": true, "host": "hooks.example.com", "parentRefs": []any{map[string]any{"name": "gateway", "namespace": "gateway-system"}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	var svc corev1.Service
	renderedBySuffix(t, out, "/webhook-service.yaml", &svc)
	if svc.Name != "agenthive-webhooks" || len(svc.Spec.Ports) != 1 || svc.Spec.Ports[0].Port != 8090 || svc.Spec.Ports[0].TargetPort.StrVal != "webhooks" {
		t.Fatalf("unexpected webhook Service: %#v", svc.Spec.Ports)
	}
	var route struct {
		Spec struct {
			Hostnames []string `json:"hostnames"`
			Rules     []struct {
				Matches []struct {
					Method string `json:"method"`
					Path   struct {
						Value string `json:"value"`
					} `json:"path"`
				} `json:"matches"`
				Backends []struct {
					Name string `json:"name"`
					Port int32  `json:"port"`
				} `json:"backendRefs"`
			} `json:"rules"`
		} `json:"spec"`
	}
	renderedBySuffix(t, out, "/webhook-httproute.yaml", &route)
	if len(route.Spec.Hostnames) != 1 || route.Spec.Hostnames[0] != "hooks.example.com" || len(route.Spec.Rules) != 1 || len(route.Spec.Rules[0].Matches) != 1 || route.Spec.Rules[0].Matches[0].Method != "POST" || route.Spec.Rules[0].Matches[0].Path.Value != "/hooks/" || route.Spec.Rules[0].Backends[0].Name != "agenthive-webhooks" {
		t.Fatalf("unexpected rendered HTTPRoute: %#v", route.Spec)
	}
	var dep appsv1.Deployment
	renderedBySuffix(t, out, "/deployment.yaml", &dep)
	portFound, listenFound, hostFound := false, false, false
	for _, p := range dep.Spec.Template.Spec.Containers[0].Ports {
		portFound = portFound || p.ContainerPort == 8090
	}
	for _, e := range dep.Spec.Template.Spec.Containers[0].Env {
		listenFound = listenFound || (e.Name == "AGENTHIVE_WEBHOOK_LISTEN" && e.Value == ":8090")
		hostFound = hostFound || (e.Name == "AGENTHIVE_WEBHOOK_PUBLIC_HOST" && e.Value == "hooks.example.com")
	}
	if !portFound || !listenFound || !hostFound {
		t.Fatal("webhook listener configuration missing from Deployment")
	}
}

func TestWebhookChartRejectsConflictingRoutes(t *testing.T) {
	_, err := renderWebhookChart(t, map[string]any{"webhooks": map[string]any{
		"httpRoute": map[string]any{"enabled": true, "host": "hooks.example.com", "parentRefs": []any{map[string]any{"name": "gateway"}}},
		"ingress":   map[string]any{"enabled": true, "host": "hooks.example.com"},
	}})
	if err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
		t.Fatalf("expected mutually exclusive routes error, got %v", err)
	}
}

func TestWebhookChartRequiresRouteHostAndParent(t *testing.T) {
	cases := []struct {
		name  string
		route map[string]any
		want  string
	}{
		{"missing host", map[string]any{"enabled": true, "parentRefs": []any{map[string]any{"name": "gateway"}}}, "webhooks.httpRoute.host is required"},
		{"missing parent", map[string]any{"enabled": true, "host": "hooks.example.com"}, "webhooks.httpRoute.parentRefs is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := renderWebhookChart(t, map[string]any{"webhooks": map[string]any{"httpRoute": tc.route}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
}

func TestWebhookIngressRendersPathClassLabelsAndTLS(t *testing.T) {
	out, err := renderWebhookChart(t, map[string]any{"webhooks": map[string]any{"ingress": map[string]any{
		"enabled": true, "host": "hooks.example.com", "className": "public", "labels": map[string]any{"team": "platform"}, "annotations": map[string]any{"example.com/setting": "value"},
		"tls": map[string]any{"enabled": true, "secretName": "webhook-tls"},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	var ingress networkingv1.Ingress
	renderedBySuffix(t, out, "/webhook-ingress.yaml", &ingress)
	if ingress.Spec.IngressClassName == nil || *ingress.Spec.IngressClassName != "public" || ingress.Labels["team"] != "platform" || ingress.Annotations["example.com/setting"] != "value" {
		t.Fatalf("Ingress metadata/class not passed through: %#v", ingress)
	}
	if len(ingress.Spec.TLS) != 1 || ingress.Spec.TLS[0].SecretName != "webhook-tls" || ingress.Spec.Rules[0].Host != "hooks.example.com" {
		t.Fatalf("Ingress host/TLS not rendered: %#v", ingress.Spec)
	}
	path := ingress.Spec.Rules[0].HTTP.Paths[0]
	if path.Path != "/hooks/" || path.PathType == nil || *path.PathType != networkingv1.PathTypePrefix || path.Backend.Service.Name != "agenthive-webhooks" || path.Backend.Service.Port.Number != 8090 {
		t.Fatalf("unexpected webhook Ingress path/backend: %#v", path)
	}
}

func TestWebhookNetworkPolicyAllows8090Separately(t *testing.T) {
	out, err := renderWebhookChart(t, map[string]any{
		"auth":     map[string]any{"mode": "proxy", "proxy": map[string]any{"trust": "sharedSecret", "adminUsers": []any{"admin"}}, "networkPolicy": map[string]any{"enabled": true, "from": []any{map[string]any{"namespaceSelector": map[string]any{"matchLabels": map[string]any{"role": "proxy"}}}}}},
		"webhooks": map[string]any{"httpRoute": map[string]any{"enabled": true, "host": "hooks.example.com", "parentRefs": []any{map[string]any{"name": "gateway"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var policy networkingv1.NetworkPolicy
	renderedBySuffix(t, out, "/networkpolicy.yaml", &policy)
	found := false
	mainPortRestricted, tlsPortRestricted := false, false
	for _, rule := range policy.Spec.Ingress {
		for _, port := range rule.Ports {
			if port.Port != nil && port.Port.IntVal == 8090 {
				found = true
				if len(rule.From) != 0 {
					t.Fatal("8090 rule unexpectedly has a source selector")
				}
			}
			if len(rule.From) > 0 && port.Port != nil && port.Port.IntVal == 8080 {
				mainPortRestricted = true
			}
			if len(rule.From) > 0 && port.Port != nil && port.Port.IntVal == 8443 {
				tlsPortRestricted = true
			}
		}
	}
	if !found {
		t.Fatal("NetworkPolicy does not allow TCP 8090")
	}
	if !mainPortRestricted || !tlsPortRestricted {
		t.Fatalf("main listener restrictions not preserved: 8080=%v 8443=%v", mainPortRestricted, tlsPortRestricted)
	}
}
