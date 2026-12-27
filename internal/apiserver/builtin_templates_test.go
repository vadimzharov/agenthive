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
	"sigs.k8s.io/controller-runtime/pkg/client"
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
	keyReq = keyReq.WithContext(withIdentity(keyReq.Context(), Identity{Subject: "local:admin", Role: "admin", Via: "api-key", APIKeyScope: "instance", Instance: "parent"}, "admin"))
	s.instanceKeyResolver = fixedInstanceKeyResolver{resolution: InstanceKeyResolution{Exists: true, Enabled: true, ChildrenSource: "templates", ChildTemplates: []string{"builtin-developer"}}}
	keyResponse := httptest.NewRecorder()
	if _, ok := s.decodeCreateRequest(keyResponse, keyReq); ok || keyResponse.Code != http.StatusNotFound {
		t.Fatalf("orchestrator key deployed hidden template: ok=%v status=%d body=%s", ok, keyResponse.Code, keyResponse.Body.String())
	}
	for _, templateField := range []string{`"templateId":"builtin-developer"`, `"template":"Developer"`} {
		req := httptest.NewRequest(http.MethodPost, "/api/instances", strings.NewReader(`{"name":"dev",`+templateField+`}`)).WithContext(keyReq.Context())
		response := httptest.NewRecorder()
		if _, ok := s.decodeCreateRequest(response, req); ok || response.Code != http.StatusNotFound {
			t.Errorf("admin-owned orchestrator key deployed hidden template via %s: ok=%v status=%d body=%s", templateField, ok, response.Code, response.Body.String())
		}
	}
	listReq := httptest.NewRequest(http.MethodGet, "/api/templates", nil).WithContext(keyReq.Context())
	listResponse := httptest.NewRecorder()
	s.handleListTemplates(listResponse, listReq)
	if listResponse.Code != http.StatusOK || strings.Contains(listResponse.Body.String(), "builtin-developer") {
		t.Fatalf("admin-owned orchestrator key listed hidden template: status=%d body=%s", listResponse.Code, listResponse.Body.String())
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
	if _, _, err := s.agentSettings.SetHarnessToolImages(context.Background(), []instances.HarnessToolImage{
		{Name: "Minimal", Repository: "tools/minimal", Tag: "current", IsDefault: true, Tools: []string{"git", "ssh", "curl", "jq"}},
		{Name: "Kubernetes", Repository: "tools/kubernetes", Tag: "current", Tools: []string{"git", "ssh", "curl", "jq", "kubectl", "helm"}},
	}, nil); err != nil {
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

func TestSetTemplateHiddenRequiresField(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	template := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-builtin-developer", Namespace: "agenthive", Annotations: map[string]string{builtintemplates.BuiltInAnnotation: "true"}}}
	s := &Server{templateClient: fake.NewClientBuilder().WithScheme(scheme).WithObjects(template).Build(), definitionNS: "agenthive"}
	req := httptest.NewRequest(http.MethodPut, "/api/templates/builtin-developer/hidden", strings.NewReader(`{}`)).WithContext(withIdentity(context.Background(), Identity{Subject: "local:admin", Role: "admin", Via: "local"}, "admin"))
	req.SetPathValue("id", "builtin-developer")
	rec := httptest.NewRecorder()
	s.handleSetTemplateHidden(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty hidden request status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestNormalizeTemplateToolboxCatalogDefaultCustomAndUnknown(t *testing.T) {
	images := []instances.HarnessToolImage{
		{Name: "Minimal", Repository: "tools/minimal", Tag: "v2", IsDefault: true},
		{Name: "Kubernetes", Repository: "tools/kubernetes", Tag: "v1"},
	}
	newCreate := func(repository, tag string) instances.CreateRequest {
		return instances.CreateRequest{ToolsImageRepository: repository, ToolsImageTag: tag, Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{"delivery":"copy"}`)}}
	}
	custom := newCreate("tools/kubernetes", "v1")
	normalizeTemplateToolbox(&custom, images)
	var customSettings map[string]any
	_ = json.Unmarshal(custom.Capabilities["toolbox"], &customSettings)
	if customSettings["image"] != "Kubernetes" || custom.ToolsImageRepository != "" || custom.ToolsImageTag != "" {
		t.Fatalf("catalog image was not stored by name: request=%+v settings=%v", custom, customSettings)
	}
	defaultCreate := newCreate("tools/minimal", "v2")
	normalizeTemplateToolbox(&defaultCreate, images)
	var defaultSettings map[string]any
	_ = json.Unmarshal(defaultCreate.Capabilities["toolbox"], &defaultSettings)
	if _, exists := defaultSettings["image"]; exists || defaultCreate.ToolsImageRepository != "" || defaultCreate.ToolsImageTag != "" {
		t.Fatalf("default image was pinned: request=%+v settings=%v", defaultCreate, defaultSettings)
	}
	unknown := newCreate("custom/tools", "legacy")
	normalizeTemplateToolbox(&unknown, images)
	var unknownSettings map[string]any
	_ = json.Unmarshal(unknown.Capabilities["toolbox"], &unknownSettings)
	if unknown.ToolsImageRepository != "custom/tools" || unknown.ToolsImageTag != "legacy" || unknownSettings["image"] != nil {
		t.Fatalf("unknown image was not preserved as repository and tag: request=%+v settings=%v", unknown, unknownSettings)
	}
}

func TestNormalizeTemplateToolboxUsesFollowedIDAfterCatalogUpdate(t *testing.T) {
	create := instances.CreateRequest{
		FollowedToolboxImageID: "stable-id", FollowedToolboxImageName: "Developer",
		ToolsImageRepository: "tools", ToolsImageTag: "old",
		Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{"delivery":"copy"}`)},
	}
	images := []instances.HarnessToolImage{{ID: "stable-id", Name: "Renamed Developer", Repository: "tools", Tag: "new"}}
	normalizeTemplateToolbox(&create, images)
	var settings map[string]any
	if err := json.Unmarshal(create.Capabilities["toolbox"], &settings); err != nil {
		t.Fatal(err)
	}
	if settings["image"] != "Renamed Developer" || create.ToolsImageRepository != "" || create.ToolsImageTag != "" {
		t.Fatalf("template did not keep the followed catalog name: request=%+v settings=%v", create, settings)
	}
}

func TestBuiltInEditPermissionsAndResetAPI(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	spec, baseline, ok := builtintemplates.ResetTemplateSpec("developer")
	if !ok {
		t.Fatal("developer seed missing")
	}
	builtin := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-builtin-developer", Namespace: "agenthive", Annotations: map[string]string{builtintemplates.BuiltInAnnotation: "true", builtintemplates.HiddenAnnotation: "true", "agenthive.io/seeded-spec-hash": "edited"}}, Spec: spec}
	builtin.Spec.Description = "edited description"
	s := &Server{templateClient: fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentTemplate{}).WithObjects(builtin).Build(), definitionNS: "agenthive"}
	userReq := httptest.NewRequest(http.MethodPut, "/api/templates/builtin-developer", strings.NewReader(`{}`)).WithContext(withIdentity(context.Background(), Identity{Subject: "local:alice", Role: "user", Via: "local"}, "user"))
	userReq.SetPathValue("id", "builtin-developer")
	userRec := httptest.NewRecorder()
	s.handleUpdateTemplate(userRec, userReq)
	if userRec.Code != http.StatusForbidden {
		t.Fatalf("non-admin edit status=%d body=%s", userRec.Code, userRec.Body.String())
	}
	adminReq := httptest.NewRequest(http.MethodPut, "/api/templates/builtin-developer", strings.NewReader(`{"name":"Renamed","instance":{"agentType":"opencode"}}`)).WithContext(withIdentity(context.Background(), Identity{Subject: "local:admin", Role: "admin", Via: "local"}, "admin"))
	adminReq.SetPathValue("id", "builtin-developer")
	adminRec := httptest.NewRecorder()
	s.handleUpdateTemplate(adminRec, adminReq)
	if adminRec.Code != http.StatusBadRequest || !strings.Contains(adminRec.Body.String(), "name and sharing are fixed") {
		t.Fatalf("built-in rename status=%d body=%s", adminRec.Code, adminRec.Body.String())
	}
	resetReq := httptest.NewRequest(http.MethodPost, "/api/templates/builtin-developer/reset", nil).WithContext(withIdentity(context.Background(), Identity{Subject: "local:admin", Role: "admin", Via: "local"}, "admin"))
	resetReq.SetPathValue("id", "builtin-developer")
	resetRec := httptest.NewRecorder()
	s.handleResetTemplate(resetRec, resetReq)
	if resetRec.Code != http.StatusOK {
		t.Fatalf("reset status=%d body=%s", resetRec.Code, resetRec.Body.String())
	}
	var live v1alpha1.AgentTemplate
	if err := s.templateClient.Get(context.Background(), client.ObjectKey{Namespace: "agenthive", Name: "tpl-builtin-developer"}, &live); err != nil {
		t.Fatal(err)
	}
	if live.Spec.Description != spec.Description || !builtintemplates.IsHidden(&live) || live.Annotations["agenthive.io/seeded-spec-hash"] != baseline || builtintemplates.IsEdited(&live) {
		t.Fatalf("reset state desc=%q hidden=%v edited=%v", live.Spec.Description, builtintemplates.IsHidden(&live), builtintemplates.IsEdited(&live))
	}
}

func TestHidingBuiltInIsRefusedWhileOrchestratorAllowsIt(t *testing.T) {
	s := newOwnershipTestServer(t)
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	developerSpec, _, _ := builtintemplates.ResetTemplateSpec("developer")
	orchestratorSpec, _, _ := builtintemplates.ResetTemplateSpec("orchestrator")
	developer := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-builtin-developer", Namespace: ownershipTestNS, Annotations: map[string]string{builtintemplates.BuiltInAnnotation: "true"}}, Spec: developerSpec}
	orchestrator := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-builtin-orchestrator", Namespace: ownershipTestNS, Annotations: map[string]string{builtintemplates.BuiltInAnnotation: "true"}}, Spec: orchestratorSpec}
	s.SetTemplateClient(fake.NewClientBuilder().WithScheme(scheme).WithObjects(developer, orchestrator).Build(), ownershipTestNS)
	spec := instances.StoredSpec{ID: "bcdfghjklmnp", Name: "parent", Namespace: "hive-bcdfghjklmnp", Owner: "local:alice", Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{"children":{"source":"templates","templates":["builtin-orchestrator"]}}`)}}
	if err := s.store.Reserve(context.Background(), spec, "request"); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPut, "/api/templates/builtin-orchestrator/hidden", strings.NewReader(`{"hidden":true}`)).WithContext(withIdentity(context.Background(), Identity{Subject: "local:admin", Role: "admin", Via: "local"}, "admin"))
	req.SetPathValue("id", "builtin-orchestrator")
	rec := httptest.NewRecorder()
	s.handleSetTemplateHidden(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("hide-in-use status=%d body=%s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodPut, "/api/templates/builtin-developer/hidden", strings.NewReader(`{"hidden":true}`)).WithContext(withIdentity(context.Background(), Identity{Subject: "local:admin", Role: "admin", Via: "local"}, "admin"))
	req.SetPathValue("id", "builtin-developer")
	rec = httptest.NewRecorder()
	s.handleSetTemplateHidden(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("hide status=%d body=%s", rec.Code, rec.Body.String())
	}
	var hidden v1alpha1.AgentTemplate
	if err := s.templateClient.Get(context.Background(), client.ObjectKey{Namespace: ownershipTestNS, Name: "tpl-builtin-developer"}, &hidden); err != nil {
		t.Fatal(err)
	}
	if !builtintemplates.IsHidden(&hidden) {
		t.Fatal("admin hide did not persist")
	}
}
