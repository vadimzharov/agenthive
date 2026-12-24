package apiserver

import (
	"testing"

	"github.com/vadimzharov/agenthive/internal/instances"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

func TestSurfaceRouteBuildersForIngressAndHTTPRoute(t *testing.T) {
	owner := metav1.OwnerReference{APIVersion: "agenthive.io/v1alpha1", Kind: "AgentInstance", Name: "agent-one", UID: types.UID("uid-one")}
	ingressSettings := instances.RoutingSettings{Type: instances.RouteTypeIngress, IngressClassName: "public"}
	ingress := buildSurfaceIngress("surface-agent-one-terminal", "agenthive", "tty.example.com", ingressSettings, map[string]string{"managed": "yes"}, map[string]string{"cert": "enabled"}, owner)
	if ingress.Spec.Rules[0].Host != "tty.example.com" || ingress.Spec.Rules[0].HTTP.Paths[0].Backend.Service.Name != "agenthive-surfaces" || ingress.Spec.Rules[0].HTTP.Paths[0].Backend.Service.Port.Number != 8091 {
		t.Fatalf("unexpected Ingress backend: %#v", ingress.Spec.Rules)
	}
	if len(ingress.Spec.TLS) != 1 || ingress.Spec.TLS[0].SecretName != "surface-agent-one-terminal-tls" || ingress.Spec.TLS[0].Hosts[0] != "tty.example.com" || ingress.OwnerReferences[0].UID != owner.UID {
		t.Fatalf("unexpected Ingress TLS/owner: %#v %#v", ingress.Spec.TLS, ingress.OwnerReferences)
	}

	routeSettings := instances.RoutingSettings{Type: instances.RouteTypeHTTPRoute, ParentRefs: []instances.GatewayParentRef{{Name: "public-gateway", Namespace: "gateway-system", SectionName: "https"}}}
	route := buildSurfaceHTTPRoute("surface-agent-one-browser", "agenthive", "web.example.com", routeSettings, nil, nil, owner)
	hosts, found, err := unstructured.NestedStringSlice(route.Object, "spec", "hostnames")
	if err != nil || !found || len(hosts) != 1 || hosts[0] != "web.example.com" {
		t.Fatalf("HTTPRoute hostnames = %#v, %v", hosts, err)
	}
	refs, _, _ := unstructured.NestedSlice(route.Object, "spec", "parentRefs")
	if len(refs) != 1 || refs[0].(map[string]interface{})["name"] != "public-gateway" {
		t.Fatalf("HTTPRoute parents = %#v", refs)
	}
	rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "rules")
	rule := rules[0].(map[string]interface{})
	backends, _, _ := unstructured.NestedSlice(rule, "backendRefs")
	if len(backends) != 1 || backends[0].(map[string]interface{})["name"] != "agenthive-surfaces" || backends[0].(map[string]interface{})["port"] != int64(8091) {
		t.Fatalf("HTTPRoute backend = %#v", backends)
	}
}
