package instances

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/charts"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	"github.com/vadimzharov/agenthive/internal/capabilityrender"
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
		image, _ := install["image"].(string)
		if _, npm := install["npm"]; npm {
			image, _ = install["baseImage"].(string) // npm installs run on the base image (#640)
		}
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
		if got := paths["skills"]; got == nil {
			t.Fatalf("%s seed is missing skills path", typ)
		}
		interactive := spec["interactive"].(map[string]any)
		_, hasTerminal := interactive["terminal"]
		if hasTerminal != profile.TerminalAlwaysOn {
			t.Fatalf("%s terminal mode = %v, profile TerminalAlwaysOn = %v", typ, hasTerminal, profile.TerminalAlwaysOn)
		}
		adapter, hasAdapter := spec["adapter"]
		hasOpenCodeAdapter := hasAdapter && adapter == "opencode"
		if profile.SupportsOpencodeConfig != hasOpenCodeAdapter {
			t.Fatalf("%s opencode adapter support mismatch", typ)
		}
		hasCodexConfig := false
		if files, ok := spec["files"].([]any); ok {
			for _, rawFile := range files {
				if file, ok := rawFile.(map[string]any); ok && file["path"] == "/etc/codex/config.toml" && file["content"] != nil && file["content"] != "" {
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
					assertSeedMatchesRenderedPod(t, typ, mode, spec, fromSeed)
				})
			}
		}
	}
}

func assertSeedMatchesRenderedPod(t *testing.T, typ AgentType, mode string, spec map[string]any, objects map[string]any) {
	t.Helper()
	envs := map[string]string{}
	mounts := map[string]bool{}
	ports := map[int]bool{}
	var renderedResources any
	var visit func(any)
	visit = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			if containerPorts, ok := x["ports"].([]any); ok {
				for _, raw := range containerPorts {
					if p, ok := raw.(map[string]any); ok {
						if n, ok := p["containerPort"].(float64); ok {
							ports[int(n)] = true
						}
					}
				}
			}
			if x["name"] == "agent" {
				if r, ok := x["resources"].(map[string]any); ok && r["requests"] != nil {
					renderedResources = r
				}
			}
			// Only the agent container's env (the CLI install init container
			// has its own HOME, #640).
			if rows, ok := x["env"].([]any); ok && x["name"] != "agent-cli-install" {
				for _, row := range rows {
					if e, ok := row.(map[string]any); ok {
						if name, ok := e["name"].(string); ok {
							if value, ok := e["value"].(string); ok {
								envs[name] = value
							}
						}
					}
				}
			}
			if rows, ok := x["volumeMounts"].([]any); ok {
				for _, row := range rows {
					if m, ok := row.(map[string]any); ok {
						if path, ok := m["mountPath"].(string); ok {
							mounts[path] = true
						}
					}
				}
			}
			for _, value := range x {
				visit(value)
			}
		case []any:
			for _, value := range x {
				visit(value)
			}
		}
	}
	for _, object := range objects {
		visit(object)
	}
	for _, raw := range spec["env"].([]any) {
		e := raw.(map[string]any)
		if envs[e["name"].(string)] != e["value"].(string) {
			t.Errorf("%s rendered env %s=%q, seed specifies %q", typ, e["name"], envs[e["name"].(string)], e["value"])
		}
	}
	paths := spec["paths"].(map[string]any)
	for _, key := range []string{"config", "data"} {
		if !mounts[paths[key].(string)] {
			t.Errorf("%s rendered pod does not mount seed %s path %q", typ, key, paths[key])
		}
	}
	if envs["HOME"] != spec["user"].(map[string]any)["home"] {
		t.Errorf("%s rendered HOME=%q, seed user.home=%q", typ, envs["HOME"], spec["user"].(map[string]any)["home"])
	}
	if mode == "persistent" && envs["AGENTHIVE_UPLOADS_DIR"] != paths["uploads"] {
		t.Errorf("%s rendered uploads path=%q, seed=%q", typ, envs["AGENTHIVE_UPLOADS_DIR"], paths["uploads"])
	}
	skills := paths["skills"].(string)
	mountedSkills := mounts[skills]
	for path := range mounts {
		if strings.HasPrefix(path, strings.TrimSuffix(skills, "/")+"/") {
			mountedSkills = true
		}
	}
	if !mountedSkills {
		t.Errorf("%s rendered pod does not mount skills at seed path %q", typ, skills)
	}
	if files, ok := spec["files"].([]any); ok {
		for _, raw := range files {
			file := raw.(map[string]any)
			if file["fromAdapter"] == true {
				continue
			}
			// The Claude Chat allowlist is present in its built-in definition,
			// but its template renders empty unless Chat is enabled. These
			// equivalence cases intentionally render agents without Chat.
			if file["path"] == claudeChatManagedSettingsPath && strings.Contains(file["content"].(string), ".chat.enabled") {
				continue
			}
			if !mounts[file["path"].(string)] {
				t.Errorf("%s rendered pod does not mount seed file %q", typ, file["path"])
			}
		}
	}
	if task, ok := spec["task"].(map[string]any); ok {
		want := task["command"].([]any)
		got, err := taskCommand(agentSpecFor(typ), "", false)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) < len(want) {
			t.Fatalf("%s task CLI shorter than seed command", typ)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%s task command[%d]=%q, seed=%q", typ, i, got[i], want[i])
			}
		}
	}
	if mode == "persistent" {
		if resources, ok := spec["resources"].(map[string]any); ok && !reflect.DeepEqual(renderedResources, resources) {
			t.Errorf("%s rendered resources %v differ from seed %v", typ, renderedResources, resources)
		}
	}
	if interactive, ok := spec["interactive"].(map[string]any); ok {
		if web, ok := interactive["web"].(map[string]any); ok && mode == "persistent" {
			port := int(web["port"].(float64))
			if !ports[port] {
				t.Errorf("%s rendered pod lacks web port %d from seed", typ, port)
			}
			if _, ok := web["terminal"]; !ok {
				t.Errorf("%s seed web surface lacks its current terminal attach command", typ)
			}
		}
	}
}

// TestCodexSeedConfigTemplateBytes renders the Codex seed's config.toml
// template and compares it byte for byte with buildCodexConfigTOML, which
// it replaces in #639. Codex has no adapter: the file is plain template data.
func TestCodexSeedConfigTemplateBytes(t *testing.T) {
	var def v1alpha1.AgentDefinition
	for _, seed := range agentseeds.Seeds() {
		if seed.ID == "codex" {
			if err := yaml.Unmarshal([]byte(seed.YAML), &def); err != nil {
				t.Fatal(err)
			}
		}
	}
	var tmpl string
	for _, f := range def.Spec.Files {
		if f.Path == "/etc/codex/config.toml" {
			tmpl = f.Content
		}
	}
	if tmpl == "" {
		t.Fatal("codex seed has no /etc/codex/config.toml content template")
	}
	for _, tc := range []struct {
		name string
		spec StoredSpec
	}{
		{"gateway-off", StoredSpec{}},
		{"gateway-on", StoredSpec{LLMBaseURL: "https://gateway.example/v1", LLMModels: []string{"hybrid", "other"}}},
		{"gateway-on-quoting", StoredSpec{LLMBaseURL: `https://gateway.example/v1?a=1&b="q"\\x`, LLMModels: []string{`model "one" ü`}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want, err := expectedCodexConfigTOML(tc.spec)
			if err != nil {
				t.Fatal(err)
			}
			got, err := capabilityrender.RenderTemplate(tmpl, map[string]interface{}{
				"llm": map[string]interface{}{
					"enabled":      tc.spec.LLMBaseURL != "",
					"baseUrl":      tc.spec.LLMBaseURL,
					"models":       tc.spec.LLMModels,
					"defaultModel": firstOrEmpty(tc.spec.LLMModels),
					"keyEnv":       def.Spec.LLM.KeyEnv,
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Fatalf("seed template differs from the pre-#639 buildCodexConfigTOML\n got: %q\nwant: %q", got, want)
			}
		})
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
	// The chart reads the per-type parts from the agent: block (#639),
	// which the provisioner builds from the definition.
	p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
	agentValues, err := p.buildAgentValues(context.Background(), StoredSpec{AgentType: AgentType(typ), Mode: mode, Name: "golden", ID: "bcdfghjklmnp"})
	if err != nil {
		t.Fatal(err)
	}
	values, err := chartutil.ToRenderValues(c, map[string]interface{}{
		"agent":     agentValues,
		"agentType": typ, "mode": mode, "task": map[string]interface{}{"instructions": "golden probe"},
		"browser": map[string]interface{}{"enabled": browser}, "skills": map[string]interface{}{"browser": map[string]interface{}{"enabled": true, "content": "fixture"}}, "image": map[string]interface{}{"repository": repository, "tag": tag},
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
