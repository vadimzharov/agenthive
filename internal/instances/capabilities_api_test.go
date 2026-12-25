package instances

import (
	"encoding/json"
	"testing"
)

func TestCreateCapabilityMapTranslation(t *testing.T) {
	req := CreateRequest{Capabilities: map[string]json.RawMessage{"browser": json.RawMessage(`{"web":{"external":true,"host":"browser.example"}}`)}}
	spec := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent"}
	if _, _, err := translateCreateFlatToCapabilities(&req, &spec); err != nil {
		t.Fatal(err)
	}
	normalizeCapabilities(&spec)
	if !spec.BrowserEnabled || spec.BrowserHost != "browser.example" {
		t.Fatalf("capability map not applied: %+v", spec)
	}
}

func TestUpdateCapabilityMapMerge(t *testing.T) {
	spec := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", Capabilities: map[string]json.RawMessage{"browser": json.RawMessage(`{"web":{"external":true,"host":"browser.example"}}`)}}
	req := UpdateRequest{Capabilities: map[string]json.RawMessage{"browser": json.RawMessage(`{"web":{"external":false}}`)}}
	if _, _, _, err := translateUpdateFlatToCapabilities(&req, &spec); err != nil {
		t.Fatal(err)
	}
	normalizeCapabilities(&spec)
	if !spec.BrowserEnabled || spec.BrowserHost != "" {
		t.Fatalf("map update not merged: %+v", spec)
	}
}

func TestSurfaceAuthRequestIsRejectedButStoredValueSurvivesUnrelatedUpdate(t *testing.T) {
	protected := json.RawMessage(`{"tty":{"external":true,"host":"tty.example","auth":"agenthive"}}`)
	create := CreateRequest{Capabilities: map[string]json.RawMessage{"terminal": protected}}
	if _, _, err := translateCreateFlatToCapabilities(&create, &StoredSpec{AgentType: AgentOpenCode}); err == nil {
		t.Fatal("create accepted auth: agenthive before the UI/API contract is available")
	}
	existing := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", Capabilities: map[string]json.RawMessage{"terminal": protected}}
	update := UpdateRequest{Capabilities: map[string]json.RawMessage{"terminal": protected}}
	if _, _, _, err := translateUpdateFlatToCapabilities(&update, &existing); err == nil {
		t.Fatal("update accepted auth: agenthive before the UI/API contract is available")
	}
	// An unrelated update has no capability map. Preserve any value already
	// stored by the server so an edit cannot silently reopen the URL.
	unrelated := UpdateRequest{}
	if _, _, _, err := translateUpdateFlatToCapabilities(&unrelated, &existing); err != nil {
		t.Fatal(err)
	}
	normalizeCapabilities(&existing)
	if string(existing.Capabilities["terminal"]) != string(protected) {
		t.Fatalf("stored protected capability changed during unrelated update: %s", existing.Capabilities["terminal"])
	}
}

func TestClaudeTerminalCapabilityDefaultHost(t *testing.T) {
	req := CreateRequest{Capabilities: map[string]json.RawMessage{"terminal": json.RawMessage(`{"tty":{"external":true}}`)}}
	var ingress *string
	wantsDefault, err := syncTerminalTTYIngressHost(AgentClaude, &ingress, req.Capabilities, nil)
	if err != nil || !wantsDefault {
		t.Fatalf("default host request = %v, %v", wantsDefault, err)
	}
}

func TestRegistryCredentialIDsStayInCapabilityMap(t *testing.T) {
	caps := map[string]json.RawMessage{"buildkit": json.RawMessage(`{}`)}
	if err := setRegistryCredentialIDs(caps, []string{"credential-id"}); err != nil {
		t.Fatal(err)
	}
	ids, found, err := registryCredentialIDsFromCapabilities(caps)
	if err != nil || !found || len(ids) != 1 || ids[0] != "credential-id" {
		t.Fatalf("resolved ids = %v, %v, %v", ids, found, err)
	}
}

func TestRegistryCredentialIDsCanBeClearedFromBuildkit(t *testing.T) {
	caps := map[string]json.RawMessage{"buildkit": json.RawMessage(`{"registryCredentialIds":["credential-id"]}`)}
	if err := setRegistryCredentialIDs(caps, []string{}); err != nil {
		t.Fatal(err)
	}
	ids, found, err := registryCredentialIDsFromCapabilities(caps)
	if err != nil || !found || len(ids) != 0 {
		t.Fatalf("cleared ids = %v, %v, %v", ids, found, err)
	}
}

func TestStringArrayCapabilitySettingsRequireStringArrays(t *testing.T) {
	setting := SettingSchema{Type: "stringArray"}
	if err := validateSettingValue(setting, json.RawMessage(`[]`)); err != nil {
		t.Fatalf("empty array rejected: %v", err)
	}
	if err := validateSettingValue(setting, json.RawMessage(`null`)); err == nil {
		t.Fatal("null string array accepted")
	}
	if err := validateSettingValue(setting, json.RawMessage(`"internet-only"`)); err == nil {
		t.Fatal("scalar string accepted as array")
	}
}

func TestCodeServerVolumeSizeValidation(t *testing.T) {
	schema := SettingSchema{Key: "volumeSize", Type: "quantity"}
	for _, tc := range []struct {
		value string
		valid bool
	}{
		{value: `"5Gi"`, valid: true},
		{value: `"1Gi"`, valid: true},
		{value: `"512Mi"`},
		{value: `"invalid"`},
	} {
		if err := validateSettingValue(schema, json.RawMessage(tc.value)); (err == nil) != tc.valid {
			t.Errorf("validateSettingValue(%s) error = %v, valid=%v", tc.value, err, tc.valid)
		}
	}
}
