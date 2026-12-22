package instances

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestAgentHiveAccessDepthAndValues(t *testing.T) {
	capability := agenthiveAccessCapability{}
	spec := StoredSpec{Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{"maxChildren":4}`)}}
	if err := capability.Validate(spec, AgentType("opencode")); err != nil {
		t.Fatalf("root capability should validate: %v", err)
	}
	if !capability.Enabled(spec) {
		t.Fatal("capability should be enabled")
	}
	spec.ParentID = "child-parent"
	if err := capability.Validate(spec, AgentType("opencode")); err == nil {
		t.Fatal("child capability should be rejected")
	}
	spec.ParentID = ""
	values := map[string]interface{}{}
	capability.ApplyValues(capabilityContext{spec: spec, agenthiveURL: "https://agenthive.agenthive.svc", cliImage: AgentHiveCLIImage{Repository: "example.com/agenthive", Tag: "sha-test", PullPolicy: "IfNotPresent"}}, values)
	got := values["agenthiveAccess"].(map[string]interface{})
	if got["maxChildren"] != 4 || got["secretName"] != "agenthive-access" {
		t.Fatalf("unexpected chart values: %#v", got)
	}
	cliImage, ok := got["cliImage"].(map[string]interface{})
	if !ok || cliImage["repository"] != "example.com/agenthive" || cliImage["tag"] != "sha-test" || cliImage["pullPolicy"] != "IfNotPresent" {
		t.Fatalf("unexpected CLI image values: %#v", got["cliImage"])
	}
	disabledValues := map[string]interface{}{}
	capability.ApplyValues(capabilityContext{spec: StoredSpec{}, cliImage: AgentHiveCLIImage{Repository: "example.com/agenthive"}}, disabledValues)
	if _, exists := disabledValues["agenthiveAccess"]; exists {
		t.Fatalf("disabled capability rendered chart values: %#v", disabledValues)
	}
}

func TestAgentHiveAccessSettingsValidateChildrenAndUnknownKeys(t *testing.T) {
	p, _ := newCapabilityTestProvisioner(t)
	for _, tc := range []struct{ raw, want string }{
		{`{"children":[]}`, "children must be an object"},
		{`{"children":{"source":"invalid"}}`, "children.source must be any or templates"},
		{`{"children":{"source":"templates","templates":[]}}`, "children.templates must not be empty"},
		{`{"unexpected":true}`, `setting "unexpected" is unknown`},
		{`{"maxChildren":"many"}`, "must be an integer"},
	} {
		err := p.validateAgentHiveAccessSettings(context.Background(), map[string]json.RawMessage{"agenthive-access": json.RawMessage(tc.raw)})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("settings %s error = %v, want %q", tc.raw, err, tc.want)
		}
	}
	for _, raw := range []string{
		`{"maxChildren":2,"children":{"source":"any","templates":[]}}`,
		`{"maxChildren":2,"children":{"source":"templates","templates":["template-id"]}}`,
	} {
		if err := p.validateAgentHiveAccessSettings(context.Background(), map[string]json.RawMessage{"agenthive-access": json.RawMessage(raw)}); err != nil {
			t.Errorf("settings %s unexpectedly rejected: %v", raw, err)
		}
	}
}

func TestEffectiveMaxChildren(t *testing.T) {
	ctx := context.Background()
	p, _ := newCapabilityTestProvisioner(t)

	t.Run("no fleet setting and no per-agent value uses default 3", func(t *testing.T) {
		spec := StoredSpec{Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{}`)}}
		if got := mustEffectiveMaxChildren(t, ctx, p, spec); got != 3 {
			t.Errorf("expected 3, got %d", got)
		}
	})

	t.Run("per-agent maxChildren overrides fleet default", func(t *testing.T) {
		spec := StoredSpec{Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{"maxChildren":5}`)}}
		if got := mustEffectiveMaxChildren(t, ctx, p, spec); got != 5 {
			t.Errorf("expected 5, got %d", got)
		}
	})

	t.Run("fleet defaultMaxChildren overrides hardcoded default", func(t *testing.T) {
		if err := p.agentSettings.SetExtensionFleetSettings(ctx, "agenthive-access", map[string]string{"defaultMaxChildren": "7"}); err != nil {
			t.Fatal(err)
		}
		spec := StoredSpec{Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{}`)}}
		if got := mustEffectiveMaxChildren(t, ctx, p, spec); got != 7 {
			t.Errorf("expected 7, got %d", got)
		}
	})

	t.Run("per-agent value overrides fleet defaultMaxChildren", func(t *testing.T) {
		spec := StoredSpec{Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{"maxChildren":2}`)}}
		if got := mustEffectiveMaxChildren(t, ctx, p, spec); got != 2 {
			t.Errorf("expected 2, got %d", got)
		}
	})

	t.Run("fleet default change is reflected", func(t *testing.T) {
		if err := p.agentSettings.SetExtensionFleetSettings(ctx, "agenthive-access", map[string]string{"defaultMaxChildren": "10"}); err != nil {
			t.Fatal(err)
		}
		spec := StoredSpec{Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{}`)}}
		if got := mustEffectiveMaxChildren(t, ctx, p, spec); got != 10 {
			t.Errorf("expected 10, got %d", got)
		}
	})
}

func TestInstanceChildRequestPolicy(t *testing.T) {
	for _, tc := range []struct {
		name    string
		request CreateRequest
		wantErr bool
	}{
		{name: "normal task"},
		{name: "deletion protection", request: CreateRequest{DeletionProtection: true}, wantErr: true},
		{name: "retained volume", request: CreateRequest{VolumeRetentionPolicy: "retain"}, wantErr: true},
		{name: "recursive access", request: CreateRequest{Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{}`)}}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateInstanceChildRequest(tc.request)
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func mustEffectiveMaxChildren(t *testing.T, ctx context.Context, p *Provisioner, spec StoredSpec) int {
	t.Helper()
	fleet, err := p.fleetDefaultMaxChildren(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return effectiveMaxChildren(spec, fleet)
}
