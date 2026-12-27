package instances

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
	// A toolbox's GNU grep can't load its libraries when ttyd starts the
	// launcher, so the launcher must not need it.
	if err := os.WriteFile(filepath.Join(bin, "grep"), []byte("#!/bin/sh\nexit 127\n"), 0700); err != nil {
		t.Fatal(err)
	}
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
	for _, name := range []string{"-x", "Tab", "a_b", "a.b", strings.Repeat("a", 33)} {
		if err := run(name, true); err == nil {
			t.Errorf("session name %q was accepted", name)
		}
	}
	if err := run(strings.Repeat("a", 32), true); err != nil {
		t.Errorf("a 32-character name was refused: %v", err)
	}
}
