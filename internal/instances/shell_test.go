package instances

import (
	"strings"
	"testing"
)

func TestParseShellAsParam(t *testing.T) {
	// Tested via the apiserver package; this file tests the shell script
	// constant and agent identity resolution logic.
}

func TestAgentShellScriptContainsExpectedElements(t *testing.T) {
	script := agentShellScript

	mustContain := []string{
		"/proc/[0-9]*/status",
		"PPid:",
		"Uid:",
		"Gid:",
		"/etc/passwd",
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

func TestAgentShellScriptNoRootFallback(t *testing.T) {
	// The script must NOT fall back to running as root when su-exec is
	// missing. It should exit non-zero instead.
	script := agentShellScript

	lines := strings.Split(script, "\n")
	exitLine := -1
	execSuExecLine := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "exit 1" && exitLine < 0 {
			// Only count the first exit 1 (after su-exec not found)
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
