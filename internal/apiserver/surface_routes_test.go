package apiserver

import (
	"context"
	"os"
	"reflect"
	"testing"

	"github.com/vadimzharov/agenthive/internal/instances"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/yaml"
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

// Protected and password URLs must behave the same behind an ingress
// controller, so the defaults here have to follow the agent chart's.
func TestSurfaceIngressDefaultsMatchAgentChart(t *testing.T) {
	data, err := os.ReadFile("../../charts/agenthive-instance/values.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var values struct {
		Ingress struct {
			ClassName   string            `json:"className"`
			Annotations map[string]string `json:"annotations"`
		} `json:"ingress"`
	}
	if err := yaml.Unmarshal(data, &values); err != nil {
		t.Fatal(err)
	}
	if got := surfaceIngressAnnotations(nil); !reflect.DeepEqual(got, values.Ingress.Annotations) {
		t.Errorf("default annotations = %v, agent chart has %v", got, values.Ingress.Annotations)
	}
	ingress := buildSurfaceIngress("surface-a-terminal", "agenthive", "tty.example.com", instances.RoutingSettings{}, nil, nil, metav1.OwnerReference{})
	if got := ingress.Spec.IngressClassName; got == nil || *got != values.Ingress.ClassName {
		t.Errorf("default class = %v, agent chart has %q", got, values.Ingress.ClassName)
	}
	got := surfaceIngressAnnotations(map[string]string{"cert-manager.io/cluster-issuer": "internal", "extra": "yes"})
	if got["cert-manager.io/cluster-issuer"] != "internal" || got["extra"] != "yes" || got["nginx.ingress.kubernetes.io/proxy-read-timeout"] != "3600" {
		t.Errorf("configured annotations not merged over the defaults: %v", got)
	}
}

func TestSurfaceIngressIsStableWithoutConfiguredClass(t *testing.T) {
	const namespace = "agenthive"
	k8s := fake.NewSimpleClientset()
	server := &Server{provisioner: instances.NewProvisioner(k8s, nil, nil, nil, nil, nil, nil, nil, instances.DefaultConfig(), nil), definitionNS: namespace}
	settings := instances.RoutingSettings{Type: instances.RouteTypeIngress}
	for i := 0; i < 2; i++ {
		if err := server.ensureSurfaceIngress(context.Background(), "surface-agent-one-terminal", "tty.example.com", settings, nil, surfaceIngressAnnotations(nil), metav1.OwnerReference{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, action := range k8s.Actions() {
		if action.GetVerb() == "update" {
			t.Fatal("unchanged Ingress was rewritten")
		}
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
