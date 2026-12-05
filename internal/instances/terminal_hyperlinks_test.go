package instances

import (
	"os"
	"strings"
	"testing"
)

func TestPersistentEntrypointsAdvertiseTmuxHyperlinks(t *testing.T) {
	for _, name := range []string{"claude-entrypoint.sh", "codex-entrypoint.sh", "opencode-entrypoint.sh"} {
		t.Run(name, func(t *testing.T) {
			content, err := os.ReadFile("../../charts/agenthive-instance/files/" + name)
			if err != nil {
				t.Fatal(err)
			}
			// All three agents now delegate tmux setup to agenthive-session.
			needle := "set -as terminal-features ',xterm*:hyperlinks'"
			if count := strings.Count(string(content), needle); count != 0 {
				t.Fatalf("entrypoint advertises tmux hyperlinks %d times, want 0 (delegated to agenthive-session)", count)
			}
			if !strings.Contains(string(content), "-a") || !strings.Contains(string(content), "/etc/agent-entrypoint/agenthive-session") {
				t.Fatalf("entrypoint does not enable URL args for the shared session launcher")
			}
		})
	}
}
