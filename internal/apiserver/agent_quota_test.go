package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/instances"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestAgentQuotaSettingsHandlers(t *testing.T) {
	ts := newTestServer(t)
	ts.agentSettings = instances.NewAgentSettingsStore(ts.k8s, testNS)
	set := httptest.NewRequest(http.MethodPut, "/api/settings/agent-quota", strings.NewReader(`{"defaultLimit":2,"overrides":{"local:alice":null}}`))
	set = set.WithContext(actor.WithRole(actor.With(context.Background(), "local:admin"), "admin"))
	setRec := httptest.NewRecorder()
	ts.handleSetAgentQuotaSettings(setRec, set)
	if setRec.Code != http.StatusOK {
		t.Fatalf("PUT status %d: %s", setRec.Code, setRec.Body.String())
	}
	get := httptest.NewRequest(http.MethodGet, "/api/settings/agent-quota", nil)
	getRec := httptest.NewRecorder()
	ts.handleGetAgentQuotaSettings(getRec, get)
	var saved instances.AgentQuotaSettings
	if err := json.Unmarshal(getRec.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.DefaultLimit == nil || *saved.DefaultLimit != 2 || saved.Overrides["local:alice"] != nil {
		t.Fatalf("saved settings = %+v", saved)
	}

	bad := httptest.NewRequest(http.MethodPut, "/api/settings/agent-quota", strings.NewReader(`{"defaultLimit":10001}`))
	badRec := httptest.NewRecorder()
	ts.handleSetAgentQuotaSettings(badRec, bad)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid settings status = %d, want 400", badRec.Code)
	}
}

func TestAgentQuotaSettingsNormalizeEffectiveOwners(t *testing.T) {
	ts := newTestServer(t)
	ts.agentSettings = instances.NewAgentSettingsStore(ts.k8s, testNS)
	set := httptest.NewRequest(http.MethodPut, "/api/settings/agent-quota", strings.NewReader(`{"overrides":{"":3,"none:":4}}`))
	set = set.WithContext(actor.WithRole(actor.With(context.Background(), "local:admin"), "admin"))
	rec := httptest.NewRecorder()
	ts.handleSetAgentQuotaSettings(rec, set)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT status %d, want 400: %s", rec.Code, rec.Body.String())
	}
	set = httptest.NewRequest(http.MethodPut, "/api/settings/agent-quota", strings.NewReader(`{"overrides":{"":3,"local:alice":2}}`))
	set = set.WithContext(actor.WithRole(actor.With(context.Background(), "local:admin"), "admin"))
	rec = httptest.NewRecorder()
	ts.handleSetAgentQuotaSettings(rec, set)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status %d: %s", rec.Code, rec.Body.String())
	}
	var saved instances.AgentQuotaSettings
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if _, ok := saved.Overrides["none:"]; !ok {
		t.Fatalf("normalized override missing from response: %+v", saved.Overrides)
	}
}

func TestGetQuotaReturnsNullForUnlimited(t *testing.T) {
	ts := newTestServer(t)
	ts.agentSettings = instances.NewAgentSettingsStore(ts.k8s, testNS)
	id := Identity{Subject: "local:alice"}
	req := httptest.NewRequest(http.MethodGet, "/api/quota", nil).WithContext(withIdentity(context.Background(), id, "user"))
	rec := httptest.NewRecorder()
	ts.handleGetQuota(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status %d: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Limit *int `json:"limit"`
		Used  int  `json:"used"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Limit != nil || got.Used != 0 {
		t.Fatalf("quota = %+v, want unlimited and 0 used", got)
	}
}

func TestAuthModeNoneQuotaIsUnlimited(t *testing.T) {
	ts := newTestServer(t)
	ts.agentSettings = instances.NewAgentSettingsStore(ts.k8s, testNS)
	zero := 0
	if err := ts.agentSettings.SetAgentQuotaSettings(context.Background(), instances.AgentQuotaSettings{DefaultLimit: &zero}); err != nil {
		t.Fatal(err)
	}
	identity := Identity{Subject: "none:", Role: "admin", Via: "none"}
	req := httptest.NewRequest(http.MethodGet, "/api/quota", nil).WithContext(withIdentity(context.Background(), identity, "admin"))
	rec := httptest.NewRecorder()
	ts.handleGetQuota(rec, req)
	var got AgentQuotaUsage
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || got.Limit != nil {
		t.Fatalf("GET quota status=%d limit=%v, want 200 and unlimited", rec.Code, got.Limit)
	}
}

func TestCreatePrecheckEnforcesOwnerQuotaAndKeepsErrorText(t *testing.T) {
	ts := newTestServer(t)
	settings := instances.NewAgentSettingsStore(ts.k8s, testNS)
	ts.agentSettings = settings
	ts.provisioner.SetAgentSettings(settings)
	zero := 0
	if err := settings.SetAgentQuotaSettings(context.Background(), instances.AgentQuotaSettings{DefaultLimit: &zero}); err != nil {
		t.Fatal(err)
	}
	id := Identity{Subject: "local:alice", Role: "user", Via: "local"}
	ctx := withIdentity(actor.WithRole(actor.With(context.Background(), id.Subject), "user"), id, "user")
	req := httptest.NewRequest(http.MethodPost, "/api/instances/check", strings.NewReader(`{"name":"new-agent","agentType":"claude"}`)).WithContext(ctx)
	rec := httptest.NewRecorder()
	ts.handleCheckCreate(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("precheck status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "agent quota reached: 0 of 0 agents in use") {
		t.Fatalf("precheck error = %s", rec.Body.String())
	}
}

func TestCreatePrecheckReportsUnreadableQuotaAsInternalError(t *testing.T) {
	ts := newTestServer(t)
	settings := instances.NewAgentSettingsStore(ts.k8s, testNS)
	ts.agentSettings = settings
	ts.provisioner.SetAgentSettings(settings)
	_, err := ts.k8s.CoreV1().ConfigMaps(testNS).Create(context.Background(), &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "agent-settings", Namespace: testNS},
		Data:       map[string]string{"global.agentQuota": "{"},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	id := Identity{Subject: "local:alice", Role: "user", Via: "local"}
	ctx := withIdentity(actor.WithRole(actor.With(context.Background(), id.Subject), "user"), id, "user")
	req := httptest.NewRequest(http.MethodPost, "/api/instances/check", strings.NewReader(`{"name":"new-agent","agentType":"claude"}`)).WithContext(ctx)
	rec := httptest.NewRecorder()
	ts.handleCheckCreate(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("precheck status = %d, want 500: %s", rec.Code, rec.Body.String())
	}
}
