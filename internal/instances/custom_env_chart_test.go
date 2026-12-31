package instances

import (
	"testing"

	"github.com/vadimzharov/agenthive/internal/credentials"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

func TestCustomEnvRenderedInAgentContainerInOrder(t *testing.T) {
	for _, agentType := range []string{"opencode", "claude", "codex"} {
		for _, mode := range []string{"persistent", "task"} {
			t.Run(agentType+"/"+mode, func(t *testing.T) {
				values := baseValues()
				values["buildkit"] = map[string]interface{}{"enabled": false, "namespace": "test-build"}
				values["agentType"], values["mode"] = agentType, mode
				values["customEnv"] = []map[string]string{{"name": "FIRST", "value": "one"}, {"name": "SECOND", "value": "two"}}
				rendered := renderInstanceChart(t, values)
				foundWorkload := false
				for _, manifest := range rendered {
					var header struct {
						Kind string `json:"kind"`
					}
					if err := yaml.Unmarshal([]byte(manifest), &header); err != nil {
						t.Fatalf("decode manifest header: %v", err)
					}
					if mode == "persistent" && header.Kind != "StatefulSet" || mode == "task" && header.Kind != "Job" {
						continue
					}
					var podSpec corev1.PodSpec
					if mode == "persistent" {
						var sts appsv1.StatefulSet
						if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
							t.Fatal(err)
						}
						podSpec, foundWorkload = sts.Spec.Template.Spec, true
					} else {
						var job batchv1.Job
						if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
							t.Fatal(err)
						}
						podSpec, foundWorkload = job.Spec.Template.Spec, true
					}
					c := containerByName(podSpec, "agent")
					if c == nil {
						t.Fatal("agent container missing")
					}
					var got []corev1.EnvVar
					for _, e := range c.Env {
						if e.Name == "FIRST" || e.Name == "SECOND" {
							got = append(got, e)
						}
					}
					want := []corev1.EnvVar{{Name: "FIRST", Value: "one"}, {Name: "SECOND", Value: "two"}}
					if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
						t.Fatalf("custom env = %#v, want %#v", got, want)
					}
				}
				if !foundWorkload {
					t.Fatal("expected workload missing")
				}
			})
		}
	}
}

func TestFileCredentialVolumeRenderedTypedForAllAgentsAndModes(t *testing.T) {
	for _, agentType := range []string{"opencode", "claude", "codex"} {
		for _, mode := range []string{"persistent", "task"} {
			t.Run(agentType+"/"+mode, func(t *testing.T) {
				values := baseValues()
				values["buildkit"] = map[string]interface{}{"enabled": false, "namespace": "test-build"}
				values["agentType"], values["mode"] = agentType, mode
				values["customEnv"] = []map[string]string{{"name": "KUBECONFIG", "value": "/etc/agenthive/files/kubeconfig.yaml"}}
				found := false
				for _, manifest := range renderInstanceChart(t, values) {
					var h struct {
						Kind string `json:"kind"`
					}
					if err := yaml.Unmarshal([]byte(manifest), &h); err != nil {
						t.Fatal(err)
					}
					if mode == "persistent" && h.Kind != "StatefulSet" || mode == "task" && h.Kind != "Job" {
						continue
					}
					var ps corev1.PodSpec
					if mode == "persistent" {
						var v appsv1.StatefulSet
						if err := yaml.Unmarshal([]byte(manifest), &v); err != nil {
							t.Fatal(err)
						}
						ps = v.Spec.Template.Spec
					} else {
						var v batchv1.Job
						if err := yaml.Unmarshal([]byte(manifest), &v); err != nil {
							t.Fatal(err)
						}
						ps = v.Spec.Template.Spec
					}
					found = true
					vol := false
					for _, v := range ps.Volumes {
						if v.Name == "file-credentials" {
							vol = true
							if v.Secret == nil || v.Secret.SecretName != "test-files" || v.Secret.Optional == nil || !*v.Secret.Optional || v.Secret.DefaultMode == nil || *v.Secret.DefaultMode != 0440 {
								t.Errorf("file Secret volume = %#v", v.Secret)
							}
						}
					}
					if !vol {
						t.Fatal("file Secret volume missing")
					}
					c := containerByName(ps, "agent")
					if c == nil {
						t.Fatal("agent container missing")
					}
					mount := false
					env := false
					for _, m := range c.VolumeMounts {
						if m.Name == "file-credentials" {
							mount = true
							if m.MountPath != "/etc/agenthive/files" || !m.ReadOnly || m.SubPath != "" {
								t.Errorf("file mount = %#v", m)
							}
						}
					}
					for _, e := range c.Env {
						if e.Name == "KUBECONFIG" && e.Value == "/etc/agenthive/files/kubeconfig.yaml" {
							env = true
						}
					}
					if !mount || !env {
						t.Fatalf("file mount/env missing: mount=%v env=%v", mount, env)
					}
				}
				if !found {
					t.Fatal("agent workload missing")
				}
			})
		}
	}
}

func TestUniversalReservedEnvNamesCoverRenderedCommonAgentEnv(t *testing.T) {
	var common map[string]struct{}
	for _, agentType := range []string{"opencode", "claude", "codex"} {
		values := baseValues()
		values["buildkit"] = map[string]interface{}{"enabled": false, "namespace": "test-build"}
		values["agentType"], values["mode"] = agentType, "persistent"
		rendered := renderInstanceChart(t, values)
		current := map[string]struct{}{}
		for _, manifest := range rendered {
			var sts appsv1.StatefulSet
			var header struct {
				Kind string `json:"kind"`
			}
			if err := yaml.Unmarshal([]byte(manifest), &header); err != nil || header.Kind != "StatefulSet" {
				continue
			}
			if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
				t.Fatal(err)
			}
			if c := containerByName(sts.Spec.Template.Spec, "agent"); c != nil {
				for _, env := range c.Env {
					current[env.Name] = struct{}{}
				}
			}
		}
		if common == nil {
			common = current
			continue
		}
		for name := range common {
			if _, ok := current[name]; !ok {
				delete(common, name)
			}
		}
	}
	for name := range common {
		// BUILDKIT_HOST appears in charted pods but is validated against
		// the per-instance rendered configuration, not at credential level.
		if name == "BUILDKIT_HOST" {
			continue
		}
		// The user's own value replaces these (TestUserCacheEnv).
		if _, ok := cacheEnvNames[name]; ok {
			if credentials.IsReservedEnvName(name) {
				t.Errorf("%q must stay usable in env credentials", name)
			}
			continue
		}
		if !credentials.IsReservedEnvName(name) {
			t.Errorf("unconditionally rendered environment variable %q is missing from credential reserved set", name)
		}
	}
}
