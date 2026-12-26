package instances

import (
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func makeTestCapability(surfaces []v1alpha1.SurfaceSpec) *v1alpha1.AgentCapability {
	return &v1alpha1.AgentCapability{
		Spec: v1alpha1.AgentCapabilitySpec{
			Agent: &v1alpha1.AgentSpec{
				Surfaces: surfaces,
			},
		},
	}
}

func countServices(objects []*unstructured.Unstructured) int {
	n := 0
	for _, obj := range objects {
		if obj.GetKind() == "Service" {
			n++
		}
	}
	return n
}

func countRoutes(objects []*unstructured.Unstructured) int {
	n := 0
	for _, obj := range objects {
		if obj.GetKind() == "Ingress" || obj.GetKind() == "HTTPRoute" {
			n++
		}
	}
	return n
}

func TestBuildSurfaceObjects_ProxyNoExternalHost(t *testing.T) {
	cap := makeTestCapability([]v1alpha1.SurfaceSpec{{Key: "share", Port: 8081, Proxy: true}})
	settings := map[string]interface{}{} // no external host configured
	objects, err := BuildSurfaceObjects(cap, "web-share", "ns", settings, RouteTypeIngress, nil, "nginx", nil, nil, map[string]string{"app": "test"})
	if err != nil {
		t.Fatalf("BuildSurfaceObjects: %v", err)
	}
	if got := countServices(objects); got != 1 {
		t.Errorf("services = %d, want 1 (proxy surface should create Service even without external host)", got)
	}
	if got := countRoutes(objects); got != 0 {
		t.Errorf("routes = %d, want 0 (no external host, so no route)", got)
	}
}

func TestBuildSurfaceObjects_ProxyWithExternalHost(t *testing.T) {
	cap := makeTestCapability([]v1alpha1.SurfaceSpec{{Key: "share", Port: 8081, Proxy: true}})
	settings := map[string]interface{}{"share": map[string]interface{}{"host": "example.com", "external": true}}
	objects, err := BuildSurfaceObjects(cap, "web-share", "ns", settings, RouteTypeIngress, nil, "nginx", nil, nil, map[string]string{"app": "test"})
	if err != nil {
		t.Fatalf("BuildSurfaceObjects: %v", err)
	}
	if got := countServices(objects); got != 1 {
		t.Errorf("services = %d, want 1", got)
	}
	if got := countRoutes(objects); got != 1 {
		t.Errorf("routes = %d, want 1 (external host set, so route should be created)", got)
	}
}

func TestBuildSurfaceObjects_ProtectedSurfaceHasServiceButNoDirectRoute(t *testing.T) {
	cap := makeTestCapability([]v1alpha1.SurfaceSpec{{Key: "share", Port: 8081}})
	settings := map[string]interface{}{"share": map[string]interface{}{"host": "share.example.com", "external": true, "auth": "agenthive"}}
	objects, err := BuildSurfaceObjects(cap, "web-share", "ns", settings, RouteTypeIngress, nil, "nginx", nil, nil, map[string]string{"app": "test"})
	if err != nil {
		t.Fatalf("BuildSurfaceObjects: %v", err)
	}
	if got := countServices(objects); got != 1 {
		t.Fatalf("services = %d, want 1", got)
	}
	if got := countRoutes(objects); got != 0 {
		t.Fatalf("routes = %d, want 0 for a protected surface", got)
	}
}

func TestBuildSurfaceObjects_NoProxyNoExternal(t *testing.T) {
	cap := makeTestCapability([]v1alpha1.SurfaceSpec{{Key: "ide", Port: 8080}})
	settings := map[string]interface{}{} // no external host
	objects, err := BuildSurfaceObjects(cap, "code-server", "ns", settings, RouteTypeIngress, nil, "nginx", nil, nil, map[string]string{"app": "test"})
	if err != nil {
		t.Fatalf("BuildSurfaceObjects: %v", err)
	}
	if got := countServices(objects); got != 0 {
		t.Errorf("services = %d, want 0 (no proxy, no external host)", got)
	}
	if got := countRoutes(objects); got != 0 {
		t.Errorf("routes = %d, want 0", got)
	}
}

func TestBuildSurfaceObjects_NoProxyWithExternal(t *testing.T) {
	cap := makeTestCapability([]v1alpha1.SurfaceSpec{{Key: "ide", Port: 8080}})
	settings := map[string]interface{}{"ide": map[string]interface{}{"host": "ide.example.com", "external": true}}
	objects, err := BuildSurfaceObjects(cap, "code-server", "ns", settings, RouteTypeIngress, nil, "nginx", nil, nil, map[string]string{"app": "test"})
	if err != nil {
		t.Fatalf("BuildSurfaceObjects: %v", err)
	}
	if got := countServices(objects); got != 1 {
		t.Errorf("services = %d, want 1", got)
	}
	if got := countRoutes(objects); got != 1 {
		t.Errorf("routes = %d, want 1", got)
	}
}

func TestBuildSurfaceObjects_ProxyExternalFalse(t *testing.T) {
	// External:false with a leftover host: the proxy surface still gets a Service
	// because proxy:true means AgentHive needs it.
	cap := makeTestCapability([]v1alpha1.SurfaceSpec{{Key: "share", Port: 8081, Proxy: true}})
	settings := map[string]interface{}{"share": map[string]interface{}{"host": "example.com", "external": false}}
	objects, err := BuildSurfaceObjects(cap, "web-share", "ns", settings, RouteTypeIngress, nil, "nginx", nil, nil, map[string]string{"app": "test"})
	if err != nil {
		t.Fatalf("BuildSurfaceObjects: %v", err)
	}
	if got := countServices(objects); got != 1 {
		t.Errorf("services = %d, want 1 (proxy surface should create Service even with external:false)", got)
	}
	if got := countRoutes(objects); got != 0 {
		t.Errorf("routes = %d, want 0 (external:false, so no route)", got)
	}
}
