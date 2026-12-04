package instances

import (
	"encoding/json"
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
	capability.ApplyValues(capabilityContext{spec: spec, agenthiveURL: "https://agenthive.agenthive.svc"}, values)
	got := values["agenthiveAccess"].(map[string]interface{})
	if got["maxChildren"] != 4 || got["secretName"] != "agenthive-access" {
		t.Fatalf("unexpected chart values: %#v", got)
	}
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
			err := validateInstanceChildRequest(tc.request, "user")
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}
