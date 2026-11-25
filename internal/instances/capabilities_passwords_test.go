package instances

import (
	"encoding/json"
	"strings"
	"testing"
)

func mapHasPassword(t *testing.T, m map[string]json.RawMessage) bool {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(string(b), "password")
}

func TestCreateRoutesMapPasswordsToWriteOnlyFields(t *testing.T) {
	req := CreateRequest{
		Name: "x", AgentType: "opencode",
		Capabilities: map[string]json.RawMessage{
			"toolbox":     json.RawMessage(`{}`),
			"browser":     json.RawMessage(`{"web":{"external":true,"password":"b-secret"}}`),
			"code-server": json.RawMessage(`{"ide":{"external":true,"password":"c-secret"}}`),
		},
	}
	spec := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent"}
	if _, err := translateCreateFlatToCapabilities(&req, &spec); err != nil {
		t.Fatal(err)
	}
	normalizeCapabilities(&spec)
	if req.BrowserPassword != "b-secret" || req.CodeServerPassword != "c-secret" {
		t.Fatalf("passwords not routed: browser=%q codeServer=%q", req.BrowserPassword, req.CodeServerPassword)
	}
	if mapHasPassword(t, spec.Capabilities) {
		t.Fatalf("password left in stored map: %s", spec.Capabilities)
	}
	if !spec.BrowserEnabled || !spec.CodeServerEnabled {
		t.Fatalf("capabilities not enabled: %+v", spec)
	}
}

func TestCreateMapPasswordConflictsWithFlat(t *testing.T) {
	req := CreateRequest{
		Name: "x", AgentType: "opencode", BrowserPassword: "flat",
		Capabilities: map[string]json.RawMessage{
			"toolbox": json.RawMessage(`{}`),
			"browser": json.RawMessage(`{"web":{"external":true,"password":"map"}}`),
		},
	}
	spec := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent"}
	_, err := translateCreateFlatToCapabilities(&req, &spec)
	if err == nil || !strings.Contains(err.Error(), "browserPassword") {
		t.Fatalf("expected a browserPassword conflict, got %v", err)
	}
}

func TestPasswordOnUnsupportedSurfaceRejected(t *testing.T) {
	req := CreateRequest{
		Name: "x", AgentType: "opencode",
		Capabilities: map[string]json.RawMessage{
			"toolbox":  json.RawMessage(`{}`),
			"terminal": json.RawMessage(`{"tty":{"external":true,"password":"x"}}`),
		},
	}
	spec := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent"}
	_, err := translateCreateFlatToCapabilities(&req, &spec)
	if err == nil || !strings.Contains(err.Error(), "capabilities.terminal.tty.password") {
		t.Fatalf("expected a terminal.tty.password error, got %v", err)
	}
}

func TestUpdateRoutesMapPasswordAndKeepsItOutOfStoredMap(t *testing.T) {
	existing := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", Capabilities: map[string]json.RawMessage{
		"toolbox": json.RawMessage(`{"delivery":"copy"}`),
		"browser": json.RawMessage(`{"web":{"external":true,"host":"h.example"}}`),
	}}
	normalizeCapabilities(&existing)
	req := UpdateRequest{Capabilities: map[string]json.RawMessage{
		"browser": json.RawMessage(`{"web":{"password":"new-secret"}}`),
	}}
	spec := existing
	if _, err := translateUpdateFlatToCapabilities(&req, &spec); err != nil {
		t.Fatal(err)
	}
	normalizeCapabilities(&spec)
	if req.BrowserPassword != "new-secret" {
		t.Fatalf("password not routed: %q", req.BrowserPassword)
	}
	if mapHasPassword(t, spec.Capabilities) {
		t.Fatalf("password left in stored map: %s", spec.Capabilities)
	}
	if spec.BrowserHost != "h.example" {
		t.Fatalf("password-only update changed the host: %q", spec.BrowserHost)
	}
}

func TestNormalizeStripsStoredSurfacePasswords(t *testing.T) {
	spec := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", Capabilities: map[string]json.RawMessage{
		"toolbox": json.RawMessage(`{}`),
		"browser": json.RawMessage(`{"web":{"external":true,"host":"h","password":"leaked"}}`),
	}}
	normalizeCapabilities(&spec)
	if mapHasPassword(t, spec.Capabilities) {
		t.Fatalf("normalize kept a password: %s", spec.Capabilities)
	}
}
