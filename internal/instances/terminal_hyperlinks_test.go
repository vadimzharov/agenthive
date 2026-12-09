package instances

import (
	"strings"
	"testing"
)

func TestPersistentEntrypointsAdvertiseTmuxHyperlinks(t *testing.T) {
	content := renderedEntrypointFiles(t, AgentClaude, "persistent")["agent-entrypoint.sh"]
	// tmux setup is delegated to agenthive-session.
	needle := "set -as terminal-features ',xterm*:hyperlinks'"
	if count := strings.Count(content, needle); count != 0 {
		t.Fatalf("entrypoint advertises tmux hyperlinks %d times, want 0 (delegated to agenthive-session)", count)
	}
	if !strings.Contains(content, "-a") || !strings.Contains(content, "/etc/agent-entrypoint/agenthive-session") {
		t.Fatalf("entrypoint does not enable URL args for the shared session launcher")
	}
}
