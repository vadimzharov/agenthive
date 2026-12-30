package instances

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/chatapi"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func runningTaskStore(t *testing.T) (*Store, context.Context, string) {
	t.Helper()
	ctx := context.Background()
	store, _ := newCRTestStore()
	spec := StoredSpec{Name: "task-agent", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentOpenCode, Owner: "local:alice"}
	if err := store.Reserve(ctx, spec, "create"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus(ctx, spec.ID, func(st *v1alpha1.AgentInstanceStatus) {
		st.Phase = string(PhaseRunning)
		st.WorkloadPhase = string(PhaseRunning)
	}); err != nil {
		t.Fatal(err)
	}
	return store, ctx, spec.ID
}

func TestAutoContinueStatusConversions(t *testing.T) {
	req := TaskRequest{AutoContinue: &TaskAutoContinueRequest{MaxRounds: 10}}
	status := initialAutoContinueStatus(req)
	if status == nil || status.MaxRounds != 10 || status.Round != 1 || status.StopReason != "" {
		t.Fatalf("initial auto-continue status = %+v", status)
	}
	status.Round = 4
	status.StopReason = "max-rounds"
	got := autoContinueStatusFromAPI(autoContinueStatusToAPI(status))
	if got == nil || *got != *status {
		t.Fatalf("round-trip status = %+v, want %+v", got, status)
	}
	if autoContinueStatusToAPI(nil) != nil || autoContinueStatusFromAPI(nil) != nil {
		t.Fatal("nil auto-continue status should remain absent")
	}
}

func TestContinuationRequestValidationAndInstanceScopedLookup(t *testing.T) {
	var req TaskRequest
	if err := json.Unmarshal([]byte(`{"instructions":"next","continueTask":"0123456789abcdef"}`), &req); err != nil || req.ContinueTask != "0123456789abcdef" {
		t.Fatalf("continueTask request decode = %#v, err=%v", req, err)
	}
	store, ctx, instanceID := runningTaskStore(t)
	const taskID = "0123456789abcdef"
	if err := store.UpdateStatus(ctx, instanceID, func(st *v1alpha1.AgentInstanceStatus) {
		st.Tasks = []v1alpha1.AgentTaskRecord{{ID: taskID, Status: "Succeeded", SessionID: "11111111-2222-4333-8444-555555555555"}}
	}); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{store: store}
	if got, err := p.TaskRecord(ctx, instanceID, taskID); err != nil || got.ID != taskID {
		t.Fatalf("same-instance task lookup = %#v, err=%v", got, err)
	}
	if _, err := p.TaskRecord(ctx, instanceID, "fedcba9876543210"); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("unknown task lookup err = %v, want 404 sentinel", err)
	}
	other := StoredSpec{Name: "other-agent", ID: "mnopqrstuvwx", Namespace: "hive-mnopqrstuvwx", AgentType: AgentOpenCode, Owner: "local:alice"}
	if err := store.Reserve(ctx, other, "create"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus(ctx, other.ID, func(st *v1alpha1.AgentInstanceStatus) {
		st.Tasks = []v1alpha1.AgentTaskRecord{{ID: "fedcba9876543210", Status: "Succeeded", SessionID: "11111111-2222-4333-8444-555555555555"}}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.TaskRecord(ctx, instanceID, "fedcba9876543210"); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("cross-instance task lookup err = %v, want 404 sentinel", err)
	}
}

func TestStartTaskRejectsContinuationWithoutDefinitionSession(t *testing.T) {
	ctx := context.Background()
	store, _ := newCRTestStore()
	spec := StoredSpec{Name: "custom-agent", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentType("custom-without-session"), Owner: "local:alice"}
	if err := store.Reserve(ctx, spec, "create"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus(ctx, spec.ID, func(st *v1alpha1.AgentInstanceStatus) {
		st.Phase = string(PhaseRunning)
		st.WorkloadPhase = string(PhaseRunning)
	}); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{store: store}
	_, err := p.StartTask(ctx, spec.ID, TaskRequest{Instructions: "continue", ContinueTask: "parent"})
	if !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("StartTask error=%v, want ErrTaskConflict", err)
	}
}

func TestCreateTaskRequestQueueCapAndSecretBoundary(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	first, err := store.CreateTaskRequest(ctx, id, TaskRequest{Instructions: "make a file"}, "local:alice")
	if err != nil {
		t.Fatal(err)
	}
	if first.Status != "Queued" || first.ID == "" {
		t.Fatalf("unexpected task record: %#v", first)
	}
	cm, err := store.client.CoreV1().ConfigMaps(store.namespace).Get(ctx, taskRequestName(id, first.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cm.Labels[taskStateLabel] != "queued" || len(cm.OwnerReferences) != 1 || !strings.Contains(cm.Data[taskKey], "make a file") {
		t.Fatalf("request config map lacks expected ownership/data: %#v", cm.ObjectMeta)
	}
	cr, err := store.GetCR(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(cr.Status.Tasks) != 0 {
		t.Fatalf("request prompt/status leaked into CR task history: %#v", cr.Status.Tasks)
	}
	for i := 1; i < maxQueuedTasks; i++ {
		if _, err := store.CreateTaskRequest(ctx, id, TaskRequest{Instructions: "queued"}, "local:alice"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.CreateTaskRequest(ctx, id, TaskRequest{Instructions: "overflow"}, "local:alice"); !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("11th queued task error = %v, want conflict", err)
	}
}

func TestTaskRequestValidation(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	for _, req := range []TaskRequest{{Instructions: ""}, {Instructions: strings.Repeat("x", maxTaskPromptBytes+1)}, {Instructions: "ok", TimeoutSeconds: 86401}, {Instructions: "ok", Repos: []RepoSpec{{URL: "https://example.invalid/repo.git"}}}} {
		if _, err := store.CreateTaskRequest(ctx, id, req, "local:alice"); err == nil {
			t.Errorf("accepted invalid task request %#v", req)
		}
	}
}

func TestCreateChatRunRequestUsesStableIDAndSafePreview(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	const runID = "0123456789abcdef"
	first, err := store.CreateChatRunRequest(ctx, id, runID, "session-1", "sensitive owner message", 120, true, "local:alice")
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.CreateChatRunRequest(ctx, id, runID, "session-1", "sensitive owner message", 120, true, "local:alice")
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != runID || second.ID != runID || first.Kind != "chat" || second.Preview != "Chat message" {
		t.Fatalf("chat run records = %#v and %#v", first, second)
	}
	cm, err := store.client.CoreV1().ConfigMaps(store.namespace).Get(ctx, taskRequestName(id, runID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cm.Labels[taskKindLabel] != "chat" {
		t.Fatalf("task kind label = %q", cm.Labels[taskKindLabel])
	}
	stored, err := decodeTaskRequest(cm)
	if err != nil || !stored.Request.ContinueSession {
		t.Fatalf("chat session continuation not persisted: request=%#v err=%v", stored.Request, err)
	}
}

func TestStoredChatRunResultSurvivesUntilDeleted(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	result := chatapi.RunResult{Outcome: chatapi.RunSucceeded, SessionID: "session-2", Handoff: "reply", Output: strings.Repeat("x", chatapi.MaxRunOutputBytes), EndedAt: time.Now().UTC()}
	if err := store.SaveChatRunResult(ctx, id, "0123456789abcdef", result); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveChatRunResult(ctx, id, "0123456789abcdef", result); err != nil {
		t.Fatalf("idempotent save: %v", err)
	}
	got, err := store.PendingChatRunResults(ctx)
	if err != nil || len(got) != 1 || got[0].Result.SessionID != result.SessionID || len(got[0].Result.Output) != chatapi.MaxRunOutputBytes {
		t.Fatalf("pending results = %#v, err=%v", got, err)
	}
	if err := store.DeleteChatRunResult(ctx, id, "0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	got, err = store.PendingChatRunResults(ctx)
	if err != nil || len(got) != 0 {
		t.Fatalf("pending after delete = %#v, err=%v", got, err)
	}
}

func TestChatRunStateTracksQueuedAndRunningRequests(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	const runID = "0123456789abcdef"
	if _, err := store.CreateChatRunRequest(ctx, id, runID, "", "message", 60, false, "local:alice"); err != nil {
		t.Fatal(err)
	}
	prov := &Provisioner{store: store}
	exists, started, err := prov.ChatRunState(ctx, id, runID)
	if err != nil || !exists || started {
		t.Fatalf("queued chat run state = %v, %v, %v", exists, started, err)
	}
	cm, err := store.client.CoreV1().ConfigMaps(store.namespace).Get(ctx, taskRequestName(id, runID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cm.Labels[taskStateLabel] = "running"
	if _, err := store.client.CoreV1().ConfigMaps(store.namespace).Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	exists, started, err = prov.ChatRunState(ctx, id, runID)
	if err != nil || !exists || !started {
		t.Fatalf("running chat run state = %v, %v, %v", exists, started, err)
	}
}

func TestTaskHandoffReturnsStoredMarkdownWithoutReparsing(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	const taskID = "0123456789abcdef"
	now := metav1.Now().Time
	body := "---\n\nThis is a Markdown rule, not front matter.\n"
	record := TaskRecord{ID: taskID, Status: "Succeeded", CreatedAt: &now,
		Handoff:     &TaskHandoffSummary{State: TaskHandoffSubmitted, Outcome: TaskHandoffUnspecified},
		HandoffBody: body, HandoffDetail: &TaskHandoff{State: TaskHandoffSubmitted, Outcome: TaskHandoffUnspecified, Artifacts: []string{}, SizeBytes: len(body)}}
	if err := store.SaveTaskRecord(ctx, id, record, "output"); err != nil {
		t.Fatal(err)
	}
	got, err := store.TaskHandoff(ctx, id, taskID, record.Handoff)
	if err != nil || got.Body != body {
		t.Fatalf("TaskHandoff() body=%q, err=%v; want original body %q", got.Body, err, body)
	}
}
