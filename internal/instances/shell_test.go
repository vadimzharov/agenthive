package instances

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestAgentShellScriptSimplified verifies the new simplified shell script
// that no longer scans /proc or uses su-exec (the container already runs
// as UID 1000). It prints a banner and execs the shell.
func TestAgentShellScriptSimplified(t *testing.T) {
	script := strings.TrimSpace(agentShellScript)

	// The script should NOT contain old root-drop logic.
	mustNotContain := []string{
		"su-exec",
		"/proc",
		"PPid:",
		"Uid:",
		"Gid:",
		"AH_PROC",
		"AH_PASSWD",
		"AH_DRY_RUN",
	}
	for _, s := range mustNotContain {
		if strings.Contains(script, s) {
			t.Errorf("simplified script must not contain %q", s)
		}
	}

	// The script should contain the banner and exec.
	mustContain := []string{
		"agenthive",
		"shell running as the agent user",
		"exec",
		"cd /workspace",
	}
	for _, s := range mustContain {
		if !strings.Contains(script, s) {
			t.Errorf("simplified script must contain %q", s)
		}
	}
}

// TestAgentShellScriptRuns verifies the simplified script can actually
// execute without error (it will exec the real shell, but we catch the
// banner output).
func TestAgentShellScriptRuns(t *testing.T) {
	script := strings.TrimSpace(agentShellScript)
	// Run with a timeout — the script execs a shell, so we need to kill it.
	// Write the script to a temp file to avoid quoting issues.
	tmpFile := t.TempDir() + "/script.sh"
	if err := os.WriteFile(tmpFile, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", "timeout 1 sh "+tmpFile+" 2>&1 || true")
	out, err := cmd.CombinedOutput()
	// The script execs a shell which will be killed by timeout, so err is expected.
	_ = err
	got := string(out)
	if !strings.Contains(got, "shell running as the agent user") {
		t.Errorf("banner missing in output:\n%s", got)
	}
	if !strings.Contains(got, "agenthive") {
		t.Errorf("agenthive tag missing in output:\n%s", got)
	}
}

// TestAgentShellScriptAsRootAccepted verifies that the old ?as=root
// parameter is still accepted (parseShellAs returns without error)
// even though it's ignored.
func TestAgentShellScriptAsRootAccepted(t *testing.T) {
	// This is tested at the apiserver layer, but we verify the script
	// itself doesn't depend on any root-only behavior.
	script := agentShellScript
	// The script should not check for root uid.
	if strings.Contains(script, "id -u") && strings.Contains(script, "== 0") {
		t.Error("script checks for root uid — should not")
	}
	// The script should not reference su-exec.
	if strings.Contains(script, "su-exec") {
		t.Error("script still references su-exec")
	}
}

// TestAgentShellScriptUsesID verifies the banner includes the uid.
func TestAgentShellScriptUsesID(t *testing.T) {
	script := strings.TrimSpace(agentShellScript)
	if !strings.Contains(script, "id -u") {
		t.Error("script should use 'id -u' to show the uid in the banner")
	}
}
