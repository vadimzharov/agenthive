package instances

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

// renderedAgentPod renders the instance chart and returns the pod spec of
// the StatefulSet (persistent) or the task Job (task).
func renderedAgentPod(t *testing.T, values map[string]interface{}, mode string) corev1.PodSpec {
	t.Helper()
	for name, manifest := range renderInstanceChart(t, values) {
		if strings.TrimSpace(manifest) == "" {
			continue
		}
		if mode == "persistent" && strings.HasSuffix(name, "statefulset.yaml") {
			var w appsv1.StatefulSet
			if err := yaml.Unmarshal([]byte(manifest), &w); err != nil {
				t.Fatal(err)
			}
			return w.Spec.Template.Spec
		}
		if mode == "task" && strings.HasSuffix(name, "task-job.yaml") {
			var w batchv1.Job
			if err := yaml.Unmarshal([]byte(manifest), &w); err != nil {
				t.Fatal(err)
			}
			return w.Spec.Template.Spec
		}
	}
	t.Fatalf("no %s workload rendered", mode)
	return corev1.PodSpec{}
}

func TestAHDeliveryAndKeyFileOnAccessAgents(t *testing.T) {
	cliImage := map[string]interface{}{"repository": "ghcr.io/example/agenthive", "tag": "v9.9.9", "pullPolicy": "IfNotPresent"}
	for _, agentType := range []AgentType{AgentOpenCode, AgentClaude, AgentCodex} {
		for _, mode := range []string{"persistent", "task"} {
			t.Run(string(agentType)+"/"+mode, func(t *testing.T) {
				values := goldenBeforeValues(t, agentType, mode, false, false)
				values["agenthiveAccess"] = map[string]interface{}{
					"enabled": true, "apiURL": "https://agenthive.example.svc",
					"secretName": "access", "maxChildren": 3, "cliImage": cliImage,
				}
				pod := renderedAgentPod(t, values, mode)

				var init *corev1.Container
				for i := range pod.InitContainers {
					if pod.InitContainers[i].Name == "ah-install" {
						init = &pod.InitContainers[i]
					}
				}
				if init == nil {
					t.Fatal("ah-install init container missing")
				}
				if init.Image != "ghcr.io/example/agenthive:v9.9.9" || init.ImagePullPolicy != corev1.PullIfNotPresent {
					t.Errorf("ah-install image = %q pull %q", init.Image, init.ImagePullPolicy)
				}
				if got := strings.Join(init.Command, " "); got != "/app/cli/ah-linux-amd64 install --to /opt/agenthive/cli" {
					t.Errorf("ah-install command = %q", got)
				}
				sc := init.SecurityContext
				if sc == nil || sc.RunAsNonRoot == nil || !*sc.RunAsNonRoot || sc.AllowPrivilegeEscalation == nil || *sc.AllowPrivilegeEscalation ||
					sc.Capabilities == nil || len(sc.Capabilities.Drop) != 1 || sc.Capabilities.Drop[0] != "ALL" {
					t.Errorf("ah-install securityContext not restricted: %+v", sc)
				}

				volumes := map[string]corev1.Volume{}
				for _, v := range pod.Volumes {
					volumes[v.Name] = v
				}
				if v, ok := volumes["agenthive-cli"]; !ok || v.EmptyDir == nil {
					t.Errorf("agenthive-cli emptyDir volume missing: %+v", v)
				}
				key, ok := volumes["agenthive-access-key"]
				if !ok || key.Secret == nil || key.Secret.SecretName != "access" || len(key.Secret.Items) != 1 ||
					key.Secret.Items[0].Key != "api-key" || key.Secret.Items[0].Path != "api-key" {
					t.Errorf("agenthive-access-key volume wrong: %+v", key)
				}

				agent := containerByName(pod, "agent")
				if agent == nil {
					t.Fatal("agent container missing")
				}
				mounts := map[string]corev1.VolumeMount{}
				for _, m := range agent.VolumeMounts {
					mounts[m.Name] = m
				}
				if m := mounts["agenthive-cli"]; m.MountPath != "/opt/agenthive/cli" || !m.ReadOnly {
					t.Errorf("agenthive-cli mount = %+v", m)
				}
				if m := mounts["agenthive-access-key"]; m.MountPath != "/etc/agenthive/access" || !m.ReadOnly {
					t.Errorf("agenthive-access-key mount = %+v", m)
				}
				env := map[string]corev1.EnvVar{}
				for _, e := range agent.Env {
					env[e.Name] = e
				}
				for _, name := range []string{"PATH", "AGENTHIVE_PATH"} {
					parts := strings.Split(env[name].Value, ":")
					if len(parts) < 2 || parts[0] != "/opt/agenthive/bin" || parts[1] != "/opt/agenthive/cli" {
						t.Errorf("%s = %q, want /opt/agenthive/bin:/opt/agenthive/cli first", name, env[name].Value)
					}
				}
				if _, ok := env["AGENTHIVE_API_KEY"]; ok {
					t.Error("AGENTHIVE_API_KEY must not be set in agent pods (#1187): the key is the file")
				}
				for _, name := range []string{"AGENTHIVE_URL", "AGENTHIVE_INSTANCE_ID"} {
					if env[name].Value == "" {
						t.Errorf("%s missing", name)
					}
				}
			})
		}
	}
}

func TestAHDeliveryAbsentWithoutAccess(t *testing.T) {
	for _, mode := range []string{"persistent", "task"} {
		t.Run(mode, func(t *testing.T) {
			pod := renderedAgentPod(t, goldenBeforeValues(t, AgentOpenCode, mode, false, false), mode)
			for _, c := range pod.InitContainers {
				if c.Name == "ah-install" {
					t.Fatal("ah-install rendered without AgentHive access")
				}
			}
			for _, v := range pod.Volumes {
				if v.Name == "agenthive-cli" || v.Name == "agenthive-access-key" {
					t.Fatalf("volume %s rendered without AgentHive access", v.Name)
				}
			}
			agent := containerByName(pod, "agent")
			for _, e := range agent.Env {
				if e.Name == "PATH" && strings.Contains(e.Value, "/opt/agenthive/cli") {
					t.Fatalf("PATH has /opt/agenthive/cli without AgentHive access: %q", e.Value)
				}
			}
		})
	}
}

func TestAHInstallNeedsCLIImage(t *testing.T) {
	values := goldenBeforeValues(t, AgentOpenCode, "persistent", false, false)
	values["agenthiveAccess"] = map[string]interface{}{"enabled": true, "apiURL": "https://a.example.svc", "secretName": "access", "maxChildren": 3}
	pod := renderedAgentPod(t, values, "persistent")
	for _, c := range pod.InitContainers {
		if c.Name == "ah-install" {
			t.Fatal("ah-install rendered without agenthiveAccess.cliImage")
		}
	}
	found := false
	for _, v := range pod.Volumes {
		found = found || v.Name == "agenthive-access-key"
	}
	if !found {
		t.Fatal("the key file is mounted whenever AgentHive access is on, even without the CLI image")
	}
	// Without the CLI image (e.g. a server started with go run), the agent
	// still gets the key as a file and never as an environment variable.
	agent := containerByName(pod, "agent")
	mounted := false
	for _, m := range agent.VolumeMounts {
		mounted = mounted || (m.Name == "agenthive-access-key" && m.MountPath == "/etc/agenthive/access" && m.ReadOnly)
	}
	if !mounted {
		t.Fatal("agent container lacks the read-only key file mount without the CLI image")
	}
	for _, e := range agent.Env {
		if e.Name == "AGENTHIVE_API_KEY" {
			t.Fatal("AGENTHIVE_API_KEY set without the CLI image")
		}
	}
}
