package instances

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

func TestNodeSchedulingRenderedWorkloads(t *testing.T) {
	selector := map[string]string{"pool.example.com/type": "agents"}
	tolerations := []map[string]interface{}{{"key": "dedicated", "operator": "Equal", "value": "agents", "effect": "NoSchedule"}}
	for _, tc := range []struct {
		name   string
		values map[string]interface{}
		find   func(string) bool
		pod    func(string) (*corev1.PodSpec, error)
	}{
		{"statefulset", func() map[string]interface{} {
			v := baseValues()
			v["nodeSelector"] = selector
			v["tolerations"] = tolerations
			return v
		}(), func(n string) bool { return strings.HasSuffix(n, "statefulset.yaml") }, func(doc string) (*corev1.PodSpec, error) {
			var x appsv1.StatefulSet
			e := yaml.Unmarshal([]byte(doc), &x)
			return &x.Spec.Template.Spec, e
		}},
		{"buildkitd", func() map[string]interface{} {
			v := baseValues()
			v["nodeSelector"] = selector
			v["tolerations"] = tolerations
			return v
		}(), func(n string) bool { return strings.HasSuffix(n, "buildkitd-deployment.yaml") }, func(doc string) (*corev1.PodSpec, error) {
			var x appsv1.Deployment
			e := yaml.Unmarshal([]byte(doc), &x)
			return &x.Spec.Template.Spec, e
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rendered := renderInstanceChart(t, tc.values)
			found := false
			for name, doc := range rendered {
				if !tc.find(name) || strings.TrimSpace(doc) == "" {
					continue
				}
				var pod *corev1.PodSpec
				var err error
				pod, err = tc.pod(doc)
				if err != nil {
					t.Fatal(err)
				}
				if pod.NodeSelector["pool.example.com/type"] != "agents" || len(pod.Tolerations) != 1 || pod.Tolerations[0].Key != "dedicated" {
					t.Fatalf("unexpected scheduling fields: %#v", pod)
				}
				found = true
			}
			if !found {
				t.Fatal("workload not rendered")
			}
		})
	}
	// With no effective values, parsed typed pod specs must remain empty.
	for _, suffix := range []string{"statefulset.yaml", "buildkitd-deployment.yaml"} {
		for name, doc := range renderInstanceChart(t, baseValues()) {
			if strings.HasSuffix(name, suffix) && strings.TrimSpace(doc) != "" {
				var pod corev1.PodSpec
				if strings.HasSuffix(suffix, "statefulset.yaml") {
					var x appsv1.StatefulSet
					if err := yaml.Unmarshal([]byte(doc), &x); err != nil {
						t.Fatal(err)
					}
					pod = x.Spec.Template.Spec
				} else {
					var x appsv1.Deployment
					if err := yaml.Unmarshal([]byte(doc), &x); err != nil {
						t.Fatal(err)
					}
					pod = x.Spec.Template.Spec
				}
				if pod.NodeSelector != nil || len(pod.Tolerations) > 0 {
					t.Fatalf("%s unexpectedly has scheduling fields", name)
				}
			}
		}
	}
}
