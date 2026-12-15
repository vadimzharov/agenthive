package instances

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

// renderedEntrypointFiles renders the agent-entrypoint ConfigMap for an
// agent type (its agent: block from the seed, as the provisioner builds it)
// and returns its data: agent-entrypoint.sh, agent-commands.sh, setup.sh,
// agenthive-session, task-wait.sh.
func renderedEntrypointFiles(t *testing.T, agent AgentType, mode string) map[string]string {
	t.Helper()
	values := baseValues()
	values["agentType"] = string(agent)
	values["mode"] = mode
	if mode == "task" {
		values["task"] = map[string]interface{}{"instructions": "probe", "jobName": "probe", "run": "once"}
	}
	for name, doc := range renderInstanceChart(t, values) {
		if !strings.HasSuffix(name, "agent-entrypoint-configmap.yaml") {
			continue
		}
		var cm corev1.ConfigMap
		if err := yaml.Unmarshal([]byte(doc), &cm); err != nil {
			t.Fatal(err)
		}
		return cm.Data
	}
	t.Fatal("agent-entrypoint ConfigMap not rendered")
	return nil
}

// writeEntrypointDir writes the rendered entrypoint files into a directory a
// test can point AGENTHIVE_ENTRYPOINT_DIR at.
func writeEntrypointDir(t *testing.T, agent AgentType) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range renderedEntrypointFiles(t, agent, "persistent") {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// seedSetup returns a built-in definition's setup script, where the
// agent-specific startup steps live since #639.
func seedSetup(agent AgentType) (string, error) {
	values, err := (&Provisioner{}).buildAgentValues(context.Background(), StoredSpec{AgentType: agent})
	if err != nil {
		return "", err
	}
	return values["setupScript"].(string), nil
}

// TestRenderedEntrypointScriptsParse renders the entrypoint scripts for each
// built-in definition and checks them with `sh -n`, so a quoting mistake in
// a definition's commands or setup fails here, not in a pod.
func TestRenderedEntrypointScriptsParse(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh is not installed")
	}
	for _, agent := range []AgentType{AgentOpenCode, AgentClaude, AgentCodex} {
		for _, mode := range []string{"persistent", "task"} {
			files := renderedEntrypointFiles(t, agent, mode)
			for _, name := range []string{"agent-entrypoint.sh", "agent-commands.sh", "setup.sh", "agenthive-session", "task-wait.sh"} {
				path := filepath.Join(t.TempDir(), name)
				if err := os.WriteFile(path, []byte(files[name]), 0o600); err != nil {
					t.Fatal(err)
				}
				if out, err := exec.Command(sh, "-n", path).CombinedOutput(); err != nil {
					t.Errorf("%s/%s %s: %v\n%s", agent, mode, name, err, out)
				}
			}
			if !strings.Contains(files["agent-commands.sh"], "agent_kind=") {
				t.Errorf("%s/%s agent-commands.sh has no agent_kind", agent, mode)
			}
		}
	}
}

// TestSupervisorLoopInEntrypoint verifies that web-mode agents have the
// supervisor loop and agent_interactive_child in their rendered files
// (#1018).
func TestSupervisorLoopInEntrypoint(t *testing.T) {
	for _, agent := range []AgentType{AgentOpenCode, AgentClaude, AgentCodex} {
		files := renderedEntrypointFiles(t, agent, "persistent")

		cmds := files["agent-commands.sh"]
		entrypoint := files["agent-entrypoint.sh"]

		// agent_interactive_child must be present in agent-commands.sh
		if !strings.Contains(cmds, "agent_interactive_child()") {
			t.Errorf("%s: agent-commands.sh missing agent_interactive_child", agent)
		}

		// agent_interactive must still use exec (for terminal agents)
		if !strings.Contains(cmds, "agent_interactive()") {
			t.Errorf("%s: agent-commands.sh missing agent_interactive", agent)
		}

		// For web agents, entrypoint must have the supervisor loop
		if agent == AgentOpenCode {
			if !strings.Contains(entrypoint, "agent_interactive_child") {
				t.Errorf("%s: entrypoint missing agent_interactive_child call", agent)
			}
			if !strings.Contains(entrypoint, "agenthive-supervisor.pid") {
				t.Errorf("%s: entrypoint missing supervisor pid file", agent)
			}
			if !strings.Contains(entrypoint, "_restart_requested") {
				t.Errorf("%s: entrypoint missing restart flag", agent)
			}
		}
	}
}
