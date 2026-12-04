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
	root := t.TempDir()
	tmpdir := filepath.Join(root, "tmux")
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(tmpdir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(tmux, filepath.Join(bin, "tmux")); err != nil {
		t.Fatal(err)
	}
	codex := filepath.Join(bin, "codex")
	if err := os.WriteFile(codex, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	launcher := "../../charts/agenthive-instance/files/agenthive-session"
	run := func(name string, detach bool) error {
		cmd := exec.Command(launcher, name)
		detachValue := ""
		if detach {
			detachValue = "1"
		}
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "TMUX_TMPDIR="+tmpdir, "AGENTHIVE_SESSION_AGENT=codex", "AGENT_WORKDIR="+root, "HOME="+root, "AGENTHIVE_SESSION_DETACH="+detachValue)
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
