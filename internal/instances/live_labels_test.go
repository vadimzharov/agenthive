package instances

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	"sigs.k8s.io/yaml"
)

// These selector values are the immutable selectors shipped before #797.
// Live-state labels belong on pod templates, outside workload selectors.
func TestLiveLabelRenderKeepsWorkloadSelectors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		values map[string]interface{}
	}{
		{name: "persistent", values: baseValues()},
		{name: "task", values: func() map[string]interface{} { v := baseValues(); v["mode"] = "task"; return v }()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for name, manifest := range renderInstanceChart(t, tc.values) {
				if manifest == "" {
					continue
				}
				switch {
				case name == "agenthive-instance/templates/statefulset.yaml":
					var obj appsv1.StatefulSet
					if !strings.Contains(manifest, "kind: StatefulSet") {
						continue
					}
					if err := yaml.Unmarshal([]byte(manifest), &obj); err != nil {
						t.Fatal(err)
					}
					want := map[string]string{"app": "opencode-01"}
					if obj.Spec.Selector == nil || len(obj.Spec.Selector.MatchLabels) != len(want) || obj.Spec.Selector.MatchLabels["app"] != want["app"] {
						t.Errorf("StatefulSet selector changed: %#v", obj.Spec.Selector)
					}
				case name == "agenthive-instance/templates/task-job.yaml":
					var obj batchv1.Job
					if err := yaml.Unmarshal([]byte(manifest), &obj); err != nil {
						t.Fatal(err)
					}
					if obj.Spec.Selector != nil {
						t.Errorf("task Job selector changed: chart should leave it unset, got %#v", obj.Spec.Selector)
					}
				case name == "agenthive-instance/templates/buildkitd-deployment.yaml":
					var obj appsv1.Deployment
					for _, doc := range strings.Split(manifest, "---") {
						if strings.Contains(doc, "kind: Deployment") {
							manifest = doc
							break
						}
					}
					if err := yaml.Unmarshal([]byte(manifest), &obj); err != nil {
						t.Fatal(err)
					}
					want := map[string]string{"app": "test-buildkitd"}
					if obj.Spec.Selector == nil || len(obj.Spec.Selector.MatchLabels) != len(want) || obj.Spec.Selector.MatchLabels["app"] != want["app"] {
						t.Errorf("BuildKit Deployment selector changed: %#v", obj.Spec.Selector)
					}
				}
			}
		})
	}
}
