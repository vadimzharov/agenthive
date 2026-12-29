package instances

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

func TestClaudeCodexSessionLauncherChartWiring(t *testing.T) {
	for _, agent := range []string{"claude", "codex", "opencode"} {
		t.Run(agent, func(t *testing.T) {
			values := baseValues()
			values["agentType"] = agent
			rendered := renderInstanceChart(t, values)
			var sts appsv1.StatefulSet
			for name, doc := range rendered {
				if strings.HasSuffix(name, "statefulset.yaml") {
					if err := yaml.Unmarshal([]byte(doc), &sts); err != nil {
						t.Fatal(err)
					}
				}
			}
			container := containerByName(sts.Spec.Template.Spec, "agent")
			if container == nil {
				t.Fatal("agent container missing")
			}
			foundLauncherMount := false
			for _, mount := range container.VolumeMounts {
				if mount.Name == "agent-entrypoint" && mount.MountPath == "/etc/agent-entrypoint" {
					foundLauncherMount = true
				}
			}
			// Each tab runs the definition's terminal command (#639).
			commands := renderedEntrypointFiles(t, AgentType(agent), "persistent")["agent-commands.sh"]
			foundAgentEnv := strings.Contains(commands, "agent_terminal() {")
			if agent == "opencode" {
				foundAgentEnv = foundAgentEnv && strings.Contains(commands, "opencode --version") && strings.Contains(commands, "opencode attach http://127.0.0.1:4096") && strings.Contains(commands, "opencode --server http://127.0.0.1:4096")
			} else {
				want := map[string]string{"claude": `exec "claude" "--add-dir" "$AGENTHIVE_UPLOADS_DIR"`, "codex": `exec "codex"`}[agent]
				foundAgentEnv = foundAgentEnv && strings.Contains(commands, want)
			}
			if !foundAgentEnv || !foundLauncherMount {
				t.Fatalf("session command/mount missing: command=%v mount=%v\n%s", foundAgentEnv, foundLauncherMount, commands)
			}
			var config corev1.ConfigMap
			for name, doc := range rendered {
				if strings.HasSuffix(name, "agent-entrypoint-configmap.yaml") {
					if err := yaml.Unmarshal([]byte(doc), &config); err != nil {
						t.Fatal(err)
					}
				}
			}
			launcher := config.Data["agenthive-session"]
			if !strings.Contains(launcher, "AGENTHIVE_SESSION_DETACH") || !strings.Contains(launcher, "new-session -d") || !strings.Contains(launcher, "terminal-features") {
				t.Fatal("shared launcher is missing exec-only detached-session mode or tmux setup")
			}
			if !strings.Contains(launcher, "agent_terminal") {
				t.Fatal("shared launcher does not call agent_terminal")
			}
		})
	}
}

func TestChatWakeLaunchersRenderOnlyWithChat(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{false: "off", true: "on"}[enabled], func(t *testing.T) {
			values := baseValues()
			values["agent"] = map[string]interface{}{"chat": map[string]interface{}{"enabled": enabled}}
			var config corev1.ConfigMap
			for name, doc := range renderInstanceChart(t, values) {
				if strings.HasSuffix(name, "agent-entrypoint-configmap.yaml") {
					if err := yaml.Unmarshal([]byte(doc), &config); err != nil {
						t.Fatal(err)
					}
				}
			}
			_, common := config.Data["agenthive-session-common"]
			_, wake := config.Data["agenthive-session-wake"]
			if common != enabled || wake != enabled {
				t.Fatalf("chat launchers present: common=%t wake=%t, chat=%t", common, wake, enabled)
			}
			if enabled && (!strings.Contains(config.Data["agenthive-session"], "agenthive-session-common") || !strings.Contains(config.Data["agenthive-session-wake"], "agenthive_tmux_run")) {
				t.Fatal("Chat launchers don't share the tmux setup")
			}
		})
	}
}
