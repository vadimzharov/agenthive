package instances

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

func TestSessionLauncherStartsFreshTmuxServer(t *testing.T) {
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed")
	}
	script, err := exec.LookPath("script")
	if err != nil {
		t.Skip("script is not installed")
	}
	root := t.TempDir()
	tmpdir := filepath.Join(root, "tmux")
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(tmpdir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	codex := filepath.Join(bin, "codex")
	// The fake agent exits at once (so the attaching first run returns),
	// unless the hold file exists: then detached sessions stay alive.
	hold := filepath.Join(root, "hold")
	if err := os.WriteFile(codex, []byte("#!/bin/sh\n[ -f "+hold+" ] && sleep 30\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	launcher, err := filepath.Abs("../../charts/agenthive-instance/files/agenthive-session")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd := exec.Command(tmux, "kill-server")
		cmd.Env = []string{"TMUX_TMPDIR=" + tmpdir, "HOME=" + root}
		_ = cmd.Run()
	})
	run := func(name string, detach bool) error {
		cmd := exec.Command(script, "-q", "-e", "-c", "/bin/sh "+launcher+" "+name, "/dev/null")
		detachValue := ""
		if detach {
			detachValue = "1"
		}
		cmd.Env = []string{
			"PATH=" + bin + ":" + filepath.Dir(tmux) + ":/usr/bin:/bin",
			"TMUX_TMPDIR=" + tmpdir,
			"AGENTHIVE_ENTRYPOINT_DIR=" + writeEntrypointDir(t, AgentCodex),
			"AGENT_WORKDIR=" + root,
			"HOME=" + root,
			"TERM=xterm-256color",
			"AGENTHIVE_SESSION_DETACH=" + detachValue,
		}
		return cmd.Run()
	}
	if err := run("first", false); err != nil {
		t.Fatalf("first attach-or-create failed on a fresh server: %v", err)
	}
	if err := os.WriteFile(hold, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := run("second", true); err != nil {
		t.Fatalf("detached session create failed: %v", err)
	}
	if err := run("second", true); err == nil {
		t.Fatal("second detached create unexpectedly succeeded")
	}
	// tmux targets match by prefix unless written "=name": an existing
	// "tab-23" must not make "tab-2" look taken.
	if err := run("tab-23", true); err != nil {
		t.Fatalf("detached create of tab-23 failed: %v", err)
	}
	if err := run("tab-2", true); err != nil {
		t.Fatalf("tab-2 refused while tab-23 exists (prefix match): %v", err)
	}
}

func TestSessionLauncherOpencodeCase(t *testing.T) {
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed")
	}
	script, err := exec.LookPath("script")
	if err != nil {
		t.Skip("script is not installed")
	}
	root := t.TempDir()
	tmpdir := filepath.Join(root, "tmux")
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(tmpdir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	// Fake opencode that reports a version and records its arguments.
	logFile := filepath.Join(root, "opencode.log")
	opencode := filepath.Join(bin, "opencode")
	if err := os.WriteFile(opencode, []byte("#!/bin/sh\nif [ \"$1\" = --version ]; then printf '%s\\n' \"$OPENCODE_VERSION\"; exit 0; fi\necho \"$@\" >> "+logFile+"\nsleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	// Fake httpd so `opencode attach http://127.0.0.1:4096` doesn't fail
	// trying to connect.
	launcher, err := filepath.Abs("../../charts/agenthive-instance/files/agenthive-session")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd := exec.Command(tmux, "kill-server")
		cmd.Env = []string{"TMUX_TMPDIR=" + tmpdir, "HOME=" + root}
		_ = cmd.Run()
	})
	for i, tc := range []struct{ version, want string }{
		{"1.19.6", "attach http://127.0.0.1:4096"},
		{"2.6.7", "--server http://127.0.0.1:4096"},
		{"unreadable", "--server http://127.0.0.1:4096"},
	} {
		cmd := exec.Command(script, "-q", "-e", "-c", "/bin/sh "+launcher+" tab-"+strconv.Itoa(i), "/dev/null")
		cmd.Env = []string{
			"PATH=" + bin + ":" + filepath.Dir(tmux) + ":/usr/bin:/bin",
			"TMUX_TMPDIR=" + tmpdir,
			"AGENTHIVE_ENTRYPOINT_DIR=" + writeEntrypointDir(t, AgentOpenCode),
			"AGENT_WORKDIR=" + root, "HOME=" + root,
			"AGENTHIVE_SESSION_DETACH=1", "OPENCODE_VERSION=" + tc.version,
		}
		if err := cmd.Run(); err != nil {
			t.Fatalf("opencode detach create (%s) failed: %v", tc.version, err)
		}
	}
	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("reading opencode log: %v", err)
	}
	for _, want := range []string{"attach http://127.0.0.1:4096", "--server http://127.0.0.1:4096"} {
		if !stringsContains(string(data), want) {
			t.Fatalf("opencode command %q missing from log: %s", want, string(data))
		}
	}
}

func stringsContains(s, substr string) bool {
	return len(s) > 0 && len(substr) > 0 && func() bool {
		for i := 0; i <= len(s)-len(substr); i++ {
			if s[i:i+len(substr)] == substr {
				return true
			}
		}
		return false
	}()
}
