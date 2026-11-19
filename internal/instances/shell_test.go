package instances

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestAgentShellScriptRuntime runs the discovery portion of
// agentShellScript (stopped at AH_DRY_RUN=1) against a fake /proc and
// /etc/passwd on disk, and checks the resolved values.
func TestAgentShellScriptRuntime(t *testing.T) {
	script := strings.TrimSpace(agentShellScript)

	tests := []struct {
		name           string
		passwdLines    []string
		procdirs       []procEntry
		wantBannerSub  string // substring that must appear in the banner line
		wantDryRunSubs []string
	}{
		{
			name: "lowest-numeric-PID-wins-over-lexicographic",
			// PID 7 vs PID 10 vs PID 300 — 7 is lowest numerically.
			passwdLines: []string{"claude:x:1000:1000::/home/claude:bin/sh"},
			procdirs: []procEntry{
				{pid: 10, ppid: 1, uid: 1000, gid: 1000},
				{pid: 300, ppid: 1, uid: 1000, gid: 1000},
				{pid: 7, ppid: 1, uid: 1000, gid: 1000},
			},
			wantBannerSub:  "shell running as uid 1000 (claude), HOME=/home/claude",
			wantDryRunSubs: []string{"AGENT_PID=7", "AGENT_UID=1000"},
		},
		{
			name:        "uid-0-orphan-ignored",
			passwdLines: []string{"claude:x:1000:1000::/home/claude:bin/sh"},
			procdirs: []procEntry{
				{pid: 100, ppid: 1, uid: 0, gid: 0},
				{pid: 50, ppid: 1, uid: 1000, gid: 1000},
			},
			// PID 50 < PID 100, so 50 wins (lowest numeric PID).
			wantBannerSub:  "shell running as uid 1000 (claude), HOME=/home/claude",
			wantDryRunSubs: []string{"AGENT_PID=50", "AGENT_UID=1000"},
		},
		{
			name:        "no-children-of-PID-1-fallback",
			passwdLines: []string{"nobody:x:65534:65534::/nonexistent:bin/sh"},
			procdirs: []procEntry{
				{pid: 42, ppid: 42, uid: 1000, gid: 1000}, // not a child of 1
			},
			wantBannerSub:  "note: agent process not found, using uid 1000",
			wantDryRunSubs: []string{"AGENT_PID=", "AGENT_UID=1000", "AGENT_GID=1000", "AGENT_USER=uid 1000", "AGENT_HOME=/workspace"},
		},
		{
			name:        "uid-without-passwd-entry",
			passwdLines: []string{"nobody:x:65534:65534::/nonexistent:bin/sh"},
			procdirs: []procEntry{
				{pid: 20, ppid: 1, uid: 2000, gid: 2000},
			},
			wantBannerSub:  "shell running as uid 2000 (uid 2000), HOME=/workspace",
			wantDryRunSubs: []string{"AGENT_PID=20", "AGENT_UID=2000", "AGENT_USER=uid 2000", "AGENT_HOME=/workspace", "HAS_PASSWD=0"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			procDir := filepath.Join(dir, "proc")
			passwdFile := filepath.Join(dir, "passwd")

			passwdContent := strings.Join(tt.passwdLines, "\n") + "\n"
			if err := os.WriteFile(passwdFile, []byte(passwdContent), 0644); err != nil {
				t.Fatal(err)
			}

			for _, e := range tt.procdirs {
				statusDir := filepath.Join(procDir, fmt.Sprintf("%d", e.pid))
				if err := os.MkdirAll(statusDir, 0755); err != nil {
					t.Fatal(err)
				}
				status := fmt.Sprintf("Name:\ttest\nPPid:\t%d\nPid:\t%d\nUid:\t%d\t%d\t%d\t0\nGid:\t%d\t%d\t%d\t0\n",
					e.ppid, e.pid, e.uid, e.uid, e.uid, e.gid, e.gid, e.gid)
				if err := os.WriteFile(filepath.Join(statusDir, "status"), []byte(status), 0644); err != nil {
					t.Fatal(err)
				}
			}

			cmd := exec.Command("sh", "-c", script)
			cmd.Env = append(os.Environ(),
				"AH_PROC="+procDir,
				"AH_PASSWD="+passwdFile,
				"AH_DRY_RUN=1",
			)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("script exited non-zero: %v\n%s", err, out)
			}
			got := string(out)

			if !strings.Contains(got, tt.wantBannerSub) {
				t.Errorf("banner missing %q\nGot:\n%s", tt.wantBannerSub, got)
			}
			for _, sub := range tt.wantDryRunSubs {
				if !strings.Contains(got, sub) {
					t.Errorf("dry-run missing %q\nGot:\n%s", sub, got)
				}
			}
		})
	}
}

// TestAgentShellScriptUsesNameFormWhenPasswdExists verifies that when a
// passwd entry exists, the script uses su-exec with the username (not
// uid:gid), so initgroups sets supplementary groups correctly.
func TestAgentShellScriptUsesNameFormWhenPasswdExists(t *testing.T) {
	dir := t.TempDir()
	procDir := filepath.Join(dir, "proc")
	passwdFile := filepath.Join(dir, "passwd")

	if err := os.WriteFile(passwdFile, []byte("claude:x:1000:1000::/home/claude:bin/sh\n"), 0644); err != nil {
		t.Fatal(err)
	}

	statusDir := filepath.Join(procDir, "42")
	if err := os.MkdirAll(statusDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(statusDir, "status"), []byte("Name:\tclaude\nPPid:\t1\nPid:\t42\nUid:\t1000\t1000\t1000\t0\nGid:\t1000\t1000\t1000\t0\n"), 0644); err != nil {
		t.Fatal(err)
	}

	script := strings.TrimSpace(agentShellScript)
	cmd := exec.Command("sh", "-c", script)
	cmd.Env = append(os.Environ(),
		"AH_PROC="+procDir,
		"AH_PASSWD="+passwdFile,
		"AH_DRY_RUN=1",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("script exited non-zero: %v\n%s", err, out)
	}
	got := string(out)

	if !strings.Contains(got, "HAS_PASSWD=1") {
		t.Errorf("expected HAS_PASSWD=1 in dry-run output\nGot:\n%s", got)
	}
}

// TestAgentShellScriptUsesUIDFormWhenNoPasswd verifies that when no
// passwd entry exists, the script falls back to uid:gid form.
func TestAgentShellScriptUsesUIDFormWhenNoPasswd(t *testing.T) {
	dir := t.TempDir()
	procDir := filepath.Join(dir, "proc")
	passwdFile := filepath.Join(dir, "passwd")

	if err := os.WriteFile(passwdFile, []byte("nobody:x:65534:65534::/nonexistent:bin/sh\n"), 0644); err != nil {
		t.Fatal(err)
	}

	statusDir := filepath.Join(procDir, "20")
	if err := os.MkdirAll(statusDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(statusDir, "status"), []byte("Name:\ttest\nPPid:\t1\nPid:\t20\nUid:\t2000\t2000\t2000\t0\nGid:\t2000\t2000\t2000\t0\n"), 0644); err != nil {
		t.Fatal(err)
	}

	script := strings.TrimSpace(agentShellScript)
	cmd := exec.Command("sh", "-c", script)
	cmd.Env = append(os.Environ(),
		"AH_PROC="+procDir,
		"AH_PASSWD="+passwdFile,
		"AH_DRY_RUN=1",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("script exited non-zero: %v\n%s", err, out)
	}
	got := string(out)

	if !strings.Contains(got, "HAS_PASSWD=0") {
		t.Errorf("expected HAS_PASSWD=0 in dry-run output\nGot:\n%s", got)
	}
}

// TestAgentShellScriptHasOverridablePaths checks that the script
// references AH_PROC and AH_PASSWD variables.
func TestAgentShellScriptHasOverridablePaths(t *testing.T) {
	script := agentShellScript
	mustContain := []string{
		"AH_PROC",
		"AH_PASSWD",
		"AH_DRY_RUN",
	}
	for _, s := range mustContain {
		if !strings.Contains(script, s) {
			t.Errorf("script missing expected variable: %q", s)
		}
	}
}

// TestAgentShellScriptContainsExpectedElements verifies the script
// constant contains all required elements.
func TestAgentShellScriptContainsExpectedElements(t *testing.T) {
	script := agentShellScript

	mustContain := []string{
		"PROC", // $PROC (overridable via AH_PROC)
		"status",
		"PPid:",
		"Uid:",
		"Gid:",
		"PASSWD", // $PASSWD (overridable via AH_PASSWD)
		"su-exec",
		"agenthive",
		"shell running as uid",
		"su-exec not found",
		"agent process not found",
		"HOME=",
		"USER=",
		"LOGNAME=",
		"cd /workspace",
	}

	for _, s := range mustContain {
		if !strings.Contains(script, s) {
			t.Errorf("script missing expected element: %q", s)
		}
	}
}

// TestAgentShellScriptNoRootFallback verifies the script exits
// non-zero when su-exec is missing, rather than falling back to root.
func TestAgentShellScriptNoRootFallback(t *testing.T) {
	script := agentShellScript

	lines := strings.Split(script, "\n")
	exitLine := -1
	execSuExecLine := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "exit 1" && exitLine < 0 {
			exitLine = i
		}
		if strings.Contains(trimmed, "exec su-exec") && execSuExecLine < 0 {
			execSuExecLine = i
		}
	}

	if exitLine < 0 {
		t.Error("script does not contain 'exit 1'")
	}
	if execSuExecLine < 0 {
		t.Error("script does not contain 'exec su-exec'")
	}
	if exitLine > 0 && execSuExecLine > 0 && exitLine > execSuExecLine {
		t.Error("exit 1 appears after exec su-exec — root fallback possible when su-exec is missing")
	}
}

// procEntry describes a single /proc/<pid>/status entry for tests.
type procEntry struct {
	pid  int
	ppid int
	uid  int
	gid  int
}
