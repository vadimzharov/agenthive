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
