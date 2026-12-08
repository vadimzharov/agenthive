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
			foundAgentEnv, foundLauncherMount := false, false
			for _, env := range container.Env {
				if env.Name == "AGENTHIVE_SESSION_AGENT" && env.Value == agent {
					foundAgentEnv = true
				}
			}
			for _, mount := range container.VolumeMounts {
				if mount.Name == "agent-entrypoint" && mount.MountPath == "/etc/agent-entrypoint" {
					foundLauncherMount = true
				}
			}
			// The legacy agent selector remains until the workload templates
			// switch to definition-backed values in the next chart step.
			if !foundAgentEnv || !foundLauncherMount {
				t.Fatalf("session env/mount missing: env=%v mount=%v", foundAgentEnv, foundLauncherMount)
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
