package instances

import (
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

func TestSurfaceListenerChartServiceAndDeploymentPort(t *testing.T) {
	chart, err := loader.LoadDir("../../charts/agenthive")
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]any{"auth": map[string]any{"mode": "none"}}
	renderValues, err := chartutil.ToRenderValues(chart, values, chartutil.ReleaseOptions{Name: "agenthive", Namespace: "agenthive"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := engine.Render(chart, renderValues)
	if err != nil {
		t.Fatal(err)
	}
	var service corev1.Service
	if err := yaml.Unmarshal([]byte(out["agenthive/templates/surface-service.yaml"]), &service); err != nil {
		t.Fatal(err)
	}
	if service.Name != "agenthive-surfaces" || len(service.Spec.Ports) != 1 || service.Spec.Ports[0].Port != 8091 || service.Spec.Ports[0].TargetPort.StrVal != "surfaces" {
		t.Fatalf("unexpected surface Service: %#v", service.Spec.Ports)
	}
	var deployment appsv1.Deployment
	if err := yaml.Unmarshal([]byte(out["agenthive/templates/deployment.yaml"]), &deployment); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, port := range deployment.Spec.Template.Spec.Containers[0].Ports {
		found = found || port.Name == "surfaces" && port.ContainerPort == 8091
	}
	if !found {
		t.Fatal("deployment does not expose the surface listener port")
	}
}
