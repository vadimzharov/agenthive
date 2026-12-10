package instances

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	"sigs.k8s.io/yaml"
)

func TestRenderedLiveObjectsCarryInstanceLabels(t *testing.T) {
	for _, tc := range []struct {
		name   string
		values map[string]interface{}
	}{
		{name: "persistent", values: func() map[string]interface{} { v := baseValues(); v["instanceId"] = "testid"; return v }()},
		{name: "task", values: func() map[string]interface{} {
			v := baseValues()
			v["mode"] = "task"
			v["instanceId"] = "testid"
			return v
		}()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen := map[string]bool{}
			for _, manifest := range renderInstanceChart(t, tc.values) {
				for _, doc := range strings.Split(manifest, "---") {
					var meta struct {
						Kind     string `json:"kind"`
						Metadata struct {
							Labels map[string]string `json:"labels"`
						} `json:"metadata"`
					}
					if err := yaml.Unmarshal([]byte(doc), &meta); err != nil || meta.Kind == "" {
						continue
					}
					switch meta.Kind {
					case "StatefulSet":
						var obj appsv1.StatefulSet
						if err := yaml.Unmarshal([]byte(doc), &obj); err != nil {
							t.Fatal(err)
						}
						id := obj.Labels[instanceIDLabel]
						if id != "testid" || obj.Labels[liveLabelsLabel] != "1" || obj.Spec.Template.Labels[instanceIDLabel] != id {
							t.Errorf("StatefulSet labels are incomplete: %#v template=%#v", obj.Labels, obj.Spec.Template.Labels)
						}
						seen["workload"] = true
					case "Job":
						var obj batchv1.Job
						if err := yaml.Unmarshal([]byte(doc), &obj); err != nil {
							t.Fatal(err)
						}
						if obj.Name == "test-clone-repo" || strings.HasSuffix(obj.Name, "-clone-repo") {
							if obj.Labels[instanceIDLabel] != "testid" || obj.Labels[liveLabelsLabel] != "1" || obj.Spec.Template.Labels[instanceIDLabel] != "testid" {
								t.Errorf("clone Job labels are incomplete: %#v template=%#v", obj.Labels, obj.Spec.Template.Labels)
							}
							seen["clone"] = true
						} else if obj.Labels[instanceIDLabel] != "testid" || obj.Spec.Template.Labels[instanceIDLabel] != "testid" || obj.Labels[liveLabelsLabel] != "1" {
							t.Errorf("task Job labels are incomplete: %#v template=%#v", obj.Labels, obj.Spec.Template.Labels)
						} else {
							seen["workload"] = true
						}
					case "Deployment":
						var obj appsv1.Deployment
						if err := yaml.Unmarshal([]byte(doc), &obj); err != nil {
							t.Fatal(err)
						}
						if obj.Labels[instanceIDLabel] != "testid" || obj.Spec.Template.Labels[instanceIDLabel] != "testid" {
							t.Errorf("Deployment pod template missing instance label: %#v", obj.Spec.Template.Labels)
						}
						seen["deployment"] = true
					case "PersistentVolumeClaim":
						if meta.Metadata.Labels[instanceIDLabel] != "testid" {
							t.Errorf("PVC %s missing instance label", metaName(doc))
						}
					case "Secret", "ConfigMap":
						name := metaName(doc)
						if strings.Contains(name, "server-auth") || strings.Contains(name, "agent-files") || strings.Contains(name, "agent-entrypoint") || strings.Contains(name, "skill-") || name == "browser-auth" {
							if meta.Metadata.Labels[instanceIDLabel] != "testid" {
								t.Errorf("%s %s missing instance label", meta.Kind, name)
							}
						}

					}
				}
			}
			if !seen["workload"] {
				t.Error("no labeled agent workload rendered")
			}
		})
	}
}

func metaName(doc string) string {
	var obj struct {
		Metadata struct {
			Name string `json:"name"`
		} `json:"metadata"`
	}
	_ = yaml.Unmarshal([]byte(doc), &obj)
	return obj.Metadata.Name
}

// These selector values are the immutable selectors shipped before #797.
// Live-state labels belong on pod templates, outside workload selectors.
func TestLiveLabelRenderKeepsWorkloadSelectors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		values map[string]interface{}
	}{
		{name: "persistent", values: func() map[string]interface{} { v := baseValues(); v["instanceId"] = "testid"; return v }()},
		{name: "task", values: func() map[string]interface{} {
			v := baseValues()
			v["mode"] = "task"
			v["instanceId"] = "testid"
			return v
		}()},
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
