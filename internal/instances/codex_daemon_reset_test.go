package instances

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestCodexDaemonReset runs the real _reset_codex_daemon_state shell
// function extracted from the codex seed definition's setup between the marker comments,
// against a temp directory with the stale daemon state from a restored
// saved config.

func TestCodexDaemonReset(t *testing.T) {
	script, err := extractDaemonResetScript()
	if err != nil {
		t.Fatalf("extract daemon reset script: %v", err)
	}

	t.Run("clears stale daemon state, keeps settings.json", func(t *testing.T) {
		dir := t.TempDir()
		codexHome := filepath.Join(dir, ".codex")

		// Set up app-server-daemon with various files.
		daemonDir := filepath.Join(codexHome, "app-server-daemon")
		os.MkdirAll(daemonDir, 0755)
		writeFile(t, filepath.Join(daemonDir, "settings.json"), `{"updater":{"autoUpdateEnabled":false}}`)
		writeFile(t, filepath.Join(daemonDir, "daemon.lock"), "lock-data")
		writeFile(t, filepath.Join(daemonDir, "daemon.pid"), "1234")
		writeFile(t, filepath.Join(daemonDir, "daemon.pid.lock"), "pid-lock")
		writeFile(t, filepath.Join(daemonDir, "daemon-updater.pid.lock"), "updater-lock")
		writeFile(t, filepath.Join(daemonDir, "daemon.stderr.log"), "log-data")
		writeFile(t, filepath.Join(daemonDir, ".hidden"), "hidden-data")

		// Set up app-server-control with a dangling symlink and a file.
		controlDir := filepath.Join(codexHome, "app-server-control")
		os.MkdirAll(controlDir, 0755)
		os.Symlink("/tmp/nonexistent-socket", filepath.Join(controlDir, "app-server-control.sock"))
		writeFile(t, filepath.Join(controlDir, "app-server-startup.lock"), "startup-lock")

		// Run the reset function.
		runDaemonReset(t, codexHome, script)

		// app-server-control should be gone entirely.
		assertFileNotExists(t, controlDir, "app-server-control should be removed")

		// app-server-daemon should exist with only settings.json.
		assertFileExists(t, daemonDir, "app-server-daemon should still exist")
		entries, err := os.ReadDir(daemonDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 {
			t.Fatalf("expected 1 entry in app-server-daemon, got %d: %v", len(entries), entries)
		}
		if entries[0].Name() != "settings.json" {
			t.Fatalf("expected settings.json, got %q", entries[0].Name())
		}

		// settings.json content should be unchanged.
		content := readFile(t, filepath.Join(daemonDir, "settings.json"))
		if content != `{"updater":{"autoUpdateEnabled":false}}` {
			t.Fatalf("settings.json content changed: got %q", content)
		}
	})

	t.Run("both dirs missing is no-op", func(t *testing.T) {
		dir := t.TempDir()
		codexHome := filepath.Join(dir, ".codex")
		os.MkdirAll(codexHome, 0755)

		runDaemonReset(t, codexHome, script)
		// Should not error.
	})

	t.Run("app-server-control is a dangling symlink", func(t *testing.T) {
		dir := t.TempDir()
		codexHome := filepath.Join(dir, ".codex")
		os.MkdirAll(codexHome, 0755)

		// app-server-control is itself a dangling symlink.
		os.Symlink("/tmp/nonexistent-control", filepath.Join(codexHome, "app-server-control"))

		runDaemonReset(t, codexHome, script)

		assertFileNotExists(t, filepath.Join(codexHome, "app-server-control"), "dangling symlink should be removed")
	})
}

func extractDaemonResetScript() (string, error) {
	// The startup steps live in the built-in definition's setup since #639.
	setup, err := seedSetup(AgentCodex)
	if err != nil {
		return "", err
	}
	data := []byte(setup)

	lines := strings.Split(string(data), "\n")
	var buf strings.Builder
	capturing := false
	for _, line := range lines {
		if strings.Contains(line, "AGENTHIVE_CODEX_DAEMON_RESET_START") {
			capturing = true
			continue
		}
		if strings.Contains(line, "AGENTHIVE_CODEX_DAEMON_RESET_END") {
			break
		}
		if capturing {
			buf.WriteString(line)
			buf.WriteString("\n")
		}
	}
	return buf.String(), nil
}

func runDaemonReset(t *testing.T, codexHome, script string) {
	t.Helper()
	wrapper := script + "\n_reset_codex_daemon_state " + codexHome + "\n"
	cmd := exec.Command("sh", "-c", wrapper)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("daemon reset failed: %v\n%s", err, out)
	}
}

func TestCodexSaveExcludes(t *testing.T) {
	// Assert the codex save command has the two new --exclude flags.
	pod := makePod("agent", []string{
		"/opt/agent-tools",
		"/home/codex/.codex",
		"/home/codex/.cache",
		"/workspace",
	})

	excludes := buildTarExcludes(pod, "agent", "/home/codex/.codex",
		agentProfiles[AgentCodex].ConfigSaveExcludes)

	got := sortedExcludes(excludes)
	want := sortedExcludes([]string{
		"./lost+found",
		"./app-server-control",
		"./app-server-daemon",
	})

	if len(got) != len(want) {
		t.Fatalf("got %d excludes, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("excludes[%d]: got %q, want %q", i, got[i], want[i])
		}
	}

	// Also verify the tar command includes them.
	args := buildConfigSaveCommand(agentProfiles[AgentCodex], excludes)
	if len(args) != 9 {
		t.Fatalf("expected 9 args, got %d: %v", len(args), args)
	}
	// Check the excludes are in the command.
	hasExclude := func(s string) bool {
		for _, a := range args {
			if a == s {
				return true
			}
		}
		return false
	}
	if !hasExclude("--exclude=./app-server-control") {
		t.Error("missing --exclude=./app-server-control")
	}
	if !hasExclude("--exclude=./app-server-daemon") {
		t.Error("missing --exclude=./app-server-daemon")
	}
}
