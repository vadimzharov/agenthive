package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/instances"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/yaml"
)

func TestTemplateDecodeRejectsInvalidShape(t *testing.T) {
	cases := []struct{ name, body string }{
		{"name in instance", `{"name":"x","instance":{"name":"agent","agentType":"claude"}}`},
		{"unknown create field", `{"name":"x","instance":{"madeUp":true}}`},
		{"unknown parameter", `{"name":"x","instance":{"agentType":"claude"},"parameters":[{"field":"unknown"}]}`},
		{"duplicate parameter", `{"name":"x","instance":{"agentType":"claude"},"parameters":[{"field":"tags"},{"field":"tags"}]}`},
		{"allowed on tags", `{"name":"x","instance":{"agentType":"claude"},"parameters":[{"field":"tags","allowed":[{"url":"git@example.com:x"}]}]}`},
		{"invalid allowed repo URL", `{"name":"x","instance":{"agentType":"claude"},"parameters":[{"field":"repos","allowed":[{"url":"https://example.com/repo.git"}]}]}`},
		{"task requires instructions", `{"name":"x","instance":{"mode":"task"}}`},
		{"optional task parameter is insufficient", `{"name":"x","instance":{"mode":"task"},"parameters":[{"field":"taskInstructions"}]}`},
		{"server password", `{"name":"x","instance":{"agentType":"claude","serverPassword":"not-stored"}}`},
		{"custom labels out of scope", `{"name":"x","instance":{"agentType":"claude","labels":{"team":"payments"}}}`},
		{"surface password", `{"name":"x","instance":{"agentType":"claude","capabilities":{"browser":{"web":{"password":"not-stored"}}}}}`},
		{"ingress host", `{"name":"x","instance":{"agentType":"claude","ingressHost":"agent.example.com"}}`},
		{"surface host", `{"name":"x","instance":{"agentType":"claude","capabilities":{"browser":{"web":{"host":"agent.example.com"}}}}}`},
		{"ssh credential name", `{"name":"x","instance":{"agentType":"claude","sshCredentialName":"ssh"}}`},
		{"env credential names", `{"name":"x","instance":{"agentType":"claude","envCredentialNames":["env"]}}`},
		{"docker credential names", `{"name":"x","instance":{"agentType":"claude","dockerConfigCredentialNames":["docker"]}}`},
		{"file credential names", `{"name":"x","instance":{"agentType":"claude","fileCredentialNames":["file"]}}`},
		{"saved config name", `{"name":"x","instance":{"agentType":"claude","restoreConfigFrom":"saved"}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{}
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, "/api/templates", strings.NewReader(tc.body))
			if _, ok := s.decodeTemplateRequest(w, r); ok || w.Code != http.StatusBadRequest {
				t.Fatalf("accepted invalid template: ok=%v status=%d body=%s", ok, w.Code, w.Body.String())
			}
		})
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/templates", strings.NewReader(`{"name":"x","instance":{"mode":"task"},"parameters":[{"field":"taskInstructions","required":true}]}`))
	if _, ok := (&Server{}).decodeTemplateRequest(w, r); !ok {
		t.Fatalf("required task parameter rejected: %s", w.Body.String())
	}
}

func TestSaveAsTemplateDropsCustomLabels(t *testing.T) {
	create, err := createRequestFromStored(instances.StoredSpec{AgentType: instances.AgentClaude, Labels: map[string]string{"team": "payments"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(create.Labels) != 0 {
		t.Fatalf("save-as-template copied labels: %v", create.Labels)
	}
}

func TestTemplateCredentialNeedCRDBoundsAndDecoderBounds(t *testing.T) {
	crd, err := os.ReadFile("../../charts/agenthive/templates/crds/agenthive.io_agenttemplates.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var definition apiextensionsv1.CustomResourceDefinition
	if err := yaml.Unmarshal(crd, &definition); err != nil {
		t.Fatal(err)
	}
	props := definition.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Properties
	parameters := props["parameters"]
	if parameters.MaxItems == nil || *parameters.MaxItems != 5 {
		t.Error("CRD does not cap parameters at five")
	}
	parameterProps := parameters.Items.Schema.Properties
	needs := parameterProps["needs"]
	if needs.MinItems == nil || *needs.MinItems != 1 || needs.MaxItems == nil || *needs.MaxItems != 10 {
		t.Error("CRD does not bound credential needs to 1..10")
	}
	needProps := needs.Items.Schema.Properties
	assertLength := func(name string, min, max int64) {
		t.Helper()
		p := needProps[name]
		if (min > 0 && (p.MinLength == nil || *p.MinLength != min)) || p.MaxLength == nil || *p.MaxLength != max {
			t.Errorf("CRD field %s length bounds = (%v, %v), want (%d, %d)", name, p.MinLength, p.MaxLength, min, max)
		}
	}
	assertLength("id", 1, 40)
	assertLength("label", 1, 80)
	assertLength("envVar", 0, 253)
	assertLength("help", 0, 300)
	if got := needProps["id"].Pattern; got != "^[a-z0-9][a-z0-9-]*$" {
		t.Errorf("CRD id pattern = %q", got)
	}
	anyKeys := needProps["anyKeys"]
	if anyKeys.MaxItems == nil || *anyKeys.MaxItems != 20 || anyKeys.Items.Schema.MinLength == nil || *anyKeys.Items.Schema.MinLength != 1 || anyKeys.Items.Schema.MaxLength == nil || *anyKeys.Items.Schema.MaxLength != 253 {
		t.Error("CRD does not bound each credential key name and list length")
	}
	cases := []string{
		`{"name":"x","instance":{"agentType":"claude"},"parameters":[{"field":"credentials","needs":[{"id":"Bad_ID","label":"Key","kind":"env","anyKeys":["K"]}]}]}`,
		`{"name":"x","instance":{"agentType":"claude"},"parameters":[{"field":"credentials","needs":[{"id":"one","label":"","kind":"env","anyKeys":["K"]}]}]}`,
		`{"name":"x","instance":{"agentType":"claude"},"parameters":[{"field":"credentials"}]}`,
	}
	for _, body := range cases {
		w := httptest.NewRecorder()
		if _, ok := (&Server{}).decodeTemplateRequest(w, httptest.NewRequest("POST", "/api/templates", strings.NewReader(body))); ok || w.Code != http.StatusBadRequest {
			t.Errorf("invalid bounds or empty credential needs accepted: %s", body)
		}
	}
}

func TestTemplateMissingSetupIsOnlyCoveredByDeclaredCredentialNeed(t *testing.T) {
	if !templateHasCredentialNeed([]v1alpha1.AgentTemplateParameter{{Field: "credentials", Needs: []v1alpha1.AgentTemplateCredentialNeed{{ID: "git", Kind: "ssh"}}}}, "ssh") {
		t.Fatal("declared SSH need should cover a missing clone key at save time")
	}
	if templateHasCredentialNeed([]v1alpha1.AgentTemplateParameter{{Field: "credentials", Needs: []v1alpha1.AgentTemplateCredentialNeed{{ID: "model", Kind: "env"}}}}, "ssh") {
		t.Fatal("an unrelated credential need must not cover the missing SSH key")
	}
	if templateHasCredentialNeed(nil, "ssh") {
		t.Fatal("missing setup without a declared credential need must remain invalid")
	}
}

func TestTemplateSaveAllowsMissingRepositoryKeyOnlyWhenDeclared(t *testing.T) {
	ts := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	ts.authMode = AuthModeLocal
	makeRequest := func(withNeed bool) (templateRequest, *httptest.ResponseRecorder, *http.Request) {
		parameters := `[]`
		if withNeed {
			parameters = `[{"field":"credentials","needs":[{"id":"git","label":"SSH key","kind":"ssh"}]}]`
		}
		body := `{"name":"Developer","instance":{"agentType":"claude","repos":[{"url":"git@github.com:org/repository.git"}]},"parameters":` + parameters + `}`
		r := httptest.NewRequest(http.MethodPost, "/api/templates", strings.NewReader(body))
		r = r.WithContext(withIdentity(r.Context(), Identity{Subject: "local:alice", Role: "user", Via: "local"}, "user"))
		w := httptest.NewRecorder()
		req, ok := ts.decodeTemplateRequest(w, r)
		if !ok {
			t.Fatalf("decode template: %s", w.Body.String())
		}
		return req, w, r
	}
	without, w, r := makeRequest(false)
	if ts.validateTemplateCreate(w, r, without) || w.Code != http.StatusBadRequest {
		t.Fatalf("missing repository key without need accepted: status=%d body=%s", w.Code, w.Body.String())
	}
	with, w, r := makeRequest(true)
	if !ts.validateTemplateCreate(w, r, with) {
		t.Fatalf("declared SSH need did not cover missing key: status=%d body=%s", w.Code, w.Body.String())
	}
	invalidBody := `{"name":"Developer","instance":{"agentType":"claude","resourceRequestsMemory":"not-a-quantity","repos":[{"url":"git@github.com:org/repository.git"}]},"parameters":[{"field":"credentials","needs":[{"id":"git","label":"SSH key","kind":"ssh"}]}]}`
	invalidReq, invalidW, invalidR := func() (templateRequest, *httptest.ResponseRecorder, *http.Request) {
		req := httptest.NewRequest(http.MethodPost, "/api/templates", strings.NewReader(invalidBody))
		req = req.WithContext(withIdentity(req.Context(), Identity{Subject: "local:alice", Role: "user", Via: "local"}, "user"))
		response := httptest.NewRecorder()
		decoded, ok := ts.decodeTemplateRequest(response, req)
		if !ok {
			t.Fatalf("decode invalid-resource template: %s", response.Body.String())
		}
		return decoded, response, req
	}()
	if ts.validateTemplateCreate(invalidW, invalidR, invalidReq) || invalidW.Code != http.StatusBadRequest || !strings.Contains(invalidW.Body.String(), "resourceRequestsMemory") {
		t.Fatalf("open SSH need hid invalid memory setting: status=%d body=%s", invalidW.Code, invalidW.Body.String())
	}
}

func TestTelegramTemplateSaveAcceptsDeclaredOpenEnvKeys(t *testing.T) {
	s := newSeededCatalogServer(t)
	s.provisioner.SetCapabilityClient(s.capabilityClient, s.agentSettings.Namespace())
	raw := `{"name":"Telegram helper","instance":{"agentType":"opencode","mode":"persistent","capabilities":{"toolbox":{},"telegram":{}}},"parameters":[{"field":"credentials","needs":[{"id":"telegram","label":"Telegram bot","kind":"env","anyKeys":["TELEGRAM_BOT_TOKEN","TELEGRAM_CHAT_ID"],"required":true}]}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/templates", strings.NewReader(raw))
	req = req.WithContext(withIdentity(req.Context(), Identity{Subject: "local:alice", Role: "user", Via: "local"}, "user"))
	w := httptest.NewRecorder()
	decoded, ok := s.decodeTemplateRequest(w, req)
	if !ok {
		t.Fatalf("decode template: %s", w.Body.String())
	}
	if !s.validateTemplateCreate(w, req, decoded) {
		t.Fatalf("declared Telegram env need did not satisfy save preflight: status=%d body=%s", w.Code, w.Body.String())
	}
	if got := templateOpenEnvKeys(decoded.Parameters); len(got) != 2 || got[0] != "TELEGRAM_BOT_TOKEN" || got[1] != "TELEGRAM_CHAT_ID" {
		t.Fatalf("template env keys = %#v", got)
	}
	store, _ := templateFixture(t)
	s.templateClient, s.definitionNS = store.templateClient, "agenthive"
	s.creds = credentials.NewManager(s.k8s, "agenthive")
	tpl := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-telegram-open", Namespace: "agenthive"}, Spec: v1alpha1.AgentTemplateSpec{Name: decoded.Name, Owner: "local:alice", Instance: runtimeJSON(decoded.Instance), Parameters: decoded.Parameters}}
	if err := s.templateClient.Create(context.Background(), tpl); err != nil {
		t.Fatal(err)
	}
	deploy := httptest.NewRequest(http.MethodPost, "/api/instances", strings.NewReader(`{"name":"telegram-agent","templateId":"telegram-open"}`))
	deploy = deploy.WithContext(withIdentity(deploy.Context(), Identity{Subject: "local:alice", Role: "user", Via: "local"}, "user"))
	deployResponse := httptest.NewRecorder()
	if _, ok := s.decodeCreateRequest(deployResponse, deploy); ok || deployResponse.Code != http.StatusBadRequest || !strings.Contains(deployResponse.Body.String(), "Telegram bot") {
		t.Fatalf("deploy without required Telegram credential status=%d body=%s", deployResponse.Code, deployResponse.Body.String())
	}
}

func TestValidateAgentHiveChildrenSetting(t *testing.T) {
	s := &Server{definitionNS: ownershipTestNS}
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	tpl := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-owned", Namespace: ownershipTestNS}, Spec: v1alpha1.AgentTemplateSpec{Name: "Owned", Owner: "local:alice", Instance: runtimeJSON([]byte(`{"agentType":"claude"}`))}}
	s.templateClient = fake.NewClientBuilder().WithScheme(scheme).WithObjects(tpl).Build()
	tests := []struct {
		name, raw string
		owner     string
		wantErr   bool
	}{
		{"default any canonical", `{"maxChildren":3}`, "local:alice", false},
		{"empty restricted list", `{"children":{"source":"templates","templates":[]}}`, "local:alice", true},
		{"unknown id", `{"children":{"source":"templates","templates":["missing"]}}`, "local:alice", true},
		{"other owner's personal template", `{"children":{"source":"templates","templates":["owned"]}}`, "local:bob", true},
		{"owned template", `{"children":{"source":"templates","templates":["owned"]}}`, "local:alice", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := s.validateAgentHiveChildren(context.Background(), tt.owner, json.RawMessage(tt.raw))
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil {
				var decoded map[string]any
				if json.Unmarshal(got, &decoded) != nil {
					t.Fatalf("invalid canonical JSON: %s", got)
				}
				children := decoded["children"].(map[string]any)
				if children["source"] != "any" && children["source"] != "templates" {
					t.Fatalf("unexpected source: %#v", children)
				}
			}
		})
	}
}

func TestTemplateDeleteConflictMessage(t *testing.T) {
	if got, want := templateDeleteConflictMessage(nil, 2), "template is allowed by 2 orchestrator(s) you can't see"; got != want {
		t.Fatalf("hidden-only conflict = %q, want %q", got, want)
	}
	if got, want := templateDeleteConflictMessage([]string{"visible"}, 2), "template is allowed by orchestrators: visible and 2 other agent(s)"; got != want {
		t.Fatalf("mixed conflict = %q, want %q", got, want)
	}
}

func TestTemplateNameClaimsAreAtomicAndOwnerScoped(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	s := &Server{templateClient: c, definitionNS: "agenthive"}
	if err := s.claimTemplateName(context.Background(), "local:alice", "Review", "tpl-a"); err != nil {
		t.Fatal(err)
	}
	if err := s.claimTemplateName(context.Background(), "local:alice", "review", "tpl-b"); err == nil {
		t.Fatal("duplicate owner/name claim succeeded")
	}
	if err := s.claimTemplateName(context.Background(), "local:bob", "Review", "tpl-c"); err != nil {
		t.Fatalf("another owner could not reuse name: %v", err)
	}
	if err := s.claimTemplateName(context.Background(), "local:alice", "Review v2", "tpl-a"); err != nil {
		t.Fatalf("rename claim failed: %v", err)
	}
}

func TestTemplatePersonalAndSharedReadVisibility(t *testing.T) {
	f := newOwnershipTestServer(t)
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	f.SetTemplateClient(c, ownershipTestNS)
	for _, tpl := range []v1alpha1.AgentTemplate{
		{ObjectMeta: metav1.ObjectMeta{Name: "tpl-personal", Namespace: ownershipTestNS}, Spec: v1alpha1.AgentTemplateSpec{Name: "Personal", Owner: "local:alice", Instance: runtimeJSON([]byte(`{"agentType":"claude"}`))}},
		{ObjectMeta: metav1.ObjectMeta{Name: "tpl-shared", Namespace: ownershipTestNS}, Spec: v1alpha1.AgentTemplateSpec{Name: "Shared", Owner: "local:alice", Shared: true, Instance: runtimeJSON([]byte(`{"agentType":"claude"}`))}},
	} {
		if err := c.Create(context.Background(), &tpl); err != nil {
			t.Fatal(err)
		}
	}
	f.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:bob", Role: "user", Via: "local"}}
	f.authMode = AuthModeLocal
	for _, tc := range []struct {
		path string
		want int
	}{{"/api/templates/personal", 404}, {"/api/templates/shared", 200}} {
		rec := httptest.NewRecorder()
		f.mux.ServeHTTP(rec, httptest.NewRequest("GET", tc.path, nil))
		if rec.Code != tc.want {
			t.Errorf("GET %s status=%d want %d: %s", tc.path, rec.Code, tc.want, rec.Body.String())
		}
	}
	for _, id := range []string{"shared", "personal"} {
		for _, method := range []string{"PUT", "DELETE"} {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(method, "/api/templates/"+id, strings.NewReader(`{"name":"x","instance":{"agentType":"claude"}}`))
			req.Header.Set("Content-Type", "application/json")
			f.mux.ServeHTTP(rec, req)
			if rec.Code != 404 {
				t.Errorf("%s %s status=%d want 404", method, id, rec.Code)
			}
		}
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/templates", strings.NewReader(`{"name":"x","shared":true,"instance":{"agentType":"claude"}}`))
	req.Header.Set("Content-Type", "application/json")
	f.mux.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("user shared create status=%d want 403", rec.Code)
	}
	rec = httptest.NewRecorder()
	f.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Role: "user", Via: "local"}}
	req = httptest.NewRequest("PUT", "/api/templates/personal", strings.NewReader(`{"name":"Personal","shared":true,"instance":{"agentType":"claude"}}`))
	req.Header.Set("Content-Type", "application/json")
	f.mux.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("user shared update status=%d want 403", rec.Code)
	}
	f.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:bob", Role: "user", Via: "local"}}
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/templates?owner=local%3Aalice", nil))
	if rec.Code != 403 {
		t.Fatalf("user owner filter status=%d want 403", rec.Code)
	}
	f.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:root", Role: "admin", Via: "local"}}
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/templates", nil))
	var listed []templateResponse
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &listed) != nil || len(listed) != 2 {
		t.Fatalf("admin list status=%d templates=%d body=%s", rec.Code, len(listed), rec.Body.String())
	}
	rec = httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/templates?owner=local%3Aalice", nil))
	listed = nil
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &listed) != nil || len(listed) != 2 {
		t.Fatalf("admin owner-filter status=%d templates=%d body=%s", rec.Code, len(listed), rec.Body.String())
	}
}

func TestCredentialDeleteNamesOnlyVisibleTemplateReferences(t *testing.T) {
	f := newOwnershipTestServer(t)
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	cc := fake.NewClientBuilder().WithScheme(scheme).Build()
	f.SetTemplateClient(cc, ownershipTestNS)
	f.authMode = AuthModeLocal
	f.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Role: "user", Via: "local"}}
	for _, tc := range []struct {
		cred, owner, templateOwner, name string
		want                             int
		visible                          bool
	}{{"visible", "local:alice", "local:alice", "Alice template", 409, true}, {"hidden", "local:alice", "local:bob", "Bob private template", 409, false}} {
		cred, err := f.creds.Create(actor.With(context.Background(), tc.owner), credentials.CreateRequest{Name: tc.cred, Kind: credentials.KindEnv, EnvValues: map[string]string{"EXAMPLE_TOKEN": "placeholder"}})
		if err != nil {
			t.Fatal(err)
		}
		instance, _ := json.Marshal(map[string]any{"envCredentialIds": []string{cred.ID}, "agentType": "claude"})
		tpl := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-" + tc.cred, Namespace: ownershipTestNS}, Spec: v1alpha1.AgentTemplateSpec{Name: tc.name, Owner: tc.templateOwner, Instance: runtimeJSON(instance)}}
		if err := cc.Create(context.Background(), tpl); err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("DELETE", "/api/credentials/"+cred.ID, nil)
		f.mux.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("delete %s status=%d want %d: %s", tc.cred, rec.Code, tc.want, rec.Body.String())
		}
		if tc.visible && !strings.Contains(rec.Body.String(), tc.name) {
			t.Fatalf("conflict did not name visible template: %s", rec.Body.String())
		}
		if !tc.visible && strings.Contains(rec.Body.String(), tc.name) {
			t.Fatalf("conflict leaked hidden template: %s", rec.Body.String())
		}
		if !tc.visible && !strings.Contains(rec.Body.String(), "and 1 other template(s)") {
			t.Fatalf("hidden template conflict count missing: %s", rec.Body.String())
		}
	}
}

func TestCustomSkillDeleteBlockedByTemplate(t *testing.T) {
	f := newOwnershipTestServer(t)
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	f.SetTemplateClient(c, ownershipTestNS)
	f.authMode = AuthModeLocal
	f.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:root", Role: "admin", Via: "local"}}
	tpl := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-skill", Namespace: ownershipTestNS}, Spec: v1alpha1.AgentTemplateSpec{Name: "Skill user", Owner: "local:alice", Instance: runtimeJSON([]byte(`{"agentType":"claude","customSkills":["review"]}`))}}
	if err := c.Create(context.Background(), tpl); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest("DELETE", "/api/custom-skills/review", nil))
	if rec.Code != http.StatusConflict {
		t.Fatalf("skill delete status=%d want 409: %s", rec.Code, rec.Body.String())
	}
}

func TestSharedTemplateRejectsPersonalCredentialAndSavedConfig(t *testing.T) {
	f := newOwnershipTestServer(t)
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	f.SetTemplateClient(c, ownershipTestNS)
	f.authMode = AuthModeLocal
	f.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:root", Role: "admin", Via: "local"}}
	cred, err := f.creds.Create(actor.With(context.Background(), "local:root"), credentials.CreateRequest{Name: "private", Kind: credentials.KindEnv, EnvValues: map[string]string{"EXAMPLE_TOKEN": "placeholder"}})
	if err != nil {
		t.Fatal(err)
	}
	cases := []string{
		`{"name":"env","shared":true,"instance":{"agentType":"claude","envCredentialIds":["` + cred.ID + `"]}}`,
		`{"name":"buildkit","shared":true,"instance":{"agentType":"claude","capabilities":{"buildkit":{"registryCredentialIds":["` + cred.ID + `"]}}}}`,
		`{"name":"saved","shared":true,"instance":{"agentType":"claude","restoreConfigFromId":"saved-id"}}`,
	}
	for _, body := range cases {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/templates", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		f.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("shared template status=%d want 400: %s", rec.Code, rec.Body.String())
		}
	}
}

func TestSharedTemplateOpenCredentialNeedDoesNotCreateFixedReference(t *testing.T) {
	ts := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	ts.creds = credentials.NewManager(ts.k8s, ownershipTestNS)
	ctx := withIdentity(actor.WithRole(actor.With(context.Background(), "local:admin"), "admin"), Identity{Subject: "local:admin", Role: "admin", Via: "local"}, "admin")
	raw := `{"name":"Open model access","shared":true,"instance":{"agentType":"claude"},"parameters":[{"field":"credentials","needs":[{"id":"model","label":"Model API key","kind":"env","anyKeys":["ANTHROPIC_API_KEY"]}]}]}`
	r := httptest.NewRequest(http.MethodPost, "/api/templates", strings.NewReader(raw)).WithContext(ctx)
	w := httptest.NewRecorder()
	req, ok := ts.decodeTemplateRequest(w, r)
	if !ok {
		t.Fatalf("decode: %s", w.Body.String())
	}
	if !ts.validateTemplateCreate(w, r, req) {
		t.Fatalf("open need was treated as a fixed credential reference: status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestTemplatePreflightRejectsForeignSavedConfigAndGatedFields(t *testing.T) {
	f := newOwnershipTestServer(t)
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	f.SetTemplateClient(fake.NewClientBuilder().WithScheme(scheme).Build(), ownershipTestNS)
	saved := instances.NewSavedConfigStore(t.TempDir())
	foreign, err := saved.Save(context.Background(), "foreign", instances.AgentClaude, "source", "local:bob", strings.NewReader("config"))
	if err != nil {
		t.Fatal(err)
	}
	f.provisioner.SetSavedConfigStore(saved)
	f.authMode = AuthModeLocal
	f.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Role: "user", Via: "local"}}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/templates", strings.NewReader(`{"name":"foreign-config","instance":{"agentType":"claude","restoreConfigFromId":"`+foreign.ID+`"}}`))
	req.Header.Set("Content-Type", "application/json")
	f.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("foreign saved config status=%d want 400: %s", rec.Code, rec.Body.String())
	}

	g := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	g.SetTemplateClient(fake.NewClientBuilder().WithScheme(scheme).Build(), ownershipTestNS)
	g.authMode = AuthModeLocal
	g.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Role: "user", Via: "local"}}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/templates", strings.NewReader(`{"name":"buildkit","instance":{"agentType":"claude","capabilities":{"buildkit":{}}}}`))
	req.Header.Set("Content-Type", "application/json")
	g.mux.ServeHTTP(rec, req)
	var denied gating403Response
	if rec.Code != http.StatusForbidden || json.Unmarshal(rec.Body.Bytes(), &denied) != nil || len(denied.Fields) == 0 {
		t.Fatalf("gated template status=%d fields=%v body=%s", rec.Code, denied.Fields, rec.Body.String())
	}
}

func TestTemplateDeleteFreesNameClaim(t *testing.T) {
	f := newOwnershipTestServer(t)
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	f.SetTemplateClient(c, ownershipTestNS)
	f.authMode = AuthModeLocal
	f.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Role: "user", Via: "local"}}
	tpl := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-removable", Namespace: ownershipTestNS}, Spec: v1alpha1.AgentTemplateSpec{Name: "Reusable", Owner: "local:alice", Instance: runtimeJSON([]byte(`{"agentType":"claude"}`))}}
	if err := c.Create(context.Background(), tpl); err != nil {
		t.Fatal(err)
	}
	if err := f.claimTemplateName(context.Background(), "local:alice", "Reusable", tpl.Name); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, httptest.NewRequest("DELETE", "/api/templates/removable", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status=%d want 204: %s", rec.Code, rec.Body.String())
	}
	if err := f.claimTemplateName(context.Background(), "local:alice", "Reusable", "tpl-new"); err != nil {
		t.Fatalf("deleted template name remains claimed: %v", err)
	}
}

type updateFailTemplateClient struct{ client.Client }

func (c updateFailTemplateClient) Update(context.Context, client.Object, ...client.UpdateOption) error {
	return errors.New("forced template update failure")
}

func TestTemplateRenameFreesOldClaimAndCaseOnlyFailureKeepsClaim(t *testing.T) {
	g := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	base := fake.NewClientBuilder().WithScheme(scheme).Build()
	g.SetTemplateClient(base, ownershipTestNS)
	g.authMode = AuthModeLocal
	g.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Role: "user", Via: "local"}}
	seed := func(id, name string) {
		tpl := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-" + id, Namespace: ownershipTestNS}, Spec: v1alpha1.AgentTemplateSpec{Name: name, Owner: "local:alice", Instance: runtimeJSON([]byte(`{"agentType":"claude"}`))}}
		if err := base.Create(context.Background(), tpl); err != nil {
			t.Fatal(err)
		}
		if err := g.claimTemplateName(context.Background(), "local:alice", name, tpl.Name); err != nil {
			t.Fatal(err)
		}
	}
	seed("rename", "Original")
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("PUT", "/api/templates/rename", strings.NewReader(`{"name":"Renamed","instance":{"agentType":"claude"}}`))
	req.Header.Set("Content-Type", "application/json")
	g.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("rename status=%d: %s", rec.Code, rec.Body.String())
	}
	if err := g.claimTemplateName(context.Background(), "local:alice", "Original", "tpl-new"); err != nil {
		t.Fatalf("successful rename kept old name claimed: %v", err)
	}

	seed("case", "CaseName")
	g.templateClient = updateFailTemplateClient{Client: base}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("PUT", "/api/templates/case", strings.NewReader(`{"name":"casename","instance":{"agentType":"claude"}}`))
	req.Header.Set("Content-Type", "application/json")
	g.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("case-only failing rename status=%d: %s", rec.Code, rec.Body.String())
	}
	if err := g.claimTemplateName(context.Background(), "local:alice", "CaseName", "tpl-other"); err == nil {
		t.Fatal("case-only failed rename deleted original name claim")
	}
}

func TestSaveInstanceAsTemplateRouter(t *testing.T) {
	f := newOwnershipTestServer(t)
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	f.SetTemplateClient(fake.NewClientBuilder().WithScheme(scheme).Build(), ownershipTestNS)
	f.provisioner.SetAgentSettings(f.agentSettings)
	f.agentSettings.SetDefaultToolsImage("example.com/agent-tools", "test")
	if _, _, err := f.agentSettings.SetHarnessToolImages(context.Background(), []instances.HarnessToolImage{{Name: "Minimal", Repository: "example.com/agent-tools", Tag: "test", IsDefault: true}}, nil); err != nil {
		t.Fatal(err)
	}
	f.agentSettings.SetDefaultRuntimeImage("example.com/agent-runtime", "test")
	f.authMode = AuthModeLocal
	f.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Role: "user", Via: "local"}}
	f.addInstance(t, "agent", "bcdfghjklmnp", "local:alice")
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/instances/bcdfghjklmnp/save-as-template", strings.NewReader(`{"name":"Saved agent"}`))
	req.Header.Set("Content-Type", "application/json")
	f.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("save-as-template status=%d want 201: %s", rec.Code, rec.Body.String())
	}
}

func TestTemplateOutListsMissingParametersAsEmpty(t *testing.T) {
	out, err := json.Marshal(templateOut(v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-abc"}}))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if string(got["parameters"]) != "[]" {
		t.Fatalf("parameters = %s, want []", got["parameters"])
	}
}

func TestUsedByOrEmptyNeverNull(t *testing.T) {
	out, _ := json.Marshal(usedByOrEmpty(nil))
	if string(out) != "[]" {
		t.Fatalf("usedByOrEmpty(nil) = %s, want []", out)
	}
}

func TestTemplatesAreSortedByName(t *testing.T) {
	out := []templateResponse{{ID: "3", Name: "Orchestrator"}, {ID: "2", Name: "go-fixer"}, {ID: "1", Name: "Orchestrator"}, {ID: "4", Name: "AgentHive helper"}}
	sortTemplates(out)
	var ids string
	for _, item := range out {
		ids += item.ID
	}
	if ids != "4213" {
		t.Fatalf("order=%s want 4213", ids)
	}
}
