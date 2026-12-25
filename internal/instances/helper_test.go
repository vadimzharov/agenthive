package instances

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"k8s.io/client-go/kubernetes/fake"
)

func TestHelperAgentReason(t *testing.T) {
	base := StoredSpec{AgentType: AgentOpenCode, Capabilities: map[string]json.RawMessage{"agenthive-docs": json.RawMessage(`{}`)}}
	for _, tc := range []struct {
		name string
		spec StoredSpec
		want string
	}{
		{"opencode", base, ""},
		{"claude", withAgentType(base, AgentClaude), ""},
		{"codex", withAgentType(base, AgentCodex), ""},
		{"pi", withAgentType(base, AgentType("pi")), ""},
		{"custom", withAgentType(base, AgentType("custom")), "unsupported_agent_type"},
		{"task", withMode(base, "task"), "not_persistent"},
		{"docs_missing", StoredSpec{AgentType: AgentCodex}, "agenthive_docs_required"},
		{"docs_null", StoredSpec{AgentType: AgentCodex, Capabilities: map[string]json.RawMessage{"agenthive-docs": json.RawMessage(`null`)}}, "agenthive_docs_required"},
		{"access", withCapability(base, "agenthive-access"), "agenthive_access_enabled"},
		{"access_null", withCapabilityRaw(base, "agenthive-access", `null`), ""},
		{"sandbox", withSandbox(base), "kubernetes_sandbox_enabled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := HelperAgentReason(tc.spec); got != tc.want {
				t.Fatalf("reason = %q, want %q", got, tc.want)
			}
		})
	}
}

func withCapabilityRaw(spec StoredSpec, name, raw string) StoredSpec {
	capabilities := make(map[string]json.RawMessage, len(spec.Capabilities)+1)
	for key, value := range spec.Capabilities {
		capabilities[key] = value
	}
	capabilities[name] = json.RawMessage(raw)
	spec.Capabilities = capabilities
	return spec
}

func withAgentType(spec StoredSpec, typ AgentType) StoredSpec { spec.AgentType = typ; return spec }
func withMode(spec StoredSpec, mode string) StoredSpec        { spec.Mode = mode; return spec }
func withCapability(spec StoredSpec, name string) StoredSpec {
	capabilities := make(map[string]json.RawMessage, len(spec.Capabilities)+1)
	for key, value := range spec.Capabilities {
		capabilities[key] = value
	}
	capabilities[name] = json.RawMessage(`{}`)
	spec.Capabilities = capabilities
	return spec
}
func withSandbox(spec StoredSpec) StoredSpec { spec.K8sSandboxEnabled = true; return spec }

func TestHelperAgentIDSetting(t *testing.T) {
	settings := NewAgentSettingsStore(fake.NewSimpleClientset(), "settings-test")
	ctx := context.Background()
	if got, err := settings.GetHelperAgentID(ctx); err != nil || got != "" {
		t.Fatalf("initial helper ID = %q, %v", got, err)
	}
	if err := settings.SetHelperAgentID(ctx, " agent-id "); err != nil {
		t.Fatal(err)
	}
	if got, err := settings.GetHelperAgentID(ctx); err != nil || got != "agent-id" {
		t.Fatalf("saved helper ID = %q, %v", got, err)
	}
	if err := settings.SetHelperAgentID(ctx, " "); err != nil {
		t.Fatal(err)
	}
	if got, err := settings.GetHelperAgentID(ctx); err != nil || got != "" {
		t.Fatalf("disabled helper ID = %q, %v", got, err)
	}
}

func TestHelperQuestionMetadataPersistsWithoutQuestionText(t *testing.T) {
	client := fake.NewSimpleClientset()
	settings := NewAgentSettingsStore(client, "settings-test")
	question := HelperQuestion{ID: "q1", AgentID: "agent1", TaskID: "task1", Owner: "local:alice", Place: "images", CreatedAt: time.Unix(10, 0).UTC()}
	if err := settings.SaveHelperQuestion(context.Background(), question); err != nil {
		t.Fatal(err)
	}
	question.Open = true
	restartedSettings := NewAgentSettingsStore(client, "settings-test")
	got, err := restartedSettings.ListHelperQuestions(context.Background())
	if err != nil || len(got) != 1 || got[0] != question {
		t.Fatalf("persisted questions = %#v, %v", got, err)
	}
	data, err := restartedSettings.rawOverrides(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(data[helperQuestionsKey], "question text") || strings.Contains(data[helperQuestionsKey], "answer text") {
		t.Fatal("question routing metadata contains question or answer text")
	}
	if err := restartedSettings.SaveHelperQuestion(context.Background(), HelperQuestion{ID: "q2", AgentID: "agent1", Owner: question.Owner, Place: "images", CreatedAt: time.Unix(11, 0).UTC()}); !errors.Is(err, ErrHelperQuestionBusy) {
		t.Fatalf("second open question error = %v, want ErrHelperQuestionBusy", err)
	}
	if err := restartedSettings.DeleteHelperQuestion(context.Background(), "q1"); err != nil {
		t.Fatal(err)
	}
	got, err = restartedSettings.ListHelperQuestions(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("deleted question metadata = %#v, %v", got, err)
	}
}
