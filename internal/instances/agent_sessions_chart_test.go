package instances

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/agentseeds"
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

func TestWakeValuesReachChartOnlyWithChat(t *testing.T) {
	p := seededDefinitions(t)
	for _, seed := range agentseeds.Seeds() {
		t.Run(seed.ID, func(t *testing.T) {
			definition, ok := agentseeds.CanonicalSeed(seed.ID)
			if !ok || definition.Spec.Interactive == nil || definition.Spec.Interactive.Wake == nil {
				t.Fatal("built-in definition has no wake policy")
			}
			for _, enabled := range []bool{false, true} {
				name := "without-chat"
				capabilities := map[string]json.RawMessage{}
				if enabled {
					name = "with-chat"
					capabilities["chat"] = json.RawMessage(`{}`)
				}
				t.Run(name, func(t *testing.T) {
					agent, err := p.buildAgentValues(context.Background(), StoredSpec{AgentType: AgentType(seed.ID), Mode: "persistent", Capabilities: capabilities})
					if err != nil {
						t.Fatal(err)
					}
					values := baseValues()
					values["agent"] = agent
					values["agentType"] = seed.ID
					values["agenthiveChat"] = map[string]interface{}{"enabled": enabled}
					rendered := renderInstanceChart(t, values)
					var sts appsv1.StatefulSet
					var entrypoint corev1.ConfigMap
					var files corev1.ConfigMap
					for path, doc := range rendered {
						switch {
						case strings.HasSuffix(path, "statefulset.yaml"):
							if err := yaml.Unmarshal([]byte(doc), &sts); err != nil {
								t.Fatal(err)
							}
						case strings.HasSuffix(path, "agent-entrypoint-configmap.yaml"):
							if err := yaml.Unmarshal([]byte(doc), &entrypoint); err != nil {
								t.Fatal(err)
							}
						case strings.HasSuffix(path, "agent-files-configmap.yaml"):
							if err := yaml.Unmarshal([]byte(doc), &files); err != nil {
								t.Fatal(err)
							}
						}
					}
					container := containerByName(sts.Spec.Template.Spec, "agent")
					if container == nil {
						t.Fatal("agent container missing")
					}
					hasSessionEnv, waitEnv := false, ""
					for _, env := range container.Env {
						if env.Name == "AGENTHIVE_SESSION_WAIT" {
							waitEnv = env.Value
						}
						if env.Name == "AGENTHIVE_SESSION_ENV" && env.Value == definition.Spec.Interactive.Wake.SessionEnv {
							hasSessionEnv = true
						}
					}
					wantWait := ""
					if enabled && len(definition.Spec.Interactive.Wake.Send) == 0 {
						wantWait = "background"
					}
					if waitEnv != wantWait {
						t.Fatalf("AGENTHIVE_SESSION_WAIT = %q, want %q", waitEnv, wantWait)
					}
					wakeFile := false
					for _, item := range agent["files"].([]map[string]interface{}) {
						if item["path"] == "/etc/agenthive/chat/wake-check.sh" {
							// Mounted, not copied at the start: the agent's user can't write to /etc.
							for _, mount := range container.VolumeMounts {
								if mount.MountPath == item["path"] && mount.SubPath == item["key"] && mount.ReadOnly {
									wakeFile = strings.Contains(files.Data[mount.SubPath], "exec ")
								}
							}
						}
					}
					if enabled {
						if !hasSessionEnv || !wakeFile || entrypoint.Data["agenthive-session-common"] == "" || entrypoint.Data["agenthive-session-wake"] == "" || !strings.Contains(entrypoint.Data["agenthive-session"], "agenthive-session-common") {
							t.Fatalf("Chat wake wiring missing: env=%t file=%t session-launcher=%t wake-launcher=%t", hasSessionEnv, wakeFile, strings.Contains(entrypoint.Data["agenthive-session"], "agenthive-session-common"), entrypoint.Data["agenthive-session-wake"] != "")
						}
					} else {
						if hasSessionEnv || wakeFile {
							t.Fatalf("wake values rendered without Chat: env=%t file=%t", hasSessionEnv, wakeFile)
						}
						allDocs := make([]string, 0, len(rendered))
						for _, doc := range rendered {
							allDocs = append(allDocs, doc)
						}
						joined := strings.Join(allDocs, "\n")
						for _, trace := range []string{"agenthive-chat", "AGENTHIVE_SESSION_ENV", "AGENTHIVE_SESSION_WAIT", "wake", "managed-settings"} {
							if strings.Contains(joined, trace) {
								t.Fatalf("no-Chat chart has Chat trace %q", trace)
							}
						}
					}
				})
			}
		})
	}
}

func TestChatWakeLaunchersRenderOnlyWithChat(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{false: "off", true: "on"}[enabled], func(t *testing.T) {
			values := baseValues()
			values["agenthiveChat"] = map[string]interface{}{"enabled": enabled}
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
