package instances

import (
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	batchv1 "k8s.io/api/batch/v1"
	"sigs.k8s.io/yaml"
)

func TestCloneJobCarriesCloneDeadline(t *testing.T) {
	chart, err := loader.LoadDir("../../charts/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	values, err := chartutil.ToRenderValues(chart, map[string]any{
		"runtimeImage":     map[string]any{"repository": "example/agent-runtime", "tag": "test"},
		"imagePullSecrets": []any{map[string]any{"name": "clone-pull-credential"}},
		"buildkit":         map[string]any{"enabled": false},
		"cloneRepo": map[string]any{
			"enabled": true,
			"repos":   []any{map[string]any{"url": "https://example.com/repo.git"}},
		},
	}, chartutil.ReleaseOptions{Name: "clone-test", Namespace: "default"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, values)
	if err != nil {
		t.Fatal(err)
	}
	for name, document := range rendered {
		if !strings.HasSuffix(name, "templates/clone-job.yaml") {
			continue
		}
		var job batchv1.Job
		if err := yaml.Unmarshal([]byte(document), &job); err != nil {
			t.Fatal(err)
		}
		if got := job.Spec.Template.Spec.ImagePullSecrets; len(got) != 1 || got[0].Name != "clone-pull-credential" {
			t.Fatalf("clone Job imagePullSecrets = %#v", got)
		}
		var script string
		for _, container := range job.Spec.Template.Spec.Containers {
			if container.Name == "clone" && len(container.Args) > 0 {
				script = container.Args[0]
			}
		}
		if !strings.Contains(script, "deadline=$(( $(date +%s) + 600 ))") || !strings.Contains(script, `timeout "$remaining" git clone`) {
			t.Fatalf("rendered clone script does not carry the configured deadline: %q", script)
		}
		return
	}
	t.Fatal("rendered clone Job not found")
}
