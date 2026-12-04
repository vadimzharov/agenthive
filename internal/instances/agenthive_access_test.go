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
