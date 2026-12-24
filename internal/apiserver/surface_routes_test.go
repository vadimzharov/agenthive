package apiserver

import (
	"context"
	"testing"

	"github.com/vadimzharov/agenthive/internal/instances"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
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

func TestDynamicRoutesReturnsUnavailableClientError(t *testing.T) {
	provisioner := instances.NewProvisioner(fake.NewSimpleClientset(), nil, nil, nil, nil, nil, nil, nil, instances.DefaultConfig(), nil)
	server := &Server{provisioner: provisioner, definitionNS: "agenthive"}
	if _, err := server.dynamicRoutes(); err == nil {
		t.Fatal("dynamicRoutes returned a nil client without an error")
	}
}

func TestSurfaceIngressKeepsDefaultedClassWhenSettingIsEmpty(t *testing.T) {
	const namespace = "agenthive"
	k8s := fake.NewSimpleClientset()
	provisioner := instances.NewProvisioner(k8s, nil, nil, nil, nil, nil, nil, nil, instances.DefaultConfig(), nil)
	server := &Server{provisioner: provisioner, definitionNS: namespace}
	owner := metav1.OwnerReference{APIVersion: "agenthive.io/v1alpha1", Kind: "AgentInstance", Name: "agent-one", UID: types.UID("uid-one")}
	settings := instances.RoutingSettings{Type: instances.RouteTypeIngress}
	current := buildSurfaceIngress("surface-agent-one-terminal", namespace, "tty.example.com", settings, nil, nil, owner)
	className := "cluster-default"
	current.Spec.IngressClassName = &className
	if _, err := k8s.NetworkingV1().Ingresses(namespace).Create(context.Background(), current, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	k8s.ClearActions()
	if err := server.ensureSurfaceIngress(context.Background(), current.Name, "tty.example.com", settings, nil, nil, owner); err != nil {
		t.Fatal(err)
	}
	for _, action := range k8s.Actions() {
		if action.GetVerb() == "update" {
			t.Fatal("Ingress with a defaulted class was rewritten when Agent routes had no class")
		}
	}
	got, err := k8s.NetworkingV1().Ingresses(namespace).Get(context.Background(), current.Name, metav1.GetOptions{})
	if err != nil || got.Spec.IngressClassName == nil || *got.Spec.IngressClassName != className {
		t.Fatalf("IngressClassName = %v, err %v; want %q", got.Spec.IngressClassName, err, className)
	}
}

func TestSurfaceRouteComparisonsIgnoreDefaultsAndForeignMetadata(t *testing.T) {
	owner := metav1.OwnerReference{APIVersion: "agenthive.io/v1alpha1", Kind: "AgentInstance", Name: "agent-one", UID: types.UID("uid-one")}
	settings := instances.RoutingSettings{Type: instances.RouteTypeHTTPRoute, ParentRefs: []instances.GatewayParentRef{{Name: "public-gateway", Namespace: "gateway-system", SectionName: "https"}}}
	desired := buildSurfaceHTTPRoute("surface-agent-one-terminal", "agenthive", "tty.example.com", settings, map[string]string{"managed": "yes"}, map[string]string{"cert": "enabled"}, owner)
	current := desired.DeepCopy()
	current.SetAnnotations(map[string]string{"cert": "enabled", "controller.example/note": "preserve"})
	current.SetLabels(map[string]string{"managed": "yes", "controller.example/label": "preserve"})
	parents, _, _ := unstructured.NestedSlice(current.Object, "spec", "parentRefs")
	parent := parents[0].(map[string]interface{})
	parent["group"], parent["kind"] = "gateway.networking.k8s.io", "Gateway"
	rules, _, _ := unstructured.NestedSlice(current.Object, "spec", "rules")
	rule := rules[0].(map[string]interface{})
	rule["matches"] = []interface{}{map[string]interface{}{"path": map[string]interface{}{"type": "PathPrefix", "value": "/"}}}
	backends, _, _ := unstructured.NestedSlice(rule, "backendRefs")
	backend := backends[0].(map[string]interface{})
	backend["group"], backend["kind"], backend["weight"] = "", "Service", int64(1)
	if !surfaceHTTPRouteSpecMatches(current.Object["spec"], desired.Object["spec"], "agenthive") {
		t.Fatal("API-defaulted HTTPRoute spec was treated as changed")
	}
	if !managedMetadataMatches(current.GetAnnotations(), map[string]string{"cert": "enabled"}) || !managedMetadataMatches(current.GetLabels(), map[string]string{"managed": "yes"}) {
		t.Fatal("foreign metadata was treated as a managed change")
	}

	ingress := buildSurfaceIngress("surface-agent-one-terminal", "agenthive", "tty.example.com", instances.RoutingSettings{}, map[string]string{"managed": "yes"}, map[string]string{"cert": "enabled"}, owner)
	if !managedMetadataMatches(map[string]string{"managed": "yes", "controller.example/note": "preserve"}, ingress.Labels) {
		t.Fatal("foreign Ingress labels were treated as a managed change")
	}
}

func TestEnsureSurfaceHTTPRouteSkipsAPIdefaultedForeignMetadata(t *testing.T) {
	const namespace = "agenthive"
	owner := metav1.OwnerReference{APIVersion: "agenthive.io/v1alpha1", Kind: "AgentInstance", Name: "agent", UID: types.UID("agent-uid"), Controller: boolPointer(true), BlockOwnerDeletion: boolPointer(true)}
	settings := instances.RoutingSettings{Type: instances.RouteTypeHTTPRoute, ParentRefs: []instances.GatewayParentRef{{Name: "public-gateway", Namespace: "gateway-system", SectionName: "https"}}}
	route := buildSurfaceHTTPRoute("surface-agent-terminal", namespace, "tty.example.com", settings, map[string]string{"managed": "yes"}, map[string]string{"cert": "enabled"}, owner)
	dyn := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), route)
	provisioner := instances.NewProvisioner(fake.NewSimpleClientset(), dyn, nil, nil, nil, nil, nil, nil, instances.DefaultConfig(), nil)
	server := &Server{provisioner: provisioner, definitionNS: namespace}
	ctx := context.Background()
	current, err := dyn.Resource(httpRouteGVR).Namespace(namespace).Get(ctx, route.GetName(), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	current.SetAnnotations(map[string]string{"cert": "enabled", "controller.example/note": "keep"})
	current.SetLabels(map[string]string{"managed": "yes", "controller.example/label": "keep"})
	parents, _, _ := unstructured.NestedSlice(current.Object, "spec", "parentRefs")
	parents[0].(map[string]interface{})["group"] = "gateway.networking.k8s.io"
	parents[0].(map[string]interface{})["kind"] = "Gateway"
	rules, _, _ := unstructured.NestedSlice(current.Object, "spec", "rules")
	rule := rules[0].(map[string]interface{})
	rule["matches"] = []interface{}{map[string]interface{}{"path": map[string]interface{}{"type": "PathPrefix", "value": "/"}}}
	backends, _, _ := unstructured.NestedSlice(rule, "backendRefs")
	backend := backends[0].(map[string]interface{})
	backend["group"], backend["kind"], backend["weight"] = "", "Service", int64(1)
	if _, err := dyn.Resource(httpRouteGVR).Namespace(namespace).Update(ctx, current, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	dyn.ClearActions()
	if err := server.ensureSurfaceHTTPRoute(ctx, route.GetName(), "tty.example.com", settings, map[string]string{"managed": "yes"}, map[string]string{"cert": "enabled"}, owner); err != nil {
		t.Fatal(err)
	}
	for _, action := range dyn.Actions() {
		if action.GetVerb() == "update" {
			t.Fatal("HTTPRoute with server defaults and foreign metadata was rewritten")
		}
	}
}

func boolPointer(value bool) *bool { return &value }
