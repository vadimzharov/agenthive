package instances

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	"sigs.k8s.io/yaml"
)

// TestTaskJobHandoffWatcherRendering verifies the task Job renders with the
// task-start init container, the TASK_TIMEOUT_SECONDS env var, and the
// task-start volume + volumeMount.
func TestTaskJobHandoffWatcherRendering(t *testing.T) {
	for _, agent := range []AgentType{AgentOpenCode, AgentClaude, AgentCodex} {
		t.Run(string(agent), func(t *testing.T) {
			values := goldenBeforeValues(t, agent, "task", false, false)
			manifests := renderInstanceChart(t, values)
			job, err := findTaskJob(manifests)
			if err != nil {
				t.Fatalf("find task Job: %v", err)
			}
			spec := job.Spec.Template.Spec

			// Check task-start init container.
			foundInit := false
			for _, ic := range spec.InitContainers {
				if ic.Name == "task-start" {
					foundInit = true
					if ic.Command == nil || len(ic.Command) != 3 || ic.Command[0] != "sh" || ic.Command[1] != "-c" {
						t.Fatalf("task-start init container command: %v", ic.Command)
					}
					if !strings.Contains(ic.Command[2], "date +%s") {
						t.Fatalf("task-start init container does not write epoch: %s", ic.Command[2])
					}
					break
				}
			}
			if !foundInit {
				t.Fatal("task-start init container not found")
			}

			// Check task-start volume.
			foundVol := false
			for _, v := range spec.Volumes {
				if v.Name == "task-start" {
					foundVol = true
					break
				}
			}
			if !foundVol {
				t.Fatal("task-start volume not found")
			}

			// Check agent container env and volumeMount.
			foundAgent := false
			for _, c := range spec.Containers {
				if c.Name != "agent" {
					continue
				}
				foundAgent = true
				foundTimeout := false
				for _, e := range c.Env {
					if e.Name == "TASK_TIMEOUT_SECONDS" {
						foundTimeout = true
						break
					}
				}
				if !foundTimeout {
					t.Fatal("TASK_TIMEOUT_SECONDS env not found on agent container")
				}
				foundMount := false
				for _, m := range c.VolumeMounts {
					if m.Name == "task-start" {
						foundMount = true
						if !m.ReadOnly {
							t.Fatal("task-start volumeMount should be readOnly")
						}
						break
					}
				}
				if !foundMount {
					t.Fatal("task-start volumeMount not found on agent container")
				}
				break
			}
			if !foundAgent {
				t.Fatal("agent container not found")
			}
		})
	}
}

func findTaskJob(manifests map[string]string) (*batchv1.Job, error) {
	for _, content := range manifests {
		var job batchv1.Job
		if err := yaml.Unmarshal([]byte(content), &job); err != nil {
			continue
		}
		if job.Kind == "Job" && job.Labels["agenthive.io/role"] == "agent" {
			return &job, nil
		}
	}
	return nil, os.ErrNotExist
}

// TestStripTaskEndedByMarker tests the marker parser used by the controller:
// the marker counts only right before the handoff frame with the same nonce.
func TestStripTaskEndedByMarker(t *testing.T) {
	frame := "AGENTHIVE-HANDOFF-BEGIN n1\nYg==\nAGENTHIVE-HANDOFF-END n1 x"
	tests := []struct {
		name, input, wantOutput, wantReason string
	}{
		{"marker before its frame", "out\nAGENTHIVE-ENDED-BY handoff n1\n" + frame, "out\n" + frame, "handoff"},
		{"nonce mismatch", "out\nAGENTHIVE-ENDED-BY handoff n2\n" + frame, "out\nAGENTHIVE-ENDED-BY handoff n2\n" + frame, ""},
		{"agent-printed marker not before a frame", "AGENTHIVE-ENDED-BY handoff n1\nmore output\n" + frame, "AGENTHIVE-ENDED-BY handoff n1\nmore output\n" + frame, ""},
		{"marker without frame", "out\nAGENTHIVE-ENDED-BY handoff n1", "out\nAGENTHIVE-ENDED-BY handoff n1", ""},
		{"no marker", "no marker here", "no marker here", ""},
		{"empty", "", "", ""},
		{"bare word", "AGENTHIVE-ENDED-BY\n" + frame, "AGENTHIVE-ENDED-BY\n" + frame, ""},
	}
	for _, tc := range tests {
		output, reason := stripTaskEndedByMarker(tc.input)
		if output != tc.wantOutput || reason != tc.wantReason {
			t.Errorf("%s: got (%q, %q), want (%q, %q)", tc.name, output, reason, tc.wantOutput, tc.wantReason)
		}
	}
}

// TestTaskHandoffWatcherScriptExists verifies the watcher script is embedded
// in the chart and readable by Go.
func TestTaskHandoffWatcherScriptExists(t *testing.T) {
	if taskHandoffWatcherScript == "" {
		t.Fatal("taskHandoffWatcherScript is empty")
	}
	// Basic sanity: should contain the argument parsing line.
	if !strings.Contains(taskHandoffWatcherScript, "sid=$1") {
		t.Fatal("watcher script does not contain expected argument parsing")
	}
}

func TestAgentTaskMarkerParsingWithStripOrder(t *testing.T) {
	input := "line1\nAGENTHIVE-ENDED-BY handoff abc\nAGENTHIVE-HANDOFF-BEGIN abc\nYg==\nAGENTHIVE-HANDOFF-END abc d41d8cd98f00b204e9800998ecf8427e"
	output, endedBy := stripTaskEndedByMarker(input)
	if endedBy != "handoff" {
		t.Fatalf("endedBy=%q, want handoff", endedBy)
	}
	if !strings.Contains(output, "AGENTHIVE-HANDOFF-BEGIN abc") || strings.Contains(output, "AGENTHIVE-ENDED-BY") {
		t.Fatalf("output after strip = %q", output)
	}
}

// TestTaskJobInitContainerOrder verifies the task-start init container
// comes before the passwd init container (it must run first to write the
// epoch before the agent container starts).
func TestTaskJobInitContainerOrder(t *testing.T) {
	values := goldenBeforeValues(t, AgentClaude, "task", false, false)
	manifests := renderInstanceChart(t, values)
	job, err := findTaskJob(manifests)
	if err != nil {
		t.Fatalf("find task Job: %v", err)
	}
	spec := job.Spec.Template.Spec
	taskStartIdx := -1
	passwdIdx := -1
	for i, ic := range spec.InitContainers {
		if ic.Name == "task-start" {
			taskStartIdx = i
		}
		if strings.Contains(ic.Name, "passwd") {
			passwdIdx = i
		}
	}
	if taskStartIdx < 0 {
		t.Fatal("task-start init container not found")
	}
	if passwdIdx < 0 {
		t.Fatal("passwd init container not found")
	}
	if taskStartIdx > passwdIdx {
		t.Errorf("task-start init container (idx %d) should come before passwd (idx %d)", taskStartIdx, passwdIdx)
	}
}

// TestTaskHandoffWatcherGoldenFiles verifies the golden runner scripts
// still contain the watcher invocation.
func TestTaskHandoffWatcherGoldenFiles(t *testing.T) {
	dir := filepath.Join("testdata", "taskrunner")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Skipf("testdata/taskrunner not found: %v", err)
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".sh") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", entry.Name(), err)
		}
		content := string(data)
		if !strings.Contains(content, "watcher_pid") {
			t.Errorf("%s: missing watcher_pid (watcher not started)", entry.Name())
		}
		if !strings.Contains(content, "wait \"$watcher_pid\"") {
			t.Errorf("%s: missing wait for watcher", entry.Name())
		}
	}
}

// TestAgentTaskEndsOnIdleHandoff runs the rendered task-mode agent_task with
// a fake CLI (#1166): one that writes a valid handoff, starts a background
// job and then idles is ended by the watcher (exit 0, marker before the
// frame, background job gone); one that fails without a handoff keeps its
// own exit code.
func TestAgentTaskEndsOnIdleHandoff(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("setsid not available")
	}
	files := renderedEntrypointFiles(t, AgentOpenCode, "task")
	commands := files["agent-commands.sh"]
	start := strings.Index(commands, "agent_task() {")
	if start < 0 {
		t.Fatalf("agent_task not found:\n%s", commands)
	}
	end := strings.Index(commands[start:], "\n}\n")
	if end < 0 {
		t.Fatal("agent_task has no end")
	}
	fn := commands[start : start+end+3]

	run := func(t *testing.T, fakeCLI string, extraEnv ...string) (string, int, string) {
		dir := t.TempDir()
		bin := filepath.Join(dir, "bin")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"opencode", "claude", "codex", "pi"} {
			if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+fakeCLI), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		watcher := filepath.Join(dir, "watcher.sh")
		if err := os.WriteFile(watcher, []byte(taskHandoffWatcherScript), 0o755); err != nil {
			t.Fatal(err)
		}
		script := strings.NewReplacer(
			"/etc/agent-entrypoint/task-handoff-watcher.sh", watcher,
			"/tmp/.agenthive-task-start/epoch", filepath.Join(dir, "epoch"),
			"/tmp/.agenthive-task", filepath.Join(dir, "task"),
		).Replace(fn) + "\nagent_task\n"
		cmd := exec.Command("sh", "-c", script)
		cmd.Env = append(os.Environ(),
			"PATH="+bin+":"+os.Getenv("PATH"),
			"AGENT_TASK_INSTRUCTIONS=do it",
			"AGENTHIVE_HANDOFF_FILE="+filepath.Join(dir, "handoff.md"),
			"AGENTHIVE_HANDOFF_MAX_BYTES=8192",
			"AGENTHIVE_TASK_IDLE_SECONDS=2",
			"AGENTHIVE_TASK_WATCH_POLL_SECONDS=1",
			"FAKE_DIR="+dir,
		)
		for _, e := range extraEnv {
			e = strings.ReplaceAll(e, "@DIR@", dir)
			if strings.HasPrefix(e, "EPOCH_NOW=") {
				if err := os.WriteFile(filepath.Join(dir, "epoch"), []byte(fmt.Sprintf("%d\n", time.Now().Unix())), 0o644); err != nil {
					t.Fatal(err)
				}
				continue
			}
			cmd.Env = append(cmd.Env, e)
		}
		done := make(chan struct{})
		var out []byte
		var err error
		go func() { out, err = cmd.CombinedOutput(); close(done) }()
		select {
		case <-done:
		case <-time.After(60 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatal("agent_task did not finish within 60s")
		}
		code := 0
		if exitErr, ok := err.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return string(out), code, dir
	}

	t.Run("valid handoff then idle with a background job", func(t *testing.T) {
		out, code, dir := run(t, `echo working
printf -- '---\noutcome: completed\n---\nDone.\n' > "$AGENTHIVE_HANDOFF_FILE"
sleep 300 &
echo $! > "$FAKE_DIR/bg.pid"
sleep 300
`)
		if code != 0 {
			t.Fatalf("exit code = %d, want 0\n%s", code, out)
		}
		stripped, endedBy := stripTaskEndedByMarker(out)
		if endedBy != "handoff" {
			t.Fatalf("endedBy = %q, want handoff\n%s", endedBy, out)
		}
		if _, handoff := stripTaskHandoffFrame(stripped, 8192); handoff.State != TaskHandoffSubmitted || handoff.Outcome != TaskHandoffOutcome("completed") {
			t.Fatalf("handoff = %+v\n%s", handoff, out)
		}
		pid, err := os.ReadFile(filepath.Join(dir, "bg.pid"))
		if err != nil {
			t.Fatal(err)
		}
		if err := exec.Command("kill", "-0", strings.TrimSpace(string(pid))).Run(); err == nil {
			t.Fatalf("background job %s still running", strings.TrimSpace(string(pid)))
		}
	})

	t.Run("background jobs in their own session or orphaned still end", func(t *testing.T) {
		out, code, dir := run(t, `printf -- '---\noutcome: completed\n---\nDone.\n' > "$AGENTHIVE_HANDOFF_FILE"
setsid sleep 301 &
echo $! > "$FAKE_DIR/own-session.pid"
( setsid sh -c 'echo $$ > "$FAKE_DIR/orphan.pid"; exec sleep 302' & )
sleep 300
`)
		orphan, _ := os.ReadFile(filepath.Join(dir, "orphan.pid"))
		if p := strings.TrimSpace(string(orphan)); p != "" {
			defer exec.Command("kill", "-KILL", p).Run()
		}
		if code != 0 {
			t.Fatalf("exit code = %d, want 0\n%s", code, out)
		}
		if _, endedBy := stripTaskEndedByMarker(out); endedBy != "handoff" {
			t.Fatalf("endedBy = %q, want handoff\n%s", endedBy, out)
		}
		pid, err := os.ReadFile(filepath.Join(dir, "own-session.pid"))
		if err != nil {
			t.Fatal(err)
		}
		if err := exec.Command("kill", "-0", strings.TrimSpace(string(pid))).Run(); err == nil {
			t.Fatalf("background job in its own session (%s) still running", strings.TrimSpace(string(pid)))
		}
	})

	t.Run("valid handoff near the deadline ends the run before the idle window", func(t *testing.T) {
		start := time.Now()
		out, code, _ := run(t, `printf -- '---\noutcome: completed\n---\nDone.\n' > "$AGENTHIVE_HANDOFF_FILE"
while :; do echo still printing; sleep 1; done
`, "AGENTHIVE_TASK_IDLE_SECONDS=300", "TASK_TIMEOUT_SECONDS=35", "EPOCH_NOW=1")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0\n%s", code, out)
		}
		if _, endedBy := stripTaskEndedByMarker(out); endedBy != "handoff" {
			t.Fatalf("endedBy = %q, want handoff\n%s", endedBy, out)
		}
		if took := time.Since(start); took > 30*time.Second {
			t.Fatalf("took %s, want under 30s (35s timeout minus the 30s margin)", took)
		}
	})

	t.Run("failure without handoff keeps the CLI exit code", func(t *testing.T) {
		out, code, _ := run(t, "echo boom\nexit 3\n")
		if code != 3 {
			t.Fatalf("exit code = %d, want 3\n%s", code, out)
		}
		if strings.Contains(out, "AGENTHIVE-ENDED-BY") {
			t.Fatalf("unexpected marker\n%s", out)
		}
	})
}

// TestTaskRunnerEndsOnIdleHandoff runs a persistent-agent runner.sh with the
// real `timeout` (GNU timeout moves the CLI into its own process group) and a
// fake CLI that writes a valid handoff, leaves a background job running and
// idles: the watcher ends the CLI and the job, and the task exits 0 with
// ended-by=handoff (#1166).
func TestTaskRunnerEndsOnIdleHandoff(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("setsid not available")
	}
	oldPrivateDir := taskPrivateDir
	defer func() { taskPrivateDir = oldPrivateDir }()
	for _, agent := range []AgentType{AgentCodex, AgentOpenCode} {
		t.Run(string(agent), func(t *testing.T) {
			root := t.TempDir()
			taskPrivateDir = func(string) string { return filepath.Join(root, "private") }
			bin := filepath.Join(root, "bin")
			private := taskPrivateDir("x")
			for _, d := range []string{bin, private} {
				if err := os.MkdirAll(d, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			fake := "#!/bin/sh\necho working\nprintf -- '---\\noutcome: completed\\n---\\nDone.\\n' > \"$AGENTHIVE_HANDOFF_FILE\"\n" +
				"sleep 300 &\necho $! > \"$BGPID\"\nsleep 300\n"
			if err := os.WriteFile(filepath.Join(bin, string(agent)), []byte(fake), 0o755); err != nil {
				t.Fatal(err)
			}
			script, err := taskRunnerScript(agent, "0123456789abcdef", filepath.Join(root, "work"), TaskRequest{Instructions: "hi", TimeoutSeconds: 600})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(private, "instructions"), []byte("hi"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(private, "runner.sh"), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			outlog := filepath.Join(private, "out.log")
			f, err := os.Create(outlog)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			bgpid := filepath.Join(root, "bg.pid")
			cmd := exec.Command("sh", filepath.Join(private, "runner.sh"))
			cmd.Dir = private
			cmd.Stdout, cmd.Stderr = f, f
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "BGPID="+bgpid,
				"AGENTHIVE_TASK_IDLE_SECONDS=2", "AGENTHIVE_TASK_WATCH_POLL_SECONDS=1")
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			select {
			case <-done:
			case <-time.After(60 * time.Second):
				_ = cmd.Process.Kill()
				t.Fatal("runner did not finish within 60s")
			}
			code, _ := os.ReadFile(filepath.Join(private, "exit.code"))
			if strings.TrimSpace(string(code)) != "0" {
				out, _ := os.ReadFile(outlog)
				t.Fatalf("exit.code = %q, want 0\n%s", code, out)
			}
			endedBy, _ := os.ReadFile(filepath.Join(private, "ended-by"))
			if strings.TrimSpace(string(endedBy)) != "handoff" {
				t.Fatalf("ended-by = %q, want handoff", endedBy)
			}
			pid, err := os.ReadFile(bgpid)
			if err != nil {
				t.Fatal(err)
			}
			if err := exec.Command("kill", "-0", strings.TrimSpace(string(pid))).Run(); err == nil {
				t.Fatalf("background job %s still running", strings.TrimSpace(string(pid)))
			}
		})
	}
}
