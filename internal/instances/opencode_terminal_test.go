package instances

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenCodeTerminalCommandByVersion(t *testing.T) {
	commands := renderedEntrypointFiles(t, AgentOpenCode, "persistent")["agent-commands.sh"]
	if commands == "" {
		t.Fatal("rendered agent-commands.sh is empty")
	}
	bin := t.TempDir()
	logPath := filepath.Join(bin, "arguments")
	fake := "#!/bin/sh\nif [ \"$1\" = --version ]; then printf '%s\\n' \"$OPENCODE_VERSION\"; else printf '%s\\n' \"$*\" >\"$OPENCODE_LOG\"; fi\n"
	if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte(fake), 0700); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ version, want string }{
		{"1.19.6", "attach http://127.0.0.1:4096"},
		{"v1.19.6", "attach http://127.0.0.1:4096"},
		{"opencode 1.19.6", "attach http://127.0.0.1:4096"},
		{"2.1.0", "--server http://127.0.0.1:4096"},
		{"2.11.3", "--server http://127.0.0.1:4096"},
		{"2.6.7", "--server http://127.0.0.1:4096"},
		{"unreadable", "--server http://127.0.0.1:4096"},
	} {
		t.Run(tc.version, func(t *testing.T) {
			cmd := exec.Command("/bin/sh", "-c", commands+"\nagent_terminal\n")
			cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "OPENCODE_VERSION=" + tc.version, "OPENCODE_LOG=" + logPath}
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("agent_terminal failed: %v: %s", err, strings.TrimSpace(string(output)))
			}
			got, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatalf("reading command log: %v", err)
			}
			if strings.TrimSpace(string(got)) != tc.want {
				t.Fatalf("terminal command = %q, want %q", strings.TrimSpace(string(got)), tc.want)
			}
		})
	}
}
