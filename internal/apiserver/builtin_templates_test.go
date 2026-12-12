package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/builtintemplates"
	"github.com/vadimzharov/agenthive/internal/instances"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/yaml"
)

func TestHiddenBuiltInCannotDeployByIDOrName(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	hidden := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-builtin-developer", Namespace: "agenthive", Annotations: map[string]string{builtintemplates.BuiltInAnnotation: "true", builtintemplates.HiddenAnnotation: "true"}}, Spec: v1alpha1.AgentTemplateSpec{Name: "Developer", Owner: "agenthive:builtin", Instance: runtimeJSON([]byte(`{"agentType":"opencode"}`))}}
	s := &Server{templateClient: fake.NewClientBuilder().WithScheme(scheme).WithObjects(hidden).Build(), definitionNS: "agenthive"}
	for _, body := range []string{`{"name":"dev","templateId":"builtin-developer"}`, `{"name":"dev","template":"Developer"}`} {
		req := httptest.NewRequest(http.MethodPost, "/api/instances", strings.NewReader(body))
		req = req.WithContext(withIdentity(req.Context(), Identity{Subject: "local:alice", Role: "user", Via: "local"}, "user"))
		rec := httptest.NewRecorder()
		if _, ok := s.decodeCreateRequest(rec, req); ok || rec.Code != http.StatusNotFound {
			t.Fatalf("hidden deployment accepted for %s: ok=%v status=%d body=%s", body, ok, rec.Code, rec.Body.String())
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/api/instances", strings.NewReader(`{"name":"dev","templateId":"builtin-developer"}`))
	req = req.WithContext(withIdentity(req.Context(), Identity{Subject: "local:admin", Role: "admin", Via: "local"}, "admin"))
	if _, ok := s.decodeCreateRequest(httptest.NewRecorder(), req); !ok {
		t.Fatal("admin could not deploy hidden built-in")
	}
	keyReq := httptest.NewRequest(http.MethodPost, "/api/instances", strings.NewReader(`{"name":"dev","templateId":"builtin-developer"}`))
	keyReq = keyReq.WithContext(withIdentity(keyReq.Context(), Identity{Via: "api-key", APIKeyScope: "instance", Instance: "parent"}, "user"))
	s.instanceKeyResolver = fixedInstanceKeyResolver{resolution: InstanceKeyResolution{Exists: true, Enabled: true, ChildrenSource: "templates", ChildTemplates: []string{"builtin-developer"}}}
	keyResponse := httptest.NewRecorder()
	if _, ok := s.decodeCreateRequest(keyResponse, keyReq); ok || keyResponse.Code != http.StatusNotFound {
		t.Fatalf("orchestrator key deployed hidden template: ok=%v status=%d body=%s", ok, keyResponse.Code, keyResponse.Body.String())
	}
}

func TestUserTemplateNameWinsOverBuiltIn(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	builtin := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-builtin-developer", Namespace: "agenthive", Annotations: map[string]string{builtintemplates.BuiltInAnnotation: "true"}}, Spec: v1alpha1.AgentTemplateSpec{Name: "Developer", Owner: "agenthive:builtin", Instance: runtimeJSON([]byte(`{"agentType":"opencode"}`))}}
	own := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-my-developer", Namespace: "agenthive"}, Spec: v1alpha1.AgentTemplateSpec{Name: "Developer", Owner: "local:alice", Instance: runtimeJSON([]byte(`{"agentType":"claude"}`))}}
	s := &Server{templateClient: fake.NewClientBuilder().WithScheme(scheme).WithObjects(builtin, own).Build(), definitionNS: "agenthive"}
	req := httptest.NewRequest(http.MethodPost, "/api/instances", strings.NewReader(`{"name":"dev","template":"Developer"}`))
	req = req.WithContext(withIdentity(req.Context(), Identity{Subject: "local:alice", Role: "user", Via: "local"}, "user"))
	got, ok := s.decodeCreateRequest(httptest.NewRecorder(), req)
	if !ok || got.TemplateID != "my-developer" || got.AgentType != "claude" {
		t.Fatalf("resolved template = %#v, ok=%v", got, ok)
	}
}

func TestBuiltInTemplateDeleteReturnsHideGuidance(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	builtin := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-builtin-developer", Namespace: "agenthive", Annotations: map[string]string{builtintemplates.BuiltInAnnotation: "true"}}, Spec: v1alpha1.AgentTemplateSpec{Name: "Developer", Owner: "agenthive:builtin"}}
	s := &Server{templateClient: fake.NewClientBuilder().WithScheme(scheme).WithObjects(builtin).Build(), definitionNS: "agenthive"}
	req := httptest.NewRequest(http.MethodDelete, "/api/templates/builtin-developer", nil).WithContext(withIdentity(context.Background(), Identity{Subject: "local:alice", Role: "user", Via: "local"}, "user"))
	rec := httptest.NewRecorder()
	req.SetPathValue("id", "builtin-developer")
	s.handleDeleteTemplate(rec, req)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "hide") {
		t.Fatalf("delete response=%d %s", rec.Code, rec.Body.String())
	}
}

func TestEveryBuiltInSeedPassesTemplateValidation(t *testing.T) {
	s := newSeededCatalogServer(t)
	s.provisioner = instances.NewProvisioner(s.k8s, nil, nil, nil, s.store, nil, s.agentSettings, nil, instances.ProvisionerConfig{AuthMode: "local"}, nil)
	s.provisioner.SetCapabilityClient(s.capabilityClient, "agenthive")
	s.authMode = AuthModeLocal
	if err := s.agentSettings.SetHarnessToolImages(context.Background(), []instances.HarnessToolImage{
		{Name: "Minimal", Repository: "tools/minimal", Tag: "current", IsDefault: true, Tools: []string{"git", "ssh", "curl", "jq"}},
		{Name: "Kubernetes", Repository: "tools/kubernetes", Tag: "current", Tools: []string{"git", "ssh", "curl", "jq", "kubectl", "helm"}},
	}); err != nil {
		t.Fatal(err)
	}
	for _, seed := range builtintemplates.Seeds() {
		var template v1alpha1.AgentTemplate
		if err := yaml.Unmarshal([]byte(seed.YAML), &template); err != nil {
			t.Fatalf("parse seed %s: %v", seed.ID, err)
		}
		body, err := json.Marshal(templateRequest{Name: template.Spec.Name, Description: template.Spec.Description, Instance: template.Spec.Instance.Raw, Parameters: template.Spec.Parameters})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "/api/templates", strings.NewReader(string(body)))
		r = r.WithContext(withIdentity(r.Context(), Identity{Subject: "local:admin", Role: "admin", Via: "local"}, "admin"))
		w := httptest.NewRecorder()
		request, ok := s.decodeTemplateRequest(w, r)
		if !ok || !s.validateTemplateCreate(w, r, request) {
			t.Errorf("seed %s failed real template validation: status=%d body=%s", seed.ID, w.Code, w.Body.String())
		}
	}
}
