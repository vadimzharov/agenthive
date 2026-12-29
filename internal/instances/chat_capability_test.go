package instances

import (
	"encoding/json"
	"testing"
)

func TestChatCapabilityIsPersistentAndCatalogued(t *testing.T) {
	capability := chatCapability{}
	spec := StoredSpec{Mode: "persistent", Capabilities: map[string]json.RawMessage{"chat": json.RawMessage(`{}`)}}
	if !capability.Enabled(spec) {
		t.Fatal("chat capability should be enabled")
	}
	if capability.RequiresToolbox() {
		t.Fatal("chat should not require the full toolbox")
	}
	if err := capability.Validate(spec, AgentOpenCode); err != nil {
		t.Fatalf("persistent agent rejected: %v", err)
	}
	spec.Mode = "task"
	if err := capability.Validate(spec, AgentOpenCode); err == nil {
		t.Fatal("task agent accepted chat")
	}
	values := map[string]interface{}{}
	spec.Mode = "persistent"
	capability.ApplyValues(capabilityContext{spec: spec}, values)
	if got, ok := values["agenthiveChat"].(map[string]interface{}); !ok || got["enabled"] != true {
		t.Fatalf("chat chart values = %#v", values["agenthiveChat"])
	}

	for _, entry := range AllCatalogCapabilities() {
		if entry.ID() != "chat" {
			continue
		}
		info := entry.DescribeForCatalog(false, UserFieldGatingSettings{}, HarnessCapabilityLabels{}, nil)
		if info.DisplayName != "Chat" || info.Category != "Collaboration" || info.HiveLabel != "CHAT" || info.Summary != "Lets this agent ask its owner a question and continue with the answer" || len(info.Settings) != 0 || len(info.FleetSettings) != 0 {
			t.Fatalf("unexpected chat catalog metadata: %+v", info)
		}
		if info.Compatibility == nil || len(info.Compatibility.Modes) != 1 || info.Compatibility.Modes[0] != "persistent" {
			t.Fatalf("unexpected chat compatibility: %+v", info.Compatibility)
		}
		return
	}
	t.Fatal("chat missing from catalog")
}

func TestAgentGetsAHForChatAndAccess(t *testing.T) {
	for _, tc := range []struct {
		name string
		caps map[string]json.RawMessage
		want bool
	}{
		{name: "none"},
		{name: "chat", caps: map[string]json.RawMessage{"chat": json.RawMessage(`{}`)}, want: true},
		{name: "access", caps: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{}`)}, want: true},
		{name: "both", caps: map[string]json.RawMessage{"chat": json.RawMessage(`{}`), "agenthive-access": json.RawMessage(`{}`)}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := agentGetsAH(StoredSpec{Capabilities: tc.caps}); got != tc.want {
				t.Fatalf("agentGetsAH = %v, want %v", got, tc.want)
			}
		})
	}
}
