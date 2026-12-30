package instances

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAutoContinueRunnerStopReasons(t *testing.T) {
	cases := []struct {
		name       string
		mode       string
		maxRounds  int
		timeout    int
		wantReason string
		wantCalls  string
	}{
		{"handoff", "handoff", 4, 10, "handoff", "1"},
		{"failed", "failed", 4, 10, "failed", "1"},
		{"max rounds", "change", 1, 10, "max-rounds", "1"},
		{"no changes", "steady", 8, 10, "no-changes", "3"},
		{"untracked round changes", "untracked", 8, 10, "no-changes", "4"},
		{"unicode untracked path", "unicode-untracked", 8, 10, "no-changes", "4"},
		{"changes outside workdir", "outside-subdir", 8, 10, "no-changes", "4"},
		{"agenthive only", "agenthive-only", 8, 10, "no-changes", "3"},
		{"outside git", "outside-git", 4, 10, "max-rounds", "4"},
		{"no session", "no-session", 8, 10, "no-session", "1"},
		{"timeout in round two", "timeout-second", 8, 1, "failed", "2"},
	}
	shells := []string{"sh"}
	if _, err := exec.LookPath("busybox"); err == nil {
		shells = append(shells, "busybox")
	}
	for _, tc := range cases {
		for _, shell := range shells {
			t.Run(tc.name+"/"+shell, func(t *testing.T) {
				got := runAutoContinueFixture(t, AgentCodex, fixtureMode(shell, tc.mode), tc.maxRounds, tc.timeout)
				if got.reason != tc.wantReason || got.calls != tc.wantCalls {
					t.Fatalf("reason=%q calls=%q, want %q / %q; output=%s", got.reason, got.calls, tc.wantReason, tc.wantCalls, got.output)
				}
			})
		}
	}
}

func TestAutoContinueRunnerReportsEachRound(t *testing.T) {
	got := runAutoContinueFixture(t, AgentCodex, "change", 2, 10)
	if got.reports != "2\n2\n" {
		t.Fatalf("run-end reports observed rounds %q, want round 2 and final round 2", got.reports)
	}
}

func TestAutoContinueHangingIntermediateReportDoesNotDelayNextRound(t *testing.T) {
	started := time.Now()
	got := runAutoContinueFixture(t, AgentCodex, "report-hang-second", 3, 10)
	if got.calls != "3" {
		t.Fatalf("CLI rounds = %q, want 3 despite hanging report", got.calls)
	}
	if elapsed := time.Since(started); elapsed >= 3*time.Second {
		t.Fatalf("hanging intermediate report delayed the runner: %s", elapsed)
	}
}

func fixtureMode(shell, mode string) string {
	if shell == "busybox" {
		return "busybox-" + mode
	}
	return mode
}

func TestAutoContinueSessionCaptureKinds(t *testing.T) {
	req := TaskRequest{TimeoutSeconds: 10, AutoContinue: &TaskAutoContinueRequest{MaxRounds: 2}, sessionID: "11111111-2222-4333-8444-555555555555"}
	claude, err := taskRunnerScript(AgentClaude, "0123456789abcdef", "/workspace/work", req)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--session-id", "11111111-2222-4333-8444-555555555555", "--resume"} {
		if !strings.Contains(claude, want) {
			t.Errorf("generated-session runner missing %q", want)
			for _, line := range strings.Split(claude, "\n") {
				if strings.Contains(line, "claude ") {
					t.Logf("CLI command: %s", line)
				}
			}
		}
	}
	codex, err := taskRunnerScript(AgentCodex, "0123456789abcdef", "/workspace/work", req)
	if err != nil || !strings.Contains(codex, `resume "$session_id"`) {
		t.Fatalf("output-session resume command missing: err=%v", err)
	}
	opencode, err := taskRunnerScript(AgentOpenCode, "0123456789abcdef", "/workspace/work", req)
	if err != nil || !strings.Contains(opencode, `--session "$session_id"`) || !strings.Contains(opencode, "awk -v sidfile=") {
		t.Fatalf("adapter-session runner missing: err=%v", err)
	}
	shells := []string{"sh"}
	if _, err := exec.LookPath("busybox"); err == nil {
		shells = append(shells, "busybox")
	}
	for _, tc := range []struct {
		agent AgentType
		id    string
	}{{AgentClaude, req.sessionID}, {AgentCodex, "01234567-89ab-4cde-8fab-0123456789ab"}, {AgentOpenCode, "ses_fixture123"}} {
		for _, shell := range shells {
			got := runAutoContinueFixture(t, tc.agent, fixtureMode(shell, "change"), 2, 10)
			if got.reason != "max-rounds" || got.calls != "2" {
				t.Fatalf("%s/%s session chain = %+v", tc.agent, shell, got)
			}
			argLines := strings.Split(strings.TrimSpace(got.args), "\n")
			if len(argLines) != 2 || !strings.Contains(argLines[1], tc.id) {
				t.Fatalf("%s/%s round 2 arguments = %q, want session %q", tc.agent, shell, got.args, tc.id)
			}
			if !strings.Contains(got.followOutput, "--- round 2 of 2 ---") {
				t.Fatalf("follower did not stay connected across %s/%s rounds: %q", tc.agent, shell, got.followOutput)
			}
		}
	}
	for _, shell := range shells {
		continued := runAutoContinueFixture(t, AgentCodex, fixtureMode(shell, "continue-no-output"), 2, 10)
		continuedArgs := strings.Split(strings.TrimSpace(continued.args), "\n")
		if continued.reason != "max-rounds" || len(continuedArgs) != 2 || !strings.Contains(continuedArgs[1], "22222222-3333-4444-8555-666666666666") {
			t.Fatalf("%s continued task lost its known session ID: %+v", shell, continued)
		}
	}
}

func TestAutoContinueCancellationDuringRoundTwoStopsRunner(t *testing.T) {
	shells := []string{"sh"}
	if _, err := exec.LookPath("busybox"); err == nil {
		shells = append(shells, "busybox")
	}
	for _, shell := range shells {
		got := runAutoContinueFixture(t, AgentCodex, fixtureMode(shell, "cancel-second"), 8, 30)
		if got.reason != "cancelled" || got.calls != "2" {
			t.Fatalf("%s cancel result = %+v", shell, got)
		}
	}
}

func TestChatRunIsRemindedOnceOfAMissingReply(t *testing.T) {
	for _, agent := range []AgentType{AgentClaude, AgentCodex, AgentOpenCode} {
		for mode, want := range map[string]struct{ reason, calls string }{
			"handoff":            {"handoff", "1"},
			"chat-asked":         {"asked", "1"},
			"chat-second":        {"handoff", "2"},
			"chat-never":         {"max-rounds", "2"},
			"chat-failed-second": {"max-rounds", "2"},
			"failed":             {"failed", "1"},
		} {
			got := runAutoContinueFixture(t, agent, mode, 2, 30)
			if got.reason != want.reason || got.calls != want.calls {
				t.Errorf("%s/%s: %s after %s calls, want %s after %s", agent, mode, got.reason, got.calls, want.reason, want.calls)
			}
			if want.calls == "2" && !strings.Contains(got.args, "continue prompt") {
				t.Errorf("%s/%s: no reminder: %s", agent, mode, got.args)
			}
		}
	}
}

type autoContinueFixtureResult struct {
	reason       string
	calls        string
	output       string
	followOutput string
	args         string
	reports      string
}

func runAutoContinueFixture(t *testing.T, agent AgentType, mode string, maxRounds, timeoutSeconds int) autoContinueFixtureResult {
	t.Helper()
	runnerShell := "sh"
	if strings.HasPrefix(mode, "busybox-") {
		runnerShell = "busybox sh"
		mode = strings.TrimPrefix(mode, "busybox-")
	}
	root := t.TempDir()
	private := filepath.Join(root, "private")
	if err := os.MkdirAll(private, 0700); err != nil {
		t.Fatal(err)
	}
	oldPrivateDir := taskPrivateDir
	taskPrivateDir = func(string) string { return private }
	t.Cleanup(func() { taskPrivateDir = oldPrivateDir })
	workdir := filepath.Join(root, "work")
	if err := os.MkdirAll(workdir, 0700); err != nil {
		t.Fatal(err)
	}
	if mode != "outside-git" {
		initAutoContinueGitRepo(t, workdir)
	}
	outsideFile := filepath.Join(workdir, "base")
	if mode == "outside-subdir" {
		workdir = filepath.Join(workdir, "sub")
		if err := os.MkdirAll(workdir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(root, "calls")
	argsLog := filepath.Join(root, "args")
	cli := "#!/bin/sh\nn=$(cat \"$TASK_CALL_COUNT\" 2>/dev/null || echo 0); n=$((n + 1)); printf '%s\\n' \"$n\" > \"$TASK_CALL_COUNT\"\n" +
		"{ printf '%s:' \"$n\"; for arg do printf ' <%s>' \"$arg\"; done; printf '\\n'; } >> \"$TASK_ARGS_LOG\"\n" +
		"case \"$TASK_TEST_MODE\" in\n" +
		"  handoff) printf 'captured\\n' > \"$AGENTHIVE_HANDOFF_FILE\";;\n" +
		"  change|report-hang-second) printf '%s\\n' \"$n\" > \"round-$n\";;\n" +
		"  untracked) if [ \"$n\" -eq 1 ]; then printf 'new\\n' > first-round-file; fi;;\n" +
		"  unicode-untracked) if [ \"$n\" -eq 1 ]; then printf 'new\\n' > 'café.txt'; fi;;\n" +
		"  outside-subdir) if [ \"$n\" -eq 1 ]; then printf 'changed\\n' > \"$TASK_OUTSIDE_FILE\"; fi;;\n" +
		"  agenthive-only) mkdir -p .agenthive; printf '%s\\n' \"$n\" > .agenthive/task-log;;\n" +
		"  timeout-second) if [ \"$n\" -eq 1 ]; then printf 'change\\n' > round-1; else sleep 5; fi;;\n" +
		"  cancel-second) if [ \"$n\" -eq 1 ]; then printf 'change\\n' > round-1; else touch \"$TASK_CANCEL_STARTED\"; sleep 20; fi;;\n" +
		"  failed) exit 7;;\n" +
		"  chat-asked) : > \"$AGENTHIVE_ASKED_FILE\";;\n" +
		"  chat-second) if [ \"$n\" -eq 2 ]; then printf 'captured\\n' > \"$AGENTHIVE_HANDOFF_FILE\"; fi;;\n" +
		"  chat-failed-second) [ \"$n\" -eq 1 ] || exit 7;;\n" +
		"esac\n" +
		"if [ \"$TASK_TEST_MODE\" != no-session ] && [ \"$TASK_TEST_MODE\" != continue-no-output ]; then echo 'session id: 01234567-89ab-4cde-8fab-0123456789ab'; fi\n"
	cliName := "codex"
	if agent == AgentClaude {
		cliName = "claude"
	}
	if agent == AgentOpenCode {
		cliName = "opencode"
		cli = strings.Replace(cli, "echo 'session id: 01234567-89ab-4cde-8fab-0123456789ab';", "echo '{\"type\":\"step-start\",\"sessionID\":\"ses_fixture123\"}';", 1)
	}
	if err := os.WriteFile(filepath.Join(bin, cliName), []byte(cli), 0700); err != nil {
		t.Fatal(err)
	}
	reportPath := filepath.Join(root, "run-end-reports")
	ah := "#!/bin/sh\nif [ \"$3\" = --check ]; then exit 0; fi\nround=$(cat \"$TASK_DIR/autoContinue.round\")\nprintf '%s\\n' \"$round\" >> \"$AH_REPORT\"\nif [ \"$AH_MODE\" = report-hang-second ] && [ \"$round\" = 2 ]; then /bin/sleep 3; fi\n"
	if err := os.WriteFile(filepath.Join(bin, "ah"), []byte(ah), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(private, "instructions"), []byte("first prompt"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(private, "continue-instructions"), []byte("continue prompt"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(private, "out.log"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	var followed bytes.Buffer
	follower := exec.Command("sh", "-c", taskFollowScriptAt(private, "fixture-follower"), "fixture-follower")
	follower.Stdout = &followed
	if err := follower.Start(); err != nil {
		t.Fatal(err)
	}
	req := TaskRequest{Instructions: "not embedded", TimeoutSeconds: timeoutSeconds, AutoContinue: &TaskAutoContinueRequest{MaxRounds: maxRounds}}
	if agent == AgentClaude {
		req.sessionID = "11111111-2222-4333-8444-555555555555"
	}
	if strings.HasPrefix(mode, "chat-") {
		req.Kind = taskKindChat
	}
	if mode == "continue-no-output" {
		req.sessionID = "22222222-3333-4444-8555-666666666666"
		req.ContinueTask = "fedcba9876543210"
	}
	script, err := taskRunnerScript(agent, "0123456789abcdef", workdir, req)
	if err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(private, "runner.sh")
	if err := os.WriteFile(runner, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	launch := "cd \"$1\" || exit; nohup setsid " + runnerShell + " \"$1/runner.sh\" > out.log 2>&1 </dev/null & pid=$!; printf '%s\\n' \"$pid\" > \"$1/pid\"; printf '%s\\n' \"$pid\""
	cmd := exec.CommandContext(ctx, "sh", "-c", launch, "task-launch", private)
	cancelStarted := filepath.Join(root, "cancel-started")
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "TASK_CALL_COUNT="+calls, "TASK_ARGS_LOG="+argsLog, "TASK_TEST_MODE="+mode, "TASK_CANCEL_STARTED="+cancelStarted, "TASK_OUTSIDE_FILE="+outsideFile, "AH_REPORT="+reportPath, "AH_MODE="+mode, "AGENTHIVE_TASK_IDLE_SECONDS=300")
	if _, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err)
	}
	if mode == "cancel-second" {
		deadline := time.Now().Add(8 * time.Second)
		for {
			if _, err := os.Stat(cancelStarted); err == nil {
				break
			}
			if time.Now().After(deadline) {
				cancel := exec.Command("sh", "-c", taskCancelScript(), "sh", private)
				_ = cancel.Run()
				_ = follower.Process.Kill()
				_ = follower.Wait()
				t.Fatal("round two did not start")
			}
			time.Sleep(20 * time.Millisecond)
		}
		cancel := exec.Command("sh", "-c", taskCancelScript(), "sh", private)
		if out, err := cancel.CombinedOutput(); err != nil {
			t.Fatalf("cancel chain: %v: %s", err, out)
		}
		_ = follower.Process.Kill()
		_ = follower.Wait()
		return autoContinueFixtureResult{reason: "cancelled", calls: strings.TrimSpace(string(mustReadFile(t, calls)))}
	}
	for {
		if _, err := os.Stat(filepath.Join(private, "exit.code")); err == nil {
			break
		}
		if ctx.Err() != nil {
			cancel := exec.Command("sh", "-c", taskCancelScript(), "sh", private)
			_ = cancel.Run()
			t.Fatalf("runner did not stop: %v", ctx.Err())
		}
		time.Sleep(20 * time.Millisecond)
	}
	reasonBytes, err := os.ReadFile(filepath.Join(private, "autoContinue.stopReason"))
	if err != nil {
		t.Fatalf("read stop reason: %v", err)
	}
	callBytes, _ := os.ReadFile(calls)
	outputBytes, _ := os.ReadFile(filepath.Join(private, "out.log"))
	if err := follower.Wait(); err != nil {
		t.Fatalf("log follower failed: %v", err)
	}
	argBytes, _ := os.ReadFile(argsLog)
	reports, _ := os.ReadFile(reportPath)
	return autoContinueFixtureResult{reason: strings.TrimSpace(string(reasonBytes)), calls: strings.TrimSpace(string(callBytes)), output: string(outputBytes), followOutput: followed.String(), args: string(argBytes), reports: string(reports)}
}

func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func initAutoContinueGitRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "base"), []byte("base\n"), 0600); err != nil {
		t.Fatal(err)
	}
	commands := [][]string{{"init", "-q", dir}, {"-C", dir, "add", "."}, {"-C", dir, "commit", "-m", "fixture"}}
	for _, args := range commands {
		cmd := exec.Command("git", args...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test Fixture", "GIT_AUTHOR_EMAIL=test@example.invalid", "GIT_COMMITTER_NAME=Test Fixture", "GIT_COMMITTER_EMAIL=test@example.invalid")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
		}
	}
}
