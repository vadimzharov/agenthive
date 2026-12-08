package instances

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/charts"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"sigs.k8s.io/yaml"
)

// Golden compatibility coverage for the transition from agentProfiles to the
// embedded built-in definitions. Every workload mode/browser combination is
// rendered through the same chart and compared as parsed Kubernetes objects.
func TestBuiltInDefinitionChartEquivalence(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}
	chart, err := loader.LoadDir(dir + "/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	seedByID := map[string]map[string]any{}
	for _, seed := range agentseeds.Seeds() {
		var d map[string]any
		if err := yaml.Unmarshal([]byte(seed.YAML), &d); err != nil {
			t.Fatal(err)
		}
		seedByID[seed.ID] = d
	}
	for _, typ := range AllAgentTypes() {
		profile := agentProfiles[typ]
		seed := seedByID[string(typ)]
		spec := seed["spec"].(map[string]any)
		install := spec["install"].(map[string]any)
		image := install["image"].(string)
		wantImage := profile.DefaultImageRepository + ":" + profile.DefaultImageTag
		if image != wantImage {
			t.Fatalf("%s seed image %q != legacy profile %q", typ, image, wantImage)
		}
		paths := spec["paths"].(map[string]any)
		user := spec["user"].(map[string]any)
		save := spec["saveConfig"].(map[string]any)
		if paths["config"] != profile.ConfigHomePath || user["name"] != profile.ConfigOwner || !reflect.DeepEqual(save["excludes"], toAnySlice(profile.ConfigSaveExcludes)) {
			t.Fatalf("%s seed does not reproduce profile paths/owner/excludes", typ)
		}
		interactive := spec["interactive"].(map[string]any)
		_, hasTerminal := interactive["terminal"]
		if hasTerminal != profile.TerminalAlwaysOn {
			t.Fatalf("%s terminal mode = %v, profile TerminalAlwaysOn = %v", typ, hasTerminal, profile.TerminalAlwaysOn)
		}
		_, hasOpenCodeAdapter := spec["adapter"]
		if profile.SupportsOpencodeConfig != hasOpenCodeAdapter {
			t.Fatalf("%s opencode adapter support mismatch", typ)
		}
		hasCodexConfig := false
		if files, ok := spec["files"].([]any); ok {
			for _, rawFile := range files {
				if file, ok := rawFile.(map[string]any); ok && file["path"] == "/home/codex/.codex/config.toml" {
					hasCodexConfig = true
				}
			}
		}
		if profile.SupportsCodexConfig != hasCodexConfig {
			t.Fatalf("%s codex config file support mismatch", typ)
		}
		for _, mode := range []string{"persistent", "task"} {
			for _, browser := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s-%s-browser-%v", typ, mode, browser), func(t *testing.T) {
					legacy := renderDefinitionFixture(t, chart, string(typ), mode, browser, profile.DefaultImageRepository, profile.DefaultImageTag)
					parts := strings.SplitN(image, ":", 2)
					fromSeed := renderDefinitionFixture(t, chart, string(typ), mode, browser, parts[0], parts[1])
					if !reflect.DeepEqual(legacy, fromSeed) {
						t.Fatal("seed-derived chart objects differ from legacy profile chart objects")
					}
				})
			}
		}
	}
}

func toAnySlice(in []string) []any {
	out := make([]any, len(in))
	for i := range in {
		out[i] = in[i]
	}
	return out
}

func renderDefinitionFixture(t *testing.T, c *chart.Chart, typ, mode string, browser bool, repository, tag string) map[string]any {
	t.Helper()
	values, err := chartutil.ToRenderValues(c, map[string]interface{}{
		"agentType": typ, "mode": mode, "task": map[string]interface{}{"instructions": "golden probe"},
		"browser": map[string]interface{}{"enabled": browser}, "image": map[string]interface{}{"repository": repository, "tag": tag},
		"runtimeImage": map[string]interface{}{"repository": "example/runtime", "tag": "test"}, "toolbox": map[string]interface{}{"enabled": false}, "buildkit": map[string]interface{}{"enabled": true, "namespace": "test-build"},
	}, chartutil.ReleaseOptions{Name: "golden", Namespace: "default"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	manifests, err := engine.Render(c, values)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]any{}
	for name, manifest := range manifests {
		var object any
		if err := yaml.Unmarshal([]byte(manifest), &object); err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		out[name] = object
	}
	return out
}
