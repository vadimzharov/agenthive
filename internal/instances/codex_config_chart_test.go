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

func TestNonCodexAgentsDoNotRenderCodexConfig(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}

	chart, err := loader.LoadDir(dir + "/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	for _, agentType := range []string{"opencode", "claude"} {
		rawValues := map[string]interface{}{
			"agentType": agentType,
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
			t.Fatalf("rendering %s chart: %v", agentType, err)
		}
		for name, content := range rendered {
			if strings.HasSuffix(name, "codex-config-configmap.yaml") && strings.TrimSpace(content) != "" {
				t.Errorf("%s should not render a non-empty codex-config-configmap.yaml: %s", agentType, name)
			}
		}
		// Also verify no codex-config mount in the statefulset.
		for name, manifest := range rendered {
			if !strings.HasSuffix(name, "statefulset.yaml") {
				continue
			}
			if strings.Contains(manifest, "codex-config") {
				t.Errorf("%s statefulset should not contain codex-config mount:\n%s", agentType, manifest)
			}
		}
	}
}

func TestCodexConfigUsesSystemLayer(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}

	chart, err := loader.LoadDir(dir + "/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"persistent", "task"} {
		rawValues := map[string]interface{}{
			"agentType": "codex",
			"mode":      mode,
			"runtimeImage": map[string]interface{}{
				"repository": "example/runtime",
				"tag":        "test",
			},
			"toolbox":          map[string]interface{}{"enabled": false},
			"opencodeTerminal": map[string]interface{}{"enabled": false},
			"buildkit":         map[string]interface{}{"enabled": true, "namespace": "test-build"},
			"codexConfig": map[string]interface{}{
				"enabled": true,
				"content": "model = \"gateway-default\"\n",
			},
		}
		if mode == "task" {
			rawValues["task"] = map[string]interface{}{"instructions": "probe"}
		}
		values, err := chartutil.ToRenderValues(chart, withAgentValues(rawValues), chartutil.ReleaseOptions{Name: "codex-system", Namespace: "default"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		rendered, err := engine.Render(chart, values)
		if err != nil {
			t.Fatalf("rendering %s Codex chart: %v", mode, err)
		}
		found := false
		for name, manifest := range rendered {
			if !strings.HasSuffix(name, workloadTemplate(mode)) {
				continue
			}
			found = true
			assertCodexConfigMount(t, mode, agentVolumeMounts(t, mode, name, manifest))
		}
		if !found {
			t.Fatalf("rendering %s Codex chart did not produce %s", mode, workloadTemplate(mode))
		}
	}
}

func workloadTemplate(mode string) string {
	if mode == "task" {
		return "task-job.yaml"
	}
	return "statefulset.yaml"
}

func agentVolumeMounts(t *testing.T, mode, name, manifest string) []corev1.VolumeMount {
	t.Helper()
	var containers []corev1.Container
	switch mode {
	case "persistent":
		var workload appsv1.StatefulSet
		if err := yaml.Unmarshal([]byte(manifest), &workload); err != nil {
			t.Fatal(err)
		}
		containers = workload.Spec.Template.Spec.Containers
	case "task":
		var workload batchv1.Job
		if err := yaml.Unmarshal([]byte(manifest), &workload); err != nil {
			t.Fatal(err)
		}
		containers = workload.Spec.Template.Spec.Containers
	}
	for _, container := range containers {
		if container.Name == "agent" {
			return container.VolumeMounts
		}
	}
	t.Fatalf("Codex container not found in %s: %v\n%s", name, containers, manifest)
	return nil
}

func assertCodexConfigMount(t *testing.T, mode string, mounts []corev1.VolumeMount) {
	t.Helper()
	foundSystemMount := false
	for _, mount := range mounts {
		if mount.Name == "codex-config" && mount.MountPath == "/etc/codex/config.toml" && mount.ReadOnly {
			foundSystemMount = true
		}
		if strings.HasPrefix(mount.MountPath, "/home/codex/.codex/config.toml") {
			t.Errorf("%s Codex workload overlays the user config: %+v", mode, mount)
		}
	}
	if !foundSystemMount {
		t.Errorf("%s Codex workload does not mount a read-only system config: %v", mode, mounts)
	}
}
