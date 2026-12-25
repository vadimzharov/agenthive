package instances

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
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
	settingsCM, err := client.CoreV1().ConfigMaps("settings-test").Get(context.Background(), agentSettingsConfigMapName, metav1.GetOptions{})
	if err == nil && settingsCM.Data[helperQuestionsKey] != "" {
		t.Fatalf("question metadata was written to shared settings ConfigMap: %#v, %v", settingsCM, err)
	}
	questionCM, err := client.CoreV1().ConfigMaps("settings-test").Get(context.Background(), helperQuestionsConfigMapName, metav1.GetOptions{})
	if err != nil || strings.Contains(questionCM.Data[helperQuestionsKey], "question text") || strings.Contains(questionCM.Data[helperQuestionsKey], "answer text") {
		t.Fatalf("question metadata ConfigMap = %#v, %v", questionCM, err)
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

func TestSaveHelperQuestionRetentionPreservesOpenQuestions(t *testing.T) {
	ctx := context.Background()
	questions := make([]HelperQuestion, 200)
	for i := range questions {
		questions[i] = HelperQuestion{ID: fmt.Sprintf("q-%03d", i), AgentID: "agent", Owner: fmt.Sprintf("local:user-%03d", i), CreatedAt: time.Unix(int64(i), 0), Open: i == 0}
	}
	raw, err := json.Marshal(questions)
	if err != nil {
		t.Fatal(err)
	}
	client := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: helperQuestionsConfigMapName, Namespace: "settings-test"}, Data: map[string]string{helperQuestionsKey: string(raw)}})
	settings := NewAgentSettingsStore(client, "settings-test")
	if err := settings.SaveHelperQuestion(ctx, HelperQuestion{ID: "new", AgentID: "agent", Owner: "local:new", CreatedAt: time.Unix(300, 0)}); err != nil {
		t.Fatal(err)
	}
	got, err := settings.ListHelperQuestions(ctx)
	if err != nil || len(got) != 200 {
		t.Fatalf("retained questions = %d, err = %v; want 200", len(got), err)
	}
	for _, question := range got {
		if question.ID == "q-000" && question.Open {
			return
		}
	}
	t.Fatal("oldest open question was evicted")
}

func TestCloseHelperQuestionSkipsWriteWhenAlreadyClosed(t *testing.T) {
	client := fake.NewSimpleClientset()
	settings := NewAgentSettingsStore(client, "settings-test")
	question := HelperQuestion{ID: "q1", AgentID: "agent", Owner: "local:alice", CreatedAt: time.Now()}
	if err := settings.SaveHelperQuestion(context.Background(), question); err != nil {
		t.Fatal(err)
	}
	if err := settings.CloseHelperQuestion(context.Background(), question.ID); err != nil {
		t.Fatal(err)
	}
	updates := countHelperQuestionUpdates(client.Actions())
	if err := settings.CloseHelperQuestion(context.Background(), question.ID); err != nil {
		t.Fatal(err)
	}
	if got := countHelperQuestionUpdates(client.Actions()); got != updates {
		t.Fatalf("update count after repeated close = %d, want unchanged at %d", got, updates)
	}
}

func TestCloseHelperQuestionForOldTaskKeepsFollowUpOpen(t *testing.T) {
	ctx := context.Background()
	settings := NewAgentSettingsStore(fake.NewSimpleClientset(), "settings-test")
	question := HelperQuestion{ID: "q", AgentID: "a", Owner: "u", TaskID: "t1"}
	if err := settings.SaveHelperQuestion(ctx, question); err != nil {
		t.Fatal(err)
	}
	question.TaskID = "t2"
	if err := settings.SaveHelperQuestion(ctx, question); err != nil {
		t.Fatal(err)
	}
	if err := settings.CloseHelperQuestionForTask(ctx, "q", "t1"); err != nil {
		t.Fatal(err)
	}
	questions, err := settings.ListHelperQuestions(ctx)
	if err != nil || len(questions) != 1 || !questions[0].Open {
		t.Fatalf("old task closed follow-up: questions=%+v err=%v", questions, err)
	}
}

func countHelperQuestionUpdates(actions []ktesting.Action) int {
	count := 0
	for _, action := range actions {
		if action.GetVerb() == "update" && action.GetResource().Resource == "configmaps" {
			count++
		}
	}
	return count
}
