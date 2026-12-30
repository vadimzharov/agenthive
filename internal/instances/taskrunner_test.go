package instances

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
)

func TestTaskExitReason(t *testing.T) {
	for code, want := range map[int]string{0: "", 124: "timed out", 143: "timed out", 125: "task setup failed", 1: ""} {
		if got := taskExitReason(code); got != want {
			t.Errorf("taskExitReason(%d) = %q, want %q", code, got, want)
		}
	}
}

func TestTaskFollowScriptDrainsGrowingLogExactlyOnce(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "out.log")
	pidPath := filepath.Join(dir, "follow.0123456789abcdef.pid")
	if err := os.WriteFile(logPath, []byte("first\n"), 0600); err != nil {
		t.Fatal(err)
	}
	script := taskFollowScriptAt(dir, "0123456789abcdef")
	cmd := exec.Command("sh", "-c", script, "follow-0123456789abcdef")
	var output bytes.Buffer
	cmd.Stdout = &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(pidPath); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("follower did not create its pid file")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := os.WriteFile(logPath, []byte("first\nsecond\n"), 0600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1200 * time.Millisecond)
	if err := os.WriteFile(logPath, []byte("first\nsecond\nthird\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "exit.code"), []byte("0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("wrapper failed: %v", err)
	}
	if got, want := output.String(), "first\nsecond\nthird\n"; got != want {
		t.Fatalf("follow output = %q, want %q", got, want)
	}
	if _, err := os.Stat(pidPath); !os.IsNotExist(err) {
		t.Fatalf("pid file still exists: %v", err)
	}
}

// A line the writer has only half flushed must not be printed early and then
// skipped; a final line without a newline is still sent once the task ends.
func TestTaskFollowScriptWaitsForCompleteLines(t *testing.T) {
	dir := t.TempDir()
	marker := "00112233445566aa"
	logPath := filepath.Join(dir, "out.log")
	if err := os.WriteFile(logPath, []byte("first\nsec"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", taskFollowScriptAt(dir, marker), "follow-"+marker)
	var output bytes.Buffer
	cmd.Stdout = &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	time.Sleep(1500 * time.Millisecond)
	if err := os.WriteFile(logPath, []byte("first\nsecond\nthi"), 0600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(dir, "exit.code"), []byte("0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("wrapper failed: %v", err)
	}
	if got, want := output.String(), "first\nsecond\nthi\n"; got != want {
		t.Fatalf("follow output = %q, want %q", got, want)
	}
}

func TestTaskFollowCleanupKillsOnlyMarkedProcess(t *testing.T) {
	dir := t.TempDir()
	marker := "0123456789abcdef"
	pidPath := filepath.Join(dir, "follow."+marker+".pid")
	cmd := exec.Command("sh", "-c", "while :; do sleep 1; done", "follow-"+marker)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	if err := os.WriteFile(pidPath, []byte(fmt.Sprintf("%d\n", cmd.Process.Pid)), 0600); err != nil {
		t.Fatal(err)
	}
	kill := exec.Command("sh", "-c", taskFollowCleanupScript(), "cleanup", pidPath, marker)
	if out, err := kill.CombinedOutput(); err != nil {
		t.Fatalf("cleanup failed: %v: %s", err, out)
	}
	deadline := time.Now().Add(2 * time.Second)
	for cmd.Process.Signal(nil) == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if cmd.Process.Signal(nil) == nil {
		t.Fatal("marked follower is still alive")
	}
	if _, err := os.Stat(pidPath); !os.IsNotExist(err) {
		t.Fatalf("pid file still exists: %v", err)
	}
}

func TestTaskFollowCancellationKillsRecordedChildren(t *testing.T) {
	dir := t.TempDir()
	marker := "fedcba9876543210"
	pidPath := filepath.Join(dir, "follow."+marker+".pid")
	if err := os.WriteFile(filepath.Join(dir, "out.log"), []byte("waiting\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", taskFollowScriptAt(dir, marker), "follow-"+marker)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	var pids []int
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(pidPath)
		if err == nil {
			fields := strings.Fields(string(data))
			if len(fields) >= 2 {
				for _, field := range fields {
					pid, parseErr := strconv.Atoi(field)
					if parseErr == nil {
						pids = append(pids, pid)
					}
				}
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(pids) < 2 {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("follower did not record its child PIDs: %v", pids)
	}
	cleanup := exec.Command("sh", "-c", taskFollowCleanupScript(), "cleanup", pidPath, marker)
	if out, err := cleanup.CombinedOutput(); err != nil {
		_ = cmd.Wait()
		t.Fatalf("cleanup failed: %v: %s", err, out)
	}
	_ = cmd.Wait()
	for _, pid := range pids {
		proc, err := os.FindProcess(pid)
		if err == nil && proc.Signal(nil) == nil {
			t.Errorf("recorded follower process %d is still alive", pid)
		}
	}
	if _, err := os.Stat(pidPath); !os.IsNotExist(err) {
		t.Fatalf("pid file still exists: %v", err)
	}
}

func TestTaskRunnerCLIAndEnvironmentParity(t *testing.T) {
	cases := []struct {
		agent   AgentType
		command string
	}{
		{AgentOpenCode, `opencode run --auto --format json -- "$AGENTHIVE_INSTRUCTIONS"`},
		{AgentClaude, `claude -p --dangerously-skip-permissions --output-format stream-json --verbose --session-id '01234567-89ab-4cde-8fab-0123456789ab' -- "$AGENTHIVE_INSTRUCTIONS"`},
		{AgentCodex, `codex exec --dangerously-bypass-approvals-and-sandbox -- "$AGENTHIVE_INSTRUCTIONS"`},
	}
	for _, tc := range cases {
		script, err := taskRunnerScript(tc.agent, "0123456789abcdef", "/workspace/tasks/0123456789abcdef", TaskRequest{Instructions: "prompt stays in file", TimeoutSeconds: 3600, sessionID: "01234567-89ab-4cde-8fab-0123456789ab"})
		if err != nil {
			t.Fatalf("%s script: %v", tc.agent, err)
		}
		if !strings.Contains(script, tc.command) {
			t.Errorf("%s argv drift: %q", tc.agent, script)
		}
		if strings.Contains(script, "events.jsonl") {
			t.Errorf("%s runner must not retain raw CLI events", tc.agent)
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

func TestTaskRunnersIncludeRunEndSupport(t *testing.T) {
	for _, agent := range []AgentType{AgentOpenCode, AgentClaude, AgentCodex} {
		script, err := taskRunnerScript(agent, "0123456789abcdef", "/workspace/tasks/work", TaskRequest{Instructions: "run", TimeoutSeconds: 60})
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"/opt/agenthive/cli/ah", "run ended --check", "run-ended-supported", "timeout -k 1s 14s", "run ended '0123456789abcdef'", "exit.code"} {
			if !strings.Contains(script, want) {
				t.Errorf("%s runner missing %q", agent, want)
			}
		}
	}
	spec := agentSpecFor(AgentOpenCode)
	script, err := taskAutoContinueRunnerScript(AgentOpenCode, "0123456789abcdef", "/workspace/tasks/work", TaskRequest{Instructions: "run", TimeoutSeconds: 60, AutoContinue: &TaskAutoContinueRequest{MaxRounds: 2}}, spec)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(script, "report_run_ended") < 2 {
		t.Fatalf("autoContinue runner does not report between rounds and on finish")
	}
}

func TestChatTaskRunnerHasChatIdentityAndTitle(t *testing.T) {
	for _, agent := range []AgentType{AgentOpenCode, AgentClaude, AgentCodex} {
		script, err := taskRunnerScript(agent, "0123456789abcdef", "/workspace", TaskRequest{Instructions: "owner message", TimeoutSeconds: 60, sessionID: "01234567-89ab-4cde-8fab-0123456789ab", OpenCodeTitle: "Chat message", Kind: "chat"})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(script, "export AGENTHIVE_TASK_ID='0123456789abcdef'") || !strings.Contains(script, "CHAT_SESSION_ID='01234567-89ab-4cde-8fab-0123456789ab'") || !strings.Contains(script, `[ "$rc" -eq 0 ]`) || strings.Contains(script, "owner message") {
			t.Errorf("%s chat runner identity or prompt boundary is wrong", agent)
		}
		if agent == AgentOpenCode && (!strings.Contains(script, "--title") || !strings.Contains(script, "Chat message")) {
			t.Errorf("%s chat runner title missing", agent)
		}
	}
}

func TestChatRunSessionContinuationUsesResumeCommand(t *testing.T) {
	piSeed, ok := agentseeds.CanonicalSeed("pi")
	if !ok {
		t.Fatal("pi seed is not registered")
	}
	cases := []struct {
		name string
		spec *v1alpha1.AgentDefinitionSpec
	}{{"opencode", agentSpecFor(AgentOpenCode)}, {"claude", agentSpecFor(AgentClaude)}, {"codex", agentSpecFor(AgentCodex)}, {"pi", &piSeed.Spec}}
	for _, tc := range cases {
		spec := tc.spec
		args, err := taskCommand(spec, "session-123", true)
		if err != nil {
			t.Fatalf("%s continuation command: %v", tc.name, err)
		}
		if tc.name == "codex" && !strings.Contains(strings.Join(args, " "), "exec resume session-123") {
			t.Errorf("%s did not resume the stored chat session: %v", tc.name, args)
		}
		if !continuingRequest(TaskRequest{Kind: "chat", ContinueSession: true}) {
			t.Errorf("%s chat continuation not detected", tc.name)
		}
	}
}

func TestRunEndSupportShellModes(t *testing.T) {
	for _, agent := range []AgentType{AgentOpenCode, AgentClaude, AgentCodex} {
		for _, mode := range []string{"missing", "old", "fine", "failing", "hanging"} {
			t.Run(string(agent)+"/"+mode, func(t *testing.T) {
				root := t.TempDir()
				bin := filepath.Join(root, "bin")
				if err := os.Mkdir(bin, 0700); err != nil {
					t.Fatal(err)
				}
				timeoutPath, err := exec.LookPath("timeout")
				if err != nil {
					t.Skip("timeout is required for bounded run-end checks")
				}
				if err := os.Symlink(timeoutPath, filepath.Join(bin, "timeout")); err != nil {
					t.Fatal(err)
				}
				mvPath, err := exec.LookPath("mv")
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(mvPath, filepath.Join(bin, "mv")); err != nil {
					t.Fatal(err)
				}
				private := filepath.Join(root, "private")
				if err := os.Mkdir(private, 0700); err != nil {
					t.Fatal(err)
				}
				reportPath := filepath.Join(root, "reports")
				if mode != "missing" {
					ah := "#!/bin/sh\nmode='" + mode + "'\nif [ \"$3\" = --check ]; then case \"$mode\" in old) exit 2;; hanging) /bin/sleep 5;; esac; exit 0; fi\nprintf '%s\\n' \"$3\" >> \"$AH_REPORT\"\n[ \"$mode\" != failing ]\n"
					if err := os.WriteFile(filepath.Join(bin, "ah"), []byte(ah), 0700); err != nil {
						t.Fatal(err)
					}
				}
				script := "TASK_DIR='" + private + "'\nexport TASK_DIR\n" + taskRunEndSupport("0123456789abcdef") + "printf '7\\n' > \"$TASK_DIR/exit.tmp\"; mv \"$TASK_DIR/exit.tmp\" \"$TASK_DIR/exit.code\"; report_run_ended\n"
				ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, "/bin/sh", "-c", script)
				cmd.Env = []string{"PATH=" + bin, "AH_REPORT=" + reportPath}
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("run-end support failed: %v: %s", err, out)
				}
				if _, err := os.Stat(filepath.Join(private, "exit.code")); err != nil {
					t.Fatalf("runner exit file missing: %v; script=%s", err, script)
				}
				_, markerErr := os.Stat(filepath.Join(private, "run-ended-supported"))
				wantMarker := mode == "fine" || mode == "failing"
				if gotMarker := markerErr == nil; gotMarker != wantMarker {
					t.Fatalf("support marker = %v, want %v", gotMarker, wantMarker)
				}
				_, reportErr := os.Stat(reportPath)
				if gotReport := reportErr == nil; gotReport != wantMarker {
					t.Fatalf("report was written = %v, want %v", gotReport, wantMarker)
				}
				code, err := os.ReadFile(filepath.Join(private, "exit.code"))
				if err != nil || string(code) != "7\n" {
					t.Fatalf("task exit code = %q, err=%v", code, err)
				}
			})
		}
	}
}

func TestTaskRunnerAddsOpenCodeTitleOnlyWhenRequested(t *testing.T) {
	req := TaskRequest{Instructions: "prompt stays in file", TimeoutSeconds: 60, OpenCodeTitle: "AgentHive helper question"}
	script, err := taskRunnerScript(AgentOpenCode, "0123456789abcdef", "/workspace/tasks/work", req)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(script, `opencode run --auto --format json --title "AgentHive helper question" -- "$AGENTHIVE_INSTRUCTIONS"`) {
		for _, line := range strings.Split(script, "\n") {
			if strings.Contains(line, "opencode run") {
				t.Fatalf("OpenCode command: %s", line)
			}
		}
		t.Fatal("OpenCode command missing")
	}
	other, err := taskRunnerScript(AgentCodex, "0123456789abcdef", "/workspace/tasks/work", req)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(other, "AgentHive helper question") {
		t.Fatal("helper title was added to a non-OpenCode command")
	}
}

func TestTaskContinuationCLIAndSessionCapture(t *testing.T) {
	id := "01234567-89ab-4cde-8fab-0123456789ab"
	for _, tc := range []struct {
		agent     AgentType
		continued bool
		want      []string
	}{{AgentClaude, false, []string{"claude -p --dangerously-skip-permissions --output-format stream-json --verbose --session-id '" + id + "' -- \"$AGENTHIVE_INSTRUCTIONS\"", "session.id"}},
		{AgentClaude, true, []string{"claude -p --dangerously-skip-permissions --output-format stream-json --verbose --resume '" + id + "' -- \"$AGENTHIVE_INSTRUCTIONS\"", "session.id"}},
		{AgentCodex, false, []string{"codex exec --dangerously-bypass-approvals-and-sandbox -- \"$AGENTHIVE_INSTRUCTIONS\"", "session id: ([0-9a-f-]+)"}},
		{AgentCodex, true, []string{"codex exec resume '" + id + "' --dangerously-bypass-approvals-and-sandbox -- \"$AGENTHIVE_INSTRUCTIONS\"", "session.id"}},
		{AgentOpenCode, false, []string{"opencode run --auto --format json -- \"$AGENTHIVE_INSTRUCTIONS\"", "| awk -v sidfile="}},
		{AgentOpenCode, true, []string{"opencode run --auto --format json --session '" + id + "' -- \"$AGENTHIVE_INSTRUCTIONS\"", "session.id"}}} {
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

func TestTaskPruneScriptKeepsNewestRunningAndCurrentAndDoesNotFollowSymlinks(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	for i := 0; i < 25; i++ {
		id := fmt.Sprintf("%016x", i+1)
		dir := filepath.Join(root, id)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if i != 0 { // The oldest folder is the still-running task.
			if err := os.WriteFile(filepath.Join(dir, "exit.code"), []byte("0"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chtimes(dir, now.Add(-26*time.Second+time.Duration(i)*time.Second), now.Add(-26*time.Second+time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	current := "ffffffffffffffff"
	if err := os.Mkdir(filepath.Join(root, current), 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "sentinel")
	if err := os.WriteFile(outside, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(root, "eeeeeeeeeeeeeeee")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", taskPruneScript, "sh", root, current, fmt.Sprint(maxTaskHistory), "3600")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("prune script: %v: %s", err, output)
	}
	for i := 0; i < 25; i++ {
		id := fmt.Sprintf("%016x", i+1)
		_, err := os.Stat(filepath.Join(root, id))
		wantPresent := i == 0 || i >= 6
		if (err == nil) != wantPresent {
			t.Errorf("folder %s present=%v, want %v (err=%v)", id, err == nil, wantPresent, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, current)); err != nil {
		t.Errorf("current folder removed: %v", err)
	}
	if got, err := os.ReadFile(outside); err != nil || string(got) != "keep" {
		t.Errorf("symlink target changed: content=%q err=%v", got, err)
	}
	if info, err := os.Lstat(filepath.Join(root, "eeeeeeeeeeeeeeee")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("task-looking symlink changed: info=%v err=%v", info, err)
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
	for _, want := range []string{"kill -0 -\"$p\"", "/proc/$p/cmdline", "runner.sh", "children", "run-ended-supported", "printf 'RUN %s %s %s %s", "printf 'AUTO %s %s\\n'", "autoContinue.stopReason"} {
		if !strings.Contains(monitor, want) {
			t.Errorf("monitor missing %q: %s", want, monitor)
		}
	}
}

func TestTaskMonitorPollIntervalFollowsRunReportMarker(t *testing.T) {
	if got := taskMonitorRequeue([]string{"RUN", "1", "1", "1", "1"}); got != time.Minute {
		t.Fatalf("reportable interval = %s, want one minute", got)
	}
	if got := taskMonitorRequeue([]string{"RUN", "1", "1", "1", "0"}); got != 5*time.Second {
		t.Fatalf("legacy interval = %s, want five seconds", got)
	}
	if got := taskMonitorRequeue([]string{"LOST"}); got != 5*time.Second {
		t.Fatalf("lost run interval = %s, want five seconds", got)
	}
}

func TestTaskMonitorReportsRoundAndStopReasonOnOneLine(t *testing.T) {
	dir := t.TempDir()
	script := strings.Replace(taskMonitorScript("0123456789abcdef"), shellQuote(taskPrivateDir("0123456789abcdef")), shellQuote(dir), 1)
	if err := os.WriteFile(filepath.Join(dir, "autoContinue.round"), []byte("3\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, reason := range []string{"handoff", "failed", "cancelled", "max-rounds", "no-changes", "no-session"} {
		if err := os.WriteFile(filepath.Join(dir, "autoContinue.stopReason"), []byte(reason+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("sh", "-c", script).CombinedOutput()
		if err != nil {
			t.Fatalf("monitor for %s: %v: %s", reason, err, out)
		}
		if !strings.Contains(string(out), "AUTO 3 "+reason+"\n") {
			t.Fatalf("monitor output for %s is not a single AUTO line: %q", reason, out)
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
		rec := TaskRecord{ID: taskID, Status: "Succeeded", CreatedAt: &now, CompletedAt: &now,
			Handoff:     &TaskHandoffSummary{State: TaskHandoffSubmitted, Outcome: TaskHandoffCompleted},
			HandoffBody: "# result", HandoffDetail: &TaskHandoff{State: TaskHandoffSubmitted, Outcome: TaskHandoffCompleted, Artifacts: []string{}, SizeBytes: 8}}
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
	if _, err := store.client.CoreV1().ConfigMaps(store.namespace).Get(ctx, taskOutputRecordName(id, "0000000000000001"), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("rotated handoff ConfigMap remains: %v", err)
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
	ah := "#!/bin/sh\nif [ \"$3\" = --check ]; then exit 0; fi\nprintf '%s %s %s\\n' \"$1\" \"$2\" \"$3\" >> \"$AH_REPORT\"\n"
	if err := os.WriteFile(filepath.Join(bin, "ah"), []byte(ah), 0755); err != nil {
		t.Fatal(err)
	}
	instructions := "-x test\n--foo test\n---\nname: x\n---\nbody"
	for _, agent := range []AgentType{AgentOpenCode, AgentClaude, AgentCodex} {
		id := "0123456789abcdef"
		script, err := taskRunnerScript(agent, id, filepath.Join(root, "work"), TaskRequest{Instructions: instructions, TimeoutSeconds: 60, sessionID: "01234567-89ab-4cde-8fab-0123456789ab"})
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
		cmd.Env = append(cmd.Env, "AH_REPORT="+filepath.Join(root, string(agent)+".reported"))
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
		report, err := os.ReadFile(filepath.Join(root, string(agent)+".reported"))
		if err != nil || string(report) != "run ended 0123456789abcdef\n" {
			t.Errorf("%s run-end report = %q, err=%v", agent, report, err)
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
		// claude -p --dangerously-skip-permissions --output-format stream-json --verbose --session-id ID -- X (9),
		// codex exec --dangerously-bypass-approvals-and-sandbox -- X (4).
		wantCount := "4\n"
		if agent == AgentOpenCode {
			wantCount = "6\n"
		} else if agent == AgentClaude {
			wantCount = "9\n"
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
	_, err := p.runTask(context.Background(), "bcdfghjklmnp", ShellTarget{}, AgentOpenCode, storedTaskRequest{ID: "0123456789abcdef", Request: TaskRequest{Instructions: "prompt", TimeoutSeconds: 60}}, "pod")
	if err == nil || !strings.Contains(err.Error(), "instructions transfer incomplete") {
		t.Fatalf("runTask error = %v", err)
	}
	if exec.launches != 0 {
		t.Fatalf("CLI launch count = %d, want 0", exec.launches)
	}
}

func TestTaskEntrypointEnvironmentAndFlagsMatchRunner(t *testing.T) {
	unquote := func(s string) string { return strings.ReplaceAll(s, `"`, "") }
	for _, agent := range []AgentType{AgentOpenCode, AgentClaude, AgentCodex} {
		files := renderedEntrypointFiles(t, agent, "task")
		// Exports in the shared entrypoint and the definition's setup must be
		// in the task runner's environment table too.
		for _, script := range []string{files["agent-entrypoint.sh"], files["setup.sh"]} {
			for _, line := range strings.Split(script, "\n") {
				if !strings.HasPrefix(line, "export ") {
					continue
				}
				name := strings.SplitN(strings.TrimPrefix(line, "export "), "=", 2)[0]
				if name != "LANG" && name != "LC_ALL" && name != "AGENTHIVE_ENTRYPOINT_DIR" {
					t.Errorf("%s exports %s missing from task runner environment table", agent, name)
				}
			}
		}
		definition := agentSpecFor(agent)
		if agent == AgentClaude {
			commands := strings.ReplaceAll(files["agent-commands.sh"], `"`, "")
			for _, marker := range []string{
				"claude -p --dangerously-skip-permissions --output-format stream-json --verbose -- $AGENT_TASK_INSTRUCTIONS",
				"node -e", "2>&1 || rc=$?", "wait $child || rc=$?", "cat $tdir/cli.rc", "AGENTHIVE-HANDOFF-BEGIN", "exit $rc",
			} {
				if !strings.Contains(commands, marker) {
					t.Errorf("rendered Claude task command missing %q:\n%s", marker, files["agent-commands.sh"])
				}
			}
			// The outputProjector path wraps the CLI in setsid + tee.
			if !strings.Contains(commands, "setsid") || !strings.Contains(commands, "tee -a") {
				t.Errorf("Claude task command missing setsid/tee:\n%s", files["agent-commands.sh"])
			}
			continue
		}
		cli := append(append([]string(nil), definition.Task.Command...), "--", `"$AGENTHIVE_INSTRUCTIONS"`)
		args := make([]string, len(cli)-1)
		for i, arg := range cli[1:] {
			args[i] = strings.ReplaceAll(arg, `"$AGENTHIVE_INSTRUCTIONS"`, `"$AGENT_TASK_INSTRUCTIONS"`)
		}
		want := unquote(strings.Join(append([]string{cli[0]}, args...), " "))
		commands := files["agent-commands.sh"]
		found := false
		for _, line := range strings.Split(commands, "\n") {
			if strings.Contains(unquote(strings.TrimSpace(line)), want) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s agent_task command differs from the task runner's %q:\n%s", agent, want, commands)
		}
		if strings.Contains(files["agent-commands.sh"], "exec "+cli[0]) {
			t.Errorf("%s agent_task still execs the CLI", agent)
		}
	}
}

func TestTaskNudgeWakesOnlyAgentRunController(t *testing.T) {
	old := &v1alpha1.AgentInstance{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{requestAnnotation: "same", taskNudgeAnnotation: "1"}}}
	new := old.DeepCopy()
	new.Annotations[taskNudgeAnnotation] = "2"
	if workChanged().Update(event.UpdateEvent{ObjectOld: old, ObjectNew: new}) {
		t.Fatal("task nudge woke the agentinstance controller")
	}
	if !taskWorkChanged().Update(event.UpdateEvent{ObjectOld: old, ObjectNew: new}) {
		t.Fatal("task nudge did not wake the agentrun controller")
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

func TestCancelTaskSerializesWithRunReconciliation(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	record, err := store.CreateTaskRequest(ctx, id, TaskRequest{Instructions: "cancel me", TimeoutSeconds: 60}, "local:alice")
	if err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{store: store, k8s: store.client}
	release, err := p.lockAgentTaskState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, cancelErr := p.CancelTask(ctx, id, record.ID)
		done <- cancelErr
	}()
	select {
	case err := <-done:
		release()
		t.Fatalf("cancel bypassed the task-state lock: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancel did not resume after run reconciliation released the lock")
	}
	cm, err := store.client.CoreV1().ConfigMaps(store.namespace).Get(ctx, taskRequestName(id, record.ID), metav1.GetOptions{})
	if err != nil || cm.Labels[taskStateLabel] != "cancel-requested" {
		t.Fatalf("cancel state = %v, err=%v", cm, err)
	}

	controllerRelease, ok := p.tryAgentReconcileLock(id)
	if !ok {
		t.Fatal("could not hold simulated slow-apply controller lock")
	}
	defer controllerRelease()
	if _, err := p.CancelTask(ctx, id, record.ID); err != nil {
		t.Fatalf("cancel waited for the controller lock: %v", err)
	}
}

type failingTaskExec struct{}

func (failingTaskExec) Run(context.Context, ShellTarget, []string, io.Reader) (string, error) {
	return "", errors.New("exec unavailable")
}

type sessionCaptureTaskExec struct{}

func (sessionCaptureTaskExec) Run(_ context.Context, _ ShellTarget, command []string, _ io.Reader) (string, error) {
	if len(command) > 0 && command[0] == "sh" {
		return "11111111-2222-4333-8444-555555555555\n\x1eSESSION\nreadable output\n", nil
	}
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
	if got.SessionID != "11111111-2222-4333-8444-555555555555" || !got.Continuable || got.Status != "Succeeded" {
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
	if _, err := exec.LookPath("awk"); err != nil {
		t.Skip("awk not available")
	}
	samples := []struct {
		name    string
		events  string
		presid  string
		wantOut string
		wantSID string
	}{
		{
			name: "text events, no json leak",
			events: `{"type":"step_start","sessionID":"ses_leaktest","part":{"type":"step-start","id":"prt_123","messageID":"msg_456","snapshot":"abc"}}
{"type":"text","sessionID":"ses_leaktest","part":{"type":"text","text":"OK","time":{"start":1,"end":2}}}
{"type":"step_finish","sessionID":"ses_leaktest","part":{"type":"step-finish","reason":"stop","tokens":{"total":100,"input":99,"output":1}}}
`,
			wantOut: "OK\n",
			wantSID: "ses_leaktest",
		},
		{
			name:    "escapes: quotes, newlines, backslashes, control chars, unicode",
			events:  `{"type":"text","sessionID":"ses_esc","part":{"type":"text","text":"say \"hi\"\nline 2\ttab C:\\dir \u0041 é \"text\":\"x\""}}` + "\n",
			wantOut: "say \"hi\"\nline 2\ttab C:\\dir A é \"text\":\"x\"\n",
			wantSID: "ses_esc",
		},
		{
			name: "stderr lines and error events stay visible",
			events: `Error: Session not found
{"type":"error","sessionID":"ses_err","error":{"name":"UnknownError","data":{"message":"provider said \"no\""}}}
`,
			wantOut: "Error: Session not found\nopencode error: provider said \"no\"\n",
			wantSID: "ses_err",
		},
		{
			name: "tool results with text parts are dropped",
			events: `{"type":"tool_use","sessionID":"ses_tool","part":{"type":"tool","tool":"skill","state":{"status":"completed","output":"x","content":[{"type":"text","text":"<skill_content>"}]}}}
{"type":"tool_use","sessionID":"ses_tool","part":{"type":"tool","tool":"bash","state":{"status":"error","content":[{"type":"error","message":"no such page"}]}}}
{"type":"text","sessionID":"ses_tool","part":{"type":"text","text":"The answer"}}
`,
			wantOut: "The answer\n",
			wantSID: "ses_tool",
		},
		{
			name:    "a continuation keeps its known session id",
			events:  `{"type":"text","sessionID":"ses_other","part":{"type":"text","text":"PELICAN"}}` + "\n",
			presid:  "ses_parent\n",
			wantOut: "PELICAN\n",
			wantSID: "ses_parent",
		},
	}
	for _, tc := range samples {
		t.Run(tc.name, func(t *testing.T) {
			sidfile := filepath.Join(t.TempDir(), "session.id")
			if tc.presid != "" {
				if err := os.WriteFile(sidfile, []byte(tc.presid), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("awk", "-v", "sidfile="+sidfile, openCodeProjectAwk)
			cmd.Stdin = strings.NewReader(tc.events)
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("awk: %v", err)
			}
			if string(out) != tc.wantOut {
				t.Errorf("output = %q, want %q", out, tc.wantOut)
			}
			sid, err := os.ReadFile(sidfile)
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(string(sid)) != tc.wantSID {
				t.Errorf("session.id = %q, want %q", sid, tc.wantSID)
			}
		})
	}
}

// TestOpenCodeRunnerStreamsAndKeepsExitCode runs the generated runner with
// a fake opencode: text must reach out.log before the CLI exits, raw events
// are discarded, and the CLI's exit code (not the projector's) is recorded.
func TestOpenCodeRunnerStreamsAndKeepsExitCode(t *testing.T) {
	if _, err := exec.LookPath("awk"); err != nil {
		t.Skip("awk not available")
	}
	oldPrivateDir := taskPrivateDir
	root := t.TempDir()
	taskPrivateDir = func(string) string { return filepath.Join(root, "private") }
	defer func() { taskPrivateDir = oldPrivateDir }()
	bin := filepath.Join(root, "bin")
	private := taskPrivateDir("x")
	for _, d := range []string{bin, private} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// The fake CLI prints one text event, then waits until out.log shows
	// it (proving the projector streams), then fails with exit 3.
	fake := "#!/bin/sh\nprintf '%s\\n' '{\"type\":\"text\",\"sessionID\":\"ses_live\",\"part\":{\"type\":\"text\",\"text\":\"first\"}}'\n" +
		"i=0; while ! grep -q first \"$OUTLOG\" 2>/dev/null; do i=$((i+1)); [ $i -gt 50 ] && { echo 'not streamed' >&2; exit 9; }; sleep 0.1; done\n" +
		"echo 'boom' >&2; exit 3\n"
	timeoutStub := "#!/bin/sh\nshift 3\nexec \"$@\"\n"
	for name, body := range map[string]string{"opencode": fake, "timeout": timeoutStub} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0755); err != nil {
			t.Fatal(err)
		}
	}
	script, err := taskRunnerScript(AgentOpenCode, "0123456789abcdef", filepath.Join(root, "work"), TaskRequest{Instructions: "hi", TimeoutSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(private, "instructions"), []byte("hi"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(private, "runner.sh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	outlog := filepath.Join(private, "out.log")
	f, err := os.Create(outlog)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cmd := exec.Command("sh", filepath.Join(private, "runner.sh"))
	cmd.Dir = private
	cmd.Stdout, cmd.Stderr = f, f
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "OUTLOG="+outlog)
	_ = cmd.Run()
	out, _ := os.ReadFile(outlog)
	if got := string(out); got != "first\nboom\n" {
		t.Errorf("out.log = %q, want streamed text then stderr", got)
	}
	code, _ := os.ReadFile(filepath.Join(private, "exit.code"))
	if strings.TrimSpace(string(code)) != "3" {
		t.Errorf("exit.code = %q, want the CLI's 3", code)
	}
	if _, err := os.Stat(filepath.Join(private, "events.jsonl")); !os.IsNotExist(err) {
		t.Errorf("events.jsonl should not be written, stat error = %v", err)
	}
	sid, _ := os.ReadFile(filepath.Join(private, "session.id"))
	if strings.TrimSpace(string(sid)) != "ses_live" {
		t.Errorf("session.id = %q", sid)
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

func TestClaudeProjectorUsesSanitizedStreamSample(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is required to run the Claude projector test")
	}
	sessionFile := filepath.Join(t.TempDir(), "session.id")
	sample, err := os.ReadFile("testdata/claude-stream.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "-e", claudeProjectNode, sessionFile)
	cmd.Stdin = strings.NewReader(string(sample))
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("node projector: %v", err)
	}
	longThought := "😀 Long reasoning line starts here. This continues across multiple lines and has enough repeated text to exceed the three hundred character limit. Lorem ipsum dolor sit amet, consectetur adipiscing elit. Sed do eiusmod tempor incididunt ut labore et dolore magna aliqua. Ut enim ad minim veniam, quis nostrud exercitation ullamco laboris nisi ut aliquip ex ea commodo consequat. More material after cutoff."
	longThought = strings.Join(strings.Fields(longThought), " ")
	runes := []rune(longThought)
	longThought = string(runes[:300]) + "..."
	want := strings.Join([]string{
		"Thinking: Short thought with multiple spaces.",
		"Thinking: " + longThought,
		"> Bash: Check which endpoints respond without auth",
		"> Bash: printf tool-sample",
		"> Bash: printf whitespace-fallback",
		"> Read: /tmp/sample.txt",
		"Done.",
	}, "\n") + "\n"
	if got := string(out); got != want {
		t.Errorf("projected output = %q, want %q", got, want)
	}
	if got, err := os.ReadFile(sessionFile); err != nil || string(got) != "session-sample\n" {
		t.Errorf("session id = %q, err = %v", got, err)
	}
}

func TestClaudeProjectorPassesWarningsAndPrintsOnlyToolErrorFirstLine(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is required to run the Claude projector test")
	}
	events := `{"type":"user","message":{"content":[{"type":"tool_result","is_error":true,"content":[{"type":"text","text":"permission denied\nprivate detail"}]}]}}
CLI warning: retrying
`
	cmd := exec.Command(node, "-e", claudeProjectNode)
	cmd.Stdin = strings.NewReader(events)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("node projector: %v", err)
	}
	if got, want := string(out), "Error: permission denied\nCLI warning: retrying\n"; got != want {
		t.Errorf("projected output = %q, want %q", got, want)
	}
}

func TestTaskRunnerGoldenScripts(t *testing.T) {
	id := "01234567-89ab-4cde-8fab-0123456789ab"
	for _, agent := range []AgentType{AgentOpenCode, AgentClaude, AgentCodex} {
		for _, continuing := range []bool{false, true} {
			name := string(agent) + "-start.sh"
			req := TaskRequest{Instructions: "golden prompt remains private", TimeoutSeconds: 3600, sessionID: id}
			if continuing {
				name = string(agent) + "-continue.sh"
				req.ContinueTask = "fedcba9876543210"
			}
			script, err := taskRunnerScript(agent, "fedcba9876543210", "/workspace/tasks/fedcba9876543210", req)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			fixture := filepath.Join("testdata", "taskrunner", name)
			if os.Getenv("UPDATE_TASKRUNNER_GOLDENS") == "1" {
				if err := os.WriteFile(fixture, []byte(script), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(fixture)
			if err != nil {
				t.Fatalf("read %s: %v", fixture, err)
			}
			if script != string(want) {
				t.Errorf("%s differs from golden fixture", name)
			}
		}
	}
}

func TestTaskCommandUsesDefinitionSessionContract(t *testing.T) {
	claude := agentSpecFor(AgentClaude)
	if got, err := taskCommand(claude, "01234567-89ab-4cde-8fab-0123456789ab", false); err != nil || !strings.Contains(strings.Join(got, " "), "--session-id 01234567-89ab-4cde-8fab-0123456789ab") {
		t.Fatalf("Claude start command=%v err=%v", got, err)
	}
	piSeed, ok := agentseeds.CanonicalSeed("pi")
	if !ok {
		t.Fatal("pi seed is not registered")
	}
	pi, err := taskCommand(&piSeed.Spec, "01234567-89ab-4cde-8fab-0123456789ab", false)
	wantPi := `pi -p --approve --session-id 01234567-89ab-4cde-8fab-0123456789ab -- "$AGENTHIVE_INSTRUCTIONS"`
	if err != nil || strings.Join(pi, " ") != wantPi {
		t.Fatalf("pi start command=%v err=%v", pi, err)
	}
	pi, err = taskCommand(&piSeed.Spec, "01234567-89ab-4cde-8fab-0123456789ab", true)
	if err != nil || strings.Join(pi, " ") != wantPi {
		t.Fatalf("pi resume command=%v err=%v", pi, err)
	}
	codex, err := taskCommand(agentSpecFor(AgentCodex), "01234567-89ab-4cde-8fab-0123456789ab", true)
	if err != nil || strings.Join(codex[:4], " ") != "codex exec resume 01234567-89ab-4cde-8fab-0123456789ab" {
		t.Fatalf("Codex resume placement=%v err=%v", codex, err)
	}
	for _, sessionID := range []string{"", "../bad", "has spaces", strings.Repeat("x", 129)} {
		if _, err := taskCommand(claude, sessionID, true); err == nil {
			t.Errorf("accepted invalid session id %q", sessionID)
		}
	}
	withoutSession := *agentSpecFor(AgentOpenCode)
	withoutSession.Task = &v1alpha1.AgentTaskSpec{Command: []string{"agent", "run"}}
	if _, err := taskCommand(&withoutSession, "", true); err == nil {
		t.Fatal("continuation accepted for definition without a session")
	}
}

func TestValidateAutoContinue(t *testing.T) {
	disabled := false
	valid := func(rounds int) TaskRequest {
		return TaskRequest{AutoContinue: &TaskAutoContinueRequest{MaxRounds: rounds}}
	}
	for _, tc := range []struct {
		name string
		req  TaskRequest
		spec *v1alpha1.AgentDefinitionSpec
		want bool
	}{
		{"disabled", TaskRequest{}, nil, false},
		{"valid", valid(1), agentSpecFor(AgentOpenCode), false},
		{"max", valid(20), agentSpecFor(AgentClaude), false},
		{"zero", valid(0), agentSpecFor(AgentClaude), true},
		{"over max", valid(21), agentSpecFor(AgentClaude), true},
		{"handoff disabled", TaskRequest{AutoContinue: &TaskAutoContinueRequest{MaxRounds: 2}, Handoff: &TaskHandoffRequest{Enabled: &disabled}}, agentSpecFor(AgentClaude), true},
		{"no session", valid(2), &v1alpha1.AgentDefinitionSpec{Task: &v1alpha1.AgentTaskSpec{}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateAutoContinue(tc.req, tc.spec); (err != nil) != tc.want {
				t.Fatalf("validateAutoContinue() error=%v, want error %v", err, tc.want)
			}
		})
	}
}

func TestAutoContinueRunnerLoopGenerated(t *testing.T) {
	for _, agent := range []AgentType{AgentClaude, AgentCodex, AgentOpenCode} {
		req := TaskRequest{Instructions: "prompt stays outside the script", TimeoutSeconds: 60, AutoContinue: &TaskAutoContinueRequest{MaxRounds: 3}}
		script, err := taskRunnerScript(agent, "fedcba9876543210", "/workspace/tasks/work", req)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"while [ \"$round\" -le \"$max_rounds\" ]", "round=1; max_rounds=3", "finish 0 handoff", "finish 0 max-rounds", "finish 0 no-changes", "task_fingerprint()", "timeout 30s sh -c", "GIT_OPTIONAL_LOCKS=0", "git -c core.quotePath=false diff", "git -c core.quotePath=false ls-files", "git rev-parse --show-toplevel", ":(exclude).agenthive/**", "case \"$file\" in .agenthive|.agenthive/*)", "session_id=$(cat", "\"$session_id\"", "rm -f \"$TASK_DIR/cli.pgid\" \"$TASK_DIR/cli.rc\" \"$TASK_DIR/cli.done\" \"$TASK_DIR/ended-by\""} {
			if !strings.Contains(script, want) {
				t.Errorf("%s auto-continue runner missing %q", agent, want)
			}
		}
		if strings.Contains(script, "prompt stays outside the script") {
			t.Fatal("runner embeds instructions")
		}
		cmd := exec.Command("sh", "-n")
		cmd.Stdin = strings.NewReader(script)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("generated %s runner sh -n: %v: %s", agent, err, out)
		}
	}
}

func TestTaskAutoContinueInstructionKeepsHandoffContract(t *testing.T) {
	req := TaskRequest{Handoff: &TaskHandoffRequest{Request: "include validation"}}
	got := taskAutoContinueInstruction(req, 4096, "0123456789abcdef")
	for _, want := range []string{"next unfinished step", "write the handoff now", "include validation", "4096 bytes", "/workspace/.agenthive/tasks/0123456789abcdef/handoff.md"} {
		if !strings.Contains(got, want) {
			t.Errorf("continuation prompt missing %q", want)
		}
	}
}

type handoffCaptureTaskExec struct {
	response string
	endedBy  string
	command  []string
}

func (e *handoffCaptureTaskExec) Run(_ context.Context, _ ShellTarget, command []string, _ io.Reader) (string, error) {
	if len(command) == 2 && command[0] == "cat" && strings.HasSuffix(command[1], "/ended-by") {
		return e.endedBy, nil
	}
	e.command = append([]string(nil), command...)
	response := strings.ReplaceAll(e.response, "%NONCE%", command[len(command)-2])
	marker := "\x1eHANDOFF:" + command[len(command)-2] + ":%SIZE%\n"
	if i := strings.Index(response, marker); i >= 0 {
		bodyStart := i + len(marker)
		response = response[:i] + strings.Replace(marker, "%SIZE%", fmt.Sprint(len(response[bodyStart:])), 1) + response[bodyStart:]
	}
	return response, nil
}

func TestFinishTaskRecordsEndedByHandoff(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	exec := &handoffCaptureTaskExec{response: "session\n\x1eSESSION\nlog\n\x1eMISSING:%NONCE%\n", endedBy: "handoff\n"}
	p := &Provisioner{store: store, taskExecutor: exec}
	now := time.Now().UTC()
	record := TaskRecord{ID: "0123456789abcdef", CreatedAt: &now, Handoff: &TaskHandoffSummary{State: TaskHandoffPending}}
	if err := p.finishTask(ctx, id, record, "Succeeded", "", ShellTarget{}); err != nil {
		t.Fatal(err)
	}
	got, err := p.TaskRecord(ctx, id, record.ID)
	if err != nil || got.EndedBy != "handoff" {
		t.Fatalf("endedBy = %q, err=%v", got.EndedBy, err)
	}
}

type retryHandoffReadExec struct{ reads int }

func (e *retryHandoffReadExec) Run(_ context.Context, _ ShellTarget, command []string, _ io.Reader) (string, error) {
	if len(command) == 2 && command[0] == "cat" && strings.HasSuffix(command[1], "/ended-by") {
		return "", nil
	}
	e.reads++
	if e.reads == 1 {
		return "", context.DeadlineExceeded
	}
	nonce := command[len(command)-2]
	return "session\n\x1eSESSION\nretained output\n\x1eMISSING:" + nonce + "\n", nil
}

type failingHandoffReadExec struct{ err error }

func (e failingHandoffReadExec) Run(_ context.Context, _ ShellTarget, command []string, _ io.Reader) (string, error) {
	if len(command) == 2 && command[0] == "cat" && strings.HasSuffix(command[1], "/ended-by") {
		return "", nil
	}
	return "", e.err
}

func TestFinishTaskRetriesOutputReadBeforeSavingTerminalState(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	now := time.Now().UTC()
	record := TaskRecord{ID: "0123456789abcdef", Status: "Running", CreatedAt: &now, Handoff: &TaskHandoffSummary{State: TaskHandoffPending}}
	if err := store.SaveTaskRecord(ctx, id, record, ""); err != nil {
		t.Fatal(err)
	}
	exec := &retryHandoffReadExec{}
	p := &Provisioner{store: store, taskExecutor: exec}
	if err := p.finishTask(ctx, id, record, "Succeeded", "", ShellTarget{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("first finishTask error = %v, want read timeout", err)
	}
	current, err := p.TaskRecord(ctx, id, record.ID)
	if err != nil || current.Status != "Running" {
		t.Fatalf("timed-out output read saved terminal status %q, err=%v", current.Status, err)
	}
	if err := p.finishTask(ctx, id, record, "Succeeded", "", ShellTarget{}); err != nil {
		t.Fatal(err)
	}
	current, err = p.TaskRecord(ctx, id, record.ID)
	if err != nil || current.Status != "Succeeded" {
		t.Fatalf("retry terminal status = %q, err=%v", current.Status, err)
	}
	output, err := p.TaskOutput(ctx, id, record.ID)
	if err != nil || !strings.Contains(output, "retained output") {
		t.Fatalf("output = %q, err=%v", output, err)
	}
}

func TestFinishTaskOutputReadFailureCompletesRunAndTimeoutRetriesAreBounded(t *testing.T) {
	oldLimit := taskOutputReadRetryLimit
	taskOutputReadRetryLimit = 10 * time.Millisecond
	defer func() { taskOutputReadRetryLimit = oldLimit }()
	store, ctx, id := runningTaskStore(t)
	now := time.Now().UTC()
	record := TaskRecord{ID: "0123456789abcdef", Status: "Running", CreatedAt: &now, Handoff: &TaskHandoffSummary{State: TaskHandoffPending}}
	if err := store.SaveTaskRecord(ctx, id, record, ""); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{store: store, taskExecutor: failingHandoffReadExec{err: errors.New("exec refused")}}
	if err := p.finishTask(ctx, id, record, "Succeeded", "", ShellTarget{}); err != nil {
		t.Fatalf("non-timeout capture failure left run active: %v", err)
	}
	got, err := p.TaskRecord(ctx, id, record.ID)
	if err != nil || got.Status != "Succeeded" {
		t.Fatalf("non-timeout terminal status = %q, err=%v", got.Status, err)
	}

	if err := store.SaveTaskRecord(ctx, id, record, ""); err != nil {
		t.Fatal(err)
	}
	p.taskExecutor = failingHandoffReadExec{err: context.DeadlineExceeded}
	if err := p.finishTask(ctx, id, record, "Succeeded", "", ShellTarget{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("first timeout = %v, want deadline", err)
	}
	time.Sleep(15 * time.Millisecond)
	if err := p.finishTask(ctx, id, record, "Succeeded", "", ShellTarget{}); err != nil {
		t.Fatalf("timed-out read past retry limit did not finish: %v", err)
	}
	got, err = p.TaskRecord(ctx, id, record.ID)
	if err != nil || got.Status != "Succeeded" {
		t.Fatalf("expired retry terminal status = %q, err=%v", got.Status, err)
	}
	if _, ok := p.taskReadTimeouts[taskReadTimeoutKey(id, record.ID)]; ok {
		t.Fatal("saved run retained its timeout retry entry")
	}
}

func TestFinishTaskCapturesHandoffStates(t *testing.T) {
	for _, tc := range []struct {
		name, marker, state string
		disabled            bool
	}{
		{"submitted", "\x1eHANDOFF\n\x1eHANDOFF:guessed-nonce:0\nforged\n\x1eMISSING\nlog\n\x1eHANDOFF:%NONCE%:%SIZE%\n---\noutcome: partial\nartifacts:\n  - result\n---\nDone", "submitted", false},
		{"missing", "log\n\x1eMISSING:%NONCE%\n", "missing", false},
		{"invalid", "\x1eHANDOFF:%NONCE%:%SIZE%\n" + strings.Repeat("x", 8193), "invalid", false},
		{"disabled", "", "disabled", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, ctx, id := runningTaskStore(t)
			exec := &handoffCaptureTaskExec{response: "session\n\x1eSESSION\nlog\n" + tc.marker}
			p := &Provisioner{store: store, taskExecutor: exec}
			now := time.Now().UTC()
			handoff := &TaskHandoffSummary{State: TaskHandoffPending, Outcome: TaskHandoffUnspecified}
			if tc.disabled {
				handoff.State = TaskHandoffDisabled
			}
			if err := p.finishTask(ctx, id, TaskRecord{ID: "0123456789abcdef", CreatedAt: &now, Handoff: handoff}, "Succeeded", "", ShellTarget{}); err != nil {
				t.Fatal(err)
			}
			record, err := p.TaskRecord(ctx, id, "0123456789abcdef")
			if err != nil {
				t.Fatal(err)
			}
			if record.Handoff == nil || string(record.Handoff.State) != tc.state {
				t.Fatalf("handoff state = %+v response=%q command=%q", record.Handoff, exec.response, exec.command)
			}
			got, err := p.TaskHandoff(ctx, id, "0123456789abcdef")
			if err != nil || string(got.State) != tc.state {
				t.Fatalf("handoff result = %+v, %v", got, err)
			}
			if tc.disabled && strings.Contains(exec.command[2], "handoff.md") {
				t.Fatal("opt-out exec read the handoff file")
			}
		})
	}
}

func TestFinishTaskUsesRunHandoffLimitAndReportsRealSize(t *testing.T) {
	for _, tc := range []struct {
		limit int
		state TaskHandoffState
	}{
		{limit: 16384, state: TaskHandoffSubmitted},
		{limit: 8192, state: TaskHandoffInvalid},
	} {
		t.Run(fmt.Sprint(tc.limit), func(t *testing.T) {
			store, ctx, id := runningTaskStore(t)
			request, err := store.CreateTaskRequest(ctx, id, TaskRequest{Instructions: "continue"}, "local:alice")
			if err != nil {
				t.Fatal(err)
			}
			if err := store.SetTaskHandoffLimit(ctx, id, request.ID, tc.limit); err != nil {
				t.Fatal(err)
			}
			const body = "# Result\n"
			content := body + strings.Repeat("x", 12*1024-len(body))
			exec := &handoffCaptureTaskExec{response: "session\n\x1eSESSION\nlog\n\x1eHANDOFF:%NONCE%:%SIZE%\n" + content}
			p := &Provisioner{store: store, taskExecutor: exec}
			now := time.Now().UTC()
			if err := p.finishTask(ctx, id, TaskRecord{ID: request.ID, CreatedAt: &now, Handoff: &TaskHandoffSummary{State: TaskHandoffPending, Outcome: TaskHandoffUnspecified}}, "Succeeded", "", ShellTarget{}); err != nil {
				t.Fatal(err)
			}
			got, err := p.TaskHandoff(ctx, id, request.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.State != tc.state || got.SizeBytes != len(content) {
				t.Fatalf("handoff state=%s size=%d, want %s size=%d", got.State, got.SizeBytes, tc.state, len(content))
			}
			if tc.state == TaskHandoffInvalid && got.Body != "" {
				t.Fatalf("oversized body was stored: %d bytes", len(got.Body))
			}
		})
	}
}

type changingHandoffCaptureExec struct{}

func (changingHandoffCaptureExec) Run(_ context.Context, _ ShellTarget, command []string, _ io.Reader) (string, error) {
	nonce := command[len(command)-2]
	body := "captured bytes"
	return "session\n\x1eSESSION\nlog\n\x1eHANDOFF:" + nonce + ":" + fmt.Sprint(len(body)+1) + "\n" + body, nil
}

func TestFinishTaskMarksHandoffChangedDuringReadInvalid(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	p := &Provisioner{store: store, taskExecutor: changingHandoffCaptureExec{}}
	now := time.Now().UTC()
	record := TaskRecord{ID: "0123456789abcdef", CreatedAt: &now, Handoff: &TaskHandoffSummary{State: TaskHandoffPending, Outcome: TaskHandoffUnspecified}}
	if err := p.finishTask(ctx, id, record, "Cancelled", "cancelled", ShellTarget{}); err != nil {
		t.Fatalf("finishTask() error = %v; cancellation must still finish", err)
	}
	got, err := p.TaskHandoff(ctx, id, record.ID)
	if err != nil || got.State != TaskHandoffInvalid || got.Reason != "handoff changed while it was being read" {
		t.Fatalf("handoff = %+v, err=%v", got, err)
	}
}

type continuationTaskExec struct {
	files map[string]string
}

func (e *continuationTaskExec) Run(_ context.Context, _ ShellTarget, command []string, stdin io.Reader) (string, error) {
	if len(command) == 2 && command[0] == "cat" && strings.HasSuffix(command[1], "/ended-by") {
		return "", nil
	}
	script := command[2]
	if strings.Contains(script, "realpath") {
		return command[4], nil
	}
	if strings.Contains(script, "cat >") {
		data, err := io.ReadAll(stdin)
		if err != nil {
			return "", err
		}
		e.files[command[4]+"/"+command[5]] = string(data)
		return fmt.Sprint(len(data)), nil
	}
	if strings.Contains(script, "HANDOFF:") {
		nonce := command[len(command)-2]
		const handoff = "continuation result"
		return "session-id\n\x1eSESSION\nlog\n\x1eHANDOFF:" + nonce + ":" + fmt.Sprint(len(handoff)) + "\n" + handoff, nil
	}
	return "", nil
}

func TestContinuationGetsHandoffContractAndOwnCapture(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	const parentID = "fedcba9876543210"
	if err := store.UpdateStatus(ctx, id, func(st *v1alpha1.AgentInstanceStatus) {
		st.Tasks = []v1alpha1.AgentTaskRecord{{ID: parentID, Status: "Succeeded", SessionID: "11111111-2222-4333-8444-555555555555", Workdir: "/workspace/tasks/original"}}
	}); err != nil {
		t.Fatal(err)
	}
	parent := TaskRecord{ID: parentID, Status: "Succeeded", SessionID: "11111111-2222-4333-8444-555555555555", Workdir: "/workspace/tasks/original"}
	request, err := continuationRequest(TaskRequest{Instructions: "finish the change", Handoff: &TaskHandoffRequest{Request: "include validation"}, ContinueTask: parentID}, AgentOpenCode, parent)
	if err != nil {
		t.Fatal(err)
	}
	queued, err := store.CreateTaskRequest(ctx, id, request, "local:alice")
	if err != nil {
		t.Fatal(err)
	}
	if queued.Handoff == nil || queued.Handoff.State != TaskHandoffPending || queued.ContinuedFrom != parentID {
		t.Fatalf("continuation record = %+v", queued)
	}
	requestCM, err := store.client.CoreV1().ConfigMaps(store.namespace).Get(ctx, taskRequestName(id, queued.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := decodeTaskRequest(requestCM)
	if err != nil {
		t.Fatal(err)
	}
	exec := &continuationTaskExec{files: map[string]string{}}
	p := &Provisioner{store: store, taskExecutor: exec}
	running, err := p.runTask(ctx, id, ShellTarget{}, AgentOpenCode, stored, "pod")
	if err != nil {
		t.Fatal(err)
	}
	instructions := exec.files[taskPrivateDir(queued.ID)+"/instructions"]
	if !strings.Contains(instructions, "## Task handoff") || !strings.Contains(instructions, "Additional handoff request: include validation") {
		t.Fatalf("continuation instructions omitted handoff contract: %q", instructions)
	}
	if running.Handoff == nil || running.Handoff.State != TaskHandoffPending || running.ContinuedFrom != parentID {
		t.Fatalf("continuation runner record = %+v", running)
	}
	if err := p.finishTask(ctx, id, running, "Succeeded", "", ShellTarget{}); err != nil {
		t.Fatal(err)
	}
	handoff, err := p.TaskHandoff(ctx, id, queued.ID)
	if err != nil || handoff.State != TaskHandoffSubmitted || handoff.Body != "continuation result" {
		t.Fatalf("continuation handoff = %+v, err=%v", handoff, err)
	}
}

func TestTaskHandoffWatcher(t *testing.T) {
	tests := []struct {
		name       string
		handoff    string
		idle       int
		deadlineIn int
		cliExits   bool
		wantMarker bool
	}{
		{name: "valid handoff and idle", handoff: "completed", idle: 1, deadlineIn: 30, wantMarker: true},
		{name: "invalid handoff", handoff: strings.Repeat("x", 20), idle: 0, deadlineIn: 30},
		{name: "near deadline", handoff: "completed", idle: 300, deadlineIn: 1, wantMarker: true},
		{name: "cli exits by itself", handoff: "completed", idle: 300, deadlineIn: 30, cliExits: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			handoff := filepath.Join(dir, "handoff.md")
			output := filepath.Join(dir, "out.log")
			marker := filepath.Join(dir, "ended-by")
			if tc.handoff != "" {
				if err := os.WriteFile(handoff, []byte(tc.handoff), 0600); err != nil {
					t.Fatal(err)
				}
			}
			deadline := time.Now().Unix() + int64(tc.deadlineIn)
			doneFile := filepath.Join(dir, "cli.done")
			cliBody := "trap 'exit 0' TERM INT; sleep 30 & wait"
			if tc.cliExits {
				cliBody = " : > '" + doneFile + "'"
			}
			cli := exec.Command("setsid", "sh", "-c", cliBody)
			if err := cli.Start(); err != nil {
				t.Fatal(err)
			}
			pgid := cli.Process.Pid
			watch := exec.Command("sh", "-c", taskHandoffWatcherScript, "watcher", strconv.Itoa(pgid), handoff, "10", output, strconv.Itoa(tc.idle), strconv.FormatInt(deadline, 10), marker, "0.05", "0.1", doneFile)
			watchDone := make(chan error, 1)
			go func() { watchDone <- watch.Run() }()
			if tc.name == "invalid handoff" {
				go func() {
					time.Sleep(300 * time.Millisecond)
					_ = os.WriteFile(doneFile, []byte("done"), 0600)
					_ = cli.Process.Kill()
				}()
			}
			select {
			case err := <-watchDone:
				if err != nil {
					t.Fatalf("watcher: %v", err)
				}
			case <-time.After(3 * time.Second):
				_ = watch.Process.Kill()
				t.Fatal("watcher did not exit")
			}
			_ = cli.Wait()
			_, markerErr := os.Stat(marker)
			if got := markerErr == nil; got != tc.wantMarker {
				t.Fatalf("marker exists = %v, want %v", got, tc.wantMarker)
			}
			recordedExit := cli.ProcessState.ExitCode()
			if markerErr == nil {
				recordedExit = 0
			}
			if tc.wantMarker && recordedExit != 0 {
				t.Fatalf("recorded exit code = %d, want 0", recordedExit)
			}
			if tc.wantMarker && killProcessGroupExists(pgid) {
				t.Fatalf("CLI process group %d is still alive", pgid)
			}
		})
	}
}

func killProcessGroupExists(pgid int) bool {
	return exec.Command("sh", "-c", "kill -0 \"-$1\" 2>/dev/null", "sh", strconv.Itoa(pgid)).Run() == nil
}

// monitoredTaskExec answers the start of a task like continuationTaskExec and
// the monitor script with a canned state.
type monitoredTaskExec struct {
	continuationTaskExec
	state string
}

type terminalCaptureTaskExec struct {
	continuationTaskExec
	state        string
	captureErr   error
	failCaptures int
	captures     int
}

func (e *terminalCaptureTaskExec) Run(ctx context.Context, target ShellTarget, command []string, stdin io.Reader) (string, error) {
	if len(command) > 2 && strings.Contains(command[2], "autoContinue.stopReason") {
		return e.state, nil
	}
	if len(command) == 2 && command[0] == "cat" && strings.HasSuffix(command[1], "/ended-by") {
		return "", nil
	}
	if len(command) > 2 && strings.Contains(command[2], "HANDOFF:") {
		e.captures++
		if e.captureErr != nil && (e.failCaptures == 0 || e.captures <= e.failCaptures) {
			return "", e.captureErr
		}
	}
	return e.continuationTaskExec.Run(ctx, target, command, stdin)
}

func TestAgentRunReconcileTerminalReadFailuresAndQueueProgress(t *testing.T) {
	for _, tc := range []struct {
		name           string
		captureErr     error
		failCaptures   int
		limit          time.Duration
		wantCaptures   int
		wantFirstError bool
	}{
		{name: "refused exec finishes immediately", captureErr: errors.New("exec refused"), wantCaptures: 1},
		{name: "deadline retries and captures output", captureErr: context.DeadlineExceeded, failCaptures: 1, wantCaptures: 2, wantFirstError: true},
		{name: "deadline limit finishes and starts next task", captureErr: context.DeadlineExceeded, limit: time.Millisecond, wantCaptures: 2, wantFirstError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oldLimit := taskOutputReadRetryLimit
			if tc.limit > 0 {
				taskOutputReadRetryLimit = tc.limit
			}
			defer func() { taskOutputReadRetryLimit = oldLimit }()
			store, ctx, id := runningTaskStore(t)
			cr, err := store.GetCR(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.EnsureFinalizer(ctx, cr); err != nil {
				t.Fatal(err)
			}
			if err := store.UpdateStatus(ctx, id, func(status *v1alpha1.AgentInstanceStatus) {
				created := metav1.Now()
				status.CreatedAt = &created
				status.ObservedRequest = cr.Annotations[requestAnnotation]
				status.ObservedGeneration = cr.Generation
			}); err != nil {
				t.Fatal(err)
			}
			spec, err := store.GetByID(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: spec.podName(), Namespace: spec.Namespace, UID: "pod-uid"}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "agent"}}}, Status: corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
			if _, err := store.client.CoreV1().Pods(spec.Namespace).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			first, err := store.CreateTaskRequest(ctx, id, TaskRequest{Instructions: "first"}, "local:test")
			if err != nil {
				t.Fatal(err)
			}
			exec := &terminalCaptureTaskExec{continuationTaskExec: continuationTaskExec{files: map[string]string{}}, captureErr: tc.captureErr, failCaptures: tc.failCaptures}
			p := &Provisioner{store: store, k8s: store.client, taskExecutor: exec}
			req := reconcile.Request{NamespacedName: types.NamespacedName{Namespace: store.namespace, Name: id}}
			if _, err := (&agentRunReconciler{p: p}).Reconcile(ctx, req); err != nil {
				t.Fatalf("start first task: %v", err)
			}
			second, err := store.CreateTaskRequest(ctx, id, TaskRequest{Instructions: "second"}, "local:test")
			if err != nil {
				t.Fatal(err)
			}
			exec.state = "EXIT 0\n"
			_, firstErr := (&agentRunReconciler{p: p}).Reconcile(ctx, req)
			if got := errors.Is(firstErr, context.DeadlineExceeded); got != tc.wantFirstError {
				t.Fatalf("first terminal reconcile error = %v, want deadline=%v", firstErr, tc.wantFirstError)
			}
			if tc.failCaptures == 1 {
				_, err = (&agentRunReconciler{p: p}).Reconcile(ctx, req)
				if err != nil {
					t.Fatalf("successful output retry: %v", err)
				}
			} else if tc.limit > 0 {
				time.Sleep(2 * time.Millisecond)
				_, err = (&agentRunReconciler{p: p}).Reconcile(ctx, req)
				if err != nil {
					t.Fatalf("reconcile after read retry limit: %v", err)
				}
			}
			if exec.captures != tc.wantCaptures {
				t.Fatalf("capture attempts = %d, want %d", exec.captures, tc.wantCaptures)
			}
			got, err := p.TaskRecord(ctx, id, first.ID)
			if err != nil || got.Status != "Succeeded" {
				t.Fatalf("first task status = %q, err=%v", got.Status, err)
			}
			if tc.failCaptures == 1 {
				output, err := p.TaskOutput(ctx, id, first.ID)
				if err != nil || !strings.Contains(output, "log") {
					t.Fatalf("retried output = %q, err=%v", output, err)
				}
			}
			if _, err := (&agentRunReconciler{p: p}).Reconcile(ctx, req); err != nil {
				t.Fatalf("start queued task: %v", err)
			}
			got, err = p.TaskRecord(ctx, id, second.ID)
			if err != nil || got.Status != "Running" {
				t.Fatalf("queued task status = %q, err=%v; want Running", got.Status, err)
			}
		})
	}
}

type contextWaitTaskExec struct{}

func (contextWaitTaskExec) Run(ctx context.Context, _ ShellTarget, _ []string, _ io.Reader) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

type signalingWaitTaskExec struct {
	continuationTaskExec
	started chan struct{}
	once    *sync.Once
}

func (e signalingWaitTaskExec) Run(ctx context.Context, target ShellTarget, command []string, stdin io.Reader) (string, error) {
	if len(command) > 2 && strings.Contains(command[2], "autoContinue.stopReason") {
		e.once.Do(func() { close(e.started) })
		<-ctx.Done()
		return "", ctx.Err()
	}
	return e.continuationTaskExec.Run(ctx, target, command, stdin)
}

func TestTaskExecTimeoutCancelsUnderlyingCall(t *testing.T) {
	p := &Provisioner{taskExecutor: contextWaitTaskExec{}}
	started := time.Now()
	_, err := p.runTaskExec(context.Background(), 10*time.Millisecond, ShellTarget{}, []string{"check"}, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("exec error = %v, want context deadline", err)
	}
	if time.Since(started) > time.Second {
		t.Fatalf("bounded exec took too long: %s", time.Since(started))
	}
}

func TestTaskMonitorTimeoutLeavesRunActiveAndReleasesLocks(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	cr, err := store.GetCR(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureFinalizer(ctx, cr); err != nil {
		t.Fatal(err)
	}
	spec, err := store.GetByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: spec.podName(), Namespace: spec.Namespace, UID: "pod-uid"}, Status: corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
	if _, err := store.client.CoreV1().Pods(spec.Namespace).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	record, err := store.CreateTaskRequest(ctx, id, TaskRequest{Instructions: "still running", TimeoutSeconds: 60}, "local:test")
	if err != nil {
		t.Fatal(err)
	}
	cm, err := store.client.CoreV1().ConfigMaps(store.namespace).Get(ctx, taskRequestName(id, record.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cm.Labels[taskStateLabel] = "running"
	if _, err := store.client.CoreV1().ConfigMaps(store.namespace).Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	started := metav1.Now()
	if err := store.UpdateStatus(ctx, id, func(status *v1alpha1.AgentInstanceStatus) {
		created := metav1.Now()
		status.CreatedAt = &created
		status.ObservedRequest = cr.Annotations[requestAnnotation]
		status.ObservedGeneration = cr.Generation
		status.Tasks = []v1alpha1.AgentTaskRecord{{ID: record.ID, Status: "Running", StartedAt: &started, PodUID: "pod-uid"}}
	}); err != nil {
		t.Fatal(err)
	}
	oldTimeout := taskExecCheckTimeout
	taskExecCheckTimeout = 10 * time.Millisecond
	defer func() { taskExecCheckTimeout = oldTimeout }()
	monitorStarted := make(chan struct{})
	p := &Provisioner{store: store, k8s: store.client, taskExecutor: signalingWaitTaskExec{continuationTaskExec: continuationTaskExec{files: map[string]string{}}, started: monitorStarted, once: &sync.Once{}}}
	req := reconcile.Request{NamespacedName: types.NamespacedName{Namespace: store.namespace, Name: id}}
	runDone := make(chan error, 1)
	go func() {
		_, runErr := (&agentRunReconciler{p: p}).Reconcile(ctx, req)
		runDone <- runErr
	}()
	<-monitorStarted
	spec.Stopped = false
	if err := store.SaveSpec(ctx, *spec, "edit-while-run-ends"); err != nil {
		t.Fatal(err)
	}
	result, err := (&instanceReconciler{p: p}).Reconcile(ctx, req)
	if err != nil || result.RequeueAfter != taskTransitionRequeue {
		t.Fatalf("instance reconcile overlapped the ending run: result=%+v err=%v", result, err)
	}
	if err := <-runDone; err != nil {
		t.Fatal(err)
	}
	got, err := p.TaskRecord(ctx, id, record.ID)
	if err != nil || got.Status != "Running" {
		t.Fatalf("timed-out monitor changed task state: status=%q err=%v", got.Status, err)
	}
	if release, ok := p.tryAgentReconcileLock(id); !ok {
		t.Fatal("controller lock remained held after monitor timeout")
	} else {
		release()
	}
	if release, err := p.lockAgentTaskState(ctx, id); err != nil {
		t.Fatalf("task-state lock remained held after monitor timeout: %v", err)
	} else {
		release()
	}
	updatedCR, err := store.GetCR(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus(ctx, id, func(status *v1alpha1.AgentInstanceStatus) {
		status.ObservedRequest = updatedCR.Annotations[requestAnnotation]
		status.ObservedGeneration = updatedCR.Generation
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.CancelTask(ctx, id, record.ID); err != nil {
		t.Fatalf("CancelTask during run/edit transition: %v", err)
	}
	if _, err := (&agentRunReconciler{p: p}).Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	got, err = p.TaskRecord(ctx, id, record.ID)
	if err != nil || got.Status != "Cancelled" {
		t.Fatalf("cancel/end final state = %q, err=%v; want Cancelled", got.Status, err)
	}
	queued, err := store.CreateTaskRequest(ctx, id, TaskRequest{Instructions: "next after edit"}, "local:test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&agentRunReconciler{p: p}).Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	got, err = p.TaskRecord(ctx, id, queued.ID)
	if err != nil || got.Status != "Running" {
		t.Fatalf("queued task after applied edit = %q, err=%v; want Running", got.Status, err)
	}
	if _, err := p.Stop(ctx, id); err != nil {
		t.Fatalf("Stop while the queued run is active: %v", err)
	}
	got, err = p.TaskRecord(ctx, id, queued.ID)
	if err != nil || got.Status != "Cancelled" {
		t.Fatalf("Stop/run final state = %q, err=%v; want Cancelled", got.Status, err)
	}
	deleteStarted := time.Now()
	if _, err := p.Delete(ctx, *spec, false); err != nil {
		t.Fatalf("Delete after monitor timeout: %v", err)
	}
	if elapsed := time.Since(deleteStarted); elapsed > time.Second {
		t.Fatalf("Delete waited beyond the shortened task exec deadline: %s", elapsed)
	}
}

func (e *monitoredTaskExec) Run(ctx context.Context, target ShellTarget, command []string, stdin io.Reader) (string, error) {
	if len(command) == 3 && command[2] != "" && strings.Contains(command[2], "autoContinue.stopReason") {
		return e.state, nil
	}
	return e.continuationTaskExec.Run(ctx, target, command, stdin)
}

func TestReconcileKeepsAutoContinueStatusFromStartToFinish(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	cr, err := store.GetCR(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureFinalizer(ctx, cr); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus(ctx, id, func(status *v1alpha1.AgentInstanceStatus) {
		created := metav1.Now()
		status.CreatedAt = &created
		status.ObservedRequest = cr.Annotations[requestAnnotation]
		status.ObservedGeneration = cr.Generation
	}); err != nil {
		t.Fatal(err)
	}
	cr, err = store.GetCR(ctx, id)
	if err != nil || !tasksMayRun(cr) {
		t.Fatalf("test fixture is not ready for run tracking: created=%v request=%q observed=%q generation=%d observedGeneration=%d finalizers=%v err=%v", cr.Status.CreatedAt != nil, cr.Annotations[requestAnnotation], cr.Status.ObservedRequest, cr.Generation, cr.Status.ObservedGeneration, cr.Finalizers, err)
	}
	spec, err := store.GetByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: spec.podName(), Namespace: spec.Namespace, UID: "pod-uid"},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "agent"}}},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}},
	}
	if _, err := store.client.CoreV1().Pods(spec.Namespace).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	queued, err := store.CreateTaskRequest(ctx, id, TaskRequest{Instructions: "work", AutoContinue: &TaskAutoContinueRequest{MaxRounds: 6}}, "local:alice")
	if err != nil {
		t.Fatal(err)
	}
	exec := &monitoredTaskExec{continuationTaskExec: continuationTaskExec{files: map[string]string{}}}
	p := &Provisioner{store: store, k8s: store.client, taskExecutor: exec}
	for _, step := range []struct {
		state, status string
		want          TaskAutoContinueStatus
	}{
		{"", "Running", TaskAutoContinueStatus{MaxRounds: 6, Round: 1}},
		{"RUN 42 1 1\nAUTO 2 \n", "Running", TaskAutoContinueStatus{MaxRounds: 6, Round: 2}},
		{"EXIT 0\nAUTO 6 max-rounds\n", "Succeeded", TaskAutoContinueStatus{MaxRounds: 6, Round: 6, StopReason: "max-rounds"}},
	} {
		exec.state = step.state
		// A fresh reconciler models AgentHive restarting while run state stays
		// in the AgentInstance and its request ConfigMap.
		r := &agentRunReconciler{p: p}
		if _, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: store.namespace, Name: id}}); err != nil {
			t.Fatal(err)
		}
		if cr, err = store.GetCR(ctx, id); err != nil {
			t.Fatal(err)
		}
		if len(cr.Status.Tasks) != 1 || cr.Status.Tasks[0].ID != queued.ID {
			t.Fatalf("after %q: tasks = %+v", step.state, cr.Status.Tasks)
		}
		got := taskRecordFromCR(cr.Status.Tasks[0])
		if got.Status != step.status || got.AutoContinue == nil || *got.AutoContinue != step.want {
			t.Fatalf("after %q: status %s, auto-continue %+v; want %s, %+v", step.state, got.Status, got.AutoContinue, step.status, step.want)
		}
	}
}
