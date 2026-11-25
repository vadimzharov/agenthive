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

// renderAgentPodSpec renders the instance chart for agentType/mode and
// returns the agent's pod spec: the StatefulSet's for persistent, the
// task Job's for task mode.
func renderAgentPodSpec(t *testing.T, agentType, mode string) corev1.PodSpec {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}
	chart, err := loader.LoadDir(dir + "/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	raw := map[string]interface{}{
		"agentType":    agentType,
		"mode":         mode,
		"runtimeImage": map[string]interface{}{"repository": "example/runtime", "tag": "test"},
		"task":         map[string]interface{}{"instructions": "test"},
		"skills": map[string]interface{}{
			"k8s-awareness": map[string]interface{}{"enabled": false},
		},
		"buildkit": map[string]interface{}{"enabled": true, "namespace": "test-build"},
	}
	values, err := chartutil.ToRenderValues(chart, raw, chartutil.ReleaseOptions{Name: "test", Namespace: "default"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, values)
	if err != nil {
		t.Fatalf("rendering %s/%s: %v", agentType, mode, err)
	}
	for name, manifest := range rendered {
		switch {
		case mode == "task" && strings.HasSuffix(name, "/task-job.yaml") && strings.TrimSpace(manifest) != "":
			var job batchv1.Job
			if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
				t.Fatalf("unmarshal task Job: %v", err)
			}
			return job.Spec.Template.Spec
		case mode == "persistent" && strings.HasSuffix(name, "/statefulset.yaml") && strings.TrimSpace(manifest) != "":
			var sts appsv1.StatefulSet
			if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
				t.Fatalf("unmarshal StatefulSet: %v", err)
			}
			return sts.Spec.Template.Spec
		}
	}
	t.Fatalf("no agent workload rendered for %s/%s", agentType, mode)
	return corev1.PodSpec{}
}

// TestGitConfigGlobalOnConfigVolume: every agent container, persistent and
// task, gets GIT_CONFIG_GLOBAL inside a directory backed by the `config`
// volume, so `git config --global` writes land somewhere writable that
// (on persistent instances) survives restarts -- issue #179.
func TestGitConfigGlobalOnConfigVolume(t *testing.T) {
	want := map[string]string{
		"opencode": "/home/opencode/.config/opencode/.gitconfig",
		"claude":   "/home/claude/.claude/.gitconfig",
		"codex":    "/home/codex/.codex/.gitconfig",
	}
	for agentType, path := range want {
		for _, mode := range []string{"persistent", "task"} {
			spec := renderAgentPodSpec(t, agentType, mode)
			c := spec.Containers[0]
			got := ""
			for _, e := range c.Env {
				if e.Name == "GIT_CONFIG_GLOBAL" {
					got = e.Value
				}
			}
			if got != path {
				t.Errorf("%s/%s: GIT_CONFIG_GLOBAL = %q, want %q", agentType, mode, got, path)
				continue
			}
			dir := path[:strings.LastIndex(path, "/")]
			covered := false
			for _, vm := range c.VolumeMounts {
				if vm.Name == "config" && vm.SubPath == "" && vm.MountPath == dir {
					covered = true
				}
			}
			if !covered {
				t.Errorf("%s/%s: %s is not the mount path of the config volume", agentType, mode, dir)
			}
		}
	}
}

// TestCodexAgentsSkillsPersisted: persistent Codex mounts the config PVC a
// second time at ~/.agents/skills (subPath agents-skills), with AgentHive's
// read-only skill mounts nested inside it; task mode and the other agent
// types get no such mount.
func TestCodexAgentsSkillsPersisted(t *testing.T) {
	const skillsDir = "/home/codex/.agents/skills"
	spec := renderAgentPodSpec(t, "codex", "persistent")
	var parent *corev1.VolumeMount
	for i, vm := range spec.Containers[0].VolumeMounts {
		if vm.MountPath == skillsDir {
			parent = &spec.Containers[0].VolumeMounts[i]
		}
		// k8s-awareness skill is now CR-based (#325) and rendered via the
		// extension renderer, not the chart's values.yaml.
	}
	if parent == nil {
		t.Fatalf("persistent codex: no mount at %s", skillsDir)
	}
	if parent.Name != "config" || parent.SubPath != "agents-skills" || parent.ReadOnly {
		t.Errorf("persistent codex: %s mount = %+v, want writable config volume with subPath agents-skills", skillsDir, *parent)
	}
	// k8s-awareness skill is now CR-based (#325) and rendered via the
	// extension renderer, not the chart's values.yaml. The nested skill
	// mount no longer exists in the chart render.

	for _, c := range []struct{ agentType, mode string }{{"codex", "task"}, {"opencode", "persistent"}, {"claude", "persistent"}} {
		for _, vm := range renderAgentPodSpec(t, c.agentType, c.mode).Containers[0].VolumeMounts {
			if vm.SubPath == "agents-skills" {
				t.Errorf("%s/%s should not mount subPath agents-skills (at %s)", c.agentType, c.mode, vm.MountPath)
			}
		}
	}
}
