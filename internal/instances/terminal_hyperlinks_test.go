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
			want := 2
			needle := "set -as terminal-features ',xterm*:hyperlinks'"
			if name != "opencode-entrypoint.sh" {
				want = 0 // Claude/Codex delegate tmux setup to agenthive-session.
				if !strings.Contains(string(content), "-a /etc/agent-entrypoint/agenthive-session") {
					t.Fatalf("entrypoint does not enable URL args for the shared session launcher")
				}
			}
			if count := strings.Count(string(content), needle); count != want {
				t.Fatalf("entrypoint advertises tmux hyperlinks %d times, want %d", count, want)
			}
		})
	}
}
