package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/instances"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func templateFixture(t *testing.T) (*Server, *fake.ClientBuilder) {
	t.Helper()
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	c := fake.NewClientBuilder().WithScheme(scheme)
	s := &Server{templateClient: c.Build(), definitionNS: "agenthive"}
	return s, c
}

func TestTemplateCredentialNeedsValidateAndAttach(t *testing.T) {
	s, _ := templateFixture(t)
	base := `{"name":"Open","instance":{"agentType":"claude","envCredentialIds":["fixed-env"]},"parameters":[{"field":"credentials","needs":[{"id":"model","label":"Model API key","kind":"env","anyKeys":["ANTHROPIC_API_KEY","CLAUDE_CODE_OAUTH_TOKEN"],"required":true}]}]}`
	decodeTemplate := func(raw string) bool {
		w := httptest.NewRecorder()
		_, ok := s.decodeTemplateRequest(w, httptest.NewRequest("POST", "/api/templates", strings.NewReader(raw)))
		return ok
	}
	for name, raw := range map[string]string{
		"duplicate need":       strings.Replace(base, `"id":"model"`, `"id":"model"},{"id":"model"`, 1),
		"invalid kind keys":    strings.Replace(base, `"kind":"env"`, `"kind":"ssh","anyKeys":["K"]`, 1),
		"fixed and open ssh":   `{"name":"Open","instance":{"agentType":"claude","sshCredentialId":"fixed"},"parameters":[{"field":"credentials","needs":[{"id":"ssh","label":"SSH key","kind":"ssh"}]}]}`,
		"multiple ssh needs":   `{"name":"Open","instance":{"agentType":"claude"},"parameters":[{"field":"credentials","needs":[{"id":"ssh1","label":"SSH 1","kind":"ssh"},{"id":"ssh2","label":"SSH 2","kind":"ssh"}]}]}`,
		"needs on other field": `{"name":"Open","instance":{"agentType":"claude"},"parameters":[{"field":"tags","needs":[{"id":"model","label":"Key","kind":"env","anyKeys":["KEY"]}]}]}`,
	} {
		if decodeTemplate(raw) {
			t.Errorf("accepted %s", name)
		}
	}
	if !decodeTemplate(base) {
		t.Fatal("valid credential need rejected")
	}

	ts := newTestServer(t)
	ts.creds = credentials.NewManager(ts.k8s, testNS)
	ctx := actor.WithRole(actor.With(context.Background(), "local:alice"), "user")
	credential, err := ts.creds.Create(ctx, credentials.CreateRequest{Name: "model", Kind: credentials.KindEnv, EnvValues: map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "write-only"}})
	if err != nil {
		t.Fatal(err)
	}
	wrongKey, err := ts.creds.Create(ctx, credentials.CreateRequest{Name: "wrong-key", Kind: credentials.KindEnv, EnvValues: map[string]string{"OTHER": "write-only"}})
	if err != nil {
		t.Fatal(err)
	}
	wrongKind, err := ts.creds.Create(ctx, credentials.CreateRequest{Name: "wrong-kind", Kind: credentials.KindFile, FileName: "config", EnvVar: "KUBECONFIG", ContentBase64: "eA=="})
	if err != nil {
		t.Fatal(err)
	}
	wrongFileEnv, err := ts.creds.Create(ctx, credentials.CreateRequest{Name: "wrong-file-env", Kind: credentials.KindFile, FileName: "config", EnvVar: "OTHER_CONFIG", ContentBase64: "eA=="})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := ts.creds.Create(ctx, credentials.CreateRequest{Name: "registry", Kind: credentials.KindRegistry, RegistryServer: "registry.example.com", RegistryUsername: "example-user", RegistryPassword: "example-placeholder"})
	if err != nil {
		t.Fatal(err)
	}
	otherCtx := actor.WithRole(actor.With(context.Background(), "local:bob"), "user")
	other, err := ts.creds.Create(otherCtx, credentials.CreateRequest{Name: "other", Kind: credentials.KindEnv, EnvValues: map[string]string{"ANTHROPIC_API_KEY": "write-only"}})
	if err != nil {
		t.Fatal(err)
	}
	s.creds = ts.creds
	s.definitionNS = "agenthive"
	tpl := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-open", Namespace: "agenthive"}, Spec: v1alpha1.AgentTemplateSpec{Name: "Open", Owner: "local:alice", Instance: runtimeJSON([]byte(`{"agentType":"claude","envCredentialIds":["fixed-env"]}`)), Parameters: []v1alpha1.AgentTemplateParameter{{Field: "credentials", Needs: []v1alpha1.AgentTemplateCredentialNeed{{ID: "model", Label: "Model API key", Kind: "env", AnyKeys: []string{"ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN"}, Required: true}}}}}}
	if err := s.templateClient.Create(context.Background(), tpl); err != nil {
		t.Fatal(err)
	}
	decode := func(id, values string, scope string) (instances.CreateRequest, int) {
		w := httptest.NewRecorder()
		body := `{"name":"agent","templateId":"open","parameters":{"credentials":` + values + `}}`
		r := httptest.NewRequest("POST", "/api/instances", strings.NewReader(body))
		r = r.WithContext(withIdentity(r.Context(), Identity{Subject: "local:alice", Role: "user", Via: "api-key", APIKeyScope: scope}, "user"))
		got, ok := s.decodeCreateRequest(w, r)
		if ok && (len(got.EnvCredentialIDs) != 2 || got.EnvCredentialIDs[0] != "fixed-env" || got.EnvCredentialIDs[1] != id) {
			t.Fatalf("fixed plus open credentials: %#v", got.EnvCredentialIDs)
		}
		return got, w.Code
	}
	_, status := decode(credential.ID, `{"model":"`+credential.ID+`"}`, "instance")
	if status != http.StatusOK {
		t.Fatalf("valid owner credential status=%d", status)
	}
	for name, id := range map[string]string{"wrong key": wrongKey.ID, "wrong kind": wrongKind.ID, "other owner's credential": other.ID} {
		_, status := decode(id, `{"model":"`+id+`"}`, "instance")
		if status != http.StatusBadRequest {
			t.Errorf("%s status=%d", name, status)
		}
	}
	for name, values := range map[string]string{"missing required": `{}`, "unknown need": `{"other":"id"}`, "unknown credential": `{"model":"missing"}`} {
		_, status := decode("", values, "instance")
		if status != http.StatusBadRequest {
			t.Errorf("%s status=%d", name, status)
		}
	}
	unknownNeedRequest := httptest.NewRequest("POST", "/", nil)
	unknownNeedRequest = unknownNeedRequest.WithContext(withIdentity(unknownNeedRequest.Context(), Identity{Subject: "local:alice", Role: "user", Via: "local"}, "user"))
	w := httptest.NewRecorder()
	if applyTemplateCredentials(w, unknownNeedRequest, ts.creds, tpl.Spec.Parameters, json.RawMessage(`{"z":"missing","a":"missing"}`), &instances.CreateRequest{}) || !strings.Contains(w.Body.String(), `unknown credential need`) || !strings.Contains(w.Body.String(), `\"a\"`) {
		t.Fatalf("unknown need errors are not deterministic: %s", w.Body.String())
	}
	orderedNeeds := []v1alpha1.AgentTemplateParameter{{Field: "credentials", Needs: []v1alpha1.AgentTemplateCredentialNeed{
		{ID: "z-first", Label: "First", Kind: "env", AnyKeys: []string{"CLAUDE_CODE_OAUTH_TOKEN"}},
		{ID: "a-second", Label: "Second", Kind: "env", AnyKeys: []string{"OTHER"}},
	}}}
	orderedReq := instances.CreateRequest{}
	w = httptest.NewRecorder()
	if !applyTemplateCredentials(w, unknownNeedRequest, ts.creds, orderedNeeds, json.RawMessage(`{"a-second":"`+wrongKey.ID+`","z-first":"`+credential.ID+`"}`), &orderedReq) || len(orderedReq.EnvCredentialIDs) != 2 || orderedReq.EnvCredentialIDs[0] != credential.ID || orderedReq.EnvCredentialIDs[1] != wrongKey.ID {
		t.Fatalf("credential attachment order did not follow declared needs: %#v, status=%d body=%s", orderedReq.EnvCredentialIDs, w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	if applyTemplateCredentials(w, unknownNeedRequest, ts.creds, []v1alpha1.AgentTemplateParameter{{Field: "credentials"}}, nil, &instances.CreateRequest{}) || w.Code != http.StatusBadRequest {
		t.Fatalf("credentials parameter without needs did not return 400: status=%d body=%s", w.Code, w.Body.String())
	}
	duplicateNeeds := []v1alpha1.AgentTemplateParameter{{Field: "credentials", Needs: []v1alpha1.AgentTemplateCredentialNeed{
		{ID: "first", Label: "First", Kind: "env", AnyKeys: []string{"CLAUDE_CODE_OAUTH_TOKEN"}},
		{ID: "second", Label: "Second", Kind: "env", AnyKeys: []string{"CLAUDE_CODE_OAUTH_TOKEN"}},
	}}}
	duplicateReq := instances.CreateRequest{EnvCredentialIDs: []string{credential.ID}}
	w = httptest.NewRecorder()
	if !applyTemplateCredentials(w, unknownNeedRequest, ts.creds, duplicateNeeds, json.RawMessage(`{"first":"`+credential.ID+`","second":"`+credential.ID+`"}`), &duplicateReq) || len(duplicateReq.EnvCredentialIDs) != 1 {
		t.Fatalf("duplicate selected credential IDs were not deduplicated: %#v, status=%d body=%s", duplicateReq.EnvCredentialIDs, w.Code, w.Body.String())
	}
	fileNeed := []v1alpha1.AgentTemplateParameter{{Field: "credentials", Needs: []v1alpha1.AgentTemplateCredentialNeed{{ID: "cluster", Label: "Kubeconfig", Kind: "file", EnvVar: "KUBECONFIG"}}}}
	contextRequest := httptest.NewRequest("POST", "/", nil)
	r := contextRequest.WithContext(withIdentity(contextRequest.Context(), Identity{Subject: "local:alice", Role: "user", Via: "local"}, "user"))
	w = httptest.NewRecorder()
	if !applyTemplateCredentials(w, r, ts.creds, fileNeed, json.RawMessage(`{"cluster":"`+wrongKind.ID+`"}`), &instances.CreateRequest{}) {
		t.Fatalf("matching file need rejected: status=%d body=%s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	if applyTemplateCredentials(w, r, ts.creds, fileNeed, json.RawMessage(`{"cluster":"`+wrongFileEnv.ID+`"}`), &instances.CreateRequest{}) || w.Code != http.StatusBadRequest {
		t.Fatalf("wrong file envVar accepted: status=%d body=%s", w.Code, w.Body.String())
	}
	fileNeeds := []v1alpha1.AgentTemplateParameter{{Field: "credentials", Needs: []v1alpha1.AgentTemplateCredentialNeed{{ID: "first", Label: "First file", Kind: "file", EnvVar: "KUBECONFIG"}, {ID: "second", Label: "Second file", Kind: "file", EnvVar: "KUBECONFIG"}}}}
	fileReq := instances.CreateRequest{FileCredentialIDs: []string{wrongKind.ID}}
	w = httptest.NewRecorder()
	if !applyTemplateCredentials(w, r, ts.creds, fileNeeds, json.RawMessage(`{"first":"`+wrongKind.ID+`","second":"`+wrongKind.ID+`"}`), &fileReq) || len(fileReq.FileCredentialIDs) != 1 {
		t.Fatalf("duplicate file credential IDs were not deduplicated: %#v, status=%d body=%s", fileReq.FileCredentialIDs, w.Code, w.Body.String())
	}
	registryNeed := []v1alpha1.AgentTemplateParameter{{Field: "credentials", Needs: []v1alpha1.AgentTemplateCredentialNeed{{ID: "push", Label: "Registry login", Kind: "registry"}}}}
	registryReq := instances.CreateRequest{Capabilities: map[string]json.RawMessage{"buildkit": json.RawMessage(`{"registryCredentialIds":["fixed-registry","` + registry.ID + `"]}`)}}
	w = httptest.NewRecorder()
	if !applyTemplateCredentials(w, r, ts.creds, registryNeed, json.RawMessage(`{"push":"`+registry.ID+`"}`), &registryReq) {
		t.Fatalf("registry need rejected: status=%d body=%s", w.Code, w.Body.String())
	}
	var buildkit struct {
		RegistryCredentialIDs []string `json:"registryCredentialIds"`
	}
	if err := json.Unmarshal(registryReq.Capabilities["buildkit"], &buildkit); err != nil {
		t.Fatal(err)
	}
	if len(buildkit.RegistryCredentialIDs) != 2 || buildkit.RegistryCredentialIDs[0] != "fixed-registry" || buildkit.RegistryCredentialIDs[1] != registry.ID {
		t.Fatalf("fixed and open registry credentials were not merged: %#v", buildkit.RegistryCredentialIDs)
	}
}

func TestTemplateGatewayResolution(t *testing.T) {
	s := newTestServer(t)
	s.agentSettings = instances.NewAgentSettingsStore(s.k8s, testNS)
	templateStore, _ := templateFixture(t)
	s.templateClient, s.definitionNS = templateStore.templateClient, "agenthive"
	tpl := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-gateway", Namespace: "agenthive"}, Spec: v1alpha1.AgentTemplateSpec{Name: "Gateway", Owner: "local:alice", Instance: runtimeJSON([]byte(`{"agentType":"opencode","llmBaseUrl":"https://template.example","llmModels":["fixed"]}`)), Parameters: []v1alpha1.AgentTemplateParameter{{Field: "llmGateway"}}}}
	if err := s.templateClient.Create(context.Background(), tpl); err != nil {
		t.Fatal(err)
	}
	if err := s.agentSettings.SetLLMEndpoints(context.Background(), []instances.LLMEndpoint{{Name: "Team gateway", BaseURL: "https://gateway.example/v1", Models: []string{"model-a", "model-b"}}}); err != nil {
		t.Fatal(err)
	}
	decode := func(parameters string) (instances.CreateRequest, *httptest.ResponseRecorder, bool) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/api/instances", strings.NewReader(`{"name":"agent","templateId":"gateway","parameters":`+parameters+`}`))
		r = r.WithContext(withIdentity(r.Context(), Identity{Subject: "local:alice", Role: "user", Via: "local"}, "user"))
		got, ok := s.decodeCreateRequest(w, r)
		return got, w, ok
	}
	opencode, w, ok := decode(`{"llmGateway":"Team gateway"}`)
	if !ok {
		t.Fatalf("gateway resolution failed: %s", w.Body.String())
	}
	if opencode.LLMBaseURL != "https://gateway.example/v1" || len(opencode.LLMModels) != 2 || opencode.LLMModels[0] != "model-a" || opencode.LLMSetDefault == nil || !*opencode.LLMSetDefault {
		t.Fatalf("unexpected gateway values: %#v", opencode)
	}
	_, w, ok = decode(`{"llmGateway":"Missing"}`)
	if ok || w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Team gateway") {
		t.Fatalf("unknown gateway response: status=%d body=%s", w.Code, w.Body.String())
	}
	fixed, w, ok := decode(`{}`)
	if !ok || fixed.LLMBaseURL != "https://template.example" || len(fixed.LLMModels) != 1 || fixed.LLMModels[0] != "fixed" {
		t.Fatalf("omitted gateway did not preserve template values: ok=%v req=%#v body=%s", ok, fixed, w.Body.String())
	}
}

func TestDecodeCreateRequestFromTemplateParameters(t *testing.T) {
	s, cb := templateFixture(t)
	_ = cb
	tpl := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-own", Namespace: "agenthive"}, Spec: v1alpha1.AgentTemplateSpec{Name: "Review", Owner: "local:alice", Instance: runtimeJSON([]byte(`{"agentType":"claude","taskInstructions":"default","repos":[{"url":"git@github.com:org/base.git"}],"tags":["base","team:one"],"sshCredentialId":"ssh-id"}`)), Parameters: []v1alpha1.AgentTemplateParameter{{Field: "taskInstructions", Required: true}, {Field: "repos", Allowed: []v1alpha1.AgentTemplateAllowedValue{{URL: "git@github.com:org/allowed.git", Branch: "main"}}}, {Field: "tags"}}}}
	if err := s.templateClient.Create(context.Background(), tpl); err != nil {
		t.Fatal(err)
	}
	s.authMode = AuthModeLocal
	req := httptest.NewRequest("POST", "/api/instances", strings.NewReader(`{"name":"worker","template":"Review","parameters":{"taskInstructions":"do work","repos":[{"url":"git@github.com:org/allowed.git"}],"tags":["team:two","base"]}}`))
	got, ok := s.decodeCreateRequest(httptest.NewRecorder(), req.WithContext(withIdentity(req.Context(), Identity{Subject: "local:alice", Role: "user", Via: "local"}, "user")))
	if !ok {
		t.Fatal("template expansion failed")
	}
	if got.Name != "worker" || got.Template != "Review" || got.TaskInstructions != "do work" || len(got.Repos) != 1 || got.Repos[0].Ref != "main" || got.SSHCredentialID != "ssh-id" || len(got.Tags) != 3 {
		t.Fatalf("unexpected expanded create: %#v", got)
	}
}

func TestTemplateToolboxCatalogNameSurvivesCheckAndDeploy(t *testing.T) {
	gs := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	templateServer, _ := templateFixture(t)
	gs.SetTemplateClient(templateServer.templateClient, "agenthive")
	tpl := &v1alpha1.AgentTemplate{
		ObjectMeta: metav1.ObjectMeta{Name: "tpl-toolbox", Namespace: "agenthive"},
		Spec:       v1alpha1.AgentTemplateSpec{Name: "Toolbox template", Owner: "local:alice", Shared: true, Instance: runtimeJSON([]byte(`{"agentType":"opencode","capabilities":{"toolbox":{"delivery":"copy","image":"Developer"}}}`))},
	}
	if err := gs.templateClient.Create(context.Background(), tpl); err != nil {
		t.Fatal(err)
	}
	identity := Identity{Subject: "local:alice", Role: "user", Via: "local"}
	r := httptest.NewRequest(http.MethodPost, "/api/instances", strings.NewReader(`{"name":"template-child","templateId":"toolbox"}`))
	req, ok := gs.decodeCreateRequest(httptest.NewRecorder(), r.WithContext(withIdentity(r.Context(), identity, "user")))
	if !ok {
		t.Fatal("template expansion failed")
	}
	if _, err := gs.provisioner.CheckCreateAvailable(context.Background(), req); err != nil {
		t.Fatalf("precheck: %v", err)
	}
	if got := string(req.Capabilities["toolbox"]); !strings.Contains(got, `"image":"Developer"`) {
		t.Fatalf("precheck lost template catalog name: %s", got)
	}
	inst, err := gs.provisioner.Create(context.Background(), req, false)
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	if inst.Spec.ToolsImageRepository == "" || strings.Contains(string(inst.Spec.Capabilities["toolbox"]), `"image"`) {
		t.Fatalf("deploy did not resolve catalog name: %#v", inst.Spec)
	}
	stored := &v1alpha1.AgentTemplate{}
	if err := gs.templateClient.Get(context.Background(), ctrlclient.ObjectKeyFromObject(tpl), stored); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(stored.Spec.Instance.Raw), `"image":"Developer"`) {
		t.Fatalf("deployment mutated the template: %s", stored.Spec.Instance.Raw)
	}
}

func TestDecodeCreateRequestTemplateErrorsAndFallback(t *testing.T) {
	s, _ := templateFixture(t)
	tpl := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-x", Namespace: "agenthive"}, Spec: v1alpha1.AgentTemplateSpec{Name: "Review", Owner: "local:alice", Shared: true, Instance: runtimeJSON([]byte(`{"agentType":"claude","taskInstructions":"default","repos":[{"url":"git@github.com:org/base.git"}]}`)), Parameters: []v1alpha1.AgentTemplateParameter{{Field: "taskInstructions", Required: true}, {Field: "repos", Allowed: []v1alpha1.AgentTemplateAllowedValue{{URL: "git@github.com:org/allowed.git", Branch: "main"}}}}}}
	if err := s.templateClient.Create(context.Background(), tpl); err != nil {
		t.Fatal(err)
	}
	s.authMode = AuthModeLocal
	cases := []struct {
		name, body string
		status     int
	}{{"required", "{\"name\":\"x\",\"templateId\":\"x\",\"parameters\":{}}", 400}, {"undeclared", "{\"name\":\"x\",\"template\":\"Review\",\"parameters\":{\"bad\":true}}", 400}, {"allowed mismatch", "{\"name\":\"x\",\"template\":\"Review\",\"parameters\":{\"taskInstructions\":\"go\",\"repos\":[{\"url\":\"git@github.com:org/other.git\"}]}}", 400}, {"fixed branch", "{\"name\":\"x\",\"template\":\"Review\",\"parameters\":{\"taskInstructions\":\"go\",\"repos\":[{\"url\":\"git@github.com:org/allowed.git\",\"ref\":\"dev\"}]}}", 400}, {"extra create field", "{\"name\":\"x\",\"template\":\"Review\",\"agentType\":\"claude\"}", 400}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			_, ok := s.decodeCreateRequest(w, func() *http.Request {
				r := httptest.NewRequest("POST", "/api/instances", strings.NewReader(tc.body))
				return r.WithContext(withIdentity(r.Context(), Identity{Subject: "local:alice", Role: "user", Via: "local"}, "user"))
			}())
			if ok || w.Code != tc.status {
				t.Fatalf("ok=%v status=%d body=%s", ok, w.Code, w.Body.String())
			}
		})
	}
	w := httptest.NewRecorder()
	got, ok := s.decodeCreateRequest(w, func() *http.Request {
		r := httptest.NewRequest("POST", "/api/instances", strings.NewReader(`{"name":"x","template":"Review","parameters":{"taskInstructions":"go"}}`))
		return r.WithContext(withIdentity(r.Context(), Identity{Subject: "local:alice", Role: "user", Via: "local"}, "user"))
	}())
	if !ok || got.Repos[0].URL != "git@github.com:org/base.git" {
		t.Fatalf("optional fallback failed: %v %#v %s", ok, got, w.Body.String())
	}
}

func TestSaveAsTemplateConversionStripsDisplayAndSurfaceSecrets(t *testing.T) {
	proxyPreference := true
	got, err := createRequestFromStored(instances.StoredSpec{Name: "old", ID: "id", Namespace: "ns", ParentID: "parent", Template: "source", AgentType: instances.AgentOpenCode, TaskInstructions: "work", EgressProxy: &proxyPreference, NoProxy: []string{"internal.example"}, IngressHost: "old.example.test", IngressAuth: "agenthive", RestoredConfigFrom: "personal-name", RestoredConfigFromID: "saved", SSHCredentialName: "display-only", SSHCredentialID: "ssh-id", Capabilities: map[string]json.RawMessage{
		"buildkit":         json.RawMessage(`{"enabled":true,"registryCredentialIds":["registry-id"]}`),
		"agenthive-access": json.RawMessage(`{"enabled":true,"maxChildren":3}`),
		"toolbox":          json.RawMessage(`{}`),
		"terminal":         json.RawMessage(`{"enabled":true,"terminal":{"host":"terminal.example.test"}}`),
		"browser":          json.RawMessage(`{"enabled":true,"web":{"host":"surface.example.test","password":"private"}}`),
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "" || got.Template != "" || got.ParentID != "" || got.IngressHost != nil || got.IngressAuth == nil || *got.IngressAuth != "agenthive" || got.RestoreConfigFromID != "saved" || got.RestoreConfigFrom != "" || got.SSHCredentialName != "" || got.SSHCredentialID != "ssh-id" {
		t.Fatalf("conversion retained display/host/lineage or lost personal config: %#v", got)
	}
	if got.EgressProxy == nil || !*got.EgressProxy || got.NoProxy == nil || len(*got.NoProxy) != 1 || (*got.NoProxy)[0] != "internal.example" {
		t.Fatalf("conversion lost proxy settings: egressProxy=%v noProxy=%v", got.EgressProxy, got.NoProxy)
	}
	if hasSurfacePassword(got.Capabilities) || hasCapabilitySurfaceHost(got.Capabilities) {
		t.Fatalf("conversion retained surface secret or host: %#v", got.Capabilities)
	}
	for name, want := range map[string]string{
		"buildkit":         `"registryCredentialIds":["registry-id"]`,
		"agenthive-access": `"maxChildren":3`,
		"toolbox":          `{}`,
	} {
		if got := string(got.Capabilities[name]); !strings.Contains(got, want) {
			t.Errorf("conversion lost non-surface capability setting %s: %s", name, got)
		}
	}
}

func TestSaveAsTemplateDropsCurrentDefaultsAndEmptyStrings(t *testing.T) {
	defaults := map[string]string{
		"toolsImageRepository": "example.com/tools", "toolsImageTag": "current",
		"resourceRequestsCpu": "250m", "resourceRequestsMemory": "512Mi", "resourceLimitsMemory": "2Gi",
		"storageConfigSize": "10Gi", "storageDataSize": "40Gi", "storageWorkspaceSize": "40Gi",
		"volumeRetentionPolicy": "delete",
	}
	got, err := createRequestFromStored(instances.StoredSpec{
		AgentType: instances.AgentClaude, ToolsImageRepository: "example.com/tools", ToolsImageTag: "current",
		ResourceRequestsCPU: "250m", ResourceRequestsMemory: "512Mi", ResourceLimitsMemory: "2Gi",
		StorageConfigSize: "10Gi", StorageDataSize: "40Gi", StorageWorkspaceSize: "40Gi", VolumeRetentionPolicy: "delete",
		ImageRepository: "", ImageTag: "", OpencodeConfigJSON: "",
	}, defaults)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	dropDefaultTemplateFields(fields, defaults)
	for key := range defaults {
		if _, ok := fields[key]; ok {
			t.Errorf("default field %q was retained", key)
		}
	}
	for _, key := range []string{"imageRepository", "imageTag", "opencodeConfigJson"} {
		if _, ok := fields[key]; ok {
			t.Errorf("empty field %q was retained", key)
		}
	}
}

func TestSaveAsTemplateKeepsCustomDefaults(t *testing.T) {
	got, err := createRequestFromStored(instances.StoredSpec{
		AgentType: instances.AgentClaude, StorageWorkspaceSize: "80Gi", ToolsImageTag: "custom",
	}, map[string]string{"storageWorkspaceSize": "40Gi", "toolsImageTag": "current"})
	if err != nil {
		t.Fatal(err)
	}
	if got.StorageWorkspaceSize != "80Gi" || got.ToolsImageTag != "custom" {
		t.Fatalf("custom values were not retained: %#v", got)
	}
}

func TestTemplateNameLookupPrefersOwnerAndRejectsAmbiguousShared(t *testing.T) {
	s, _ := templateFixture(t)
	for _, tpl := range []*v1alpha1.AgentTemplate{
		{ObjectMeta: metav1.ObjectMeta{Name: "tpl-own", Namespace: "agenthive"}, Spec: v1alpha1.AgentTemplateSpec{Name: "same", Owner: "local:alice", Instance: runtimeJSON([]byte(`{"agentType":"claude"}`))}},
		{ObjectMeta: metav1.ObjectMeta{Name: "tpl-shared", Namespace: "agenthive"}, Spec: v1alpha1.AgentTemplateSpec{Name: "same", Owner: "local:admin", Shared: true, Instance: runtimeJSON([]byte(`{"agentType":"opencode"}`))}},
		{ObjectMeta: metav1.ObjectMeta{Name: "tpl-shared-a", Namespace: "agenthive"}, Spec: v1alpha1.AgentTemplateSpec{Name: "ambiguous", Owner: "local:a", Shared: true, Instance: runtimeJSON([]byte(`{"agentType":"claude"}`))}},
		{ObjectMeta: metav1.ObjectMeta{Name: "tpl-shared-b", Namespace: "agenthive"}, Spec: v1alpha1.AgentTemplateSpec{Name: "ambiguous", Owner: "local:b", Shared: true, Instance: runtimeJSON([]byte(`{"agentType":"codex"}`))}},
	} {
		if err := s.templateClient.Create(context.Background(), tpl); err != nil {
			t.Fatal(err)
		}
	}
	id := Identity{Subject: "local:alice", Role: "user", Via: "api-key", APIKeyScope: "instance", Instance: "parent"}
	decode := func(body string) (instances.CreateRequest, bool, *httptest.ResponseRecorder) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/api/instances", strings.NewReader(body))
		r = r.WithContext(withIdentity(r.Context(), id, "user"))
		req, ok := s.decodeCreateRequest(w, r)
		return req, ok, w
	}
	got, ok, w := decode(`{"name":"child","template":"same"}`)
	if !ok || got.AgentType != "claude" || got.ParentID != "" {
		t.Fatalf("own template should win: ok=%v req=%#v body=%s", ok, got, w.Body.String())
	}
	_, ok, w = decode(`{"name":"child","template":"ambiguous"}`)
	if ok || w.Code != 400 || !strings.Contains(w.Body.String(), "templateId") {
		t.Fatalf("ambiguous shared name status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestInstanceKeyTemplateVisibilityExcludesOtherAdminPersonalTemplates(t *testing.T) {
	s, _ := templateFixture(t)
	for _, tpl := range []*v1alpha1.AgentTemplate{
		{ObjectMeta: metav1.ObjectMeta{Name: "tpl-own", Namespace: "agenthive"}, Spec: v1alpha1.AgentTemplateSpec{Name: "Owner private", Owner: "local:admin", Instance: runtimeJSON([]byte(`{"agentType":"claude"}`))}},
		{ObjectMeta: metav1.ObjectMeta{Name: "tpl-other", Namespace: "agenthive"}, Spec: v1alpha1.AgentTemplateSpec{Name: "Other private", Owner: "local:other", Instance: runtimeJSON([]byte(`{"agentType":"claude"}`))}},
		{ObjectMeta: metav1.ObjectMeta{Name: "tpl-shared", Namespace: "agenthive"}, Spec: v1alpha1.AgentTemplateSpec{Name: "Shared", Owner: "local:other", Shared: true, Instance: runtimeJSON([]byte(`{"agentType":"claude"}`))}},
	} {
		if err := s.templateClient.Create(context.Background(), tpl); err != nil {
			t.Fatal(err)
		}
	}
	s.mux = http.NewServeMux()
	s.authMode = AuthModeLocal
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:admin", Role: "admin", Via: "api-key", APIKeyScope: "instance", Instance: "parent"}}
	s.routes()
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/templates", nil))
	if rec.Code != 200 {
		t.Fatalf("list status=%d: %s", rec.Code, rec.Body.String())
	}
	var listed []templateResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed) != 2 {
		t.Fatalf("instance key saw %d templates, want own + shared: %s", len(listed), rec.Body.String())
	}
	for _, item := range listed {
		if item.Name == "Other private" {
			t.Fatal("instance key exposed another owner's personal template")
		}
	}
}

func TestTemplateScopedInstanceKeyListsAndReadsOnlyAllowedTemplates(t *testing.T) {
	s, _ := templateFixture(t)
	for _, tpl := range []*v1alpha1.AgentTemplate{
		{ObjectMeta: metav1.ObjectMeta{Name: "tpl-allowed", Namespace: "agenthive"}, Spec: v1alpha1.AgentTemplateSpec{Name: "Allowed", Owner: "local:alice", Instance: runtimeJSON([]byte(`{"agentType":"claude"}`))}},
		{ObjectMeta: metav1.ObjectMeta{Name: "tpl-other", Namespace: "agenthive"}, Spec: v1alpha1.AgentTemplateSpec{Name: "Other", Owner: "local:alice", Instance: runtimeJSON([]byte(`{"agentType":"claude"}`))}},
	} {
		if err := s.templateClient.Create(context.Background(), tpl); err != nil {
			t.Fatal(err)
		}
	}
	s.instanceKeyResolver = fixedInstanceKeyResolver{resolution: InstanceKeyResolution{Exists: true, Enabled: true, ChildrenSource: "templates", ChildTemplates: []string{"allowed"}}}
	s.mux = http.NewServeMux()
	s.authMode = AuthModeLocal
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Role: "user", Via: "api-key", APIKeyScope: "instance", Instance: "parent"}}
	s.routes()
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/templates", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listed []templateResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].ID != "allowed" {
		t.Fatalf("listed templates=%+v", listed)
	}
	for id, want := range map[string]int{"allowed": http.StatusOK, "other": http.StatusNotFound} {
		rec = httptest.NewRecorder()
		s.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/templates/"+id, nil))
		if rec.Code != want {
			t.Errorf("get %s status=%d want=%d body=%s", id, rec.Code, want, rec.Body.String())
		}
	}
}

func TestTemplatePrecheckUsesDeployerGatingAndNameCollision(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	s.SetTemplateClient(c, "agenthive")
	for _, tpl := range []*v1alpha1.AgentTemplate{
		{ObjectMeta: metav1.ObjectMeta{Name: "tpl-build", Namespace: "agenthive"}, Spec: v1alpha1.AgentTemplateSpec{Name: "Build", Owner: "local:admin", Shared: true, Instance: runtimeJSON([]byte(`{"agentType":"claude","capabilities":{"buildkit":{}}}`))}},
		{ObjectMeta: metav1.ObjectMeta{Name: "tpl-basic", Namespace: "agenthive"}, Spec: v1alpha1.AgentTemplateSpec{Name: "Basic", Owner: "local:alice", Instance: runtimeJSON([]byte(`{"agentType":"claude"}`))}},
	} {
		if err := c.Create(context.Background(), tpl); err != nil {
			t.Fatal(err)
		}
	}
	s.authMode = AuthModeLocal
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Role: "user", Via: "local"}}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/instances/check", strings.NewReader(`{"name":"build-child","templateId":"build"}`))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	var denied gating403Response
	if rec.Code != http.StatusForbidden || json.Unmarshal(rec.Body.Bytes(), &denied) != nil || len(denied.Fields) == 0 {
		t.Fatalf("deployer gating status=%d fields=%v body=%s", rec.Code, denied.Fields, rec.Body.String())
	}
	if err := s.store.Reserve(context.Background(), instances.StoredSpec{Name: "taken", ID: "abcdefghjkmn", Namespace: "hive-abcdefghjkmn", AgentType: instances.AgentClaude, Mode: "persistent", Owner: "local:alice"}, "taken"); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/instances/check", strings.NewReader(`{"name":"taken","templateId":"basic"}`))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("precheck collision status=%d want 409: %s", rec.Code, rec.Body.String())
	}
}
