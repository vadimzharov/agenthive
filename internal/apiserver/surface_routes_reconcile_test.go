package apiserver

import (
	"context"
	"testing"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/imagebuilds"
	"github.com/vadimzharov/agenthive/internal/instances"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	controllerfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestSurfaceRouteReconciliationSwitchesRouteAndDeletesTLSSecret(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	instanceGVR := schema.GroupVersionResource{Group: v1alpha1.GroupVersion.Group, Version: v1alpha1.GroupVersion.Version, Resource: "agentinstances"}
	routeGVR := schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{instanceGVR: "AgentInstanceList", routeGVR: "HTTPRouteList"})
	settings := instances.NewAgentSettingsStore(k8s, apiKeyE2ENamespace)
	store := instances.NewStore(k8s, dyn, apiKeyE2ENamespace)
	provisioner := instances.NewProvisioner(k8s, dyn, nil, nil, store, nil, settings, nil, instances.DefaultConfig(), nil)
	server, err := New(provisioner, nil, settings, imagebuilds.NewStore(k8s, apiKeyE2ENamespace), nil, "/dev/null", []byte("surface-route-reconcile-test-key-long"))
	if err != nil {
		t.Fatal(err)
	}
	server.SetAuthMode(AuthModeLocal)
	server.SetSurfacePublicURL("https://hive.example.com")
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	owner := &v1alpha1.AgentInstance{ObjectMeta: metav1.ObjectMeta{Name: "agent-one-id", Namespace: apiKeyE2ENamespace, UID: "agent-one-uid"}}
	server.SetTemplateClient(controllerfake.NewClientBuilder().WithScheme(scheme).WithObjects(owner).Build(), apiKeyE2ENamespace)
	obj := &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": v1alpha1.GroupVersion.String(), "kind": "AgentInstance", "metadata": map[string]interface{}{"name": "agent-one-id", "namespace": apiKeyE2ENamespace}, "spec": map[string]interface{}{"id": "agent-one-id", "name": "agent-one", "owner": "local:alice", "namespace": "hive-agent-one", "agentType": "opencode", "capabilities": map[string]interface{}{"terminal": map[string]interface{}{"tty": map[string]interface{}{"external": true, "host": "tty.example.com", "auth": "agenthive"}}}}}}
	if _, err := dyn.Resource(instanceGVR).Namespace(apiKeyE2ENamespace).Create(context.Background(), obj, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := server.reconcileSurfaceRoutes(context.Background()); err != nil {
		t.Fatal(err)
	}
	ingress, err := k8s.NetworkingV1().Ingresses(apiKeyE2ENamespace).Get(context.Background(), "surface-agent-one-id-terminal", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(ingress.Spec.TLS) != 1 || ingress.OwnerReferences[0].UID != owner.UID {
		t.Fatalf("Ingress TLS/owner = %#v %#v", ingress.Spec.TLS, ingress.OwnerReferences)
	}
	if _, err := k8s.CoreV1().Secrets(apiKeyE2ENamespace).Create(context.Background(), &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "surface-agent-one-id-terminal-tls", Namespace: apiKeyE2ENamespace}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := provisioner.SetRoutingSettings(context.Background(), instances.RoutingSettings{Type: instances.RouteTypeHTTPRoute, ParentRefs: []instances.GatewayParentRef{{Name: "public-gateway", Namespace: "gateway-system"}}}); err != nil {
		t.Fatal(err)
	}
	if err := server.reconcileSurfaceRoutes(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := k8s.NetworkingV1().Ingresses(apiKeyE2ENamespace).Get(context.Background(), "surface-agent-one-id-terminal", metav1.GetOptions{}); err == nil {
		t.Fatal("old Ingress remains after route switch")
	}
	if _, err := k8s.CoreV1().Secrets(apiKeyE2ENamespace).Get(context.Background(), "surface-agent-one-id-terminal-tls", metav1.GetOptions{}); err == nil {
		t.Fatal("TLS Secret remains after Ingress deletion")
	}
	if _, err := dyn.Resource(routeGVR).Namespace(apiKeyE2ENamespace).Get(context.Background(), "surface-agent-one-id-terminal", metav1.GetOptions{}); err != nil {
		t.Fatalf("HTTPRoute was not created: %v", err)
	}
	server.SetAuthMode(AuthModeNone)
	if err := server.reconcileSurfaceRoutes(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := dyn.Resource(routeGVR).Namespace(apiKeyE2ENamespace).Get(context.Background(), "surface-agent-one-id-terminal", metav1.GetOptions{}); err == nil {
		t.Fatal("HTTPRoute remains with auth mode none")
	}
}

func TestSurfaceRouteReconciliationContinuesAfterOwnerLookupError(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	instanceGVR := schema.GroupVersionResource{Group: v1alpha1.GroupVersion.Group, Version: v1alpha1.GroupVersion.Version, Resource: "agentinstances"}
	routeGVR := schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{instanceGVR: "AgentInstanceList", routeGVR: "HTTPRouteList"})
	settings := instances.NewAgentSettingsStore(k8s, apiKeyE2ENamespace)
	store := instances.NewStore(k8s, dyn, apiKeyE2ENamespace)
	provisioner := instances.NewProvisioner(k8s, dyn, nil, nil, store, nil, settings, nil, instances.DefaultConfig(), nil)
	server, err := New(provisioner, nil, settings, imagebuilds.NewStore(k8s, apiKeyE2ENamespace), nil, "/dev/null", []byte("surface-route-reconcile-test-key-long"))
	if err != nil {
		t.Fatal(err)
	}
	server.SetAuthMode(AuthModeLocal)
	server.SetSurfacePublicURL("https://hive.example.com")
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	owner := &v1alpha1.AgentInstance{ObjectMeta: metav1.ObjectMeta{Name: "agent-two-id", Namespace: apiKeyE2ENamespace, UID: "agent-two-uid"}}
	server.SetTemplateClient(controllerfake.NewClientBuilder().WithScheme(scheme).WithObjects(owner).Build(), apiKeyE2ENamespace)
	for _, item := range []struct{ id, host string }{{"agent-one-id", "one.example.com"}, {"agent-two-id", "two.example.com"}} {
		obj := &unstructured.Unstructured{Object: map[string]interface{}{
			"apiVersion": v1alpha1.GroupVersion.String(), "kind": "AgentInstance",
			"metadata": map[string]interface{}{"name": item.id, "namespace": apiKeyE2ENamespace},
			"spec":     map[string]interface{}{"id": item.id, "name": item.id, "owner": "local:alice", "namespace": "hive-" + item.id, "agentType": "opencode", "capabilities": map[string]interface{}{"terminal": map[string]interface{}{"tty": map[string]interface{}{"external": true, "host": item.host, "auth": "agenthive"}}}},
		}}
		if _, err := dyn.Resource(instanceGVR).Namespace(apiKeyE2ENamespace).Create(context.Background(), obj, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := server.reconcileSurfaceRoutes(context.Background()); err == nil {
		t.Fatal("missing first owner did not report a reconciliation error")
	}
	if _, err := k8s.NetworkingV1().Ingresses(apiKeyE2ENamespace).Get(context.Background(), "surface-agent-two-id-terminal", metav1.GetOptions{}); err != nil {
		t.Fatalf("second agent route was skipped after first route failed: %v", err)
	}
	if _, err := dyn.Resource(routeGVR).Namespace(apiKeyE2ENamespace).List(context.Background(), metav1.ListOptions{}); err != nil {
		t.Fatalf("route cleanup did not run after first route failed: %v", err)
	}
}
