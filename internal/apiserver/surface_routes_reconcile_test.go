package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/imagebuilds"
	"github.com/vadimzharov/agenthive/internal/instances"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	controllerfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestExtensionSurfaceRouteNamesAreBoundedAndStable(t *testing.T) {
	part := instances.SurfaceAuthPart{Capability: "web-share", Key: "share"}
	name := surfaceRouteName("agent-id", surfacePartName(part))
	if name != surfaceRouteName("agent-id", surfacePartName(part)) || len(name) > 63 {
		t.Fatalf("extension route name is not stable or DNS length bounded: %q", name)
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			t.Fatalf("extension route name contains invalid DNS character: %q", name)
		}
	}
}

func TestSurfaceRouteReconciliationSwitchesRouteAndDeletesTLSSecret(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	instanceGVR := schema.GroupVersionResource{Group: v1alpha1.GroupVersion.Group, Version: v1alpha1.GroupVersion.Version, Resource: "agentinstances"}
	routeGVR := schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}
	certGVR := schema.GroupVersionResource{Group: "cert-manager.io", Version: "v1", Resource: "certificates"}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{instanceGVR: "AgentInstanceList", routeGVR: "HTTPRouteList", certGVR: "CertificateList"})
	settings := instances.NewAgentSettingsStore(k8s, apiKeyE2ENamespace)
	store := instances.NewStore(k8s, dyn, apiKeyE2ENamespace)
	provisioner := instances.NewProvisioner(k8s, dyn, nil, nil, store, nil, settings, nil, instances.DefaultConfig(), nil)
	server, err := New(provisioner, nil, settings, imagebuilds.NewStore(k8s, apiKeyE2ENamespace), nil, "/dev/null", []byte("surface-route-reconcile-test-key-long"))
	if err != nil {
		t.Fatal(err)
	}
	server.SetAuthMode(AuthModeLocal)
	server.SetSurfacePublicURL("https://hive.example.com")
	if err := provisioner.SetRoutingSettings(context.Background(), instances.RoutingSettings{Type: instances.RouteTypeIngress}); err != nil {
		t.Fatal(err)
	}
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
	if _, err := k8s.CoreV1().Secrets(apiKeyE2ENamespace).Create(context.Background(), &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "surface-agent-one-id-terminal-tls", Namespace: apiKeyE2ENamespace}, Type: corev1.SecretTypeTLS}, metav1.CreateOptions{}); err != nil {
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

func TestSurfaceRouteReconcilersKeepRoutesOnCapabilityReadErrors(t *testing.T) {
	for _, applyHook := range []bool{false, true} {
		name := "scheduled"
		if applyHook {
			name = "apply hook"
		}
		t.Run(name, func(t *testing.T) {
			server := newSurfaceTestServer(t)
			ctx := context.Background()
			server.authMode = AuthModeLocal
			server.publicURL = "https://agenthive.example"
			server.publicURLHost = "agenthive.example"
			if err := server.provisioner.SetRoutingSettings(ctx, instances.RoutingSettings{Type: instances.RouteTypeIngress}); err != nil {
				t.Fatal(err)
			}
			spec := server.addInstance(t, "share", "bcdfghjklmnp", "persistent", map[string]json.RawMessage{
				"web-share": json.RawMessage(`{"share":{"external":true,"host":"share.example","auth":"agenthive"}}`),
			})
			server.surfaceHostCache = buildSurfaceHostCache([]instances.StoredSpec{spec})
			server.surfaceHostCacheAt = time.Now()
			routeName := surfaceRouteName(spec.ID, "surfaces:web-share:share")
			_, err := server.provisioner.KubernetesClient().NetworkingV1().Ingresses(server.definitionNS).Create(ctx, &networkingv1.Ingress{
				ObjectMeta: metav1.ObjectMeta{Name: routeName, Namespace: server.definitionNS, Labels: map[string]string{surfaceRouteLabel: "true"}, OwnerReferences: []metav1.OwnerReference{{Name: spec.ID}}},
				Spec:       networkingv1.IngressSpec{Rules: []networkingv1.IngressRule{{Host: "share.example"}}},
			}, metav1.CreateOptions{})
			if err != nil {
				t.Fatal(err)
			}
			server.capabilityClient = &failOnceCapabilityClient{Client: server.capabilityClient, fail: true}
			if applyHook {
				err = server.reconcileSurfaceRoutesForApply(ctx, spec)
			} else {
				err = server.reconcileSurfaceRoutes(ctx)
			}
			if !applyHook && err == nil {
				t.Fatal("reconcile did not report the transient capability read error")
			}
			if _, err := server.provisioner.KubernetesClient().NetworkingV1().Ingresses(server.definitionNS).Get(ctx, routeName, metav1.GetOptions{}); err != nil {
				t.Fatalf("existing route was pruned after a read error: %v", err)
			}
		})
	}
}

func TestSurfaceRouteApplyHookIsScopedToAgent(t *testing.T) {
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
	if err := provisioner.SetRoutingSettings(context.Background(), instances.RoutingSettings{Type: instances.RouteTypeIngress}); err != nil {
		t.Fatal(err)
	}
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	owners := []client.Object{}
	applySpecs := map[string]instances.StoredSpec{}
	if _, ok, err := server.surfaceTargetForHost(context.Background(), "a.example.com"); err != nil || ok {
		t.Fatalf("initial host cache lookup = ok %v, err %v", ok, err)
	}
	for _, item := range []struct {
		id, host  string
		protected bool
	}{{"agent-a-id", "a.example.com", true}, {"agent-b-id", "b.example.com", true}, {"agent-c-id", "c.example.com", false}} {
		capabilities := map[string]interface{}{}
		if item.protected {
			capabilities["terminal"] = map[string]interface{}{"tty": map[string]interface{}{"external": true, "host": item.host, "auth": "agenthive"}}
		}
		obj := &unstructured.Unstructured{Object: map[string]interface{}{
			"apiVersion": v1alpha1.GroupVersion.String(), "kind": "AgentInstance",
			"metadata": map[string]interface{}{"name": item.id, "namespace": apiKeyE2ENamespace},
			"spec":     map[string]interface{}{"id": item.id, "name": item.id, "owner": "local:alice", "namespace": "hive-" + item.id, "agentType": "opencode", "capabilities": capabilities},
		}}
		if _, err := dyn.Resource(instanceGVR).Namespace(apiKeyE2ENamespace).Create(context.Background(), obj, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		owners = append(owners, &v1alpha1.AgentInstance{ObjectMeta: metav1.ObjectMeta{Name: item.id, Namespace: apiKeyE2ENamespace, UID: types.UID(item.id + "-uid")}})
		stored := instances.StoredSpec{ID: item.id, Name: item.id, Namespace: "hive-" + item.id, AgentType: instances.AgentOpenCode}
		if item.protected {
			raw, _ := json.Marshal(map[string]interface{}{"tty": map[string]interface{}{"external": true, "host": item.host, "auth": "agenthive"}})
			stored.Capabilities = map[string]json.RawMessage{"terminal": raw}
		}
		applySpecs[item.id] = stored
	}
	server.SetTemplateClient(controllerfake.NewClientBuilder().WithScheme(scheme).WithObjects(owners...).Build(), apiKeyE2ENamespace)
	listed, listErr := provisioner.ListStoredSpecs(context.Background())
	if listErr != nil || len(listed) != 3 {
		t.Fatalf("listed specs count=%d err=%v", len(listed), listErr)
	}
	if target, ok, err := server.freshSurfaceTargetForHost(context.Background(), "a.example.com"); err != nil || !ok || target.Spec.ID != "agent-a-id" {
		t.Fatalf("fresh target for A = %#v, %v, %v", target, ok, err)
	}
	k8s.PrependReactor("create", "ingresses", func(action clienttesting.Action) (bool, runtime.Object, error) {
		if create, ok := action.(clienttesting.CreateAction); ok {
			if ing, ok := create.GetObject().(*networkingv1.Ingress); ok && ing.Name == surfaceRouteName("agent-a-id", "terminal") {
				return true, nil, errors.New("API rejected agent A route")
			}
		}
		return false, nil, nil
	})
	if err := server.reconcileSurfaceRoutesForApply(context.Background(), applySpecs["agent-a-id"]); err == nil {
		t.Fatal("agent A route creation failure did not fail its apply")
	}
	if err := server.reconcileSurfaceRoutesForApply(context.Background(), applySpecs["agent-b-id"]); err != nil {
		t.Fatalf("agent B protected route was blocked by agent A: %v", err)
	}
	if err := server.reconcileSurfaceRoutesForApply(context.Background(), applySpecs["agent-c-id"]); err != nil {
		t.Fatalf("agent C without a protected route was blocked by agent A: %v", err)
	}
	if _, err := k8s.NetworkingV1().Ingresses(apiKeyE2ENamespace).Get(context.Background(), surfaceRouteName("agent-b-id", "terminal"), metav1.GetOptions{}); err != nil {
		t.Fatalf("agent B protected route was not created: %v", err)
	}
}

func TestOrphanedSurfaceTLSSecretSweepIsExactAndKeepsCertificateSecrets(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	certGVR := schema.GroupVersionResource{Group: "cert-manager.io", Version: "v1", Resource: "certificates"}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{certGVR: "CertificateList"},
		&unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "cert-manager.io/v1", "kind": "Certificate", "metadata": map[string]interface{}{"name": "managed-cert", "namespace": apiKeyE2ENamespace}, "spec": map[string]interface{}{"secretName": "surface-agenttwo-browser-tls"}}},
	)
	settings := instances.NewAgentSettingsStore(k8s, apiKeyE2ENamespace)
	store := instances.NewStore(k8s, dyn, apiKeyE2ENamespace)
	provisioner := instances.NewProvisioner(k8s, dyn, nil, nil, store, nil, settings, nil, instances.DefaultConfig(), nil)
	server, err := New(provisioner, nil, settings, imagebuilds.NewStore(k8s, apiKeyE2ENamespace), nil, "/dev/null", []byte("surface-route-reconcile-test-key-long"))
	if err != nil {
		t.Fatal(err)
	}
	server.definitionNS = apiKeyE2ENamespace
	for _, secret := range []struct {
		name   string
		typeOf corev1.SecretType
	}{{"surface-agentone-terminal-tls", corev1.SecretTypeTLS}, {"surface-agentone-terminal-tls-extra", corev1.SecretTypeTLS}, {"surface-agenttwo-browser-tls", corev1.SecretTypeTLS}, {"surface-agentthree-terminal-tls", corev1.SecretTypeOpaque}} {
		if _, err := k8s.CoreV1().Secrets(apiKeyE2ENamespace).Create(context.Background(), &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: secret.name}, Type: secret.typeOf}, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := server.pruneOrphanedSurfaceTLSSecrets(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"surface-agentone-terminal-tls", "surface-agentone-terminal-tls-extra", "surface-agenttwo-browser-tls", "surface-agentthree-terminal-tls"} {
		_, err := k8s.CoreV1().Secrets(apiKeyE2ENamespace).Get(context.Background(), name, metav1.GetOptions{})
		shouldRemain := name != "surface-agentone-terminal-tls"
		if shouldRemain != (err == nil) {
			t.Errorf("secret %q presence=%v, want presence=%v (err=%v)", name, err == nil, shouldRemain, err)
		}
	}
}

// A cluster can have neither the Gateway API nor cert-manager: the API server
// then answers "not found" to both lists, and the sweep must still run.
func TestOrphanedSurfaceTLSSecretSweepWithoutGatewayOrCertManager(t *testing.T) {
	k8s := fake.NewSimpleClientset(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "surface-agentone-terminal-tls", Namespace: apiKeyE2ENamespace}, Type: corev1.SecretTypeTLS})
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{httpRouteGVR: "HTTPRouteList", certificateGVR: "CertificateList"})
	for _, gvr := range []schema.GroupVersionResource{httpRouteGVR, certificateGVR} {
		dyn.PrependReactor("list", gvr.Resource, func(clienttesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewNotFound(gvr.GroupResource(), "")
		})
	}
	settings := instances.NewAgentSettingsStore(k8s, apiKeyE2ENamespace)
	store := instances.NewStore(k8s, dyn, apiKeyE2ENamespace)
	provisioner := instances.NewProvisioner(k8s, dyn, nil, nil, store, nil, settings, nil, instances.DefaultConfig(), nil)
	server, err := New(provisioner, nil, settings, imagebuilds.NewStore(k8s, apiKeyE2ENamespace), nil, "/dev/null", []byte("surface-route-reconcile-test-key-long"))
	if err != nil {
		t.Fatal(err)
	}
	server.definitionNS = apiKeyE2ENamespace
	if err := server.pruneSurfaceRoutes(context.Background(), nil, nil, instances.RouteTypeIngress); err != nil {
		t.Fatal(err)
	}
	if _, err := k8s.CoreV1().Secrets(apiKeyE2ENamespace).Get(context.Background(), "surface-agentone-terminal-tls", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("orphaned TLS Secret remains: %v", err)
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
