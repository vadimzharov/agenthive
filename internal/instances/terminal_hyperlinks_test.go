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
			if count := strings.Count(string(content), "set -as terminal-features ',xterm*:hyperlinks'"); count != 2 {
				t.Fatalf("entrypoint advertises tmux hyperlinks %d times, want 2 (credentialed and uncredentialed ttyd)", count)
			}
		})
	}
}
