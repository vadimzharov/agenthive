package instances

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	"sigs.k8s.io/yaml"
)

func TestRestoredConfigVolumeRendersAsPVCSource(t *testing.T) {
	values := baseValues()
	values["restoreConfig"] = map[string]interface{}{"enabled": true}
	rendered := renderInstanceChart(t, values)
	var sts appsv1.StatefulSet
	for _, body := range rendered {
		if strings.Contains(body, "kind: StatefulSet") {
			if err := yaml.Unmarshal([]byte(body), &sts); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	for _, v := range sts.Spec.Template.Spec.Volumes {
		if v.Name == "config" {
			if v.PersistentVolumeClaim == nil || v.PersistentVolumeClaim.ClaimName != "test-config" {
				t.Fatalf("config volume = %#v", v.PersistentVolumeClaim)
			}
			return
		}
	}
	t.Fatal("rendered StatefulSet has no config volume")
}

func TestTaskChartHasNoPersistentPVCObjects(t *testing.T) {
	values := baseValues()
	values["mode"] = "task"
	rendered := renderInstanceChart(t, values)
	for name, body := range rendered {
		if strings.Contains(name, "persistent-pvcs.yaml") && strings.Contains(body, "kind: PersistentVolumeClaim") {
			t.Fatalf("task rendered persistent PVC object: %s", body)
		}
	}
	var workspaceReferenced bool
	for _, body := range rendered {
		workspaceReferenced = workspaceReferenced || strings.Contains(body, "claimName: test-workspace")
	}
	if !workspaceReferenced {
		t.Fatal("task workspace PVC reference changed")
	}
}
