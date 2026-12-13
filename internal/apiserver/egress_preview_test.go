package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/instances"
)

func setupEgressPreviewServer(t *testing.T) *testServer {
	t.Helper()
	ts := newTestServer(t)
	settings := instances.NewAgentSettingsStore(ts.k8s, testNS)
	if err := settings.SetNetworkPolicySetting(context.Background(), instances.NetworkPolicySetting{Mode: "open", IngressFrom: []instances.NetworkPolicyPeer{}, AgentEgress: "open"}); err != nil {
		t.Fatal(err)
	}
	ts.agentSettings = settings
	ts.provisioner.SetAgentSettings(settings)
	return ts
}

func TestNetworkPolicyPreviewWarnsForPrivateRemoteAndNPMAgent(t *testing.T) {
	ts := setupEgressPreviewServer(t)
	for _, spec := range []instances.StoredSpec{
		{Name: "private-repo", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Owner: "local:alice", AgentType: instances.AgentOpenCode, RepoURL: "https://10.0.0.8/org/repo.git"},
		{Name: "npm-agent", ID: "qrstvwxz24567", Namespace: "hive-qrstvwz24567", Owner: "local:bob", AgentType: instances.AgentClaude},
	} {
		if err := ts.store.Reserve(context.Background(), spec, "request-"+spec.ID); err != nil {
			t.Fatal(err)
		}
	}
	body := `{"mode":"open","agentEgress":"restricted","ingressFrom":[]}`
	req := httptest.NewRequest(http.MethodPost, "/api/settings/network-policy/preview", strings.NewReader(body))
	rec := httptest.NewRecorder()
	ts.handlePreviewNetworkPolicy(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got struct {
		Warnings []struct {
			Agent  egressPreviewAgent `json:"agent"`
			Reason string             `json:"reason"`
		} `json:"warnings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	private, npm := false, false
	for _, warning := range got.Warnings {
		if warning.Agent.Name == "private-repo" && strings.Contains(warning.Reason, "private address") {
			private = true
		}
		if warning.Agent.Name == "npm-agent" && strings.Contains(warning.Reason, "npm") {
			npm = true
		}
	}
	if !private || !npm {
		t.Fatalf("expected private remote and npm warnings, got %+v", got.Warnings)
	}
}

func TestInstanceNetworkAuthorizationMatchesInstanceRead(t *testing.T) {
	ts := setupEgressPreviewServer(t)
	spec := instances.StoredSpec{Name: "owned", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Owner: "local:alice", AgentType: instances.AgentOpenCode}
	if err := ts.store.Reserve(context.Background(), spec, "request"); err != nil {
		t.Fatal(err)
	}
	call := func(subject, role string) int {
		req := httptest.NewRequest(http.MethodGet, "/api/instances/bcdfghjklmnp/network", nil)
		req.SetPathValue("id", spec.ID)
		req = req.WithContext(withIdentity(context.Background(), Identity{Subject: subject, Role: role}, role))
		rec := httptest.NewRecorder()
		ts.handleInstanceNetwork(rec, req)
		return rec.Code
	}
	if got := call("local:alice", "user"); got != 200 {
		t.Fatalf("owner status=%d", got)
	}
	if got := call("local:bob", "user"); got != 404 {
		t.Fatalf("other user status=%d, want 404", got)
	}
	if got := call("local:admin", "admin"); got != 200 {
		t.Fatalf("admin status=%d", got)
	}
}
