package instances

import (
	"reflect"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

func TestCustomLabelsOnlyReachAgentPodTemplates(t *testing.T) {
	custom := map[string]interface{}{
		"team":                         "payments",
		"app":                          "user-value",
		"agenthive.io/instance-id":     "user-value",
		"agenthive.io/buildkit-client": "user-value",
	}
	for _, mode := range []string{"persistent", "task"} {
		t.Run(mode, func(t *testing.T) {
			values := baseValues()
			values["mode"] = mode
			values["instanceId"] = "instance-test"
			values["customLabels"] = custom
			if mode == "task" {
				values["task"] = map[string]interface{}{"run": 1}
			}
			found := false
			for name, rendered := range renderInstanceChart(t, values) {
				for _, piece := range strings.Split(rendered, "---") {
					if strings.TrimSpace(piece) == "" {
						continue
					}
					if !strings.Contains(piece, "\nkind:") {
						continue
					}
					var object map[string]interface{}
					if err := yaml.Unmarshal([]byte(piece), &object); err != nil {
						t.Fatalf("parse %s: %v\n%s", name, err, piece)
					}
					u := unstructured.Unstructured{Object: object}
					metaLabels, _, _ := unstructured.NestedStringMap(object, "metadata", "labels")
					if _, exists := metaLabels["team"]; exists {
						t.Fatalf("custom label reached resource metadata in %s", name)
					}
					selector, _, _ := unstructured.NestedStringMap(object, "spec", "selector", "matchLabels")
					if _, exists := selector["team"]; exists {
						t.Fatalf("custom label reached selector in %s", name)
					}
					podLabels, hasPodLabels, _ := unstructured.NestedStringMap(object, "spec", "template", "metadata", "labels")
					if !hasPodLabels {
						continue
					}
					if u.GetKind() != "StatefulSet" && u.GetKind() != "Job" {
						if _, exists := podLabels["team"]; exists {
							t.Fatalf("custom label reached non-agent pod template in %s", name)
						}
						continue
					}
					if podLabels["team"] != "payments" || podLabels["app"] == "user-value" || podLabels["agenthive.io/instance-id"] != "instance-test" || podLabels["agenthive.io/buildkit-client"] != "true" {
						t.Fatalf("unexpected pod labels in %s: %#v", name, podLabels)
					}
					found = true
				}
			}
			if !found {
				t.Fatal("agent workload pod template not rendered")
			}
		})
	}
}

func TestCustomLabelsEmptyDoesNotChangeRenderedChart(t *testing.T) {
	without := renderInstanceChart(t, baseValues())
	values := baseValues()
	values["customLabels"] = map[string]interface{}{}
	withEmpty := renderInstanceChart(t, values)
	if !reflect.DeepEqual(without, withEmpty) {
		t.Fatal("empty customLabels changed rendered chart")
	}
}
