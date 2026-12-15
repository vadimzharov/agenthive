package instances

import (
	"os"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"

	"github.com/vadimzharov/agenthive/charts"
)

func TestAgenthivePathConfigMapRendered(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}

	chart, err := loader.LoadDir(dir + "/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}

	rawValues := map[string]interface{}{
		"agentType": "codex",
		"mode":      "persistent",
		"runtimeImage": map[string]interface{}{
			"repository": "example/runtime",
			"tag":        "test",
		},
		"toolbox":          map[string]interface{}{"enabled": false},
		"opencodeTerminal": map[string]interface{}{"enabled": false},
		"buildkit":         map[string]interface{}{"enabled": true, "namespace": "test-build"},
	}
	values, err := chartutil.ToRenderValues(chart, withAgentValues(rawValues), chartutil.ReleaseOptions{Name: "test", Namespace: "default"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, values)
	if err != nil {
		t.Fatal(err)
	}

	found := false
	for name, content := range rendered {
		if strings.HasSuffix(name, "agenthive-path-configmap.yaml") && strings.TrimSpace(content) != "" {
			found = true
			if !strings.Contains(content, "agenthive-path.sh") {
				t.Error("ConfigMap should contain agenthive-path.sh key")
			}
			if !strings.Contains(content, "AGENTHIVE_PATH") {
				t.Error("ConfigMap script should reference AGENTHIVE_PATH")
			}
		}
	}
	if !found {
		t.Error("agenthive-path-configmap.yaml not rendered")
	}
}

func TestAgenthivePathMountedAllAgents(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}

	chart, err := loader.LoadDir(dir + "/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}

	for _, agentType := range []string{"opencode", "claude", "codex"} {
		for _, mode := range []string{"persistent", "task"} {
			rawValues := map[string]interface{}{
				"agentType": agentType,
				"mode":      mode,
				"runtimeImage": map[string]interface{}{
					"repository": "example/runtime",
					"tag":        "test",
				},
				"toolbox":          map[string]interface{}{"enabled": true},
				"opencodeTerminal": map[string]interface{}{"enabled": false},
				"buildkit":         map[string]interface{}{"enabled": true, "namespace": "test-build"},
			}
			if mode == "task" {
				rawValues["task"] = map[string]interface{}{"instructions": "probe"}
			}

			values, err := chartutil.ToRenderValues(chart, withAgentValues(rawValues), chartutil.ReleaseOptions{Name: "test", Namespace: "default"}, nil)
			if err != nil {
				t.Fatalf("%s/%s: %v", agentType, mode, err)
			}
			rendered, err := engine.Render(chart, values)
			if err != nil {
				t.Fatalf("%s/%s: %v", agentType, mode, err)
			}

			for name, manifest := range rendered {
				if !strings.HasSuffix(name, workloadTemplate(mode)) {
					continue
				}

				var agentMounts []corev1.VolumeMount
				switch mode {
				case "persistent":
					var workload appsv1.StatefulSet
					if err := yaml.Unmarshal([]byte(manifest), &workload); err != nil {
						t.Fatalf("%s/%s: %v", agentType, mode, err)
					}
					for _, c := range workload.Spec.Template.Spec.Containers {
						if c.Name == "agent" {
							agentMounts = c.VolumeMounts
						}
					}
				case "task":
					var workload batchv1.Job
					if err := yaml.Unmarshal([]byte(manifest), &workload); err != nil {
						t.Fatalf("%s/%s: %v", agentType, mode, err)
					}
					for _, c := range workload.Spec.Template.Spec.Containers {
						if c.Name == "agent" {
							agentMounts = c.VolumeMounts
						}
					}
				}

				foundMount := false
				for _, m := range agentMounts {
					if m.Name == "agenthive-path" && m.MountPath == "/etc/profile.d/agenthive-path.sh" && m.ReadOnly {
						foundMount = true
					}
				}
				if !foundMount {
					t.Errorf("%s/%s: agent container missing agenthive-path mount at /etc/profile.d/agenthive-path.sh", agentType, mode)
				}
			}
		}
	}
}

func TestExtraPathRendersInPathForStatefulSetAndTaskJob(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}
	chart, err := loader.LoadDir(dir + "/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode    string
		toolbox bool
	}{{"persistent", false}, {"persistent", true}, {"task", false}, {"task", true}} {
		raw := map[string]interface{}{
			"agentType": "opencode", "mode": tc.mode,
			"agent":            map[string]interface{}{"extraPath": []interface{}{"/opt/hermes/bin", "/opt/hermes/.venv/bin"}},
			"runtimeImage":     map[string]interface{}{"repository": "example/runtime", "tag": "test"},
			"toolbox":          map[string]interface{}{"enabled": tc.toolbox},
			"opencodeTerminal": map[string]interface{}{"enabled": false},
			"buildkit":         map[string]interface{}{"enabled": true, "namespace": "test-build"},
		}
		if tc.mode == "task" {
			raw["task"] = map[string]interface{}{"instructions": "probe"}
		}
		values, err := chartutil.ToRenderValues(chart, withAgentValues(raw), chartutil.ReleaseOptions{Name: "test", Namespace: "default"}, nil)
		if err != nil {
			t.Fatalf("%s/%t: %v", tc.mode, tc.toolbox, err)
		}
		rendered, err := engine.Render(chart, values)
		if err != nil {
			t.Fatalf("%s/%t: %v", tc.mode, tc.toolbox, err)
		}
		for name, manifest := range rendered {
			if !strings.HasSuffix(name, workloadTemplate(tc.mode)) {
				continue
			}
			var containers []corev1.Container
			if tc.mode == "persistent" {
				var obj appsv1.StatefulSet
				if err := yaml.Unmarshal([]byte(manifest), &obj); err != nil {
					t.Fatal(err)
				}
				containers = obj.Spec.Template.Spec.Containers
			} else {
				var obj batchv1.Job
				if err := yaml.Unmarshal([]byte(manifest), &obj); err != nil {
					t.Fatal(err)
				}
				containers = obj.Spec.Template.Spec.Containers
			}
			for _, c := range containers {
				if c.Name != "agent" {
					continue
				}
				for _, name := range []string{"PATH", "AGENTHIVE_PATH"} {
					value := ""
					for _, e := range c.Env {
						if e.Name == name {
							value = e.Value
						}
					}
					for _, entry := range []string{"/opt/hermes/bin", "/opt/hermes/.venv/bin"} {
						if !strings.Contains(value, entry) {
							t.Errorf("%s/%t %s missing %s: %s", tc.mode, tc.toolbox, name, entry, value)
						}
					}
				}
			}
		}
	}
}
