package instances

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/agentseeds"
)

const claudeChatManagedSettingsPath = "/etc/claude-code/managed-settings.d/50-agenthive-chat.json"

func TestChatCapabilityIsPersistentAndCatalogued(t *testing.T) {
	capability := chatCapability{}
	spec := StoredSpec{Mode: "persistent", Capabilities: map[string]json.RawMessage{"chat": json.RawMessage(`{}`)}}
	if !capability.Enabled(spec) {
		t.Fatal("chat capability should be enabled")
	}
	if capability.RequiresToolbox() {
		t.Fatal("chat should not require the full toolbox")
	}
	if _, ok := interface{}(capability).(SkillProvider); !ok {
		t.Fatal("chat must provide its agent skill")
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

func TestClaudeChatPermissionsFileOnlyRendersWithChat(t *testing.T) {
	seed, ok := agentseeds.CanonicalSeed("claude")
	if !ok {
		t.Fatal("Claude seed missing")
	}
	for _, enabled := range []bool{false, true} {
		spec := StoredSpec{Mode: "persistent"}
		if enabled {
			spec.Capabilities = map[string]json.RawMessage{"chat": json.RawMessage(`{}`)}
		}
		context := definitionTemplateContext(spec, seed.Spec, nil)
		files, err := renderAgentFiles("claude", spec, seed.Spec, context)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, file := range files {
			if file["path"] != claudeChatManagedSettingsPath {
				continue
			}
			found = true
			if file["mode"] != "overlay" || !strings.Contains(file["content"].(string), `"Bash(ah ask:*)"`) || !strings.Contains(file["content"].(string), `"Bash(ah answer:*)"`) || !strings.Contains(file["content"].(string), `"Bash(ah tell:*)"`) || !strings.Contains(file["content"].(string), `"Bash(ah peers:*)"`) {
				t.Fatalf("unexpected Claude chat managed settings: %#v", file)
			}
		}
		if found != enabled {
			t.Fatalf("chat=%v rendered managed settings=%v", enabled, found)
		}
	}
}

func TestChatOnlyDefinitionFilesRenderForChatAgents(t *testing.T) {
	for _, seed := range agentseeds.Seeds() {
		t.Run(seed.ID, func(t *testing.T) {
			definition, ok := agentseeds.CanonicalSeed(seed.ID)
			if !ok {
				t.Fatal("canonical definition missing")
			}
			plain := StoredSpec{AgentType: AgentType(seed.ID), Mode: "persistent"}
			withChat := plain
			withChat.Capabilities = map[string]json.RawMessage{"chat": json.RawMessage(`{}`)}
			plainFiles, err := renderAgentFiles(seed.ID, plain, definition.Spec, definitionTemplateContext(plain, definition.Spec, nil))
			if err != nil {
				t.Fatal(err)
			}
			chatFiles, err := renderAgentFiles(seed.ID, withChat, definition.Spec, definitionTemplateContext(withChat, definition.Spec, nil))
			if err != nil {
				t.Fatal(err)
			}
			hasPermissionFile := func(files []map[string]interface{}) bool {
				for _, file := range files {
					if file["path"] == claudeChatManagedSettingsPath {
						return true
					}
				}
				return false
			}
			want := seed.ID == "claude"
			if hasPermissionFile(plainFiles) || hasPermissionFile(chatFiles) != want {
				t.Fatalf("chat-specific file plain=%v with-chat=%v, want Chat file only for Claude when enabled", hasPermissionFile(plainFiles), hasPermissionFile(chatFiles))
			}
		})
	}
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

func TestChatAndAccessShareChartValuesWithoutOverwriting(t *testing.T) {
	spec := StoredSpec{Capabilities: map[string]json.RawMessage{
		"chat":             json.RawMessage(`{}`),
		"agenthive-access": json.RawMessage(`{"maxChildren":7,"children":{"source":"templates","templates":["builtin-review"]}}`),
	}}
	ctx := capabilityContext{spec: spec, agenthiveURL: "https://agenthive.example", cliImage: AgentHiveCLIImage{Repository: "example/agenthive", Tag: "sha-test", PullPolicy: "IfNotPresent"}}
	for _, order := range [][]Capability{{chatCapability{}, agenthiveAccessCapability{}}, {agenthiveAccessCapability{}, chatCapability{}}} {
		values := map[string]interface{}{}
		for _, capability := range order {
			capability.ApplyValues(ctx, values)
		}
		got, ok := values["agenthiveAccess"].(map[string]interface{})
		if !ok || got["enabled"] != true || got["maxChildren"] != 7 || got["apiURL"] != ctx.agenthiveURL || got["secretName"] != "agenthive-access" {
			t.Fatalf("order %T/%T agenthiveAccess = %#v", order[0], order[1], values["agenthiveAccess"])
		}
		children, ok := got["children"].(map[string]interface{})
		if !ok || children["source"] != "templates" || !reflect.DeepEqual(children["templates"], []string{"builtin-review"}) {
			t.Fatalf("order %T/%T children = %#v", order[0], order[1], got["children"])
		}
		cliImage, ok := got["cliImage"].(map[string]interface{})
		if !ok || cliImage["repository"] != "example/agenthive" || cliImage["tag"] != "sha-test" {
			t.Fatalf("order %T/%T CLI image = %#v", order[0], order[1], got["cliImage"])
		}
	}
}

func TestChatSkillRendersOnlyWhenEnabled(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		values := baseValues()
		values["skills"] = map[string]interface{}{"chat": map[string]interface{}{"enabled": enabled, "content": "Ask your owner\n\nah answer <number>"}}
		rendered := renderInstanceChart(t, values)
		found := false
		for _, manifest := range rendered {
			if strings.Contains(manifest, "name: test-skill-chat") {
				found = found || (strings.Contains(manifest, "Ask your owner") && strings.Contains(manifest, "ah answer <number>"))
			}
		}
		if found != enabled {
			t.Fatalf("chat enabled=%v rendered skill=%v", enabled, found)
		}
	}
}
