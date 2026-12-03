package instances

import (
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

func TestCustomEnvRenderedInAgentContainerInOrder(t *testing.T) {
	values := baseValues()
	values["customEnv"] = []map[string]string{{"name": "FIRST", "value": "one"}, {"name": "SECOND", "value": "two"}}
	rendered := renderInstanceChart(t, values)
	for _, manifest := range rendered {
		var sts appsv1.StatefulSet
		if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil || sts.Kind != "StatefulSet" {
			continue
		}
		for _, c := range sts.Spec.Template.Spec.Containers {
			if c.Name != "agent" {
				continue
			}
			var found []corev1.EnvVar
			for _, e := range c.Env {
				if e.Name == "FIRST" || e.Name == "SECOND" {
					found = append(found, e)
				}
			}
			if len(found) != 2 || found[0].Name != "FIRST" || found[0].Value != "one" || found[1].Name != "SECOND" || found[1].Value != "two" {
				t.Fatalf("agent custom env = %#v", found)
			}
			return
		}
	}
	t.Fatal("rendered chart has no agent StatefulSet")
}
