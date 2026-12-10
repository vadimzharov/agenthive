package instances

import (
	"context"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

func TestAgentFilesRenderForPersistentAndTaskWorkloads(t *testing.T) {
	for _, mode := range []string{"persistent", "task"} {
		t.Run(mode, func(t *testing.T) {
			agent, err := (&Provisioner{}).buildAgentValues(context.Background(), StoredSpec{AgentType: AgentClaude, Mode: mode})
			if err != nil {
				t.Fatal(err)
			}
			agent["files"] = []map[string]interface{}{
				{"key": "overlay.conf-0123456789", "path": "/home/claude/.config/overlay.conf", "mode": "overlay", "content": "read only"},
				{"key": "seed.conf-1123456789", "path": "/home/claude/.config/seed.conf", "mode": "seed", "content": "seed data"},
				{"key": "replace.conf-2123456789", "path": "/workspace/replace.conf", "mode": "replace", "content": "replace data"},
			}
			values := map[string]interface{}{
				"agentType": "claude", "mode": mode, "agent": agent,
				"runtimeImage": map[string]interface{}{"repository": "example/runtime", "tag": "test"},
				"toolbox":      map[string]interface{}{"enabled": false}, "buildkit": map[string]interface{}{"enabled": false},
				"opencodeTerminal": map[string]interface{}{"enabled": false},
			}
			if mode == "task" {
				values["task"] = map[string]interface{}{"instructions": "probe"}
			}
			rendered := renderInstanceChart(t, values)
			var config corev1.ConfigMap
			foundConfig := false
			for name, manifest := range rendered {
				if name == "agenthive-instance/templates/agent-files-configmap.yaml" && strings.TrimSpace(manifest) != "" {
					if err := yaml.Unmarshal([]byte(manifest), &config); err != nil {
						t.Fatal(err)
					}
					foundConfig = true
				}
			}
			if !foundConfig || config.Name != "test-agent-files" || len(config.Data) != 3 {
				t.Fatalf("unexpected agent-files ConfigMap: found=%v object=%+v", foundConfig, config)
			}
			var mounts []corev1.VolumeMount
			for name, manifest := range rendered {
				if mode == "persistent" && name == "agenthive-instance/templates/statefulset.yaml" {
					var obj appsv1.StatefulSet
					if err := yaml.Unmarshal([]byte(manifest), &obj); err != nil {
						t.Fatal(err)
					}
					mounts = agentContainerMounts(obj.Spec.Template.Spec.Containers)
				}
				if mode == "task" && name == "agenthive-instance/templates/task-job.yaml" {
					var obj batchv1.Job
					if err := yaml.Unmarshal([]byte(manifest), &obj); err != nil {
						t.Fatal(err)
					}
					mounts = agentContainerMounts(obj.Spec.Template.Spec.Containers)
				}
			}
			for _, want := range []string{"/home/claude/.config/overlay.conf", "/etc/agenthive/agent-files"} {
				found := false
				for _, mount := range mounts {
					if mount.MountPath == want {
						found = true
						if want == "/home/claude/.config/overlay.conf" && (!mount.ReadOnly || mount.SubPath == "") {
							t.Errorf("overlay mount is not a read-only subPath: %+v", mount)
						}
					}
				}
				if !found {
					t.Errorf("missing mount at %s: %+v", want, mounts)
				}
			}
		})
	}
}

func TestOpenCodeAdapterFilesAreSkippedWhenEmpty(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec StoredSpec
		want bool
	}{
		{name: "empty adapter output", spec: StoredSpec{AgentType: AgentOpenCode}, want: false},
		{name: "gateway config", spec: StoredSpec{AgentType: AgentOpenCode, LLMBaseURL: "https://gateway.example/v1", LLMModels: []string{"model"}}, want: true},
		{name: "custom config", spec: StoredSpec{AgentType: AgentOpenCode, OpencodeConfigJSON: `{"theme":"dark"}`}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seeded := tc.spec
			seeded.OpencodeConfigJSON, _ = seedOpencodeConfig(seeded)
			agent, err := (&Provisioner{}).buildAgentValues(context.Background(), seeded)
			if err != nil {
				t.Fatal(err)
			}
			files := agent["files"].([]map[string]interface{})
			if (len(files) != 0) != tc.want {
				t.Fatalf("files=%v, want file=%v", files, tc.want)
			}
			if tc.want && (files[0]["path"] != "/home/opencode/.config/opencode/opencode.json" || files[0]["key"] == "") {
				t.Fatalf("unexpected adapter file: %+v", files[0])
			}
			for _, mode := range []string{"persistent", "task"} {
				values := map[string]interface{}{
					"agentType": "opencode", "mode": mode, "agent": agent,
					"runtimeImage": map[string]interface{}{"repository": "example/runtime", "tag": "test"},
					"toolbox":      map[string]interface{}{"enabled": false}, "buildkit": map[string]interface{}{"enabled": false},
					"opencodeTerminal": map[string]interface{}{"enabled": false},
				}
				if mode == "task" {
					values["task"] = map[string]interface{}{"instructions": "probe"}
				}
				rendered := renderInstanceChart(t, values)
				var config corev1.ConfigMap
				foundConfig, staged := false, false
				var mounts []corev1.VolumeMount
				for name, manifest := range rendered {
					if name == "agenthive-instance/templates/agent-files-configmap.yaml" && strings.TrimSpace(manifest) != "" {
						if err := yaml.Unmarshal([]byte(manifest), &config); err != nil {
							t.Fatal(err)
						}
						foundConfig = true
					}
					if name == "agenthive-instance/templates/agent-entrypoint-configmap.yaml" {
						var entrypoint corev1.ConfigMap
						if err := yaml.Unmarshal([]byte(manifest), &entrypoint); err != nil {
							t.Fatal(err)
						}
						staged = strings.Contains(entrypoint.Data["agent-files.tsv"], "\t/home/opencode/.config/opencode/opencode.json\tseed")
					}
					if mode == "persistent" && name == "agenthive-instance/templates/statefulset.yaml" {
						var obj appsv1.StatefulSet
						if err := yaml.Unmarshal([]byte(manifest), &obj); err != nil {
							t.Fatal(err)
						}
						mounts = agentContainerMounts(obj.Spec.Template.Spec.Containers)
					}
					if mode == "task" && name == "agenthive-instance/templates/task-job.yaml" {
						var obj batchv1.Job
						if err := yaml.Unmarshal([]byte(manifest), &obj); err != nil {
							t.Fatal(err)
						}
						mounts = agentContainerMounts(obj.Spec.Template.Spec.Containers)
					}
				}
				if foundConfig != tc.want {
					t.Fatalf("%s ConfigMap found=%v, want=%v", mode, foundConfig, tc.want)
				}
				if tc.want {
					got, gotErr := normalizeOpencodeConfigJSON(config.Data[files[0]["key"].(string)])
					want, wantErr := normalizeOpencodeConfigJSON(seeded.OpencodeConfigJSON)
					if gotErr != nil || wantErr != nil || got != want {
						t.Errorf("adapter output changed: got %q want %q", got, want)
					}
				}
				if staged != tc.want {
					t.Errorf("%s staged seed=%v, want=%v", mode, staged, tc.want)
				}
				for _, mount := range mounts {
					if mount.MountPath == "/home/opencode/.config/opencode/opencode.json" {
						t.Errorf("%s unexpectedly mounts opencode.json: %+v", mode, mount)
					}
				}
			}
		})
	}
}

func agentContainerMounts(containers []corev1.Container) []corev1.VolumeMount {
	for _, container := range containers {
		if container.Name == "agent" {
			return container.VolumeMounts
		}
	}
	return nil
}
