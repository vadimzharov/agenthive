package instances

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"k8s.io/client-go/kubernetes/fake"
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

func TestSurfaceAuthRequestAndStoredValue(t *testing.T) {
	protected := json.RawMessage(`{"tty":{"external":true,"host":"tty.example","auth":"agenthive"}}`)
	create := CreateRequest{Capabilities: map[string]json.RawMessage{"terminal": protected}}
	if _, _, err := translateCreateFlatToCapabilities(&create, &StoredSpec{AgentType: AgentOpenCode}); err != nil {
		t.Fatalf("create rejected supported surface auth: %v", err)
	}
	existing := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", Capabilities: map[string]json.RawMessage{"terminal": protected}}
	update := UpdateRequest{Capabilities: map[string]json.RawMessage{"terminal": protected}}
	if _, _, _, err := translateUpdateFlatToCapabilities(&update, &existing); err != nil {
		t.Fatalf("update rejected supported surface auth: %v", err)
	}
	// An unrelated update has no capability map. Preserve any value already
	// stored by the server so an edit cannot silently reopen the URL.
	unrelated := UpdateRequest{}
	if _, _, _, err := translateUpdateFlatToCapabilities(&unrelated, &existing); err != nil {
		t.Fatal(err)
	}
	normalizeCapabilities(&existing)
	var got, want map[string]interface{}
	_ = json.Unmarshal(existing.Capabilities["terminal"], &got)
	_ = json.Unmarshal(protected, &want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("stored protected capability changed during unrelated update: %s", existing.Capabilities["terminal"])
	}
}

func TestSurfaceAuthValidation(t *testing.T) {
	for _, tc := range []struct {
		name, id, raw, wantErr string
	}{
		{"terminal sign-in", "terminal", `{"tty":{"auth":"agenthive"}}`, ""},
		{"browser sign-in", "browser", `{"web":{"auth":"agenthive"}}`, ""},
		{"extension surface without sign-in", "code-server", `{"ide":{"auth":"agenthive"}}`, "not supported for this surface"},
		{"invalid mode", "browser", `{"web":{"auth":"other"}}`, "must be password or agenthive"},
		{"wrong type", "browser", `{"web":{"auth":true}}`, "must be a string"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := findCapabilityInfo(tc.id, nil)
			if info == nil {
				modes := []string{"password", "agenthive"}
				if tc.id == "code-server" {
					modes = nil
				}
				info = &CapabilityInfo{ID: tc.id, Settings: []SettingSchema{{Key: "ide", Type: "surface", AuthModes: modes}}}
			}
			err := validateCapabilitySettingsFromInfo(tc.id, json.RawMessage(tc.raw), info)
			if tc.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("error = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestUnchangedStoredExtensionAuthDoesNotBlockUnrelatedValidation(t *testing.T) {
	protected := json.RawMessage(`{"share":{"external":true,"auth":"agenthive"}}`)
	info := []CapabilityInfo{{ID: "web-share", Settings: []SettingSchema{{Key: "share", Type: "surface"}}}}
	spec := &StoredSpec{Capabilities: map[string]json.RawMessage{"web-share": protected}}
	if err := validateCapabilitiesMapWithPrevious(spec, AgentOpenCode, "persistent", info, map[string]json.RawMessage{"web-share": protected}); err != nil {
		t.Fatalf("unchanged stored auth blocked unrelated validation: %v", err)
	}
	if err := validateCapabilitiesMapWithPrevious(spec, AgentOpenCode, "persistent", info, nil); err == nil || !strings.Contains(err.Error(), "not supported for this surface") {
		t.Fatalf("new unsupported auth validation error = %v", err)
	}
}

func TestUpdatePrecheckAllowsUnrelatedEditWithUnsupportedStoredAuth(t *testing.T) {
	protected := json.RawMessage(`{"share":{"external":true,"host":"share.example","auth":"agenthive"}}`)
	existing := &StoredSpec{ID: "bcdfghjklmnp", AgentType: AgentOpenCode, Mode: "persistent", Capabilities: map[string]json.RawMessage{"web-share": protected}}
	p := &Provisioner{cfg: ProvisionerConfig{AuthMode: "local", SurfacePublicHost: "agenthive.example"}}
	if err := p.validateUpdateCapabilities(context.Background(), existing, UpdateRequest{Tags: []string{"team:docs"}}); err != nil {
		t.Fatalf("unrelated update precheck rejected stored unsupported auth: %v", err)
	}
}

func TestSurfaceAuthRequiresAuthModeButStoredValueAllowsUnrelatedUpdate(t *testing.T) {
	protected := json.RawMessage(`{"tty":{"external":true,"host":"tty.example","auth":"agenthive"}}`)
	spec := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", Capabilities: map[string]json.RawMessage{"terminal": protected}}
	p := &Provisioner{cfg: ProvisionerConfig{AuthMode: "none"}}
	if err := p.validateSurfaceAuthAvailability(context.Background(), spec, nil); err == nil || !strings.Contains(err.Error(), "requires an authentication mode") {
		t.Fatalf("new protected URL validation error = %v", err)
	}
	if err := p.validateSurfaceAuthAvailability(context.Background(), spec, &spec); err != nil {
		t.Fatalf("existing protected URL blocked an unrelated edit: %v", err)
	}
}

func TestOpencodeWebUIAuthValidationAndOmittedUpdate(t *testing.T) {
	base := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", IngressHost: "ui.example", IngressAuth: "password"}
	local := &Provisioner{cfg: ProvisionerConfig{AuthMode: "local", SurfacePublicHost: "hive.example"}}
	if err := local.validateSurfaceAuthAvailability(context.Background(), StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", IngressHost: "ui.example", IngressAuth: "agenthive"}, nil); err != nil {
		t.Fatalf("valid opencode sign-in rejected: %v", err)
	}
	if err := local.validateUpdateCapabilities(context.Background(), &base, UpdateRequest{Tags: []string{"team:docs"}}); err != nil {
		t.Fatalf("omitted ingressAuth blocked unrelated update: %v", err)
	}
	noAuth := &Provisioner{cfg: ProvisionerConfig{AuthMode: "none", SurfacePublicHost: "hive.example"}}
	protected := base
	protected.IngressAuth = "agenthive"
	if err := noAuth.validateSurfaceAuthAvailability(context.Background(), protected, nil); err == nil || !strings.Contains(err.Error(), "requires an authentication mode") {
		t.Fatalf("auth mode none error = %v", err)
	}
	terminal := protected
	terminal.AgentType = AgentClaude
	if err := local.validateSurfaceAuthAvailability(context.Background(), terminal, nil); err == nil || !strings.Contains(err.Error(), "capabilities.terminal.tty.auth") {
		t.Fatalf("terminal agent error = %v", err)
	}
}

func TestOpencodeWebUIHostValidationNamesIngressAuth(t *testing.T) {
	protected := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", IngressHost: "hive.example", IngressAuth: "agenthive"}
	p := &Provisioner{cfg: ProvisionerConfig{AuthMode: "local", SurfacePublicHost: "hive.example"}}
	err := p.validateSurfaceAuthAvailability(context.Background(), protected, nil)
	if err == nil || !strings.Contains(err.Error(), "ingressAuth") || strings.Contains(err.Error(), "capabilities.") {
		t.Fatalf("protected host error = %v, want ingressAuth field", err)
	}
}

func TestSurfaceAuthRejectsUnavailableAndClaimedHosts(t *testing.T) {
	protected := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", Capabilities: map[string]json.RawMessage{
		"terminal": json.RawMessage(`{"tty":{"external":true,"host":"tty.example","auth":"agenthive"}}`),
	}}
	missingURL := &Provisioner{cfg: ProvisionerConfig{AuthMode: "local"}}
	if err := missingURL.validateSurfaceAuthAvailability(context.Background(), protected, nil); err == nil || !strings.Contains(err.Error(), "public URL is not configured") {
		t.Fatalf("missing public URL error = %v", err)
	}
	generated := protected
	generated.Capabilities = map[string]json.RawMessage{"terminal": json.RawMessage(`{"tty":{"external":true,"auth":"agenthive"}}`)}
	noAuth := &Provisioner{cfg: ProvisionerConfig{AuthMode: "none", SurfacePublicHost: "hive.example"}}
	if err := noAuth.validateSurfaceAuthAvailability(context.Background(), generated, nil); err == nil || !strings.Contains(err.Error(), "requires an authentication mode") {
		t.Fatalf("generated host with auth mode none error = %v", err)
	}
	reserved := &Provisioner{cfg: ProvisionerConfig{AuthMode: "local", SurfacePublicHost: "tty.example"}}
	if err := reserved.validateSurfaceAuthAvailability(context.Background(), protected, nil); err == nil || !strings.Contains(err.Error(), "reserved for AgentHive") {
		t.Fatalf("reserved host error = %v", err)
	}
	client := fake.NewSimpleClientset()
	store := NewStore(client, newFakeDynamic(), storeTestNS)
	other := StoredSpec{Name: "other", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentOpenCode, Mode: "persistent", IngressHost: "tty.example"}
	if err := store.Reserve(context.Background(), other, "req"); err != nil {
		t.Fatal(err)
	}
	conflict := &Provisioner{cfg: ProvisionerConfig{AuthMode: "local", SurfacePublicHost: "hive.example"}, store: store}
	if err := conflict.validateSurfaceAuthAvailability(context.Background(), protected, nil); err == nil || !strings.Contains(err.Error(), "already used by another agent") {
		t.Fatalf("claimed host error = %v", err)
	}
}

func TestSurfaceAuthRejectsFlatHostUpdateToAgentHiveHost(t *testing.T) {
	existing := &StoredSpec{AgentType: AgentCodex, Mode: "persistent", Capabilities: map[string]json.RawMessage{
		"terminal": json.RawMessage(`{"tty":{"external":true,"host":"old.example","auth":"agenthive"}}`),
	}}
	p := &Provisioner{cfg: ProvisionerConfig{AuthMode: "local", SurfacePublicHost: "hive.example"}}
	newHost := "hive.example"
	err := p.validateUpdateCapabilities(context.Background(), existing, UpdateRequest{IngressHost: &newHost})
	if err == nil || !strings.Contains(err.Error(), "reserved for AgentHive") {
		t.Fatalf("flat host update error = %v, want reserved-host validation", err)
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

// Terminal settings of agents with a built-in terminal are merged like any
// other capability: a partial update must neither remove the URL nor silently
// turn a protected one into a password URL.
func TestPartialTerminalUpdateKeepsHostAndAuth(t *testing.T) {
	host := func(s string) *string { return &s }
	for _, tc := range []struct {
		name, update string
		ingressHost  *string
		want         string
		wantHost     string
	}{
		{"only auth", `{"tty":{"auth":"password"}}`, nil, `{"tty":{"auth":"password","external":true,"host":"old.example"}}`, "old.example"},
		{"only host", `{"tty":{"host":"new.example"}}`, nil, `{"tty":{"auth":"agenthive","external":true,"host":"new.example"}}`, "new.example"},
		{"host and external", `{"tty":{"external":true,"host":"new.example"}}`, nil, `{"tty":{"auth":"agenthive","external":true,"host":"new.example"}}`, "new.example"},
		{"empty", `{}`, nil, `{"tty":{"auth":"agenthive","external":true,"host":"old.example"}}`, "old.example"},
		{"turned off", `{"tty":{"external":false}}`, nil, `{"tty":{"auth":"agenthive","external":false,"host":"old.example"}}`, ""},
		{"with ingressHost", `{"tty":{"auth":"agenthive"}}`, host("new.example"), `{"tty":{"auth":"agenthive","external":true,"host":"new.example"}}`, "new.example"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := StoredSpec{AgentType: AgentClaude, Mode: "persistent", IngressHost: "old.example", Capabilities: map[string]json.RawMessage{
				"terminal": json.RawMessage(`{"tty":{"external":true,"host":"old.example","auth":"agenthive"}}`),
			}}
			req := UpdateRequest{IngressHost: tc.ingressHost, Capabilities: map[string]json.RawMessage{"terminal": json.RawMessage(tc.update)}}
			if _, _, _, err := translateUpdateFlatToCapabilities(&req, &spec); err != nil {
				t.Fatal(err)
			}
			// Update stores the request's terminal entry for these agents.
			spec.Capabilities["terminal"] = req.Capabilities["terminal"]
			normalizeCapabilities(&spec)
			if spec.IngressHost != tc.wantHost {
				t.Errorf("ingressHost = %q, want %q", spec.IngressHost, tc.wantHost)
			}
			var got, want any
			_ = json.Unmarshal(spec.Capabilities["terminal"], &got)
			_ = json.Unmarshal([]byte(tc.want), &want)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("terminal = %s, want %s", spec.Capabilities["terminal"], tc.want)
			}
		})
	}
}
