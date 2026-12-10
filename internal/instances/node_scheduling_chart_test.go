package instances

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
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
			v := buildkitValues("rootless", true)
			v["nodeSelector"] = selector
			v["tolerations"] = tolerations
			return v
		}(), func(n string) bool { return strings.HasSuffix(n, "buildkitd-deployment.yaml") }, func(doc string) (*corev1.PodSpec, error) {
			var x appsv1.Deployment
			e := yaml.Unmarshal([]byte(doc), &x)
			if x.Kind != "Deployment" {
				return nil, e
			}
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
				for _, piece := range strings.Split(doc, "---") {
					if strings.TrimSpace(piece) == "" {
						continue
					}
					pod, err := tc.pod(piece)
					if err != nil {
						t.Fatal(err)
					}
					if pod == nil {
						continue
					}
					if pod.NodeSelector["pool.example.com/type"] != "agents" || len(pod.Tolerations) != 1 || pod.Tolerations[0].Key != "dedicated" {
						t.Fatalf("unexpected scheduling fields: %#v", pod)
					}
					found = true
				}
			}
			if !found {
				t.Fatal("workload not rendered")
			}
		})
	}
	for _, tc := range []struct {
		name   string
		values map[string]interface{}
		suffix string
	}{
		{name: "task job", values: func() map[string]interface{} {
			v := baseValues()
			v["mode"] = "task"
			v["task"] = map[string]interface{}{"run": 1}
			v["nodeSelector"] = selector
			v["tolerations"] = tolerations
			return v
		}(), suffix: "task-job.yaml"},
		{name: "clone job", values: func() map[string]interface{} {
			v := baseValues()
			v["cloneRepo"] = map[string]interface{}{"enabled": true, "url": "https://example.invalid/repo.git"}
			v["nodeSelector"] = selector
			v["tolerations"] = tolerations
			return v
		}(), suffix: "clone-job.yaml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			found := false
			for name, doc := range renderInstanceChart(t, tc.values) {
				if !strings.HasSuffix(name, tc.suffix) || strings.TrimSpace(doc) == "" {
					continue
				}
				var job batchv1.Job
				if err := yaml.Unmarshal([]byte(doc), &job); err != nil {
					t.Fatal(err)
				}
				pod := job.Spec.Template.Spec
				if pod.NodeSelector["pool.example.com/type"] != "agents" || len(pod.Tolerations) != 1 || pod.Tolerations[0].Key != "dedicated" {
					t.Fatalf("unexpected scheduling fields: %#v", pod)
				}
				found = true
			}
			if !found {
				t.Fatal("job not rendered")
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
