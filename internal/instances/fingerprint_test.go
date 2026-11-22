package instances

import (
	"context"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/charts"
	appsv1 "k8s.io/api/apps/v1"
	"sigs.k8s.io/yaml"
)

func copyChartFS(t *testing.T, source fs.FS) fstest.MapFS {
	t.Helper()
	copy := fstest.MapFS{}
	if err := fs.WalkDir(source, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(source, path)
		if err != nil {
			return err
		}
		copy[path] = &fstest.MapFile{Data: data}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return copy
}

func TestChartHashDeterministicAndNormalized(t *testing.T) {
	chart := copyChartFS(t, charts.AgentHiveInstanceFS)
	first := hashChartFS(chart)
	if got := hashChartFS(chart); got != first {
		t.Fatalf("hashChartFS is nondeterministic: %q != %q", got, first)
	}

	versionOnly := copyChartFS(t, chart)
	chartYAML := string(versionOnly["agenthive-instance/Chart.yaml"].Data)
	chartYAML = strings.Replace(chartYAML, "version: 0.5.1", "version: 9.8.7", 1)
	chartYAML = strings.Replace(chartYAML, "appVersion: \"1.0\"", "appVersion: \"9.8.7\"", 1)
	versionOnly["agenthive-instance/Chart.yaml"] = &fstest.MapFile{Data: []byte(chartYAML)}
	if got := hashChartFS(versionOnly); got != first {
		t.Fatalf("version-only Chart.yaml changes changed hash: %q != %q", got, first)
	}

	mutated := copyChartFS(t, chart)
	path := "agenthive-instance/templates/statefulset.yaml"
	content := string(mutated[path].Data)
	if content == "" {
		t.Fatalf("missing template %q", path)
	}
	mutated[path] = &fstest.MapFile{Data: []byte(content + "\n")}
	if got := hashChartFS(mutated); got == first {
		t.Fatal("template byte change did not change chart hash")
	}
}

func TestChartVersionDoesNotAppearInPodTemplateMetadata(t *testing.T) {
	chart, err := fs.ReadFile(charts.AgentHiveInstanceFS, "agenthive-instance/Chart.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var metadata struct {
		Version string `yaml:"version"`
	}
	if err := yaml.Unmarshal(chart, &metadata); err != nil {
		t.Fatal(err)
	}
	rendered := renderInstanceChart(t, baseValues())
	for name, manifest := range rendered {
		if !strings.HasSuffix(name, ".yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var object map[string]interface{}
		if err := yaml.Unmarshal([]byte(manifest), &object); err != nil {
			t.Fatalf("decode %s: %v", name, err)
		}
		spec, _ := object["spec"].(map[string]interface{})
		template, _ := spec["template"].(map[string]interface{})
		metadata, _ := template["metadata"].(map[string]interface{})
		for _, key := range []string{"labels", "annotations"} {
			values, _ := metadata[key].(map[string]interface{})
			if _, exists := values["helm.sh/chart"]; exists {
				t.Errorf("%s pod template has helm.sh/chart %s", name, key)
			}
			for label, value := range values {
				if strings.Contains(toString(value), metadata.Version) {
					t.Errorf("%s pod template %s %q contains chart version %q", name, key, label, metadata.Version)
				}
			}
		}
	}
}

func TestHarnessHashesAreRelevantPerAgent(t *testing.T) {
	base := renderInputs{
		harness: HarnessCapabilityImages{BrowserRepository: "browser", BrowserTag: "v1"},
		capResources: HarnessCapabilityResources{BrowserRequestsCPU: "100m"},
		runtimeImage: RuntimeImage{Repository: "runtime", Tag: "v1"},
		routing: RoutingSettings{Type: RouteTypeIngress, IngressClassName: "nginx"},
		builtinSkills: map[string]HarnessSkill{},
	}
	plain := StoredSpec{AgentType: AgentOpenCode}
	browser := StoredSpec{AgentType: AgentOpenCode, BrowserEnabled: true}
	routed := StoredSpec{AgentType: AgentOpenCode, IngressHost: "agent.example"}
	plainHashes := hashesFor(plain, base)
	browserHashes := hashesFor(browser, base)
	routedHashes := hashesFor(routed, base)

	changedBrowser := base
	changedBrowser.capResources.BrowserRequestsCPU = "200m"
	if reasons := ComputeUpdateReasons(&RenderedWith{HarnessHashes: plainHashes}, "chart", hashesFor(plain, changedBrowser)); len(reasons) != 0 {
		t.Fatalf("browser resources affected agent without browser: %v", reasons)
	}
	if reasons := ComputeUpdateReasons(&RenderedWith{HarnessHashes: browserHashes}, "chart", hashesFor(browser, changedBrowser)); !contains(reasons, "browser resources") {
		t.Fatalf("browser resource change reasons = %v, want browser resources", reasons)
	}

	changedRouting := base
	changedRouting.routing.IngressClassName = "other"
	if reasons := ComputeUpdateReasons(&RenderedWith{HarnessHashes: plainHashes}, "chart", hashesFor(plain, changedRouting)); len(reasons) != 0 {
		t.Fatalf("routing affected agent without host: %v", reasons)
	}
	if reasons := ComputeUpdateReasons(&RenderedWith{HarnessHashes: routedHashes}, "chart", hashesFor(routed, changedRouting)); !contains(reasons, "routing") {
		t.Fatalf("routing change reasons = %v, want routing", reasons)
	}

	changedRuntime := base
	changedRuntime.runtimeImage.Tag = "v2"
	if reasons := ComputeUpdateReasons(&RenderedWith{HarnessHashes: plainHashes}, "chart", hashesFor(plain, changedRuntime)); !contains(reasons, "runtime image") {
		t.Fatalf("runtime image change reasons = %v, want runtime image", reasons)
	}
}

func hashesFor(spec StoredSpec, inputs renderInputs) map[string]string {
	return HarnessHashesFromSpec(spec, inputs.harness, inputs.capResources, inputs.runtimeImage, inputs.routing, inputs.builtinSkills)
}

func TestComputeUpdateAvailableOlderAndTask(t *testing.T) {
	if got := computeUpdateAvailable(StoredSpec{}, renderInputs{}, nil, "chart"); got == nil || !contains(got.Reasons, "rendered by an older AgentHive") {
		t.Fatalf("missing fingerprint update = %#v", got)
	}
	if got := computeUpdateAvailable(StoredSpec{Mode: "task"}, renderInputs{}, nil, "chart"); got != nil {
		t.Fatalf("task-mode update = %#v, want nil", got)
	}
	stored := &v1alpha1.RenderedWithStatus{ChartHash: "chart", HarnessHashes: map[string]string{"runtimeImage": "runtime"}}
	if got := computeUpdateAvailable(StoredSpec{RenderedWithCR: stored}, renderInputs{}, context.Canceled, "chart"); got == nil || !contains(got.Reasons, "could not compare (settings unavailable)") || len(got.Reasons) != 1 {
		t.Fatalf("settings error update = %#v, want single unavailable reason", got)
	}
}

func TestUpdateAvailableSettingsUnavailableDoesNotReportDriftCategories(t *testing.T) {
	stored := &v1alpha1.RenderedWithStatus{
		ChartHash:     "old-chart",
		HarnessHashes: map[string]string{"runtimeImage": "old-runtime", "capability.browser.resources": "old-browser"},
	}
	got := computeUpdateAvailable(StoredSpec{BrowserEnabled: true, RenderedWithCR: stored}, renderInputs{}, context.DeadlineExceeded, "new-chart")
	if got == nil || len(got.Reasons) != 1 || got.Reasons[0] != "could not compare (settings unavailable)" {
		t.Fatalf("update = %#v, want only settings-unavailable reason", got)
	}
}

func TestRenderChartPodTemplateMetadataIsVersionFree(t *testing.T) {
	chart, err := fs.ReadFile(charts.AgentHiveInstanceFS, "agenthive-instance/Chart.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var chartInfo struct { Version string `yaml:"version"` }
	if err := yaml.Unmarshal(chart, &chartInfo); err != nil {
		t.Fatal(err)
	}
	for name, manifest := range renderInstanceChart(t, baseValues()) {
		var sts appsv1.StatefulSet
		if !strings.HasSuffix(name, "/statefulset.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
			t.Fatalf("decode StatefulSet: %v", err)
		}
		for key, value := range sts.Spec.Template.Labels {
			if key == "helm.sh/chart" || strings.Contains(value, chartInfo.Version) {
				t.Errorf("pod template label %q=%q contains chart version or helm chart key", key, value)
			}
		}
		for key, value := range sts.Spec.Template.Annotations {
			if key == "helm.sh/chart" || strings.Contains(value, chartInfo.Version) {
				t.Errorf("pod template annotation %q=%q contains chart version or helm chart key", key, value)
			}
		}
	}
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func toString(value interface{}) string {
	text, _ := value.(string)
	return text
}
