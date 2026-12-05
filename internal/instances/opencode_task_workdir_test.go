package instances

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	"sigs.k8s.io/yaml"
)

// TestOpencodeTaskWorkdir verifies that the opencode task Job sets
// workingDir and AGENT_WORKDIR, matching the Claude/Codex behavior
// (issue #603).
func TestOpencodeTaskWorkdir(t *testing.T) {
	// Without a repo: AGENT_WORKDIR should be /workspace.
	values := baseValues()
	values["mode"] = "task"
	values["task"] = map[string]interface{}{"instructions": "test"}
	rendered := renderInstanceChart(t, values)

	var found bool
	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "task-job.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var job batchv1.Job
		if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
			t.Fatalf("unmarshaling task-job.yaml: %v", err)
		}
		found = true

		c := job.Spec.Template.Spec.Containers[0]
		if c.WorkingDir != "/workspace" {
			t.Errorf("workingDir = %q, want /workspace", c.WorkingDir)
		}

		envMap := make(map[string]string)
		for _, e := range c.Env {
			envMap[e.Name] = e.Value
		}
		if envMap["AGENT_WORKDIR"] != "/workspace" {
			t.Errorf("AGENT_WORKDIR = %q, want /workspace", envMap["AGENT_WORKDIR"])
		}
	}
	if !found {
		t.Fatal("task-job.yaml not rendered")
	}
}

// TestOpencodeTaskWorkdirWithRepo verifies that when a single repo with
// a subdirectory is cloned, AGENT_WORKDIR points to that subdirectory
// (issue #603).
func TestOpencodeTaskWorkdirWithRepo(t *testing.T) {
	values := baseValues()
	values["mode"] = "task"
	values["task"] = map[string]interface{}{"instructions": "test"}
	values["cloneRepo"] = map[string]interface{}{
		"enabled": true,
		"repos": []interface{}{
			map[string]interface{}{
				"url": "https://github.com/octocat/Hello-World.git",
				"dir": "hello",
			},
		},
	}
	rendered := renderInstanceChart(t, values)

	var found bool
	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "task-job.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var job batchv1.Job
		if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
			t.Fatalf("unmarshaling task-job.yaml: %v", err)
		}
		found = true

		c := job.Spec.Template.Spec.Containers[0]
		if c.WorkingDir != "/workspace" {
			t.Errorf("workingDir = %q, want /workspace", c.WorkingDir)
		}

		envMap := make(map[string]string)
		for _, e := range c.Env {
			envMap[e.Name] = e.Value
		}
		if envMap["AGENT_WORKDIR"] != "/workspace/hello" {
			t.Errorf("AGENT_WORKDIR = %q, want /workspace/hello", envMap["AGENT_WORKDIR"])
		}
	}
	if !found {
		t.Fatal("task-job.yaml not rendered")
	}
}

// TestOpencodePersistentWorkdir verifies that the persistent opencode
// StatefulSet sets workingDir and AGENT_WORKDIR, matching the
// Claude/Codex behavior (issue #623).
func TestOpencodePersistentWorkdir(t *testing.T) {
	values := baseValues()
	// mode: persistent is the default from baseValues
	rendered := renderInstanceChart(t, values)

	var found bool
	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var ss appsv1.StatefulSet
		if err := yaml.Unmarshal([]byte(manifest), &ss); err != nil {
			t.Fatalf("unmarshaling statefulset.yaml: %v", err)
		}
		found = true

		c := ss.Spec.Template.Spec.Containers[0]
		if c.WorkingDir != "/workspace" {
			t.Errorf("persistent opencode workingDir = %q, want /workspace", c.WorkingDir)
		}

		envMap := make(map[string]string)
		for _, e := range c.Env {
			envMap[e.Name] = e.Value
		}
		if envMap["AGENT_WORKDIR"] != "/workspace" {
			t.Errorf("AGENT_WORKDIR = %q, want /workspace", envMap["AGENT_WORKDIR"])
		}
	}
	if !found {
		t.Fatal("statefulset.yaml not rendered")
	}
}

// TestOpencodePersistentWorkdirWithRepo verifies that when a single repo
// with a subdirectory is cloned, AGENT_WORKDIR points to that subdirectory
// (issue #623).
func TestOpencodePersistentWorkdirWithRepo(t *testing.T) {
	values := baseValues()
	values["cloneRepo"] = map[string]interface{}{
		"enabled": true,
		"repos": []interface{}{
			map[string]interface{}{
				"url": "https://github.com/octocat/Hello-World.git",
				"dir": "hello",
			},
		},
	}
	rendered := renderInstanceChart(t, values)

	var found bool
	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var ss appsv1.StatefulSet
		if err := yaml.Unmarshal([]byte(manifest), &ss); err != nil {
			t.Fatalf("unmarshaling statefulset.yaml: %v", err)
		}
		found = true

		c := ss.Spec.Template.Spec.Containers[0]
		if c.WorkingDir != "/workspace" {
			t.Errorf("workingDir = %q, want /workspace", c.WorkingDir)
		}

		envMap := make(map[string]string)
		for _, e := range c.Env {
			envMap[e.Name] = e.Value
		}
		if envMap["AGENT_WORKDIR"] != "/workspace/hello" {
			t.Errorf("AGENT_WORKDIR = %q, want /workspace/hello", envMap["AGENT_WORKDIR"])
		}
	}
	if !found {
		t.Fatal("statefulset.yaml not rendered")
	}
}
