package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/vadimzharov/agenthive/internal/instances"
)

func newGatingTestServer(t *testing.T, gatingSettings instances.UserFieldGatingSettings) *gatingTestServer {
	t.Helper()
	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
	store := instances.NewStore(k8s, dyn, "agenthive")

	// Create settings ConfigMap.
	client := k8s
	agentSettings := instances.NewAgentSettingsStore(client, "agenthive")
	ctx := context.Background()

	// Set gating settings.
	if err := agentSettings.SetUserFieldGatingSettings(ctx, gatingSettings); err != nil {
		t.Fatalf("set gating settings: %v", err)
	}
	// Seed agent defaults — just ensure something is stored; actual
	// default values come from agentProfiles inside the instances pkg.
	// The test only needs Get() to not error.
	for _, at := range instances.AllAgentTypes() {
		if err := agentSettings.Set(ctx, at, "default-repo", "default-tag"); err != nil {
			t.Fatalf("set agent defaults %s: %v", at, err)
		}
	}
	// Seed tools image.
	agentSettings.SetDefaultToolsImage("ghcr.io/vadimzharov/agent-tools", "v1.0.0")
	// Seed runtime image (needed by Create, not by CheckCreateAvailable).
	agentSettings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")

	prov := instances.NewProvisioner(k8s, nil, nil, nil, store, nil, agentSettings, nil, instances.ProvisionerConfig{}, nil)
	s := &Server{
		provisioner:   prov,
		agentSettings: agentSettings,
		mux:           http.NewServeMux(),
		authenticator: &NoneAuthenticator{},
		authMode:      AuthModeNone,
		auditLogger:   nil,
		proxyTokenKey: []byte("test-key-must-be-32-bytes-long!!"),
		browserAuth:   map[string]browserAuthEntry{},
	}
	s.routes()
	return &gatingTestServer{
		Server: s,
		k8s:    k8s,
		store:  store,
	}
}

type gatingTestServer struct {
	*Server
	k8s   *fake.Clientset
	store *instances.Store
}

type gating403Response struct {
	Error  string   `json:"error"`
	Fields []string `json:"fields"`
}

// ---------- POST /api/instances gating ----------

func TestCreateInstanceGatedFieldsReturn403(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Via: "local"}}
	s.authMode = AuthModeLocal

	payload := map[string]any{
		"name":         "test-gated",
		"agentType":    "opencode",
		"ingressHost":  "custom.example.com",
		"capabilities": map[string]any{"buildkit": map[string]any{}},
	}
	body := strings.NewReader(string(mustJSON(t, payload)))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/instances", body)
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body: %s", rec.Code, rec.Body.String())
	}
	var resp gating403Response
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Error == "" {
		t.Error("expected non-empty error message")
	}
	if len(resp.Fields) == 0 {
		t.Error("expected non-empty fields")
	}
	for _, want := range []string{"ingressHost", "capabilities.buildkit"} {
		found := false
		for _, f := range resp.Fields {
			if f == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing field %q in %v", want, resp.Fields)
		}
	}
}

func TestDefaultHostsRequireDomainReturnsBadRequest(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	for _, endpoint := range []string{"/api/instances", "/api/instances/check"} {
		t.Run(endpoint, func(t *testing.T) {
			payload := map[string]any{"name": "default-host-domain", "defaultHosts": []string{"ingress"}}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, endpoint, strings.NewReader(string(mustJSON(t, payload))))
			req.Header.Set("Content-Type", "application/json")
			s.mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestSetDomainSettingsKeepsOmittedExposeByDefault(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	if err := s.agentSettings.SetDomain(context.Background(), "initial.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := s.agentSettings.SetDomainExposeByDefault(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/settings/domain", strings.NewReader(`{"domain":"example.com"}`))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Domain          string `json:"domain"`
		ExposeByDefault bool   `json:"exposeByDefault"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Domain != "example.com" || !got.ExposeByDefault {
		t.Fatalf("settings = %+v, want domain and retained exposeByDefault", got)
	}
}

func TestSetDomainSettingsOmittedDomainClearsSavedDomain(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	if err := s.agentSettings.SetDomain(context.Background(), "initial.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := s.agentSettings.SetDomainExposeByDefault(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/settings/domain", strings.NewReader(`{"exposeByDefault":false}`))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Domain          string `json:"domain"`
		ExposeByDefault bool   `json:"exposeByDefault"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Domain != "" || got.ExposeByDefault {
		t.Fatalf("settings = %+v, want omitted domain cleared and exposeByDefault updated", got)
	}
}

func TestSetDomainSettingsInvalidSurfaceAuthDefaultWritesNothing(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	ctx := context.Background()
	if err := s.agentSettings.SetDomain(ctx, "before.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := s.agentSettings.SetDomainExposeByDefault(ctx, true); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/settings/domain", strings.NewReader(`{"domain":"after.example.com","exposeByDefault":false,"surfaceAuthDefault":"invalid"}`))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body: %s", rec.Code, rec.Body.String())
	}
	domain, err := s.agentSettings.GetDomain(ctx)
	if err != nil {
		t.Fatal(err)
	}
	expose, err := s.agentSettings.GetDomainExposeByDefault(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if domain != "before.example.com" || !expose {
		t.Fatalf("invalid request partially wrote settings: domain=%q expose=%v", domain, expose)
	}
}

func TestUpdateInstanceUsesCurrentDomainForNewSurfaceHostname(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	ctx := context.Background()
	if err := s.agentSettings.SetDomain(ctx, "old.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := s.agentSettings.SetDomainExposeByDefault(ctx, true); err != nil {
		t.Fatal(err)
	}
	existing := instances.StoredSpec{
		Name:        "existing-host",
		ID:          "bcdfghjklmnp",
		Namespace:   "hive-bcdfghjklmnp",
		Mode:        "persistent",
		AgentType:   instances.AgentOpenCode,
		IngressHost: "existing.example.net",
	}
	if err := s.store.Reserve(ctx, existing, "req1"); err != nil {
		t.Fatalf("reserve existing instance: %v", err)
	}
	newSurface := instances.StoredSpec{
		Name:      "edit-default-host",
		ID:        "bcdfghjklmnq",
		Namespace: "hive-bcdfghjklmnq",
		Mode:      "persistent",
		AgentType: instances.AgentClaude,
	}
	if err := s.store.Reserve(ctx, newSurface, "req2"); err != nil {
		t.Fatalf("reserve instance to edit: %v", err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/settings/domain", strings.NewReader(`{"domain":"new.example.com"}`))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("set domain status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	got, err := s.store.GetByID(ctx, existing.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.IngressHost != "existing.example.net" {
		t.Fatalf("existing ingress host = %q, want unchanged existing hostname", got.IngressHost)
	}
	body := strings.NewReader(`{"capabilities":{"terminal":{"tty":{"external":true}}}}`)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/instances/"+newSurface.ID, body)
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("edit status = %d, want 202; body: %s", rec.Code, rec.Body.String())
	}
	got, err = s.store.GetByID(ctx, newSurface.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.IngressHost != "hive-bcdfghjklmnq-tty.new.example.com" {
		t.Fatalf("new surface ingress host = %q, want generated hostname using current domain", got.IngressHost)
	}
}

func TestCreateInstanceNoGatingInAuthModeNone(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	// AuthModeNone — everyone is admin, so no gating.
	// But we also don't actually need the full K8S infrastructure
	// — the request will fail for other reasons (no namespace, etc.),
	// just not with a 403.
	s.authMode = AuthModeNone
	s.authenticator = &NoneAuthenticator{}

	payload := map[string]any{
		"name":         "test-none",
		"agentType":    "opencode",
		"ingressHost":  "custom.example.com",
		"capabilities": map[string]any{"buildkit": map[string]any{}},
	}
	body := strings.NewReader(string(mustJSON(t, payload)))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/instances", body)
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)

	// Should NOT be 403 — will fail for other reasons (namespace creation, etc.)
	if rec.Code == http.StatusForbidden {
		t.Fatalf("should not be 403 in auth.mode=none; body: %s", rec.Body.String())
	}
}

// ---------- POST /api/instances/check gating ----------

func TestCheckCreateGatedFieldsReturn403(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Via: "local"}}
	s.authMode = AuthModeLocal

	payload := map[string]any{
		"name":         "test-check",
		"agentType":    "opencode",
		"ingressHost":  "custom.example.com",
		"capabilities": map[string]any{"buildkit": map[string]any{}},
	}
	body := strings.NewReader(string(mustJSON(t, payload)))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/instances/check", body)
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body: %s", rec.Code, rec.Body.String())
	}
	var resp gating403Response
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Error == "" {
		t.Error("expected non-empty error message")
	}
	if len(resp.Fields) == 0 {
		t.Error("expected non-empty fields")
	}
}

// ---------- PUT /api/instances/{id} gating ----------

func TestUpdateInstanceGatedFieldsReturn403(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Via: "local"}}
	s.authMode = AuthModeLocal

	// Create an instance first.
	spec := instances.StoredSpec{
		Name:      "test-update",
		ID:        "bcdfghjklmnp",
		Namespace: "hive-bcdfghjklmnp",
		Mode:      "persistent",
		AgentType: instances.AgentOpenCode,
		Owner:     "local:alice",
	}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatalf("reserve: %v", err)
	}

	payload := map[string]any{
		"ingressHost":  "new.example.com",
		"capabilities": map[string]any{"buildkit": map[string]any{}},
	}
	body := strings.NewReader(string(mustJSON(t, payload)))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("PUT", "/api/instances/bcdfghjklmnp", body)
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body: %s", rec.Code, rec.Body.String())
	}
	var resp gating403Response
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Error == "" {
		t.Error("expected non-empty error message")
	}
	if len(resp.Fields) == 0 {
		t.Error("expected non-empty fields")
	}
}

// ---------- POST /api/instances/{id}/check gating ----------

func TestCheckUpdateGatedFieldsReturn403(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Via: "local"}}
	s.authMode = AuthModeLocal

	spec := instances.StoredSpec{
		Name:      "test-check-update",
		ID:        "qrstvwxz2456",
		Namespace: "hive-qrstvwxz2456",
		Mode:      "persistent",
		AgentType: instances.AgentOpenCode,
		Owner:     "local:alice",
	}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatalf("reserve: %v", err)
	}

	payload := map[string]any{
		"ingressHost":  "new.example.com",
		"capabilities": map[string]any{"k8s-sandbox": map[string]any{}},
	}
	body := strings.NewReader(string(mustJSON(t, payload)))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/instances/qrstvwxz2456/check", body)
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body: %s", rec.Code, rec.Body.String())
	}
	var resp gating403Response
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Error == "" {
		t.Error("expected non-empty error message")
	}
	if len(resp.Fields) == 0 {
		t.Error("expected non-empty fields")
	}
}

// The update check refuses a preset with the same status as the update itself.
func TestCheckUpdateRefusedPresetReturns422(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Via: "local"}}
	s.authMode = AuthModeLocal
	spec := instances.StoredSpec{Name: "test-check-preset", ID: "qrstvwxz2457", Namespace: "hive-qrstvwxz2457", Mode: "persistent", AgentType: instances.AgentOpenCode, Owner: "local:alice"}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/instances/qrstvwxz2457/check", strings.NewReader(`{"egressPresets":["unknown"]}`))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422; body: %s", rec.Code, rec.Body.String())
	}
}

// ---------- Admin can bypass gating ----------

func TestAdminCanSetGatedFields(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:admin", Role: "admin", Via: "local"}}
	s.authMode = AuthModeLocal

	// Admin check — no hostname to avoid HTTPRoute list panic on fake client.
	payload := map[string]any{
		"name":             "test-admin",
		"agentType":        "opencode",
		"capabilities":     map[string]any{"buildkit": map[string]any{}, "k8s-sandbox": map[string]any{}},
		"runtimeClassName": "gvisor",
	}
	body := strings.NewReader(string(mustJSON(t, payload)))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/instances/check", body)
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)

	// Admin should NOT get 403 (may fail for other reasons, but not 403).
	if rec.Code == http.StatusForbidden {
		t.Fatalf("admin should not get 403; body: %s", rec.Body.String())
	}
}

// ---------- Runtime class error includes allowed classes ----------

func TestRuntimeClass403IncludesAllowedClasses(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{
		AllowedRuntimeClasses: []string{"gvisor"},
		DefaultRuntimeClass:   "gvisor",
	})
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Via: "local"}}
	s.authMode = AuthModeLocal

	payload := map[string]any{
		"name":             "test-rc",
		"agentType":        "opencode",
		"runtimeClassName": "kata",
	}
	body := strings.NewReader(string(mustJSON(t, payload)))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/instances/check", body)
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body: %s", rec.Code, rec.Body.String())
	}
	bodyStr := rec.Body.String()
	if !strings.Contains(bodyStr, "runtimeClassName") {
		t.Errorf("error should mention runtimeClassName: %s", bodyStr)
	}
	if !strings.Contains(bodyStr, "allowed runtime classes") {
		t.Errorf("error should mention allowed runtime classes: %s", bodyStr)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return data
}

//
