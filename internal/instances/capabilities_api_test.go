package instances

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// --- Helper to build a StoredSpec with defaults as the provisioner would ---

func buildTestCreateSpec(agentType AgentType, mode string) StoredSpec {
	return StoredSpec{
		Name:                    "test",
		ID:                      "abc123",
		Namespace:               "hive-abc123",
		AgentType:               agentType,
		Mode:                    mode,
		ToolboxDisabled:         false,
		ToolsDeliveryMode:       "copy",
		BrowserEnabled:          false,
		CodeServerEnabled:       false,
		OpencodeTerminalEnabled: true, // default for opencode
		BuildkitEnabled:         false,
		RegistryEnabled:         false,
		K8sSandboxEnabled:       false,
		K8sAwarenessEnabled:     false,
	}
}

// --- Alias table round-trip tests (flat → map via translate + normalize) ---

func TestAliasTableRoundTrip(t *testing.T) {
	browserOn := true
	browserOff := false
	browserHost := "browser.example.com"
	codeOn := true
	codeOff := false
	codeHost := "code.example.com"
	termOn := true
	termOff := false
	termHost := "tty.example.com"
	buildkitOn := true
	registryOn := true
	sandboxOn := true
	awarenessOn := true
	toolboxOn := true
	toolboxOff := false
	deliveryMode := "image-volume"

	type aliasRow struct {
		name          string
		flatCreateReq CreateRequest
		mapKey        string
		mapValue      map[string]interface{} // nil means capability should be absent
		setFlatField  func(*StoredSpec)      // set the flat field on spec before translate
	}

	rows := []aliasRow{
		{
			name:          "toolboxEnabled:true",
			flatCreateReq: CreateRequest{ToolboxEnabled: &toolboxOn},
			mapKey:        "toolbox",
			mapValue:      map[string]interface{}{},
			setFlatField:  func(s *StoredSpec) { s.ToolboxDisabled = false },
		},
		{
			name:          "toolboxEnabled:false",
			flatCreateReq: CreateRequest{ToolboxEnabled: &toolboxOff},
			mapKey:        "toolbox",
			mapValue:      nil,
			setFlatField:  func(s *StoredSpec) { s.ToolboxDisabled = true },
		},
		{
			name:          "toolsDeliveryMode",
			flatCreateReq: CreateRequest{ToolsDeliveryMode: deliveryMode},
			mapKey:        "toolbox",
			mapValue:      map[string]interface{}{"delivery": deliveryMode},
			setFlatField:  func(s *StoredSpec) { s.ToolsDeliveryMode = deliveryMode },
		},
		{
			name:          "browserEnabled:true",
			flatCreateReq: CreateRequest{BrowserEnabled: &browserOn},
			mapKey:        "browser",
			mapValue:      map[string]interface{}{},
			setFlatField:  func(s *StoredSpec) { s.BrowserEnabled = true },
		},
		{
			name:          "browserEnabled:false",
			flatCreateReq: CreateRequest{BrowserEnabled: &browserOff},
			mapKey:        "browser",
			mapValue:      nil,
			setFlatField:  func(s *StoredSpec) { s.BrowserEnabled = false },
		},
		{
			name:          "browserHost",
			flatCreateReq: CreateRequest{BrowserHost: &browserHost},
			mapKey:        "browser",
			mapValue:      map[string]interface{}{"web": map[string]interface{}{"external": true, "host": browserHost}},
			setFlatField:  func(s *StoredSpec) { s.BrowserEnabled = true; s.BrowserHost = browserHost },
		},
		{
			name:          "codeServerEnabled:true",
			flatCreateReq: CreateRequest{CodeServerEnabled: &codeOn},
			mapKey:        "code-server",
			mapValue:      map[string]interface{}{},
			setFlatField:  func(s *StoredSpec) { s.CodeServerEnabled = true },
		},
		{
			name:          "codeServerEnabled:false",
			flatCreateReq: CreateRequest{CodeServerEnabled: &codeOff},
			mapKey:        "code-server",
			mapValue:      nil,
			setFlatField:  func(s *StoredSpec) { s.CodeServerEnabled = false },
		},
		{
			name:          "codeServerHost",
			flatCreateReq: CreateRequest{CodeServerHost: &codeHost},
			mapKey:        "code-server",
			mapValue:      map[string]interface{}{"ide": map[string]interface{}{"external": true, "host": codeHost}},
			setFlatField:  func(s *StoredSpec) { s.CodeServerEnabled = true; s.CodeServerHost = codeHost },
		},
		{
			name:          "opencodeTerminalEnabled:true",
			flatCreateReq: CreateRequest{OpencodeTerminalEnabled: &termOn},
			mapKey:        "terminal",
			mapValue:      map[string]interface{}{},
			setFlatField:  func(s *StoredSpec) { s.OpencodeTerminalEnabled = true },
		},
		{
			name:          "opencodeTerminalEnabled:false",
			flatCreateReq: CreateRequest{OpencodeTerminalEnabled: &termOff},
			mapKey:        "terminal",
			mapValue:      nil,
			setFlatField:  func(s *StoredSpec) { s.OpencodeTerminalEnabled = false },
		},
		{
			name:          "opencodeTerminalHost",
			flatCreateReq: CreateRequest{OpencodeTerminalHost: &termHost},
			mapKey:        "terminal",
			mapValue:      map[string]interface{}{"tty": map[string]interface{}{"external": true, "host": termHost}},
			setFlatField:  func(s *StoredSpec) { s.OpencodeTerminalEnabled = true; s.OpencodeTerminalHost = termHost },
		},
		{
			name:          "buildkitEnabled:true",
			flatCreateReq: CreateRequest{BuildkitEnabled: &buildkitOn},
			mapKey:        "buildkit",
			mapValue:      map[string]interface{}{},
			setFlatField:  func(s *StoredSpec) { s.BuildkitEnabled = true },
		},
		{
			name:          "registryEnabled:true",
			flatCreateReq: CreateRequest{RegistryEnabled: &registryOn},
			mapKey:        "registry",
			mapValue:      map[string]interface{}{},
			setFlatField:  func(s *StoredSpec) { s.RegistryEnabled = true },
		},
		{
			name:          "k8sSandboxEnabled:true",
			flatCreateReq: CreateRequest{K8sSandboxEnabled: &sandboxOn},
			mapKey:        "k8s-sandbox",
			mapValue:      map[string]interface{}{},
			setFlatField:  func(s *StoredSpec) { s.K8sSandboxEnabled = true },
		},
		{
			name:          "k8sAwarenessEnabled:true",
			flatCreateReq: CreateRequest{K8sAwarenessEnabled: &awarenessOn},
			mapKey:        "k8s-awareness",
			mapValue:      map[string]interface{}{},
			setFlatField:  func(s *StoredSpec) { s.K8sAwarenessEnabled = true },
		},
	}

	for _, row := range rows {
		t.Run(row.name+"-create", func(t *testing.T) {
			spec := buildTestCreateSpec(AgentOpenCode, "persistent")
			row.setFlatField(&spec)

			usedFlat, _, err := translateCreateFlatToCapabilities(&row.flatCreateReq, &spec)
			if err != nil {
				t.Fatalf("translateCreateFlatToCapabilities: %v", err)
			}
			if !usedFlat {
				t.Error("expected usedFlat=true")
			}

			// When no map in request, spec.Capabilities is nil after translate.
			// normalizeCapabilities builds the map from the flat fields.
			normalizeCapabilities(&spec)

			if row.mapValue == nil {
				if _, ok := spec.Capabilities[row.mapKey]; ok {
					t.Errorf("expected %s to be absent from map", row.mapKey)
				}
			} else {
				checkCapability(t, spec.Capabilities, row.mapKey, row.mapValue)
			}
		})
	}
}

// --- Web buildPayload test ---

func TestWebBuildPayloadRoundTrip(t *testing.T) {
	browserOn := true
	codeOn := true
	termOn := true
	termHost := "tty.hive.example.com"

	req := CreateRequest{
		Name:                    "my-agent",
		AgentType:               "opencode",
		Mode:                    "persistent",
		BrowserEnabled:          &browserOn,
		CodeServerEnabled:       &codeOn,
		OpencodeTerminalEnabled: &termOn,
		OpencodeTerminalHost:    &termHost,
		StorageConfigSize:       "1Gi",
		StorageDataSize:         "10Gi",
		StorageWorkspaceSize:    "10Gi",
	}

	spec := buildTestCreateSpec(AgentOpenCode, "persistent")
	spec.BrowserEnabled = true
	spec.CodeServerEnabled = true
	spec.OpencodeTerminalEnabled = true
	spec.OpencodeTerminalHost = termHost

	usedFlat, _, err := translateCreateFlatToCapabilities(&req, &spec)
	if err != nil {
		t.Fatalf("translateCreateFlatToCapabilities: %v", err)
	}
	if !usedFlat {
		t.Error("expected usedFlat=true")
	}

	normalizeCapabilities(&spec)

	if !spec.BrowserEnabled {
		t.Error("BrowserEnabled should be true")
	}
	if !spec.CodeServerEnabled {
		t.Error("CodeServerEnabled should be true")
	}
	if !spec.OpencodeTerminalEnabled {
		t.Error("OpencodeTerminalEnabled should be true")
	}
	if spec.OpencodeTerminalHost != termHost {
		t.Errorf("OpencodeTerminalHost = %q, want %q", spec.OpencodeTerminalHost, termHost)
	}
	if spec.ToolboxDisabled {
		t.Error("ToolboxDisabled should be false")
	}
}

// --- No map and no flat fields → defaults ---

func TestNoMapNoFlatDefaults(t *testing.T) {
	req := CreateRequest{}
	spec := buildTestCreateSpec(AgentOpenCode, "persistent")

	usedFlat, _, err := translateCreateFlatToCapabilities(&req, &spec)
	if err != nil {
		t.Fatalf("translateCreateFlatToCapabilities: %v", err)
	}
	if usedFlat {
		t.Error("expected usedFlat=false")
	}
	if spec.Capabilities != nil {
		t.Errorf("expected nil Capabilities, got %v", spec.Capabilities)
	}

	normalizeCapabilities(&spec)
	if spec.Capabilities == nil {
		t.Fatal("Capabilities should not be nil after normalize")
	}
	if _, ok := spec.Capabilities["toolbox"]; !ok {
		t.Error("toolbox should be in map (default on)")
	}
	if _, ok := spec.Capabilities["terminal"]; !ok {
		t.Error("terminal should be in map (default for opencode)")
	}
}

// --- Map-only presence semantics ---

func TestMapOnlyPresenceSemantics(t *testing.T) {
	req := CreateRequest{
		Capabilities: map[string]json.RawMessage{
			"browser": json.RawMessage(`{}`),
		},
	}
	spec := buildTestCreateSpec(AgentOpenCode, "persistent")

	usedFlat, _, err := translateCreateFlatToCapabilities(&req, &spec)
	if err != nil {
		t.Fatalf("translateCreateFlatToCapabilities: %v", err)
	}
	if usedFlat {
		t.Error("expected usedFlat=false")
	}

	normalizeCapabilities(&spec)

	if !spec.ToolboxDisabled {
		t.Error("ToolboxDisabled should be true (no toolbox in map)")
	}
	if !spec.BrowserEnabled {
		t.Error("BrowserEnabled should be true")
	}
}

// --- Merge with null and nested objects ---

func TestUpdateMergeNullAndNestedObjects(t *testing.T) {
	existing := buildTestCreateSpec(AgentOpenCode, "persistent")
	existing.Capabilities = map[string]json.RawMessage{
		"toolbox":     json.RawMessage(`{"delivery":"copy"}`),
		"browser":     json.RawMessage(`{"web":{"external":true,"host":"old.example.com"}}`),
		"code-server": json.RawMessage(`{}`),
		"terminal":    json.RawMessage(`{}`),
	}

	req := UpdateRequest{
		Capabilities: map[string]json.RawMessage{
			"browser":     json.RawMessage(`{"web":{"external":false}}`),
			"code-server": json.RawMessage(`null`),
			"registry":    json.RawMessage(`{}`),
		},
	}

	usedFlat, _, _, err := translateUpdateFlatToCapabilities(&req, &existing, []CapabilityInfo{{ID: "code-server", Tier: "extension", Settings: []SettingSchema{{Key: "ide", Type: "surface"}}}, {ID: "registry", Tier: "extension"}})
	if err != nil {
		t.Fatalf("translateUpdateFlatToCapabilities: %v", err)
	}
	if usedFlat {
		t.Error("expected usedFlat=false")
	}

	// browser merged deeply (#324 approval, #339): nested objects merge key
	// by key, so turning the surface off keeps the stored host for later...
	checkCapability(t, existing.Capabilities, "browser", map[string]interface{}{
		"web": map[string]interface{}{"external": false, "host": "old.example.com"},
	})
	// ...while the derived flat host is empty: the surface isn't exposed.
	normalizeCapabilities(&existing)
	if existing.BrowserHost != "" {
		t.Errorf("BrowserHost = %q, want empty while web.external is false", existing.BrowserHost)
	}
	// code-server removed.
	if _, ok := existing.Capabilities["code-server"]; ok {
		t.Error("code-server should be removed")
	}
	// registry added.
	if _, ok := existing.Capabilities["registry"]; !ok {
		t.Error("registry should be added")
	}
	// toolbox and terminal unchanged.
	if _, ok := existing.Capabilities["toolbox"]; !ok {
		t.Error("toolbox should remain")
	}
	if _, ok := existing.Capabilities["terminal"]; !ok {
		t.Error("terminal should remain")
	}
}

// --- Conflict tests ---

func TestConflictDetection(t *testing.T) {
	browserOn := true
	browserOff := false
	browserHost := "new.example.com"

	tests := []struct {
		name    string
		req     CreateRequest
		wantErr string
	}{
		{
			name: "browserEnabled false with map browser",
			req: CreateRequest{
				BrowserEnabled: &browserOff,
				Capabilities: map[string]json.RawMessage{
					"browser": json.RawMessage(`{}`),
				},
			},
			wantErr: "browserEnabled conflicts with capabilities.browser",
		},
		{
			name: "browserEnabled true without map browser → add",
			req: CreateRequest{
				BrowserEnabled: &browserOn,
				Capabilities: map[string]json.RawMessage{
					"toolbox": json.RawMessage(`{}`),
				},
			},
			wantErr: "",
		},
		{
			name: "browserHost conflicts with map host",
			req: CreateRequest{
				BrowserHost: &browserHost,
				Capabilities: map[string]json.RawMessage{
					"browser": json.RawMessage(`{"web":{"external":true,"host":"old.example.com"}}`),
				},
			},
			wantErr: "browserHost conflicts with capabilities.browser.web.host",
		},
		{
			name: "codeServerEnabled false with map code-server",
			req: CreateRequest{
				CodeServerEnabled: &browserOff,
				Capabilities: map[string]json.RawMessage{
					"code-server": json.RawMessage(`{}`),
				},
			},
			wantErr: "codeServerEnabled conflicts with capabilities.code-server",
		},
		{
			name: "buildkitEnabled false with map buildkit",
			req: CreateRequest{
				BuildkitEnabled: &browserOff,
				Capabilities: map[string]json.RawMessage{
					"buildkit": json.RawMessage(`{}`),
				},
			},
			wantErr: "buildkitEnabled conflicts with capabilities.buildkit",
		},
		{
			name: "toolboxEnabled false with map toolbox",
			req: CreateRequest{
				ToolboxEnabled: &browserOff,
				Capabilities: map[string]json.RawMessage{
					"toolbox": json.RawMessage(`{}`),
				},
			},
			wantErr: "toolboxEnabled conflicts with capabilities.toolbox",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := buildTestCreateSpec(AgentOpenCode, "persistent")
			_, _, err := translateCreateFlatToCapabilities(&tt.req, &spec, []CapabilityInfo{{ID: "code-server", Tier: "extension", Settings: []SettingSchema{{Key: "ide", Type: "surface"}}}})
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("expected no error, got: %v", err)
				}
			} else {
				if err == nil {
					t.Error("expected error, got nil")
				} else if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error = %q, want contains %q", err.Error(), tt.wantErr)
				}
			}
		})
	}
}

// --- Unknown id, unknown key, wrong type ---

func TestValidateCapabilitiesMapTypes(t *testing.T) {
	tests := []struct {
		name    string
		capMap  map[string]json.RawMessage
		wantErr string
	}{
		{
			name:    "unknown capability id",
			capMap:  map[string]json.RawMessage{"unknown-cap": json.RawMessage(`{}`)},
			wantErr: "capabilities.unknown-cap: unknown capability id",
		},
		{
			name:    "unknown setting key",
			capMap:  map[string]json.RawMessage{"browser": json.RawMessage(`{"unknownKey":true}`)},
			wantErr: "capabilities.browser.unknownKey: unknown setting key",
		},
		{
			name:    "invalid JSON",
			capMap:  map[string]json.RawMessage{"browser": json.RawMessage(`{invalid}`)},
			wantErr: "capabilities.browser: invalid JSON",
		},
		{
			name:    "valid browser surface",
			capMap:  map[string]json.RawMessage{"browser": json.RawMessage(`{"web":{"external":true,"host":"example.com"}}`)},
			wantErr: "",
		},
		{
			name:    "valid toolbox",
			capMap:  map[string]json.RawMessage{"toolbox": json.RawMessage(`{"delivery":"copy"}`)},
			wantErr: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateCapabilitiesMapTypes(tt.capMap)
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("expected no error, got: %v", err)
				}
			} else {
				if err == nil {
					t.Error("expected error, got nil")
				} else if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error = %q, want contains %q", err.Error(), tt.wantErr)
				}
			}
		})
	}
}

// Enum validation happens in validateCapabilitySettings, not validateCapabilitiesMapTypes.
func TestValidateCapabilitySettingsEnum(t *testing.T) {
	cap := FindCatalogCapability("toolbox")
	if cap == nil {
		t.Fatal("toolbox capability not found")
	}

	// Invalid enum value.
	err := validateCapabilitySettings("toolbox", json.RawMessage(`{"delivery":"invalid"}`), cap)
	if err == nil {
		t.Fatal("expected error for invalid enum")
	}
	if !strings.Contains(err.Error(), "not in allowed values") {
		t.Errorf("error = %q, want contains 'not in allowed values'", err.Error())
	}

	// Valid enum value.
	err = validateCapabilitySettings("toolbox", json.RawMessage(`{"delivery":"copy"}`), cap)
	if err != nil {
		t.Errorf("expected no error for valid enum, got: %v", err)
	}
}

// --- requires-toolbox → 400 ---

func TestRequiresToolbox(t *testing.T) {
	tests := []struct {
		name    string
		spec    StoredSpec
		wantErr string
	}{
		{
			name: "browser and browser-headless conflict",
			spec: StoredSpec{
				Capabilities: map[string]json.RawMessage{
					"toolbox":          json.RawMessage(`{}`),
					"browser":          json.RawMessage(`{}`),
					"browser-headless": json.RawMessage(`{}`),
				},
				AgentType: AgentOpenCode,
			},
			wantErr: "capabilities.browser: conflicts with capabilities.browser-headless",
		},
		{
			name: "buildkit without toolbox",
			spec: StoredSpec{
				Capabilities: map[string]json.RawMessage{
					"buildkit": json.RawMessage(`{}`),
				},
				AgentType: AgentOpenCode,
			},
			wantErr: "capabilities.buildkit: requires capabilities.toolbox",
		},
		{
			name: "browser without toolbox",
			spec: StoredSpec{
				Capabilities: map[string]json.RawMessage{
					"browser": json.RawMessage(`{}`),
				},
				AgentType: AgentOpenCode,
			},
			wantErr: "capabilities.browser: requires capabilities.toolbox",
		},
		{
			name: "buildkit with toolbox",
			spec: StoredSpec{
				Capabilities: map[string]json.RawMessage{
					"toolbox":  json.RawMessage(`{}`),
					"buildkit": json.RawMessage(`{}`),
				},
				AgentType: AgentOpenCode,
			},
			wantErr: "",
		},
		{
			name: "k8s-sandbox without toolbox",
			spec: StoredSpec{
				Capabilities: map[string]json.RawMessage{
					"k8s-sandbox": json.RawMessage(`{}`),
				},
				AgentType: AgentOpenCode,
			},
			wantErr: "capabilities.k8s-sandbox: requires capabilities.toolbox",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateCapabilitiesMap(&tt.spec, tt.spec.AgentType, "persistent")
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("expected no error, got: %v", err)
				}
			} else {
				if err == nil {
					t.Error("expected error, got nil")
				} else if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error = %q, want contains %q", err.Error(), tt.wantErr)
				}
			}
		})
	}
}

// TestCapabilityValidationDeterministic verifies that capability validation
// errors are deterministic across multiple runs (no map iteration flakiness).
func TestCapabilityValidationDeterministic(t *testing.T) {
	spec := StoredSpec{
		Capabilities: map[string]json.RawMessage{
			"toolbox":          json.RawMessage(`{}`),
			"browser":          json.RawMessage(`{}`),
			"browser-headless": json.RawMessage(`{}`),
		},
		AgentType: AgentOpenCode,
	}
	wantErr := "capabilities.browser: conflicts with capabilities.browser-headless"
	for i := 0; i < 50; i++ {
		err := validateCapabilitiesMap(&spec, spec.AgentType, "persistent")
		if err == nil {
			t.Fatalf("iteration %d: expected error, got nil", i)
		}
		if err.Error() != wantErr {
			t.Fatalf("iteration %d: error = %q, want %q", i, err.Error(), wantErr)
		}
	}
}

// --- terminal on claude/codex is now accepted ---

func TestTerminalOnClaude(t *testing.T) {
	spec := StoredSpec{
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`{}`),
		},
		AgentType: AgentClaude,
	}
	err := validateCapabilitiesMap(&spec, AgentClaude, "persistent")
	if err != nil {
		t.Errorf("expected no error for terminal on claude, got: %v", err)
	}

	spec2 := StoredSpec{
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`{}`),
		},
		AgentType: AgentCodex,
	}
	err2 := validateCapabilitiesMap(&spec2, AgentCodex, "persistent")
	if err2 != nil {
		t.Errorf("expected no error for terminal on codex, got: %v", err2)
	}
}

// --- terminal: null on update for claude/codex → 400 ---

func TestTerminalNullUpdateClaude(t *testing.T) {
	spec := &StoredSpec{
		AgentType: AgentClaude,
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`{}`),
		},
	}
	req := &UpdateRequest{
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`null`),
		},
	}
	_, _, _, err := translateUpdateFlatToCapabilities(req, spec)
	if err == nil {
		t.Error("expected error for terminal: null on claude")
	} else if !strings.Contains(err.Error(), "built in") {
		t.Errorf("error = %q, want contains 'built in'", err.Error())
	}
}

func TestTerminalNullUpdateOpencode(t *testing.T) {
	spec := &StoredSpec{
		AgentType: AgentOpenCode,
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`{}`),
		},
	}
	req := &UpdateRequest{
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`null`),
		},
	}
	_, _, _, err := translateUpdateFlatToCapabilities(req, spec)
	if err != nil {
		t.Errorf("terminal: null should succeed for opencode, got: %v", err)
	}
	if _, ok := spec.Capabilities["terminal"]; ok {
		t.Error("terminal should be removed from capabilities")
	}
}

// --- Gating 403 bodies ---

func TestGating403Bodies(t *testing.T) {
	err := &FieldGatedError{
		Fields: []string{"capabilities.buildkit", "capabilities.k8s-sandbox"},
		Detail: "requires admin role",
	}
	if !strings.Contains(err.Error(), "capabilities.buildkit") {
		t.Errorf("error should name capability: %s", err.Error())
	}
	if !strings.Contains(err.Error(), "capabilities.k8s-sandbox") {
		t.Errorf("error should name capability: %s", err.Error())
	}
}

// --- Deprecation header test ---

func TestDeprecationHeader(t *testing.T) {
	req := CreateRequest{
		BrowserEnabled: boolPtr(true),
	}
	if !HasFlatCapabilityFields(&req) {
		t.Error("expected HasFlatCapabilityFields=true")
	}

	req2 := CreateRequest{
		Capabilities: map[string]json.RawMessage{
			"browser": json.RawMessage(`{}`),
		},
	}
	if HasFlatCapabilityFields(&req2) {
		t.Error("expected HasFlatCapabilityFields=false (map only)")
	}

	uReq := UpdateRequest{
		BrowserEnabled: boolPtr(true),
	}
	if !HasFlatCapabilityFieldsUpdate(&uReq) {
		t.Error("expected HasFlatCapabilityFieldsUpdate=true")
	}

	uReq2 := UpdateRequest{
		Capabilities: map[string]json.RawMessage{
			"browser": json.RawMessage(`{}`),
		},
	}
	if HasFlatCapabilityFieldsUpdate(&uReq2) {
		t.Error("expected HasFlatCapabilityFieldsUpdate=false (map only)")
	}
}

// --- Update conflict tests ---

func TestUpdateConflictDetection(t *testing.T) {
	browserOff := false

	tests := []struct {
		name     string
		existing map[string]json.RawMessage
		req      UpdateRequest
		wantErr  string
	}{
		{
			name: "browserEnabled false with existing browser",
			existing: map[string]json.RawMessage{
				"browser": json.RawMessage(`{"web":{"external":true,"host":"example.com"}}`),
			},
			req: UpdateRequest{
				BrowserEnabled: &browserOff,
			},
			wantErr: "browserEnabled conflicts with capabilities.browser",
		},
		{
			name:     "browserEnabled false with map browser",
			existing: map[string]json.RawMessage{},
			req: UpdateRequest{
				BrowserEnabled: &browserOff,
				Capabilities: map[string]json.RawMessage{
					"browser": json.RawMessage(`{}`),
				},
			},
			wantErr: "browserEnabled conflicts with capabilities.browser",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := buildTestCreateSpec(AgentOpenCode, "persistent")
			spec.Capabilities = tt.existing

			_, _, _, err := translateUpdateFlatToCapabilities(&tt.req, &spec)
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("expected no error, got: %v", err)
				}
			} else {
				if err == nil {
					t.Error("expected error, got nil")
				} else if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error = %q, want contains %q", err.Error(), tt.wantErr)
				}
			}
		})
	}
}

// --- Compatibility tests ---

func TestCompatibilityValidation(t *testing.T) {
	tests := []struct {
		name    string
		spec    StoredSpec
		mode    string
		wantErr string
	}{
		{
			name: "code-server with task mode",
			spec: StoredSpec{
				Capabilities: map[string]json.RawMessage{
					"code-server": json.RawMessage(`{}`),
				},
				AgentType: AgentOpenCode,
			},
			mode:    "task",
			wantErr: "capabilities.code-server: not compatible with mode task",
		},
		{
			name: "code-server with persistent mode",
			spec: StoredSpec{
				Capabilities: map[string]json.RawMessage{
					"code-server": json.RawMessage(`{}`),
				},
				AgentType: AgentOpenCode,
			},
			mode:    "persistent",
			wantErr: "",
		},
		{
			name: "built-in terminal with task mode",
			spec: StoredSpec{
				Capabilities: map[string]json.RawMessage{"terminal": json.RawMessage(`{"tty":{}}`)},
				AgentType:    AgentCodex,
			},
			mode:    "task",
			wantErr: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateCapabilitiesMap(&tt.spec, tt.spec.AgentType, tt.mode, []CapabilityInfo{{ID: "code-server", Tier: "extension", Compatibility: &CapabilityCompat{AgentTypes: []string{"*"}, Modes: []string{"persistent"}}}})
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("expected no error, got: %v", err)
				}
			} else {
				if err == nil {
					t.Error("expected error, got nil")
				} else if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error = %q, want contains %q", err.Error(), tt.wantErr)
				}
			}
		})
	}
}

// --- Surface conflict tests ---

func TestSurfaceHostConflict(t *testing.T) {
	host1 := "host1.example.com"
	host2 := "host2.example.com"

	capMap := map[string]json.RawMessage{
		"browser": json.RawMessage(`{"web":{"external":true,"host":"` + host1 + `"}}`),
	}

	err := mergeSurfaceHostStrict(capMap, "browser", "web", host2)
	if err == nil {
		t.Fatal("expected conflict error")
	}
	var conflict *CapabilityConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("expected CapabilityConflictError, got %T: %v", err, err)
	}
	if conflict.FlatField != "browserHost" {
		t.Errorf("FlatField = %q, want browserHost", conflict.FlatField)
	}
	if !strings.Contains(conflict.MapPath, "capabilities.browser.web.host") {
		t.Errorf("MapPath = %q, want capabilities.browser.web.host", conflict.MapPath)
	}
}

func TestSurfaceHostNoConflict(t *testing.T) {
	host := "example.com"

	capMap := map[string]json.RawMessage{
		"browser": json.RawMessage(`{"web":{"external":true,"host":"` + host + `"}}`),
	}

	err := mergeSurfaceHostStrict(capMap, "browser", "web", host)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
}

func TestSurfaceHostNewCapability(t *testing.T) {
	host := "example.com"

	capMap := map[string]json.RawMessage{}

	err := mergeSurfaceHostStrict(capMap, "browser", "web", host)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if _, ok := capMap["browser"]; !ok {
		t.Error("browser should be added to map")
	}

	var obj map[string]json.RawMessage
	if err := json.Unmarshal(capMap["browser"], &obj); err != nil {
		t.Fatalf("failed to unmarshal browser: %v", err)
	}
	var web map[string]interface{}
	if err := json.Unmarshal(obj["web"], &web); err != nil {
		t.Fatalf("failed to unmarshal web: %v", err)
	}
	if web["host"] != host {
		t.Errorf("host = %v, want %s", web["host"], host)
	}
}

// The precheck (validateCreateCapabilities, used by POST /api/instances/check)
// must report flat/map conflicts instead of swallowing them, so the dialog
// stays open on an error the real Create would return.
func TestValidateCreateCapabilitiesReportsConflict(t *testing.T) {
	p := &Provisioner{}
	f := false
	req := CreateRequest{
		Name:           "x",
		AgentType:      "opencode",
		BrowserEnabled: &f,
		Capabilities:   map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`), "browser": json.RawMessage(`{}`)},
	}
	err := p.validateCreateCapabilities(context.Background(), req)
	if err == nil || !strings.Contains(err.Error(), "browserEnabled") {
		t.Fatalf("expected a browserEnabled conflict error, got %v", err)
	}
}

// --- syncTerminalTTYIngressHost: ingressHost "" + tty.external:true conflict ---

func TestSyncTerminalTTYIngressHostConflictEmptyFlat(t *testing.T) {
	empty := ""
	capabilities := map[string]json.RawMessage{
		"terminal": json.RawMessage(`{"tty":{"external":true}}`),
	}
	_, err := syncTerminalTTYIngressHost(AgentClaude, nil, capabilities, &empty)
	if err == nil {
		t.Fatal("expected conflict error for ingressHost='' + tty.external:true")
	}
	var ce *CapabilityConflictError
	if !errors.As(err, &ce) {
		t.Fatalf("expected CapabilityConflictError, got %T: %v", err, err)
	}
	if ce.FlatField != "ingressHost" {
		t.Errorf("FlatField = %q, want %q", ce.FlatField, "ingressHost")
	}
}

// --- specFromMap: terminal.tty maps to IngressHost for claude ---

func TestSpecFromMapTerminalTTYToIngressHost(t *testing.T) {
	spec := StoredSpec{
		AgentType: AgentClaude,
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`{"tty":{"external":true,"host":"myhost.example.com"}}`),
		},
	}
	normalizeCapabilities(&spec)
	if spec.IngressHost != "myhost.example.com" {
		t.Errorf("IngressHost = %q, want %q", spec.IngressHost, "myhost.example.com")
	}
}

func TestSpecFromMapTerminalTTYExternalFalseClearsIngressHost(t *testing.T) {
	spec := StoredSpec{
		AgentType:   AgentClaude,
		IngressHost: "existing.example.com",
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`{"tty":{"external":false}}`),
		},
	}
	normalizeCapabilities(&spec)
	if spec.IngressHost != "" {
		t.Errorf("IngressHost = %q, want empty", spec.IngressHost)
	}
}

// --- translateUpdateFlatToCapabilities: terminal.tty for claude ---

func TestUpdateTerminalTTYExternalTrueWithHost(t *testing.T) {
	spec := &StoredSpec{
		AgentType: AgentClaude,
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`{"tty":{"external":false}}`),
		},
	}
	req := &UpdateRequest{
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`{"tty":{"external":true,"host":"newhost.example.com"}}`),
		},
	}
	_, _, _, err := translateUpdateFlatToCapabilities(req, spec)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if spec.IngressHost != "newhost.example.com" {
		t.Errorf("IngressHost = %q, want %q", spec.IngressHost, "newhost.example.com")
	}
}

func TestUpdateTerminalTTYExternalFalseClearsHost(t *testing.T) {
	spec := &StoredSpec{
		AgentType:   AgentClaude,
		IngressHost: "existing.example.com",
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`{"tty":{"external":true,"host":"existing.example.com"}}`),
		},
	}
	req := &UpdateRequest{
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`{"tty":{"external":false}}`),
		},
	}
	_, wantDefault, _, err := translateUpdateFlatToCapabilities(req, spec)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if wantDefault {
		t.Error("wantDefault should be false when external:false")
	}
	if spec.IngressHost != "" {
		t.Errorf("IngressHost = %q, want empty", spec.IngressHost)
	}
}

func TestUpdateTerminalTTYExternalTrueWantDefault(t *testing.T) {
	spec := &StoredSpec{
		AgentType: AgentClaude,
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`{"tty":{"external":false}}`),
		},
	}
	req := &UpdateRequest{
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`{"tty":{"external":true}}`),
		},
	}
	_, wantDefault, _, err := translateUpdateFlatToCapabilities(req, spec)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !wantDefault {
		t.Error("wantDefault should be true when external:true with no host")
	}
}

func TestUpdateTerminalConflictIngressHostEmpty(t *testing.T) {
	empty := ""
	spec := &StoredSpec{
		AgentType: AgentClaude,
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`{"tty":{"external":false}}`),
		},
	}
	req := &UpdateRequest{
		IngressHost: &empty,
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`{"tty":{"external":true}}`),
		},
	}
	_, _, _, err := translateUpdateFlatToCapabilities(req, spec)
	if err == nil {
		t.Fatal("expected conflict error")
	}
	var ce *CapabilityConflictError
	if !errors.As(err, &ce) {
		t.Fatalf("expected CapabilityConflictError, got %T: %v", err, err)
	}
}
