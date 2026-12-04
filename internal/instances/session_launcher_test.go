package instances

import (
	"os"
	"os/exec"
	"path/filepath"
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
	if err := os.WriteFile(codex, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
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
		cmd := exec.Command(script, "-q", "-e", "-c", launcher+" "+name, "/dev/null")
		detachValue := ""
		if detach {
			detachValue = "1"
		}
		cmd.Env = []string{
			"PATH=" + bin + ":" + filepath.Dir(tmux) + ":/usr/bin:/bin",
			"TMUX_TMPDIR=" + tmpdir,
			"AGENTHIVE_SESSION_AGENT=codex",
			"AGENT_WORKDIR=" + root,
			"HOME=" + root,
			"AGENTHIVE_SESSION_DETACH=" + detachValue,
		}
		return cmd.Run()
	}
	if err := run("first", false); err != nil {
		t.Fatalf("first attach-or-create failed on a fresh server: %v", err)
	}
	if err := run("second", true); err != nil {
		t.Fatalf("detached session create failed: %v", err)
	}
	if err := run("second", true); err == nil {
		t.Fatal("second detached create unexpectedly succeeded")
	}
}
