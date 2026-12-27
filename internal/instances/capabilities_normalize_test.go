package instances

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
)

func TestTemplateCredentialIDsUsesOnlyResolvedCreateFields(t *testing.T) {
	ids := TemplateCredentialIDs(CreateRequest{
		SSHCredentialID: "ssh", EnvCredentialIDs: []string{"env"},
		DockerConfigCredentialIDs: []string{"docker"}, FileCredentialIDs: []string{"file"},
		Capabilities: map[string]json.RawMessage{
			"buildkit": json.RawMessage(`{"registryCredentialIds":["registry"]}`),
			"other":    json.RawMessage(`{"credentialMode":"not-an-id"}`),
		},
	})
	want := []string{"env", "docker", "file", "ssh", "registry"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("TemplateCredentialIDs() = %#v, want %#v", ids, want)
	}
}

func TestNormalizeCapabilitiesLegacyFlatFields(t *testing.T) {
	spec := &StoredSpec{
		ToolboxDisabled:           false,
		ToolsDeliveryMode:         "image-volume",
		BrowserEnabled:            true,
		BrowserHost:               "browser.example.com",
		CodeServerEnabled:         true,
		CodeServerHost:            "code.example.com",
		OpencodeTerminalEnabled:   true,
		OpencodeTerminalHost:      "tty.example.com",
		BuildkitEnabled:           true,
		DockerConfigCredentialIDs: []string{"cred-1", "cred-2"},
		RegistryEnabled:           true,
		K8sSandboxEnabled:         true,
		K8sAwarenessEnabled:       true,
	}

	normalizeCapabilities(spec)

	if spec.Capabilities == nil {
		t.Fatal("Capabilities map is nil after normalization")
	}

	checkCapability(t, spec.Capabilities, "toolbox", map[string]interface{}{"delivery": "image-volume"})
	checkCapability(t, spec.Capabilities, "browser", map[string]interface{}{"web": map[string]interface{}{"external": true, "host": "browser.example.com"}})
	checkCapability(t, spec.Capabilities, "code-server", map[string]interface{}{"ide": map[string]interface{}{"external": true, "host": "code.example.com"}})
	checkCapability(t, spec.Capabilities, "terminal", map[string]interface{}{"tty": map[string]interface{}{"external": true, "host": "tty.example.com"}})
	checkCapability(t, spec.Capabilities, "buildkit", map[string]interface{}{"registryCredentialIds": []string{"cred-1", "cred-2"}})
	checkCapability(t, spec.Capabilities, "registry", map[string]interface{}{})
	checkCapability(t, spec.Capabilities, "k8s-sandbox", map[string]interface{}{})
	checkCapability(t, spec.Capabilities, "k8s-awareness", map[string]interface{}{})

	if _, ok := spec.Capabilities["toolbox"]; !ok {
		t.Error("missing toolbox capability")
	}
}

func TestRegistryCredentialIDsFromCapabilities(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    []string
		wantSet bool
		wantErr bool
	}{
		{name: "omitted", input: `{}`, wantSet: false},
		{name: "buildkit omitted refs", input: `{"buildkit":{}}`, wantSet: false},
		{name: "explicit empty", input: `{"buildkit":{"registryCredentialIds":[]}}`, want: []string{}, wantSet: true},
		{name: "IDs", input: `{"buildkit":{"registryCredentialIds":["cred-1"]}}`, want: []string{"cred-1"}, wantSet: true},
		{name: "invalid type", input: `{"buildkit":{"registryCredentialIds":"cred-1"}}`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var capabilities map[string]json.RawMessage
			if err := json.Unmarshal([]byte(tt.input), &capabilities); err != nil {
				t.Fatal(err)
			}
			got, set, err := registryCredentialIDsFromCapabilities(capabilities)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if set != tt.wantSet || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got (%v, %v), want (%v, %v)", got, set, tt.want, tt.wantSet)
			}
		})
	}
}

func TestNormalizeCapabilitiesMapToFlat(t *testing.T) {
	spec := &StoredSpec{
		Capabilities: map[string]json.RawMessage{
			"toolbox":     mustRaw(t, map[string]string{"delivery": "copy"}),
			"browser":     mustRaw(t, map[string]interface{}{"web": map[string]interface{}{"external": true, "host": "br.example.com"}}),
			"code-server": mustRaw(t, map[string]interface{}{"ide": map[string]interface{}{"external": true, "host": "cs.example.com"}}),
			"terminal":    mustRaw(t, map[string]interface{}{"tty": map[string]interface{}{"external": true, "host": "tt.example.com"}}),
			"buildkit": mustRaw(t, map[string]json.RawMessage{
				"registryCredentialIds": mustRaw(t, []string{"id-1"}),
			}),
			"registry":      json.RawMessage("{}"),
			"k8s-sandbox":   json.RawMessage("{}"),
			"k8s-awareness": json.RawMessage("{}"),
		},
	}

	normalizeCapabilities(spec)

	if spec.ToolboxDisabled {
		t.Error("ToolboxDisabled should be false")
	}
	if spec.ToolsDeliveryMode != "copy" {
		t.Errorf("ToolsDeliveryMode = %q, want copy", spec.ToolsDeliveryMode)
	}
	if !spec.BrowserEnabled || spec.BrowserHost != "br.example.com" {
		t.Errorf("browser: enabled=%v host=%q", spec.BrowserEnabled, spec.BrowserHost)
	}
	if !spec.CodeServerEnabled || spec.CodeServerHost != "cs.example.com" {
		t.Errorf("code-server: enabled=%v host=%q", spec.CodeServerEnabled, spec.CodeServerHost)
	}
	if !spec.OpencodeTerminalEnabled || spec.OpencodeTerminalHost != "tt.example.com" {
		t.Errorf("terminal: enabled=%v host=%q", spec.OpencodeTerminalEnabled, spec.OpencodeTerminalHost)
	}
	if !spec.BuildkitEnabled {
		t.Error("BuildkitEnabled should be true")
	}
	if !reflect.DeepEqual(spec.DockerConfigCredentialIDs, []string{"id-1"}) {
		t.Errorf("DockerConfigCredentialIDs = %v", spec.DockerConfigCredentialIDs)
	}
	if !spec.RegistryEnabled {
		t.Error("RegistryEnabled should be true")
	}
	if !spec.K8sSandboxEnabled {
		t.Error("K8sSandboxEnabled should be true")
	}
	if !spec.K8sAwarenessEnabled {
		t.Error("K8sAwarenessEnabled should be true")
	}
}

func TestNormalizeCapabilitiesEmptyMap(t *testing.T) {
	spec := &StoredSpec{
		Capabilities: map[string]json.RawMessage{},
	}
	normalizeCapabilities(spec)
	if !spec.ToolboxDisabled {
		t.Error("all flat fields should be off when map is empty")
	}
}

func TestNormalizeCapabilitiesNilMapNoFlat(t *testing.T) {
	// ToolboxDisabled defaults to false (toolbox is on by default), so
	// buildCapabilitiesMap will add a toolbox entry. Use ToolboxDisabled=true
	// to verify an empty map is returned.
	spec := &StoredSpec{ToolboxDisabled: true}
	normalizeCapabilities(spec)
	if spec.Capabilities != nil {
		t.Error("map should stay nil when all flat fields are zero")
	}
}

func TestSpecToCRCapabilitiesMapOnly(t *testing.T) {
	spec := StoredSpec{
		Name: "test", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		BrowserEnabled: true, BrowserHost: "browser.example.com",
		BuildkitEnabled:           true,
		DockerConfigCredentialIDs: []string{"cred-id"},
		K8sSandboxEnabled:         true,
	}
	cr := specToCR(spec, "agenthive")

	encoded, err := json.Marshal(cr.Spec)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"browserEnabled", "browserHost", "buildkitEnabled", "k8sSandboxEnabled", "dockerConfigCredentialIds"} {
		if strings.Contains(string(encoded), `"`+key+`"`) {
			t.Errorf("legacy field %q was written: %s", key, encoded)
		}
	}

	// Capabilities map is also written.
	caps := cr.Spec.Capabilities
	if caps == nil {
		t.Fatal("CR spec.capabilities is nil")
	}
	if _, ok := caps["browser"]; !ok {
		t.Error("missing browser in capabilities map")
	}
	if _, ok := caps["buildkit"]; !ok {
		t.Error("missing buildkit in capabilities map")
	}
	if _, ok := caps["k8s-sandbox"]; !ok {
		t.Error("missing k8s-sandbox in capabilities map")
	}
}

func TestCRToSpecNewCRWithMap(t *testing.T) {
	cr := &v1alpha1.AgentInstance{
		Spec: v1alpha1.AgentInstanceSpec{
			Name:      "new",
			ID:        "bcdfghjklmnp",
			Namespace: "hive-bcdfghjklmnp",
			Capabilities: map[string]apiextensionsv1.JSON{
				"browser": {Raw: mustRaw(t, map[string]interface{}{"web": map[string]interface{}{"external": true, "host": "br.example.com"}})},
				"buildkit": {Raw: mustRaw(t, map[string]json.RawMessage{
					"registryCredentialIds": mustRaw(t, []string{"new-cred"}),
				})},
				"registry":    {Raw: json.RawMessage("{}")},
				"k8s-sandbox": {Raw: json.RawMessage("{}")},
			},
		},
		Status: v1alpha1.AgentInstanceStatus{
			SandboxNamespace: "hive-bcdfghjklmnp-sandbox",
			Capabilities: map[string]v1alpha1.InstanceCapabilityStatus{
				"k8s-sandbox": {Phase: "Ready", Namespace: "hive-bcdfghjklmnp-sandbox"},
				"buildkit":    {Phase: "Ready", Namespace: "hive-bcdfghjklmnp-build"},
			},
		},
	}

	spec := crToSpec(cr)

	// Flat fields derived from map.
	if !spec.BrowserEnabled || spec.BrowserHost != "br.example.com" {
		t.Errorf("browser: enabled=%v host=%q", spec.BrowserEnabled, spec.BrowserHost)
	}
	if !spec.BuildkitEnabled {
		t.Error("BuildkitEnabled should be true")
	}
	if !reflect.DeepEqual(spec.DockerConfigCredentialIDs, []string{"new-cred"}) {
		t.Errorf("DockerConfigCredentialIDs = %v", spec.DockerConfigCredentialIDs)
	}
	if !spec.RegistryEnabled {
		t.Error("RegistryEnabled should be true")
	}
	if !spec.K8sSandboxEnabled {
		t.Error("K8sSandboxEnabled should be true")
	}

	// Status capabilities preserved.
	if spec.CapabilitiesStatus == nil {
		t.Fatal("CapabilitiesStatus is nil")
	}
	sandboxStatus := spec.CapabilitiesStatus["k8s-sandbox"]
	if sandboxStatus.Phase != "Ready" || sandboxStatus.Namespace != "hive-bcdfghjklmnp-sandbox" {
		t.Errorf("k8s-sandbox status = %+v", sandboxStatus)
	}
	buildkitStatus := spec.CapabilitiesStatus["buildkit"]
	if buildkitStatus.Phase != "Ready" || buildkitStatus.Namespace != "hive-bcdfghjklmnp-build" {
		t.Errorf("buildkit status = %+v", buildkitStatus)
	}
}

func TestSpecToCRCapabilitiesStatusRoundTrip(t *testing.T) {
	spec := StoredSpec{
		Name: "test", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		BrowserEnabled: true,
		CapabilitiesStatus: map[string]v1alpha1.InstanceCapabilityStatus{
			"k8s-sandbox": {Phase: "Ready", Message: "all good", Namespace: "hive-bcdfghjklmnp-sandbox"},
			"registry":    {Phase: "Failed", Message: "some error"},
		},
	}
	cr := specToCR(spec, "agenthive")
	restored := crToSpec(cr)

	if !reflect.DeepEqual(restored.CapabilitiesStatus, spec.CapabilitiesStatus) {
		t.Errorf("status round trip differs:\ngot  %+v\nwant %+v", restored.CapabilitiesStatus, spec.CapabilitiesStatus)
	}
}

func TestAliasRoundtripIdempotent(t *testing.T) {
	spec := &StoredSpec{
		Name: "idempotent", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		BrowserEnabled: true, BrowserHost: "b.example.com",
		BuildkitEnabled:           true,
		DockerConfigCredentialIDs: []string{"id-1"},
		RegistryEnabled:           true,
	}

	// First normalization: builds map from flat fields.
	normalizeCapabilities(spec)
	cap1 := deepCopyMap(spec.Capabilities)

	// Second normalization: should be a no-op since map is already set.
	normalizeCapabilities(spec)
	cap2 := deepCopyMap(spec.Capabilities)

	if !mapsEqual(cap1, cap2) {
		t.Error("normalizeCapabilities is not idempotent")
	}
}

func TestRoundTripLegacyToNewAndBack(t *testing.T) {
	// Start with a legacy spec (only flat fields, no map).
	legacy := StoredSpec{
		Name: "legacy", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		BrowserEnabled: true, BrowserHost: "b.example.com",
		CodeServerEnabled: true, CodeServerHost: "c.example.com",
		BuildkitEnabled:           true,
		DockerConfigCredentialIDs: []string{"cred-1"},
		RegistryEnabled:           true,
		K8sSandboxEnabled:         true,
		K8sAwarenessEnabled:       true,
	}

	// spec -> CR -> spec: should produce map + flat fields.
	cr := specToCR(legacy, "agenthive")
	restored := crToSpec(cr)

	// Flat fields must agree.
	if restored.BrowserEnabled != legacy.BrowserEnabled || restored.BrowserHost != legacy.BrowserHost {
		t.Errorf("browser mismatch: %+v vs %+v", restored, legacy)
	}
	if restored.CodeServerEnabled != legacy.CodeServerEnabled {
		t.Error("code-server mismatch")
	}
	if restored.BuildkitEnabled != legacy.BuildkitEnabled {
		t.Error("buildkit mismatch")
	}
	if !reflect.DeepEqual(restored.DockerConfigCredentialIDs, legacy.DockerConfigCredentialIDs) {
		t.Errorf("dockerConfigCredentialIDs mismatch: %+v vs %+v", restored.DockerConfigCredentialIDs, legacy.DockerConfigCredentialIDs)
	}

	// Map must exist.
	if restored.Capabilities == nil {
		t.Fatal("map is nil")
	}

	// Round-trip again: should be stable.
	cr2 := specToCR(restored, "agenthive")
	restored2 := crToSpec(cr2)

	if !reflect.DeepEqual(restored.Capabilities, restored2.Capabilities) {
		t.Error("capabilities map not stable across round trips")
	}
	if restored.BrowserEnabled != restored2.BrowserEnabled {
		t.Error("flat fields changed on second round trip")
	}
}

func TestNormalizeCapabilitiesAliasRowsRoundTrip(t *testing.T) {
	rows := []struct {
		name string
		spec StoredSpec
	}{
		{"toolbox", StoredSpec{ToolsDeliveryMode: "image-volume"}},
		{"browser", StoredSpec{ToolboxDisabled: true, BrowserEnabled: true, BrowserHost: "browser.example.com"}},
		{"code-server", StoredSpec{ToolboxDisabled: true, CodeServerEnabled: true, CodeServerHost: "code.example.com"}},
		{"terminal", StoredSpec{ToolboxDisabled: true, OpencodeTerminalEnabled: true, OpencodeTerminalHost: "tty.example.com"}},
		{"buildkit", StoredSpec{ToolboxDisabled: true, BuildkitEnabled: true, DockerConfigCredentialIDs: []string{"cred-1"}}},
		{"registry", StoredSpec{ToolboxDisabled: true, RegistryEnabled: true}},
		{"k8s-sandbox", StoredSpec{ToolboxDisabled: true, K8sSandboxEnabled: true}},
		{"k8s-awareness", StoredSpec{ToolboxDisabled: true, K8sAwarenessEnabled: true}},
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			want := row.spec
			normalizeCapabilities(&row.spec)
			got := StoredSpec{Capabilities: row.spec.Capabilities}
			normalizeCapabilities(&got)

			if !sameCapabilityAliases(got, want) {
				t.Errorf("round trip aliases differ:\ngot  %+v\nwant %+v", got, want)
			}
		})
	}
}
func TestNormalizeCapabilitiesAbsentClearsDerivedValues(t *testing.T) {
	spec := &StoredSpec{
		Capabilities:              map[string]json.RawMessage{"registry": json.RawMessage("{}")},
		ToolsDeliveryMode:         "image-volume",
		OpencodeTerminalEnabled:   true,
		OpencodeTerminalHost:      "old-tty.example.com",
		BrowserEnabled:            true,
		BrowserHost:               "old-browser.example.com",
		CodeServerEnabled:         true,
		CodeServerHost:            "old-code.example.com",
		BuildkitEnabled:           true,
		DockerConfigCredentialIDs: []string{"old-credential"},
		K8sSandboxEnabled:         true,
		K8sAwarenessEnabled:       true,
	}

	normalizeCapabilities(spec)

	if spec.ToolboxDisabled != true {
		t.Errorf("toolbox disabled should be true when absent from map")
	}
	if spec.ToolsDeliveryMode != "image-volume" {
		t.Errorf("toolsDeliveryMode should be preserved when toolbox absent from map: got %q", spec.ToolsDeliveryMode)
	}
	if spec.OpencodeTerminalEnabled || spec.OpencodeTerminalHost != "" || spec.BrowserEnabled || spec.BrowserHost != "" || spec.CodeServerEnabled || spec.CodeServerHost != "" {
		t.Errorf("surface aliases not reset: %+v", spec)
	}
	if spec.BuildkitEnabled || spec.K8sSandboxEnabled || spec.K8sAwarenessEnabled {
		t.Errorf("capability aliases not reset: %+v", spec)
	}
	if spec.DockerConfigCredentialIDs == nil || len(spec.DockerConfigCredentialIDs) != 1 {
		t.Errorf("dockerConfigCredentialIDs should be preserved when buildkit absent from map: %+v", spec.DockerConfigCredentialIDs)
	}
	if !spec.RegistryEnabled {
		t.Error("present registry capability should remain enabled")
	}
}

func sameCapabilityAliases(got, want StoredSpec) bool {
	gotDelivery := got.ToolsDeliveryMode
	wantDelivery := want.ToolsDeliveryMode
	if gotDelivery == "" {
		gotDelivery = "copy"
	}
	if wantDelivery == "" {
		wantDelivery = "copy"
	}
	return got.ToolboxDisabled == want.ToolboxDisabled &&
		gotDelivery == wantDelivery &&
		got.BrowserEnabled == want.BrowserEnabled && got.BrowserHost == want.BrowserHost &&
		got.CodeServerEnabled == want.CodeServerEnabled && got.CodeServerHost == want.CodeServerHost &&
		got.OpencodeTerminalEnabled == want.OpencodeTerminalEnabled && got.OpencodeTerminalHost == want.OpencodeTerminalHost &&
		got.BuildkitEnabled == want.BuildkitEnabled && reflect.DeepEqual(got.DockerConfigCredentialIDs, want.DockerConfigCredentialIDs) &&
		got.RegistryEnabled == want.RegistryEnabled && got.K8sSandboxEnabled == want.K8sSandboxEnabled && got.K8sAwarenessEnabled == want.K8sAwarenessEnabled
}

func checkCapability(t *testing.T, m map[string]json.RawMessage, key string, want map[string]interface{}) {
	t.Helper()
	raw, ok := m[key]
	if !ok {
		t.Errorf("missing capability %q", key)
		return
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal %q: %v", key, err)
	}
	for k, wantValue := range want {
		gotValue, ok := got[k]
		if !ok {
			t.Errorf("%s: missing key %q", key, k)
			continue
		}
		wantRaw, err := json.Marshal(wantValue)
		if err != nil {
			t.Fatalf("marshal expected value for %s.%s: %v", key, k, err)
		}
		var gotDecoded, wantDecoded interface{}
		if err := json.Unmarshal(gotValue, &gotDecoded); err != nil {
			t.Fatalf("unmarshal %s.%s: %v", key, k, err)
		}
		if err := json.Unmarshal(wantRaw, &wantDecoded); err != nil {
			t.Fatalf("unmarshal expected %s.%s: %v", key, k, err)
		}
		if !reflect.DeepEqual(gotDecoded, wantDecoded) {
			t.Errorf("%s.%s = %v, want %v", key, k, gotDecoded, wantDecoded)
		}
	}
}

func mustRaw(t *testing.T, v interface{}) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func deepCopyMap(m map[string]json.RawMessage) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(m))
	for k, v := range m {
		out[k] = append([]byte(nil), v...)
	}
	return out
}

func mapsEqual(a, b map[string]json.RawMessage) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		vb, ok := b[k]
		if !ok {
			return false
		}
		if !reflect.DeepEqual(v, vb) {
			return false
		}
	}
	return true
}

// TestClaudeTerminalSynthesis: Claude terminal capabilities and ingressHost
// remain synchronized, and stale opencode terminal fields are cleared.
func TestClaudeTerminalSynthesis(t *testing.T) {
	// buildCapabilitiesMap: claude with ingressHost → terminal in map.
	spec := &StoredSpec{
		AgentType:   AgentClaude,
		IngressHost: "ui.example.com",
	}
	normalizeCapabilities(spec)
	raw, ok := spec.Capabilities["terminal"]
	if !ok {
		t.Fatal("missing terminal in capabilities map for claude")
	}
	var capObj map[string]json.RawMessage
	_ = json.Unmarshal(raw, &capObj)
	if capObj["tty"] == nil {
		t.Error("terminal should have tty surface")
	}

	// specFromMap maps terminal.tty back onto IngressHost.
	spec2 := &StoredSpec{
		AgentType:               AgentClaude,
		IngressHost:             "ui.example.com",
		OpencodeTerminalEnabled: true,
		OpencodeTerminalHost:    "stale.example.com",
		Capabilities: map[string]json.RawMessage{
			"terminal": mustRaw(t, map[string]interface{}{"tty": map[string]interface{}{"external": true, "host": "tty.example.com"}}),
		},
	}
	normalizeCapabilities(spec2)
	if spec2.IngressHost != "tty.example.com" {
		t.Errorf("IngressHost = %q, want tty.example.com from terminal.tty.host", spec2.IngressHost)
	}
	if spec2.OpencodeTerminalEnabled || spec2.OpencodeTerminalHost != "" {
		t.Errorf("OpencodeTerminal fields should be reset for claude, got enabled=%v host=%q", spec2.OpencodeTerminalEnabled, spec2.OpencodeTerminalHost)
	}
}

// TestCodexTerminalSynthesis: same for codex.
func TestCodexTerminalSynthesis(t *testing.T) {
	spec := &StoredSpec{
		AgentType:   AgentCodex,
		IngressHost: "ui.example.com",
	}
	normalizeCapabilities(spec)
	if _, ok := spec.Capabilities["terminal"]; !ok {
		t.Error("terminal should be in capabilities map for codex")
	}
}

// TestOpencodeTerminalUnchanged: opencode terminal still uses
// OpencodeTerminalEnabled/Host, not IngressHost.
func TestOpencodeTerminalUnchanged(t *testing.T) {
	spec := &StoredSpec{
		AgentType:               AgentOpenCode,
		OpencodeTerminalEnabled: true,
		OpencodeTerminalHost:    "tty.example.com",
	}
	normalizeCapabilities(spec)
	raw, ok := spec.Capabilities["terminal"]
	if !ok {
		t.Fatal("missing terminal in capabilities map for opencode")
	}
	var capObj map[string]json.RawMessage
	_ = json.Unmarshal(raw, &capObj)
	var ttyObj map[string]interface{}
	_ = json.Unmarshal(capObj["tty"], &ttyObj)
	if ttyObj["external"] != true || ttyObj["host"] != "tty.example.com" {
		t.Errorf("terminal.tty = %v", ttyObj)
	}
}

func TestCustomEnvCRRoundTrip(t *testing.T) {
	in := StoredSpec{Name: "agent", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Env: []EnvVar{{Name: "FOO", Value: "first"}, {Name: "BAR", Value: "second"}}}
	got := crToSpec(specToCR(in, "agenthive"))
	if !reflect.DeepEqual(got.Env, in.Env) {
		t.Fatalf("env = %#v, want %#v", got.Env, in.Env)
	}
}

func TestMarshalSurfaceCapabilityKeepsAuthWhenHostChanges(t *testing.T) {
	for _, tc := range []struct {
		key, previous, host string
	}{
		{"tty", `{"tty":{"external":true,"host":"old.example","auth":"agenthive"}}`, "new.example"},
		{"web", `{"web":{"external":true,"host":"old.example","auth":"password"}}`, ""},
	} {
		t.Run(tc.key, func(t *testing.T) {
			got := marshalSurfaceCapability(tc.key, tc.host, json.RawMessage(tc.previous))
			var capability map[string]json.RawMessage
			var surface map[string]json.RawMessage
			_ = json.Unmarshal(got, &capability)
			_ = json.Unmarshal(capability[tc.key], &surface)
			var auth, host string
			var external bool
			_ = json.Unmarshal(surface["auth"], &auth)
			_ = json.Unmarshal(surface["host"], &host)
			_ = json.Unmarshal(surface["external"], &external)
			wantAuth := "agenthive"
			if tc.key == "web" {
				wantAuth = "password"
			}
			if auth != wantAuth || host != tc.host || external != (tc.host != "") {
				t.Fatalf("surface = auth %q host %q external %v", auth, host, external)
			}
		})
	}
}

func TestSurfaceAuthSurvivesAgentInstanceRoundTrip(t *testing.T) {
	in := StoredSpec{ID: "bcdfghjklmnp", Name: "agent", Namespace: "hive-bcdfghjklmnp", AgentType: AgentOpenCode, Mode: "persistent", Capabilities: map[string]json.RawMessage{
		"terminal": json.RawMessage(`{"tty":{"external":false,"auth":"agenthive"}}`),
		"browser":  json.RawMessage(`{"web":{"external":true,"host":"browser.example","auth":"password"}}`),
	}}
	out := crToSpec(specToCR(in, storeTestNS))
	if !hasAgentHiveProtectedSurface(out, "terminal", "tty") {
		t.Fatalf("terminal auth lost in CR round trip: %s", out.Capabilities["terminal"])
	}
	var browser map[string]json.RawMessage
	var web map[string]json.RawMessage
	_ = json.Unmarshal(out.Capabilities["browser"], &browser)
	_ = json.Unmarshal(browser["web"], &web)
	var auth string
	_ = json.Unmarshal(web["auth"], &auth)
	if auth != "password" {
		t.Fatalf("browser auth = %q, want password", auth)
	}
}

func TestExistingDeliveryModeIgnoresChangedCreateDefault(t *testing.T) {
	// The chart default is consumed only by Create. Existing specs without a
	// stored value resolve to the historical copy behavior during normalization.
	spec := StoredSpec{AgentType: AgentOpenCode, Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`)}}
	normalizeCapabilities(&spec)
	if spec.ToolsDeliveryMode != "copy" {
		t.Fatalf("legacy stored mode = %q, want copy", spec.ToolsDeliveryMode)
	}

	// An edit that does not mention delivery keeps the stored value.
	req := UpdateRequest{Tags: []string{"edited"}}
	if _, _, _, err := translateUpdateFlatToCapabilities(&req, &spec, nil); err != nil {
		t.Fatal(err)
	}
	normalizeCapabilities(&spec)
	if spec.ToolsDeliveryMode != "copy" {
		t.Fatalf("mode after unrelated edit = %q, want copy", spec.ToolsDeliveryMode)
	}
}

func TestToolboxTogglePreservesStoredDeliveryMode(t *testing.T) {
	spec := StoredSpec{AgentType: AgentOpenCode, ToolsDeliveryMode: "image-volume", Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{"delivery":"image-volume"}`)}}
	// Turning the toolbox off omits it from the capability map, but keeps the
	// stored delivery choice for when it is enabled again.
	spec.Capabilities = map[string]json.RawMessage{}
	normalizeCapabilities(&spec)
	if !spec.ToolboxDisabled || spec.ToolsDeliveryMode != "image-volume" {
		t.Fatalf("toolbox-off state = disabled:%t mode:%q", spec.ToolboxDisabled, spec.ToolsDeliveryMode)
	}
	spec.Capabilities = map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`)}
	normalizeCapabilities(&spec)
	if spec.ToolboxDisabled || spec.ToolsDeliveryMode != "image-volume" {
		t.Fatalf("toolbox-on state = disabled:%t mode:%q", spec.ToolboxDisabled, spec.ToolsDeliveryMode)
	}
}
