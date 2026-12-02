package instances

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/event"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

func TestTaskExitReason(t *testing.T) {
	for code, want := range map[int]string{0: "", 124: "timed out", 143: "timed out", 125: "task setup failed", 1: ""} {
		if got := taskExitReason(code); got != want {
			t.Errorf("taskExitReason(%d) = %q, want %q", code, got, want)
		}
	}
}

func TestTaskRunnerCLIAndEnvironmentParity(t *testing.T) {
	cases := []struct {
		agent   AgentType
		command string
	}{
		{AgentOpenCode, `opencode run --auto --format json -- "$AGENTHIVE_INSTRUCTIONS"`},
		{AgentClaude, `claude -p --dangerously-skip-permissions --session-id `},
		{AgentCodex, `codex exec --dangerously-bypass-approvals-and-sandbox -- "$AGENTHIVE_INSTRUCTIONS"`},
	}
	for _, tc := range cases {
		script, err := taskRunnerScript(tc.agent, "0123456789abcdef", "/workspace/tasks/0123456789abcdef", TaskRequest{Instructions: "prompt stays in file", TimeoutSeconds: 3600})
		if err != nil {
			t.Fatalf("%s script: %v", tc.agent, err)
		}
		if !strings.Contains(script, tc.command) {
			t.Errorf("%s argv drift: %q", tc.agent, script)
		}
		if !strings.Contains(script, "export LANG=C.UTF-8") || !strings.Contains(script, "export LC_ALL=C.UTF-8") {
			t.Errorf("%s locale environment drift", tc.agent)
		}
		if strings.Contains(script, "prompt stays in file") {
			t.Errorf("%s embeds prompt in runner", tc.agent)
		}
		for _, credentialName := range []string{"LLM_API_KEY", "LITELLM_API_KEY", "ANTHROPIC_API_KEY", "OPENAI_API_KEY"} {
			if strings.Contains(script, credentialName) {
				t.Errorf("%s runner refers to credential env name %s", tc.agent, credentialName)
			}
		}
	}
}

func TestTaskContinuationCLIAndSessionCapture(t *testing.T) {
	id := "01234567-89ab-4cde-8fab-0123456789ab"
	for _, tc := range []struct {
		agent     AgentType
		continued bool
		want      []string
	}{{AgentClaude, false, []string{"claude -p --dangerously-skip-permissions --session-id '" + id + "' -- \"$AGENTHIVE_INSTRUCTIONS\"", "session.id"}},
		{AgentClaude, true, []string{"claude -p --dangerously-skip-permissions --resume '" + id + "' -- \"$AGENTHIVE_INSTRUCTIONS\"", "session.id"}},
		{AgentCodex, false, []string{"codex exec --dangerously-bypass-approvals-and-sandbox -- \"$AGENTHIVE_INSTRUCTIONS\"", "session id: \\([0-9a-f-]"}},
		{AgentCodex, true, []string{"codex exec resume '" + id + "' --dangerously-bypass-approvals-and-sandbox -- \"$AGENTHIVE_INSTRUCTIONS\"", "session.id"}},
		{AgentOpenCode, false, []string{"opencode run --auto --format json -- \"$AGENTHIVE_INSTRUCTIONS\"", "oc_proj", "events.jsonl"}},
		{AgentOpenCode, true, []string{"opencode run --auto --format json --session '" + id + "' -- \"$AGENTHIVE_INSTRUCTIONS\"", "session.id", "events.jsonl"}}} {
		req := TaskRequest{Instructions: "kept outside script", TimeoutSeconds: 60, sessionID: id}
		if tc.continued {
			req.ContinueTask = "0123456789abcdef"
		}
		script, err := taskRunnerScript(tc.agent, "fedcba9876543210", "/workspace/tasks/work", req)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range tc.want {
			if !strings.Contains(script, want) {
				t.Errorf("%s continued=%v script missing %q", tc.agent, tc.continued, want)
			}
		}
		if strings.Contains(script, "kept outside script") {
			t.Fatal("runner embedded prompt text")
		}
	}
	got, err := newTaskSessionID()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 36 || got[14] != '4' || (got[19] != '8' && got[19] != '9' && got[19] != 'a' && got[19] != 'b') {
		t.Fatalf("session id is not an RFC 4122 UUID: %q", got)
	}
}

func TestTaskRunnerFreshCloneAndSetupFailure(t *testing.T) {
	script, err := taskRunnerScript(AgentOpenCode, "0123456789abcdef", "/workspace/tasks/0123456789abcdef", TaskRequest{TimeoutSeconds: 120, Repos: []RepoSpec{{URL: "git@code.example:team/app.git", Ref: "main"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"git' 'clone' '--branch' 'main' '--' 'git@code.example:team/app.git' '/workspace/tasks/0123456789abcdef/app", "repository clone failed", "finish 125", "timeout -k 10s 120s"} {
		if !strings.Contains(script, want) {
			t.Errorf("runner script missing %q:\n%s", want, script)
		}
	}
}

func TestValidTaskID(t *testing.T) {
	for _, tc := range []struct {
		id    string
		valid bool
	}{{"0123456789abcdef", true}, {"../../etc/passwd", false}, {"AAAAAAAAAAAAAAAA", false}, {"0123", false}} {
		if validTaskID(tc.id) != tc.valid {
			t.Errorf("validTaskID(%q) = %v", tc.id, validTaskID(tc.id))
		}
	}
}

func TestTaskMonitorChecksProcessGroupAndTaskID(t *testing.T) {
	monitor := taskMonitorScript("0123456789abcdef")
	for _, want := range []string{"kill -0 -\"$p\"", "/proc/$p/cmdline", "runner.sh", "children", "printf 'RUN %s %s %s"} {
		if !strings.Contains(monitor, want) {
			t.Errorf("monitor missing %q: %s", want, monitor)
		}
	}
}

func TestCancelActiveTaskPreservesQueue(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	rec, err := store.CreateTaskRequest(ctx, id, TaskRequest{Instructions: "do not retain this prompt"}, "local:alice")
	if err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{store: store, k8s: store.client}
	if err := p.cancelActiveTask(ctx, id, "cancelled: agent restarted by local:alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.client.CoreV1().ConfigMaps(store.namespace).Get(ctx, taskRequestName(id, rec.ID), metav1.GetOptions{}); err != nil {
		t.Fatalf("queued request was removed: %v", err)
	}
	got, err := p.TaskRecord(ctx, id, rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "Queued" {
		t.Fatalf("queued record = %#v", got)
	}
	if _, err := store.TaskOutput(ctx, id, rec.ID); !errors.Is(err, ErrTaskOutputNotFound) {
		t.Fatalf("queued task unexpectedly has output: %v", err)
	}
}

func TestCancelQueuedTasksRemovesPrompt(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	rec, err := store.CreateTaskRequest(ctx, id, TaskRequest{Instructions: "do not retain this prompt"}, "local:alice")
	if err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{store: store, k8s: store.client}
	if err := p.cancelQueuedTasks(ctx, id, "cancelled: agent deleted by local:alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.client.CoreV1().ConfigMaps(store.namespace).Get(ctx, taskRequestName(id, rec.ID), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("request object still present: %v", err)
	}
	got, err := p.TaskRecord(ctx, id, rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "Cancelled" || got.Reason != "cancelled: agent deleted by local:alice" {
		t.Fatalf("cancelled record = %#v", got)
	}
}

func TestTaskRecordIncludesRunningRequestBeforeStatusWrite(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	req, err := store.CreateTaskRequest(ctx, id, TaskRequest{Instructions: "  still running  ", Workdir: "/workspace/project", TimeoutSeconds: 90}, "local:alice")
	if err != nil {
		t.Fatal(err)
	}
	cm, err := store.client.CoreV1().ConfigMaps(store.namespace).Get(ctx, taskRequestName(id, req.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	started := time.Date(2026, 6, 7, 8, 9, 10, 0, time.UTC)
	if err := store.MarkTaskRunnerStarted(ctx, cm, "pod-uid", started); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{store: store, k8s: store.client}
	got, err := p.TaskRecord(ctx, id, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "Running" || got.StartedAt == nil || !got.StartedAt.Equal(started) || got.PodUID != "pod-uid" || got.Preview != "still running" || got.Workdir != "/workspace/project" || got.TimeoutSeconds != 90 {
		t.Fatalf("synthesized running record = %#v", got)
	}
	if err := store.UpdateStatus(ctx, id, func(st *v1alpha1.AgentInstanceStatus) {
		st.Tasks = append(st.Tasks, v1alpha1.AgentTaskRecord{ID: req.ID, Status: "Failed", Reason: "status record", Preview: "authoritative"})
	}); err != nil {
		t.Fatal(err)
	}
	records, err := p.TaskRecords(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, record := range records {
		if record.ID == req.ID {
			count++
			if record.Status != "Failed" || record.Reason != "status record" || record.Preview != "authoritative" {
				t.Fatalf("CR status not authoritative: %#v", record)
			}
		}
	}
	if count != 1 {
		t.Fatalf("task record count = %d, want 1: %#v", count, records)
	}
}

func TestTaskRecordIncludesCancelRequestedRunningAndMissingAnnotations(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	p := &Provisioner{store: store, k8s: store.client}
	runningReq, err := store.CreateTaskRequest(ctx, id, TaskRequest{Instructions: "running"}, "local:alice")
	if err != nil {
		t.Fatal(err)
	}
	cm, err := store.client.CoreV1().ConfigMaps(store.namespace).Get(ctx, taskRequestName(id, runningReq.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MarkTaskRunnerStarted(ctx, cm, "pod-uid", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	cm, err = store.client.CoreV1().ConfigMaps(store.namespace).Get(ctx, taskRequestName(id, runningReq.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cm.Labels[taskStateLabel] = "cancel-requested"
	if _, err := store.client.CoreV1().ConfigMaps(store.namespace).Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	got, err := p.TaskRecord(ctx, id, runningReq.ID)
	if err != nil || got.Status != "Running" || got.PodUID != "pod-uid" {
		t.Fatalf("cancel-requested active task = %#v, %v", got, err)
	}

	plainReq, err := store.CreateTaskRequest(ctx, id, TaskRequest{Instructions: "no annotations"}, "local:alice")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := store.client.CoreV1().ConfigMaps(store.namespace).Get(ctx, taskRequestName(id, plainReq.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	plain.Labels[taskStateLabel] = "running"
	if _, err := store.client.CoreV1().ConfigMaps(store.namespace).Update(ctx, plain, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	got, err = p.TaskRecord(ctx, id, plainReq.ID)
	if err != nil || got.Status != "Running" || got.StartedAt != nil || got.PodUID != "" {
		t.Fatalf("running task without annotations = %#v, %v", got, err)
	}
}

func TestTaskOutputStoreTailCapAndHistoryRotation(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	for i := 0; i < maxTaskHistory+1; i++ {
		taskID := fmt.Sprintf("%016x", i+1)
		now := time.Now().UTC()
		rec := TaskRecord{ID: taskID, Status: "Succeeded", CreatedAt: &now, CompletedAt: &now}
		if err := store.SaveTaskRecord(ctx, id, rec, strings.Repeat("x", maxTaskOutputBytes+10)); err != nil {
			t.Fatal(err)
		}
	}
	cr, err := store.GetCR(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(cr.Status.Tasks) != maxTaskHistory {
		t.Fatalf("task history length %d", len(cr.Status.Tasks))
	}
	if _, err := store.TaskOutput(ctx, id, "0000000000000001"); !errors.Is(err, ErrTaskOutputNotFound) {
		t.Fatalf("rotated output remains: %v", err)
	}
	output, err := store.TaskOutput(ctx, id, cr.Status.Tasks[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(output) != maxTaskOutputBytes {
		t.Fatalf("output cap = %d bytes", len(output))
	}
}

func TestTaskRunnerPreservesInstructionsAsSingleArgument(t *testing.T) {
	oldPrivateDir := taskPrivateDir
	root := t.TempDir()
	taskPrivateDir = func(string) string { return filepath.Join(root, "private") }
	defer func() { taskPrivateDir = oldPrivateDir }()
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"opencode", "claude", "codex", "timeout"} {
		body := "#!/bin/sh\nprintf '%s\\n' \"$#\" > \"$COUNT\"\nfor arg do case \"$arg\" in *body) printf '%s' \"$arg\" > \"$RESULT\";; esac; done\n"
		if agent == "opencode" {
			body = "#!/bin/sh\nprintf '%s\\n' \"$#\" > \"$COUNT\"\nfor arg do case \"$arg\" in *body) printf '%s' \"$arg\" > \"$RESULT\";; esac; done\nprintf '{\"type\":\"step_start\",\"sessionID\":\"ses_test1234567890abcdef\",\"part\":{\"type\":\"step-start\"}}\\n'\nprintf '{\"type\":\"text\",\"sessionID\":\"ses_test1234567890abcdef\",\"part\":{\"type\":\"text\",\"text\":\"mock\"}}\\n'\nprintf '{\"type\":\"step_finish\",\"sessionID\":\"ses_test1234567890abcdef\",\"part\":{\"type\":\"step-finish\",\"reason\":\"stop\"}}\\n'\n"
		}
		if agent == "codex" {
			body = "#!/bin/sh\necho 'session id: 12345678-1234-1234-1234-123456789abc' >&2\n" + strings.TrimPrefix(body, "#!/bin/sh\n")
		}
		if agent == "timeout" {
			body = "#!/bin/sh\nshift 3\nexec \"$@\"\n"
		}
		if err := os.WriteFile(filepath.Join(bin, agent), []byte(body), 0755); err != nil {
			t.Fatal(err)
		}
	}
	instructions := "-x test\n--foo test\n---\nname: x\n---\nbody"
	for _, agent := range []AgentType{AgentOpenCode, AgentClaude, AgentCodex} {
		id := "0123456789abcdef"
		script, err := taskRunnerScript(agent, id, filepath.Join(root, "work"), TaskRequest{Instructions: instructions, TimeoutSeconds: 60})
		if err != nil {
			t.Fatal(err)
		}
		private := taskPrivateDir(id)
		if err := os.MkdirAll(private, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(private, "instructions"), []byte(instructions), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(private, "runner.sh"), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		result := filepath.Join(root, string(agent)+".result")
		cmd := exec.Command("sh", filepath.Join(private, "runner.sh"))
		cmd.Dir = private
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "RESULT="+result, "COUNT="+filepath.Join(root, string(agent)+".count"))
		logFile, err := os.Create(filepath.Join(private, "out.log"))
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stdout, cmd.Stderr = logFile, logFile
		if err := cmd.Run(); err != nil {
			_ = logFile.Close()
			t.Fatalf("%s runner: %v", agent, err)
		}
		if err := logFile.Close(); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(result)
		if err != nil {
			t.Fatal(err)
		}
		count, err := os.ReadFile(filepath.Join(root, string(agent)+".count"))
		if err != nil {
			t.Fatal(err)
		}
		// argv after the program name: opencode run --auto --format json -- X (6),
		// claude -p --dangerously-skip-permissions --session-id ID -- X (6),
		// codex exec --dangerously-bypass-approvals-and-sandbox -- X (4).
		wantCount := "4\n"
		if agent == AgentOpenCode || agent == AgentClaude {
			wantCount = "6\n"
		}
		if string(count) != wantCount || string(got) != instructions {
			t.Errorf("%s argv count=%q instruction=%q", agent, count, got)
		}
		exitCode, err := os.ReadFile(filepath.Join(private, "exit.code"))
		if err != nil {
			t.Fatal(err)
		}
		if string(exitCode) != "0\n" {
			t.Errorf("%s exit.code = %q", agent, exitCode)
		}
		if agent == AgentCodex {
			sessionID, err := os.ReadFile(filepath.Join(private, "session.id"))
			if err != nil || strings.TrimSpace(string(sessionID)) != "12345678-1234-1234-1234-123456789abc" {
				t.Errorf("Codex session.id = %q, err=%v", sessionID, err)
			}
		}
	}
}

func TestTaskRunnerRejectsEmptyInstructions(t *testing.T) {
	script, err := taskRunnerScript(AgentOpenCode, "0123456789abcdef", "/workspace/tasks/0123456789abcdef", TaskRequest{TimeoutSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(script, `[ ! -s "$TASK_DIR/instructions" ]`) || !strings.Contains(script, "task setup: instructions file is empty") {
		t.Fatalf("runner has no empty-instructions guard:\n%s", script)
	}
}

type transferTaskExec struct {
	writes      int
	alwaysShort bool
	commands    [][]string
	launches    int
}

func (f *transferTaskExec) Run(_ context.Context, _ ShellTarget, command []string, stdin io.Reader) (string, error) {
	f.commands = append(f.commands, append([]string(nil), command...))
	if stdin == nil {
		joined := strings.Join(command, " ")
		if strings.Contains(joined, "realpath") {
			return "/workspace", nil
		}
		if strings.Contains(joined, "nohup setsid") {
			f.launches++
		}
		return "", nil
	}
	f.writes++
	data, _ := io.ReadAll(stdin)
	if f.alwaysShort || f.writes == 1 {
		return fmt.Sprint(len(data) - 1), nil
	}
	return fmt.Sprint(len(data)), nil
}

func TestWriteTaskFileRetriesShortTransfer(t *testing.T) {
	exec := &transferTaskExec{}
	p := &Provisioner{taskExecutor: exec}
	prefix := ShellTarget{}
	if err := p.writeTaskFile(context.Background(), prefix, "/private", "instructions", []byte("prompt")); err != nil {
		t.Fatal(err)
	}
	if exec.writes != 2 {
		t.Fatalf("write attempts = %d, want 2", exec.writes)
	}
	for _, cmd := range exec.commands {
		if !strings.Contains(strings.Join(cmd, " "), `chmod 700 "$1" && umask 077`) {
			t.Fatalf("task file write must keep the private dir at 0700: %q", cmd)
		}
	}
}

func TestWriteTaskFileFailsAfterShortTransferRetry(t *testing.T) {
	exec := &transferTaskExec{alwaysShort: true}
	p := &Provisioner{taskExecutor: exec}
	err := p.writeTaskFile(context.Background(), ShellTarget{}, "/private", "runner.sh", []byte("script"))
	if err == nil || !strings.Contains(err.Error(), "task setup: runner.sh transfer incomplete (got 5 of 6 bytes)") {
		t.Fatalf("transfer error = %v", err)
	}
	if exec.writes != 2 || len(exec.commands) != 2 {
		t.Fatalf("write attempts=%d commands=%d", exec.writes, len(exec.commands))
	}
}

func TestRunTaskDoesNotLaunchAfterRepeatedShortTransfer(t *testing.T) {
	oldPrivateDir := taskPrivateDir
	taskPrivateDir = func(string) string { return "/private" }
	defer func() { taskPrivateDir = oldPrivateDir }()
	exec := &transferTaskExec{alwaysShort: true}
	p := &Provisioner{taskExecutor: exec}
	_, err := p.runTask(context.Background(), ShellTarget{}, AgentOpenCode, storedTaskRequest{ID: "0123456789abcdef", Request: TaskRequest{Instructions: "prompt", TimeoutSeconds: 60}}, "pod")
	if err == nil || !strings.Contains(err.Error(), "instructions transfer incomplete (got 5 of 6 bytes)") {
		t.Fatalf("runTask error = %v", err)
	}
	if exec.launches != 0 {
		t.Fatalf("CLI launch count = %d, want 0", exec.launches)
	}
}

func TestTaskEntrypointEnvironmentAndFlagsMatchRunner(t *testing.T) {
	files := map[AgentType]string{AgentOpenCode: "opencode-entrypoint.sh", AgentClaude: "claude-entrypoint.sh", AgentCodex: "codex-entrypoint.sh"}
	for agent, file := range files {
		data, err := os.ReadFile(filepath.Join("..", "..", "charts", "agenthive-instance", "files", file))
		if err != nil {
			t.Fatal(err)
		}
		script := string(data)
		for _, line := range strings.Split(script, "\n") {
			if !strings.HasPrefix(line, "export ") {
				continue
			}
			name := strings.SplitN(strings.TrimPrefix(line, "export "), "=", 2)[0]
			if name != "LANG" && name != "LC_ALL" {
				t.Errorf("%s exports %s missing from task runner environment table", agent, name)
			}
		}
		cli, err := taskCLI(agent)
		if err != nil {
			t.Fatal(err)
		}
		args := make([]string, len(cli)-1)
		for i, arg := range cli[1:] {
			args[i] = strings.ReplaceAll(arg, `"$AGENTHIVE_INSTRUCTIONS"`, `"$AGENT_TASK_INSTRUCTIONS"`)
		}
		want := "exec " + strings.Join(append([]string{cli[0]}, args...), " ")
		found := false
		for _, line := range strings.Split(script, "\n") {
			if strings.TrimSpace(line) == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s task entrypoint command missing %q", agent, want)
		}
	}
}

func TestWorkChangedAllowsTaskNudgeOnly(t *testing.T) {
	old := &v1alpha1.AgentInstance{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{requestAnnotation: "same", taskNudgeAnnotation: "1"}}}
	new := old.DeepCopy()
	new.Annotations[taskNudgeAnnotation] = "2"
	if !workChanged().Update(event.UpdateEvent{ObjectOld: old, ObjectNew: new}) {
		t.Fatal("task nudge update was filtered")
	}
	new = old.DeepCopy()
	new.Annotations[requestAnnotation] = "changed"
	if !workChanged().Update(event.UpdateEvent{ObjectOld: old, ObjectNew: new}) {
		t.Fatal("request update was filtered")
	}
	new = old.DeepCopy()
	new.Annotations["unrelated"] = "change"
	if workChanged().Update(event.UpdateEvent{ObjectOld: old, ObjectNew: new}) {
		t.Fatal("unrelated annotation update was accepted")
	}
}

type failingTaskExec struct{}

func (failingTaskExec) Run(context.Context, ShellTarget, []string, io.Reader) (string, error) {
	return "", errors.New("exec unavailable")
}

type sessionCaptureTaskExec struct{}

func (sessionCaptureTaskExec) Run(_ context.Context, _ ShellTarget, command []string, _ io.Reader) (string, error) {
	if len(command) > 0 && command[0] == "cat" {
		return "11111111-2222-4333-8444-555555555555\n", nil
	}
	if len(command) > 0 && command[0] == "tail" {
		return "readable output\n", nil
	}
	return "", nil
}

func TestFinishTaskPersistsSessionSidecarIntoStatus(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	p := &Provisioner{store: store, taskExecutor: sessionCaptureTaskExec{}}
	now := time.Now().UTC()
	record := TaskRecord{ID: "0123456789abcdef", Status: "Running", CreatedAt: &now, Workdir: "/workspace/tasks/original"}
	if err := p.finishTask(ctx, id, record, "Succeeded", "", ShellTarget{}); err != nil {
		t.Fatal(err)
	}
	got, err := p.TaskRecord(ctx, id, record.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.SessionID != "11111111-2222-4333-8444-555555555555" || got.Status != "Succeeded" {
		t.Fatalf("finished task = %#v", got)
	}
	output, err := store.TaskOutput(ctx, id, record.ID)
	if err != nil || output != "readable output\n" {
		t.Fatalf("task output = %q, err=%v", output, err)
	}
}

func TestCancelActiveTaskBestEffortPreservesStartTime(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	req, err := store.CreateTaskRequest(ctx, id, TaskRequest{Instructions: "run"}, "local:alice")
	if err != nil {
		t.Fatal(err)
	}
	cm, err := store.client.CoreV1().ConfigMaps(store.namespace).Get(ctx, taskRequestName(id, req.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cm.Labels[taskStateLabel] = "running"
	if _, err := store.client.CoreV1().ConfigMaps(store.namespace).Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	started := metav1.NewTime(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	if err := store.UpdateStatus(ctx, id, func(st *v1alpha1.AgentInstanceStatus) {
		st.Tasks = []v1alpha1.AgentTaskRecord{{ID: req.ID, Status: "Running", CreatedAt: metaTime(*req.CreatedAt), StartedAt: &started, Preview: "run", Workdir: req.Workdir}}
		setActiveTaskSummary(st)
	}); err != nil {
		t.Fatal(err)
	}
	spec, err := store.GetByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	store.client.CoreV1().Pods(spec.Namespace).Create(ctx, &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: spec.podName()}, Status: corev1.PodStatus{Phase: corev1.PodRunning}}, metav1.CreateOptions{})
	p := &Provisioner{store: store, k8s: store.client, taskExecutor: failingTaskExec{}}
	if err := p.cancelActiveTask(ctx, id, "cancelled: restart"); err != nil {
		t.Fatalf("best effort cancel returned error: %v", err)
	}
	got, err := p.TaskRecord(ctx, id, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "Cancelled" {
		t.Fatalf("status = %q", got.Status)
	}
	if got.StartedAt == nil || !got.StartedAt.Equal(started.Time) {
		t.Fatalf("startedAt = %v, want %v", got.StartedAt, started)
	}
}

func TestOpenCodeJSONProjection(t *testing.T) {
	samples := []struct {
		name    string
		events  string
		wantOut string
		wantSID string
	}{
		{
			name: "basic text event",
			events: `{"type":"step_start","sessionID":"ses_abc123","part":{"type":"step-start"}}
{"type":"text","sessionID":"ses_abc123","part":{"type":"text","text":"Hello world"}}
{"type":"step_finish","sessionID":"ses_abc123","part":{"type":"step-finish","reason":"stop"}}
`,
			wantOut: "Hello world\n",
			wantSID: "ses_abc123",
		},
		{
			name: "no json leak",
			events: `{"type":"step_start","sessionID":"ses_leaktest","part":{"type":"step-start","id":"prt_123","messageID":"msg_456","snapshot":"abc"}}
{"type":"text","sessionID":"ses_leaktest","part":{"type":"text","text":"OK","time":{"start":1,"end":2}}}
{"type":"step_finish","sessionID":"ses_leaktest","part":{"type":"step-finish","reason":"stop","tokens":{"total":100,"input":99,"output":1}}}
`,
			wantOut: "OK\n",
			wantSID: "ses_leaktest",
		},
	}
	for _, tc := range samples {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			script := `#!/bin/sh
TASK_DIR='` + root + `'
oc_proj() {
  while IFS= read -r line; do
    if [ ! -s "$TASK_DIR/session.id" ]; then
      case "$line" in *'"sessionID"'*) printf '%s\n' "$(printf '%s' "$line" | sed 's/.*"sessionID":"\([^"]*\)".*/\1/')" > "$TASK_DIR/session.id";; esac
    fi
    case "$line" in
      *'"type":"text"'*)
        printf '%s\n' "$(printf '%s' "$line" | sed 's/.*"text":"\([^"]*\)".*/\1/')";;
    esac
  done
}
printf '%s' '` + tc.events + `' > "$TASK_DIR/events.jsonl"; rc=0; cat "$TASK_DIR/events.jsonl" | oc_proj > "$TASK_DIR/out.log"; finish "$rc"
finish() { rc=$1; printf '%s\n' "$rc" > "$TASK_DIR/exit.code"; }
`
			if err := os.WriteFile(filepath.Join(root, "runner.sh"), []byte(script), 0755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", filepath.Join(root, "runner.sh"))
			cmd.Dir = root
			if err := cmd.Run(); err != nil {
				t.Fatalf("runner: %v", err)
			}
			out, err := os.ReadFile(filepath.Join(root, "out.log"))
			if err != nil {
				t.Fatal(err)
			}
			if string(out) != tc.wantOut {
				t.Errorf("output = %q, want %q", out, tc.wantOut)
			}
			sid, err := os.ReadFile(filepath.Join(root, "session.id"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(string(sid)) != tc.wantSID {
				t.Errorf("session.id = %q, want %q", sid, tc.wantSID)
			}
			// Verify no JSON in output
			if strings.Contains(string(out), `"type"`) {
				t.Error("output contains JSON")
			}
		})
	}
}

func TestOpenCodeContinuationChain(t *testing.T) {
	id := "01234567-89ab-4cde-8fab-0123456789ab"
	// New task (no session ID, no continuation)
	newScript, err := taskRunnerScript(AgentOpenCode, "aaaaaaaaaaaaaaaa", "/workspace/tasks/aaaaaaaaaaaaaaaa", TaskRequest{Instructions: "task A", TimeoutSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(newScript, "opencode run --auto --format json -- \"$AGENTHIVE_INSTRUCTIONS\"") {
		t.Errorf("new opencode task missing expected command:\n%s", newScript)
	}
	if strings.Contains(newScript, "--session") {
		t.Error("new opencode task should not have --session")
	}
	// Continuation task
	contScript, err := taskRunnerScript(AgentOpenCode, "bbbbbbbbbbbbbbbb", "/workspace/tasks/continuation", TaskRequest{Instructions: "task B", TimeoutSeconds: 60, ContinueTask: "parent-task", sessionID: id})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(contScript, "--session '"+id+"'") {
		t.Errorf("continuation opencode task missing --session:\n%s", contScript)
	}
	if !strings.Contains(contScript, "session.id") {
		t.Error("continuation opencode task should write session.id")
	}
}

func TestOpenCodeTaskCLIFor(t *testing.T) {
	// New session
	cli, err := taskCLIFor(AgentOpenCode, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(cli, " "), "opencode run --auto --format json --") {
		t.Errorf("new opencode CLI = %v", cli)
	}
	// Continuation
	cli, err = taskCLIFor(AgentOpenCode, "ses_test123", true)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(cli, " ")
	if !strings.Contains(got, "--session 'ses_test123'") {
		t.Errorf("continue opencode CLI = %v", cli)
	}
}
