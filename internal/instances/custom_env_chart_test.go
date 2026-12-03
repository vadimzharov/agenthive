package instances

import (
	"testing"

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
				values["agentType"], values["mode"] = agentType, mode
				values["customEnv"] = []map[string]string{{"name": "FIRST", "value": "one"}, {"name": "SECOND", "value": "two"}}
				rendered := renderInstanceChart(t, values)
				foundWorkload := false
				for _, manifest := range rendered {
					var podSpec corev1.PodSpec
					if mode == "persistent" {
						var sts appsv1.StatefulSet
						if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil || sts.Kind != "StatefulSet" {
							continue
						}
						podSpec, foundWorkload = sts.Spec.Template.Spec, true
					} else {
						var job batchv1.Job
						if err := yaml.Unmarshal([]byte(manifest), &job); err != nil || job.Kind != "Job" {
							continue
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
