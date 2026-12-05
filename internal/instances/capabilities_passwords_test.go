package instances

import (
	"encoding/json"
	"strings"
	"testing"
)

func hasStoredPassword(t *testing.T, m map[string]json.RawMessage) bool {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(string(b), `"password"`)
}

func TestCreateMapPasswordsAreWriteOnly(t *testing.T) {
	req := CreateRequest{Capabilities: map[string]json.RawMessage{"browser": json.RawMessage(`{"web":{"external":true,"password":"secret"}}`)}}
	spec := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent"}
	_, passwords, err := translateCreateFlatToCapabilities(&req, &spec)
	if err != nil {
		t.Fatal(err)
	}
	normalizeCapabilities(&spec)
	if passwords["browser"]["web"] != "secret" {
		t.Fatalf("password missing from secret payload: %+v", passwords)
	}
	if hasStoredPassword(t, spec.Capabilities) {
		t.Fatalf("password remained in map: %s", spec.Capabilities)
	}
}

func TestUpdateMapPasswordIsWriteOnly(t *testing.T) {
	spec := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", Capabilities: map[string]json.RawMessage{"browser": json.RawMessage(`{"web":{"external":true,"host":"h"}}`)}}
	req := UpdateRequest{Capabilities: map[string]json.RawMessage{"browser": json.RawMessage(`{"web":{"password":"secret"}}`)}}
	_, _, passwords, err := translateUpdateFlatToCapabilities(&req, &spec)
	if err != nil {
		t.Fatal(err)
	}
	normalizeCapabilities(&spec)
	if passwords["browser"]["web"] != "secret" || hasStoredPassword(t, spec.Capabilities) {
		t.Fatalf("password handling failed: %+v / %s", passwords, spec.Capabilities)
	}
	if spec.BrowserHost != "h" {
		t.Fatalf("password-only update changed host: %q", spec.BrowserHost)
	}
}
