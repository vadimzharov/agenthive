package instances

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestTaskRunnerCLIAndEnvironmentParity(t *testing.T) {
	cases := []struct {
		agent   AgentType
		command string
	}{
		{AgentOpenCode, "opencode run $AGENTHIVE_INSTRUCTIONS --auto"},
		{AgentClaude, "claude -p $AGENTHIVE_INSTRUCTIONS --dangerously-skip-permissions"},
		{AgentCodex, "codex exec $AGENTHIVE_INSTRUCTIONS --dangerously-bypass-approvals-and-sandbox"},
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

func TestTaskMonitorChecksProcessGroupAndRunnerPath(t *testing.T) {
	monitor := taskMonitorScript("0123456789abcdef")
	for _, want := range []string{"kill -0 -- \"-$p\"", "/proc/$p/cmdline", "runner.sh", "printf 'RUN %s %s %s"} {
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
