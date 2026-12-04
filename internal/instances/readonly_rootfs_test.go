package instances

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

func TestReadOnlyRootFilesystemRendersAgentAndInitContainers(t *testing.T) {
	for _, mode := range []string{"persistent", "task"} {
		t.Run(mode, func(t *testing.T) {
			values := baseValues()
			values["mode"] = mode
			values["readOnlyRootFilesystem"] = true
			manifest := renderInstanceChart(t, values)
			foundAgent := false
			for name, rendered := range manifest {
				if !strings.Contains(rendered, "kind: StatefulSet") && !strings.Contains(rendered, "kind: Job") {
					continue
				}
				var pod corev1.PodSpec
				if strings.Contains(rendered, "kind: StatefulSet") {
					var obj appsv1.StatefulSet
					if err := yaml.Unmarshal([]byte(rendered), &obj); err != nil {
						t.Fatalf("%s: %v", name, err)
					}
					pod = obj.Spec.Template.Spec
				} else {
					var obj batchv1.Job
					if err := yaml.Unmarshal([]byte(rendered), &obj); err != nil {
						t.Fatalf("%s: %v", name, err)
					}
					pod = obj.Spec.Template.Spec
				}
				for _, c := range pod.Containers {
					if c.Name != "agent" {
						continue
					}
					foundAgent = true
					if c.SecurityContext == nil || c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem {
						t.Errorf("%s: agent is not read-only", name)
					}
					if !hasMount(c.VolumeMounts, "tmp", "/tmp") {
						t.Errorf("%s: agent has no writable /tmp mount", name)
					}
				}
				for _, c := range pod.InitContainers {
					if c.Name == "browser" {
						continue
					}
					if c.SecurityContext == nil || c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem {
						t.Errorf("%s/%s: init container is not read-only", name, c.Name)
					}
					if !hasMount(c.VolumeMounts, "tmp", "/tmp") {
						t.Errorf("%s/%s: no writable /tmp mount", name, c.Name)
					}
				}
				if mode == "task" && strings.Contains(name, "clone-job") {
					continue
				}
			}
			if !foundAgent {
				t.Fatal("rendered workload has no agent container")
			}
		})
	}
}

func TestReadOnlyRootFilesystemOffKeepsExistingRender(t *testing.T) {
	values := baseValues()
	before := renderInstanceChart(t, values)
	values["readOnlyRootFilesystem"] = false
	after := renderInstanceChart(t, values)
	if len(before) != len(after) {
		t.Fatalf("render count changed: %d != %d", len(before), len(after))
	}
	for name, rendered := range before {
		if after[name] != rendered {
			t.Errorf("%s changed with read-only root filesystem disabled", name)
		}
	}
}

func hasMount(mounts []corev1.VolumeMount, name, path string) bool {
	for _, mount := range mounts {
		if mount.Name == name && mount.MountPath == path && !mount.ReadOnly {
			return true
		}
	}
	return false
}

func TestReadOnlyRootFilesystemCloneJobWithSSH(t *testing.T) {
	values := baseValues()
	values["readOnlyRootFilesystem"] = true
	values["sshSecretName"] = "clone-ssh"
	values["cloneRepo"] = map[string]interface{}{
		"enabled": true,
		"repos":   []interface{}{map[string]interface{}{"url": "git@example.invalid:org/repo.git", "ref": "main", "dir": ""}},
	}
	manifest := renderInstanceChart(t, values)
	for name, rendered := range manifest {
		if !strings.Contains(rendered, "kind: Job") || !strings.Contains(name, "clone-job") {
			continue
		}
		var job batchv1.Job
		if err := yaml.Unmarshal([]byte(rendered), &job); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, c := range job.Spec.Template.Spec.Containers {
			if c.SecurityContext == nil || c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem {
				t.Errorf("%s/%s is not read-only", name, c.Name)
			}
			if !hasMount(c.VolumeMounts, "tmp", "/tmp") {
				t.Errorf("%s/%s has no writable /tmp mount", name, c.Name)
			}
		}
		for _, c := range job.Spec.Template.Spec.InitContainers {
			if c.SecurityContext == nil || c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem {
				t.Errorf("%s/%s is not read-only", name, c.Name)
			}
			if !hasMount(c.VolumeMounts, "tmp", "/tmp") {
				t.Errorf("%s/%s has no writable /tmp mount", name, c.Name)
			}
		}
		return
	}
	t.Fatal("clone Job was not rendered")
}
