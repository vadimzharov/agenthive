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

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/charts"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
)

// oldK8SAwarenessSkillContent is the skill content from main's values.yaml
// before k8s-awareness was moved to an AgentCapability CR (#325). Used for
// the equivalence test.
const oldK8SAwarenessSkillContent = `---
name: Kubernetes awareness
description: What this environment's own hosting actually is -- use this whenever you need to reason about your own runtime (logs, restarts, networking, disk persistence), not a separate cluster you deploy into.
---

This instance runs as a single container in a Kubernetes Pod (a
StatefulSet, or in task mode a one-shot Job) -- not Docker Compose,
not a plain VM, and not (by itself) access to the Kubernetes API.

## What this means in practice

- **Logs**: stdout/stderr are captured by the kubelet, not a local
  log file you control the rotation of.
- **Restarts**: if this container crashes or its node is replaced,
  Kubernetes restarts it from the same image -- anything not
  written to a mounted PersistentVolumeClaim (config/data/workspace)
  is lost. The temporary home folder also has a size limit; if it is
  exceeded, Kubernetes replaces the pod. Everything else in home,
  /tmp, and background processes are lost. Keep worktrees,
  node_modules, and large files in /workspace.
- **Networking**: this pod reaches any other bundled service (e.g.
  buildkitd, the registry) by Kubernetes Service DNS name, read
  from an env var -- never by guessing an IP.
- **No cluster access by default**: this is informational only. If
  the Kubernetes sandbox capability is also enabled, it grants
  admin access to one separate namespace for deploying/testing
  manifests -- see that skill for how to use it; it is not the
  same thing as this pod's own hosting.

## Working principles

1. **Don't assume Docker.** No Docker socket, no ` + "`" + `docker` + "`" + ` CLI
   access to the host, no local image store.
2. **Don't assume host filesystem persistence.** Only mounted
   PersistentVolumeClaims survive a restart.
`

// k8sAwarenessSkillContent is the skill content from the seeded k8s-awareness
// AgentCapability CR, used for rendering tests and equivalence checks.
func k8sAwarenessSkillContent() string {
	seeds := capabilityseeds.Seeds()
	for _, s := range seeds {
		if s.ID == "k8s-awareness" {
			var cap v1alpha1.AgentCapability
			if err := yaml.Unmarshal([]byte(s.YAML), &cap); err != nil {
				return ""
			}
			if cap.Spec.Skill != nil {
				return cap.Spec.Skill.Content
			}
		}
	}
	return ""
}

// renderAgentPodSpecWithSkills renders the instance chart for agentType/mode
// with the given skills map and returns the agent's pod spec: the StatefulSet's
// for persistent, the task Job's for task mode.
func renderAgentPodSpecWithSkills(t *testing.T, agentType, mode string, skills map[string]interface{}) corev1.PodSpec {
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
		"skills":       skills,
		"buildkit":     map[string]interface{}{"enabled": true, "namespace": "test-build"},
	}
	values, err := chartutil.ToRenderValues(chart, withAgentValues(raw), chartutil.ReleaseOptions{Name: "test", Namespace: "default"}, nil)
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

// renderAgentPodSpec renders the instance chart for agentType/mode and
// returns the agent's pod spec: the StatefulSet's for persistent, the
// task Job's for task mode.
func renderAgentPodSpec(t *testing.T, agentType, mode string) corev1.PodSpec {
	return renderAgentPodSpecWithSkills(t, agentType, mode, map[string]interface{}{
		"k8s-awareness": map[string]interface{}{"enabled": false},
	})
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
// types get no such mount. The k8s-awareness skill is rendered with the
// extension renderer (#325) and appears as a nested read-only mount.
func TestCodexAgentsSkillsPersisted(t *testing.T) {
	const skillsDir = "/home/codex/.agents/skills"
	skillContent := k8sAwarenessSkillContent()
	if skillContent == "" {
		t.Fatal("k8s-awareness seed skill content not found")
	}
	spec := renderAgentPodSpecWithSkills(t, "codex", "persistent", map[string]interface{}{
		"k8s-awareness": map[string]interface{}{"enabled": true, "content": skillContent},
	})
	var parent *corev1.VolumeMount
	var nestedSkillMount *corev1.VolumeMount
	for i, vm := range spec.Containers[0].VolumeMounts {
		if vm.MountPath == skillsDir {
			parent = &spec.Containers[0].VolumeMounts[i]
		}
		// Codex uses per-file subPath mounts (#733): the mount path is
		// ~/.agents/skills/<name>/<file>, not the directory itself.
		if vm.Name == "skill-k8s-awareness" && strings.Contains(vm.MountPath, "/k8s-awareness/") {
			nestedSkillMount = &spec.Containers[0].VolumeMounts[i]
		}
	}
	if parent == nil {
		t.Fatalf("persistent codex: no mount at %s", skillsDir)
	}
	if parent.Name != "config" || parent.SubPath != "agents-skills" || parent.ReadOnly {
		t.Errorf("persistent codex: %s mount = %+v, want writable config volume with subPath agents-skills", skillsDir, *parent)
	}
	if nestedSkillMount == nil {
		t.Errorf("persistent codex: missing nested read-only skill mount for k8s-awareness")
	} else if !nestedSkillMount.ReadOnly {
		t.Errorf("persistent codex: k8s-awareness skill mount should be read-only")
	}

	for _, c := range []struct{ agentType, mode string }{{"codex", "task"}, {"opencode", "persistent"}, {"claude", "persistent"}} {
		for _, vm := range renderAgentPodSpec(t, c.agentType, c.mode).Containers[0].VolumeMounts {
			if vm.SubPath == "agents-skills" {
				t.Errorf("%s/%s should not mount subPath agents-skills (at %s)", c.agentType, c.mode, vm.MountPath)
			}
		}
	}
}

// TestK8SAwarenessSkillEquivalence verifies that the k8s-awareness skill
// content from the AgentCapability CR seed (#325) matches the content that
// main's values.yaml delivered before the migration.
func TestK8SAwarenessSkillEquivalence(t *testing.T) {
	seedContent := k8sAwarenessSkillContent()
	if seedContent == "" {
		t.Fatal("k8s-awareness seed skill content not found")
	}
	if seedContent != oldK8SAwarenessSkillContent {
		t.Errorf("seed skill content differs from main's values.yaml content\n--- seed ---\n%s\n--- old ---\n%s", seedContent, oldK8SAwarenessSkillContent)
	}
}
