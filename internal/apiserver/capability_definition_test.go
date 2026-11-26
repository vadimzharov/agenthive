package apiserver

import (
	"encoding/json"
	"net/http"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/yaml"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
)

func newDefinitionTestServer(t *testing.T, cap *v1alpha1.AgentCapability) *catalogTestServer {
	t.Helper()
	s := newCatalogTestServer(t)
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	builder := fakeclient.NewClientBuilder().WithScheme(scheme)
	if cap != nil {
		builder = builder.WithObjects(cap).WithStatusSubresource(cap)
	}
	s.SetCapabilityClient(builder.Build())
	return s
}

func TestGetDefinitionUnmodified(t *testing.T) {
	seed := capabilityseeds.Seeds()[1] // code-server
	var cap v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(seed.YAML), &cap); err != nil {
		t.Fatal(err)
	}
	cap.Namespace = "agenthive"
	seedHash := capabilityseeds.SeedHash(seed.ID)
	baseline, _ := capabilityseeds.SpecHash(cap.Spec)
	cap.Status.SeededHash = seedHash
	cap.Annotations = map[string]string{"agenthive.io/seeded-spec-hash": baseline}
	cap.Finalizers = []string{"agenthive.io/in-use"}
	cap.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid", Message: "Capability definition is valid"}}

	s := newDefinitionTestServer(t, &cap)
	rec := doCatalogRequest(s, "GET", "/api/capabilities/code-server/definition", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d: %s", rec.Code, rec.Body.String())
	}
	var resp capabilityDefinitionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.ID != "code-server" {
		t.Errorf("id = %q", resp.ID)
	}
	if !resp.Status.Valid {
		t.Error("valid must be true")
	}
	if resp.Status.Modified {
		t.Error("modified must be false")
	}
	if resp.Status.NewerBuiltInAvailable {
		t.Error("newerBuiltInAvailable must be false")
	}
	if !resp.Status.InUse {
		t.Error("inUse must be true")
	}
	if resp.BuiltIn == nil {
		t.Error("builtIn must not be nil for seeded capability")
	}
}

func TestGetDefinitionModifiedSameBuiltIn(t *testing.T) {
	seed := capabilityseeds.Seeds()[1] // code-server
	var cap v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(seed.YAML), &cap); err != nil {
		t.Fatal(err)
	}
	cap.Namespace = "agenthive"
	baseline, _ := capabilityseeds.SpecHash(cap.Spec)
	cap.Annotations = map[string]string{"agenthive.io/seeded-spec-hash": baseline}

	// Edit the spec.
	cap.Spec.DisplayName = "Edited"
	s := newDefinitionTestServer(t, &cap)
	rec := doCatalogRequest(s, "GET", "/api/capabilities/code-server/definition", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d: %s", rec.Code, rec.Body.String())
	}
	var resp capabilityDefinitionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Status.Modified {
		t.Error("modified must be true")
	}
	if resp.Status.NewerBuiltInAvailable {
		t.Error("newerBuiltInAvailable must be false (built-in unchanged)")
	}
}

func TestGetDefinitionModifiedNewerBuiltIn(t *testing.T) {
	seed := capabilityseeds.Seeds()[1] // code-server
	var cap v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(seed.YAML), &cap); err != nil {
		t.Fatal(err)
	}
	cap.Namespace = "agenthive"
	cap.Annotations = map[string]string{"agenthive.io/seeded-spec-hash": "old-hash"}
	cap.Spec.DisplayName = "Edited"

	s := newDefinitionTestServer(t, &cap)
	rec := doCatalogRequest(s, "GET", "/api/capabilities/code-server/definition", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d: %s", rec.Code, rec.Body.String())
	}
	var resp capabilityDefinitionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Status.Modified {
		t.Error("modified must be true")
	}
	if !resp.Status.NewerBuiltInAvailable {
		t.Error("newerBuiltInAvailable must be true (built-in changed)")
	}
}

func TestGetDefinitionCoreCapability(t *testing.T) {
	s := newCatalogTestServer(t)
	rec := doCatalogRequest(s, "GET", "/api/capabilities/buildkit/definition", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("core capability = %d, want 404", rec.Code)
	}
}

func TestGetDefinitionUnknown(t *testing.T) {
	s := newCatalogTestServer(t)
	rec := doCatalogRequest(s, "GET", "/api/capabilities/nonexistent/definition", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown = %d, want 404", rec.Code)
	}
}

func TestResetCapability(t *testing.T) {
	seed := capabilityseeds.Seeds()[1] // code-server
	var cap v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(seed.YAML), &cap); err != nil {
		t.Fatal(err)
	}
	cap.Namespace = "agenthive"
	seedHash := capabilityseeds.SeedHash(seed.ID)
	baseline, _ := capabilityseeds.SpecHash(cap.Spec)
	cap.Status.SeededHash = seedHash
	cap.Annotations = map[string]string{"agenthive.io/seeded-spec-hash": baseline}

	// Edit the spec.
	cap.Spec.DisplayName = "Edited"
	s := newDefinitionTestServer(t, &cap)

	rec := doCatalogRequest(s, "POST", "/api/capabilities/code-server/reset", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST = %d: %s", rec.Code, rec.Body.String())
	}
	var resp capabilityDefinitionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Status.Modified {
		t.Error("after reset, modified must be false")
	}
	if resp.Status.NewerBuiltInAvailable {
		t.Error("after reset, newerBuiltInAvailable must be false")
	}
	if resp.Spec.DisplayName != "code-server IDE" {
		t.Errorf("spec.DisplayName = %q, want code-server IDE", resp.Spec.DisplayName)
	}
}

func TestResetNonSeeded(t *testing.T) {
	s := newCatalogTestServer(t)
	rec := doCatalogRequest(s, "POST", "/api/capabilities/nonexistent/reset", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("non-seeded reset = %d, want 404", rec.Code)
	}
}
