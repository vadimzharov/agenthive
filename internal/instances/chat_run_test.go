package instances

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/chatapi"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const chatRunA, chatRunB = "0123456789abcdef", "fedcba9876543210"

// chatPodExec plays the agent's pod.
type chatPodExec struct {
	files   map[string]string
	state   string
	session string
	handoff string
	startup error
	killed  int
}

func (e *chatPodExec) Run(_ context.Context, _ ShellTarget, command []string, stdin io.Reader) (string, error) {
	if len(command) < 3 {
		return "", nil
	}
	script := command[2]
	switch {
	case script == chatWorkdirScript:
		return "/workspace/repo\n", e.startup
	case script == taskCancelScript():
		e.killed++
	case strings.Contains(script, "realpath"):
		return command[4], e.startup
	case strings.Contains(script, "cat >"):
		data, err := io.ReadAll(stdin)
		e.files[command[5]] = string(data)
		return fmt.Sprint(len(data)), err
	case strings.Contains(script, "autoContinue.stopReason"):
		return e.state, nil
	case strings.Contains(script, "HANDOFF:"):
		nonce := command[len(command)-2]
		out := e.session + "\n\x1eSESSION\nthe log"
		if e.handoff == "" {
			return out + "\n\x1eMISSING:" + nonce + "\n", nil
		}
		return out + "\n\x1eHANDOFF:" + nonce + ":" + fmt.Sprint(len(e.handoff)) + "\n" + e.handoff, nil
	}
	return "", nil
}

type chatRunFixture struct {
	t     *testing.T
	ctx   context.Context
	store *Store
	p     *Provisioner
	pod   *chatPodExec
	id    string
}

func newChatRunFixture(t *testing.T, agent AgentType) *chatRunFixture {
	t.Helper()
	ctx := context.Background()
	store, _ := newCRTestStore()
	spec := StoredSpec{Name: "chat-agent", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: agent, Owner: "local:alice", Capabilities: map[string]json.RawMessage{"chat": json.RawMessage(`{}`)}}
	if err := store.Reserve(ctx, spec, "create"); err != nil {
		t.Fatal(err)
	}
	cr, err := store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureFinalizer(ctx, cr); err != nil {
		t.Fatal(err)
	}
	f := &chatRunFixture{t: t, ctx: ctx, store: store, id: spec.ID, pod: &chatPodExec{files: map[string]string{}, session: "session-1", handoff: "the reply"}}
	f.status(func(st *v1alpha1.AgentInstanceStatus) {
		created := metav1.Now()
		st.CreatedAt, st.Phase, st.WorkloadPhase = &created, string(PhaseRunning), string(PhaseRunning)
		st.ObservedRequest, st.ObservedGeneration = cr.Annotations[requestAnnotation], cr.Generation
	})
	stored, err := store.GetByID(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: stored.podName(), Namespace: spec.Namespace, UID: "pod-uid"}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "agent"}}}, Status: corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
	if _, err := store.client.CoreV1().Pods(spec.Namespace).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	f.p = &Provisioner{store: store, k8s: store.client, taskExecutor: f.pod}
	return f
}

func (f *chatRunFixture) status(change func(*v1alpha1.AgentInstanceStatus)) {
	f.t.Helper()
	if err := f.store.UpdateStatus(f.ctx, f.id, change); err != nil {
		f.t.Fatal(err)
	}
}

func (f *chatRunFixture) start(runID, session string) {
	f.t.Helper()
	if err := f.p.StartChatRun(f.ctx, f.id, runID, session, "secret owner text", 600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *chatRunFixture) reconcile() {
	f.t.Helper()
	if _, err := (&agentRunReconciler{p: f.p}).Reconcile(f.ctx, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: f.store.namespace, Name: f.id}}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *chatRunFixture) wantState(runID string, want ChatRunState) {
	f.t.Helper()
	if got, err := f.p.ChatRunState(f.ctx, f.id, runID); err != nil || got != want {
		f.t.Fatalf("state of %s = %q, %v; want %q", runID, got, err, want)
	}
}

// result returns the kept result, and checks that nothing else is left.
func (f *chatRunFixture) result(runID string) chatapi.RunResult {
	f.t.Helper()
	f.wantState(runID, ChatRunEnded)
	result, found, err := f.p.ChatRunResult(f.ctx, f.id, runID)
	if err != nil || !found {
		f.t.Fatalf("result of %s: found=%v, %v", runID, found, err)
	}
	cr, err := f.store.GetCR(f.ctx, f.id)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, record := range cr.Status.Tasks {
		if record.ID == runID {
			f.t.Fatalf("ended chat run is still in the status: %+v", record)
		}
	}
	if _, err := f.store.TaskOutput(f.ctx, f.id, runID); !errors.Is(err, ErrTaskOutputNotFound) {
		f.t.Fatalf("chat run was stored as a task: %v", err)
	}
	return result
}

func TestChatRunFromMessageToResult(t *testing.T) {
	for _, agent := range []AgentType{AgentOpenCode, AgentClaude, AgentCodex} {
		t.Run(string(agent), func(t *testing.T) {
			f := newChatRunFixture(t, agent)
			f.start(chatRunA, "")
			f.start(chatRunA, "")
			f.wantState(chatRunA, ChatRunQueued)
			f.reconcile()
			f.wantState(chatRunA, ChatRunRunning)
			f.start(chatRunA, "")
			select {
			case <-f.p.ChatRunEvents():
			default:
				t.Fatal("no event when the run started")
			}

			cr, err := f.store.GetCR(f.ctx, f.id)
			if err != nil {
				t.Fatal(err)
			}
			active := cr.Status.ActiveTask
			if active == nil || active.Kind != "chat" || active.Preview != "Chat message" || len(cr.Status.Tasks) != 1 {
				t.Fatalf("active work = %+v of %d", active, len(cr.Status.Tasks))
			}
			if status, _ := json.Marshal(cr.Status); strings.Contains(string(status), "secret owner text") {
				t.Fatal("the message is in the agent's status")
			}
			if records, err := f.p.TaskRecords(f.ctx, f.id); err != nil || len(records) != 0 {
				t.Fatalf("chat run is listed as a task: %+v, %v", records, err)
			}
			script := f.pod.files["runner.sh"]
			for _, want := range []string{"export AGENTHIVE_TASK_ID='" + chatRunA + "'", "unset AGENTHIVE_SESSION_ENV", "WORKDIR='/workspace/repo'"} {
				if !strings.Contains(script, want) {
					t.Errorf("runner lacks %q", want)
				}
			}
			if reminder := f.pod.files["continue-instructions"]; !strings.Contains(reminder, "without a task handoff") || !strings.Contains(reminder, "secret owner text") || !strings.Contains(reminder, "## Task handoff") {
				t.Fatalf("reminder = %q", reminder)
			}
			if cr.Status.Tasks[0].AutoContinue != nil {
				t.Error("the reminder is shown as a round")
			}
			if agent == AgentOpenCode && !strings.Contains(script, "--title") {
				t.Error("new opencode session has no title")
			}
			if !strings.Contains(f.pod.files["instructions"], "secret owner text") || !strings.Contains(f.pod.files["instructions"], "## Task handoff") {
				t.Fatalf("instructions = %q", f.pod.files["instructions"])
			}

			f.pod.state = "EXIT 0\n"
			f.reconcile()
			got := f.result(chatRunA)
			if got.Outcome != chatapi.RunSucceeded || got.Handoff != "the reply" || got.SessionID != "session-1" || !strings.Contains(got.Output, "the log") || got.StartedAt == nil || got.EndedAt.IsZero() || got.Reason != "" {
				t.Fatalf("result = %+v", got)
			}
			// Handed out again because the first report got lost.
			f.start(chatRunA, "")
			f.wantState(chatRunA, ChatRunEnded)
			if err := f.p.DeleteChatRunResult(f.ctx, f.id, chatRunA); err != nil {
				t.Fatal(err)
			}
			f.wantState(chatRunA, ChatRunUnknown)

			// The next message continues the session.
			f.pod.state = ""
			f.start(chatRunB, "session-1")
			f.reconcile()
			if script := f.pod.files["runner.sh"]; !strings.Contains(script, "'session-1' > \"$TASK_DIR/session.id\"") || strings.Contains(script, "--title") {
				t.Fatalf("second run doesn't continue the session:\n%s", script)
			}
		})
	}
}

func TestChatRunEndings(t *testing.T) {
	stop := func(f *chatRunFixture) {
		if err := f.p.CancelChatRun(f.ctx, f.id, chatRunA); err != nil {
			f.t.Fatal(err)
		}
		f.reconcile()
	}
	cancel := func(reason string) func(*chatRunFixture) {
		return func(f *chatRunFixture) {
			if err := f.p.cancelActiveTask(f.ctx, f.id, reason); err != nil {
				f.t.Fatal(err)
			}
			if err := f.p.cancelQueuedTasks(f.ctx, f.id, reason); err != nil {
				f.t.Fatal(err)
			}
		}
	}
	state := func(s string) func(*chatRunFixture) {
		return func(f *chatRunFixture) { f.pod.state = s; f.reconcile() }
	}
	for _, tc := range []struct {
		name    string
		queued  bool
		end     func(*chatRunFixture)
		outcome chatapi.RunOutcome
		reason  string
	}{
		{"exit code", false, state("EXIT 3\n"), chatapi.RunFailed, "The run failed with exit code 3."},
		{"time limit", false, state("EXIT 124\n"), chatapi.RunFailed, "The run reached its time limit."},
		{"setup", false, state("EXIT 125\n"), chatapi.RunFailed, "The run couldn't be started."},
		{"lost process", false, state("LOST\n"), chatapi.RunFailed, "The run ended unexpectedly."},
		{"stopped by the owner", false, stop, chatapi.RunCancelled, "You stopped it."},
		{"stopped in the queue", true, stop, chatapi.RunCancelled, "You stopped it before the agent started."},
		{"agent stopped", false, cancel("the agent was stopped"), chatapi.RunFailed, "The agent was stopped."},
		{"agent stopped, queued", true, cancel("the agent was stopped"), chatapi.RunFailed, "The agent was stopped."},
		{"agent edited by restart", false, cancel("cancelled: agent updated by local:restart"), chatapi.RunFailed, "The agent was edited during the run."},
		{"agent restarted", false, cancel("cancelled: agent restarted by local:deleter"), chatapi.RunFailed, "The agent was restarted during the run."},
		{"agent deleted", true, cancel("cancelled: agent deleted by local:alice"), chatapi.RunFailed, "The agent was deleted."},
		{"new pod", false, func(f *chatRunFixture) {
			f.status(func(st *v1alpha1.AgentInstanceStatus) { st.Tasks[0].PodUID = "old-pod" })
			f.reconcile()
		}, chatapi.RunFailed, "The agent restarted during the run."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChatRunFixture(t, AgentClaude)
			f.start(chatRunA, "")
			if !tc.queued {
				f.reconcile()
			}
			tc.end(f)
			got := f.result(chatRunA)
			if got.Outcome != tc.outcome || got.Reason != tc.reason {
				t.Fatalf("result = %q %q, want %q %q", got.Outcome, got.Reason, tc.outcome, tc.reason)
			}
			if !tc.queued && got.SessionID != "session-1" {
				t.Fatalf("the session of the run is lost: %+v", got)
			}
			if tc.queued && got.SessionID != "" {
				t.Fatalf("a run that never started reports session %q", got.SessionID)
			}
		})
	}
}

func TestChatRunThatCannotStartHidesTheInternalError(t *testing.T) {
	f := newChatRunFixture(t, AgentCodex)
	f.pod.startup = errors.New("dial tcp: internal detail")
	f.start(chatRunA, "")
	f.reconcile()
	if got := f.result(chatRunA); got.Outcome != chatapi.RunFailed || got.Reason != "The run couldn't be started." {
		t.Fatalf("result = %+v", got)
	}
}

func TestChatRunRecoveredAfterRestartStaysAChatRun(t *testing.T) {
	f := newChatRunFixture(t, AgentCodex)
	f.start(chatRunA, "")
	f.reconcile()
	// AgentHive stopped before it wrote the status.
	f.status(func(st *v1alpha1.AgentInstanceStatus) { st.Tasks, st.ActiveTask = nil, nil })
	f.reconcile()
	cr, err := f.store.GetCR(f.ctx, f.id)
	if err != nil || len(cr.Status.Tasks) != 1 || cr.Status.Tasks[0].Kind != "chat" || cr.Status.Tasks[0].Preview != "Chat message" {
		t.Fatalf("recovered records = %+v, %v", cr.Status.Tasks, err)
	}
	f.pod.state = "EXIT 0\n"
	f.reconcile()
	if got := f.result(chatRunA); got.Handoff != "the reply" {
		t.Fatalf("result = %+v", got)
	}
}

func TestStoppingAChatRunLeavesTasksAlone(t *testing.T) {
	f := newChatRunFixture(t, AgentCodex)
	task, err := f.store.CreateTaskRequest(f.ctx, f.id, TaskRequest{Instructions: "a task"}, "local:alice")
	if err != nil {
		t.Fatal(err)
	}
	f.reconcile()
	f.start(chatRunA, "")
	if err := f.p.CancelChatRun(f.ctx, f.id, task.ID); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("cancelling a task as a chat run: %v", err)
	}
	if err := f.p.CancelChatRun(f.ctx, f.id, chatRunA); err != nil {
		t.Fatal(err)
	}
	f.reconcile()
	if got := f.result(chatRunA); got.Outcome != chatapi.RunCancelled {
		t.Fatalf("result = %+v", got)
	}
	if got, err := f.p.TaskRecord(f.ctx, f.id, task.ID); err != nil || got.Status != "Running" || f.pod.killed != 0 {
		t.Fatalf("the running task was touched: %+v, %v, killed %d", got, err, f.pod.killed)
	}
}

func TestStartChatRunRefusals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*chatRunFixture)
		want   error
	}{
		{"starting", func(f *chatRunFixture) {
			f.status(func(st *v1alpha1.AgentInstanceStatus) { st.WorkloadPhase = string(PhaseStarting) })
		}, ErrAgentNotReady},
		{"queue full", func(f *chatRunFixture) {
			for i := 0; i < maxQueuedTasks; i++ {
				if _, err := f.store.CreateTaskRequest(f.ctx, f.id, TaskRequest{Instructions: "x"}, "local:alice"); err != nil {
					t.Fatal(err)
				}
			}
		}, ErrTaskQueueFull},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChatRunFixture(t, AgentCodex)
			tc.change(f)
			if err := f.p.StartChatRun(f.ctx, f.id, chatRunA, "", "x", 60); !errors.Is(err, tc.want) || !errors.Is(err, ErrTaskConflict) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
	f := newChatRunFixture(t, AgentCodex)
	for _, bad := range [][2]string{{"not-an-id", ""}, {chatRunA, "bad session; rm"}} {
		if err := f.p.StartChatRun(f.ctx, f.id, bad[0], bad[1], "x", 60); !errors.Is(err, ErrTaskInvalid) {
			t.Fatalf("%q was accepted: %v", bad, err)
		}
	}
}

func TestUnreadableChatRunResultDoesNotBlockOthers(t *testing.T) {
	f := newChatRunFixture(t, AgentCodex)
	for _, id := range []string{chatRunA, chatRunB} {
		if err := f.store.SaveChatRunResult(f.ctx, f.id, id, chatapi.RunResult{Outcome: chatapi.RunSucceeded, Handoff: id}); err != nil {
			t.Fatal(err)
		}
	}
	configMaps := f.store.client.CoreV1().ConfigMaps(f.store.namespace)
	cm, err := configMaps.Get(f.ctx, chatRunResultName(f.id, chatRunA), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cm.Data[taskKey] = "{"
	if _, err := configMaps.Update(f.ctx, cm, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	got, err := f.p.PendingChatRunResults(f.ctx)
	if err != nil || len(got) != 1 || got[0].RunID != chatRunB {
		t.Fatalf("pending results = %+v, %v", got, err)
	}
}

func TestChatRunOutputFitsAndStaysText(t *testing.T) {
	f := newChatRunFixture(t, AgentCodex)
	now := time.Now()
	record := TaskRecord{ID: chatRunA, Kind: "chat", Status: "Succeeded", HandoffBody: "\n x" + strings.Repeat("ü", chatapi.MaxReplyBytes), CompletedAt: &now}
	if err := f.p.saveEndedTask(f.ctx, f.id, record, "\xff"+strings.Repeat("ü", chatapi.MaxRunOutputBytes)); err != nil {
		t.Fatal(err)
	}
	got := f.result(chatRunA)
	if len(got.Output) > chatapi.MaxRunOutputBytes || len(got.Handoff) > chatapi.MaxReplyBytes || !utf8.ValidString(got.Output) || strings.ContainsRune(got.Output, utf8.RuneError) || strings.ContainsRune(got.Handoff, utf8.RuneError) {
		t.Fatalf("output %d bytes, handoff %d bytes", len(got.Output), len(got.Handoff))
	}
}

func TestChatSessionScript(t *testing.T) {
	const id = "01234567-89ab-4cde-8fab-0123456789ab"
	for _, tc := range []struct {
		name, exit, recorded, transcript, log, pattern, want string
	}{
		{name: "succeeded", exit: "0", want: id},
		{name: "failed before the session existed", exit: "1"},
		{name: "stopped with a session", transcript: ".claude/projects/-workspace/" + id + ".jsonl", want: id},
		{name: "stopped, only other files", transcript: ".claude/todos/" + id + ".json"},
		{name: "timed out with a session", exit: "124", transcript: ".pi/agent/sessions/x/2026_" + id + ".jsonl", want: id},
		{name: "already recorded", exit: "1", recorded: "other", want: "other"},
		{name: "stopped codex", log: "session id: abc-123\nsession id: def-456\n", pattern: `session id: ([0-9a-f-]+)`, want: "abc-123"},
		{name: "codex without a session", log: "error\n", pattern: `session id: ([0-9a-f-]+)`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, home := t.TempDir(), t.TempDir()
			for name, content := range map[string]string{filepath.Join(dir, "exit.code"): tc.exit, filepath.Join(dir, "session.id"): tc.recorded, filepath.Join(dir, "out.log"): tc.log, filepath.Join(home, tc.transcript): tc.transcript} {
				if content == "" {
					continue
				}
				if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(name, []byte(content+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("sh", "-c", chatSessionScript, "sh", dir, id, tc.pattern)
			cmd.Env = append(os.Environ(), "HOME="+home)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			got, _ := os.ReadFile(filepath.Join(dir, "session.id"))
			if strings.TrimSpace(string(got)) != tc.want {
				t.Fatalf("session = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestChatWorkdirScript(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command("sh", "-c", chatWorkdirScript)
	cmd.Env = append(os.Environ(), "AGENT_WORKDIR="+dir)
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.Output(); err != nil || strings.TrimSpace(string(out)) != want {
		t.Fatalf("workdir = %q, %v; want %q", out, err, want)
	}
}
