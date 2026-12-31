package instances

import (
	"context"
	"encoding/json"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/charts"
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
	mutated[path] = &fstest.MapFile{Data: []byte(content + "\nchanged: true\n")}
	if got := hashChartFS(mutated); got == first {
		t.Fatal("template byte change did not change chart hash")
	}
}

func TestChartHashIgnoresSelectedComments(t *testing.T) {
	base := fstest.MapFS{
		"Chart.yaml":              &fstest.MapFile{Data: []byte("apiVersion: v2\nversion: 1.0.0\nappVersion: 1.0\n")},
		"values.yaml":             &fstest.MapFile{Data: []byte("replicas: 2\n")},
		"templates/resource.yaml": &fstest.MapFile{Data: []byte("kind: ConfigMap\nmetadata:\n  name: example\n")},
		"templates/_helpers.tpl":  &fstest.MapFile{Data: []byte("{{ define \"name\" }}example{{ end }}\n")},
		"files/entrypoint.sh":     &fstest.MapFile{Data: []byte("#!/bin/sh\necho ok\n")},
	}
	baseline := hashChartFS(base)

	withComments := copyChartFS(t, base)
	withComments["values.yaml"] = &fstest.MapFile{Data: []byte("# value comment\nreplicas: 2\n")}
	withComments["templates/resource.yaml"] = &fstest.MapFile{Data: []byte("# template comment\nkind: ConfigMap\n\nmetadata:\n  name: example\n")}
	withComments["templates/_helpers.tpl"] = &fstest.MapFile{Data: []byte("{{/* one line */}}\n{{- /* multi\nline */ -}}\n{{ define \"name\" }}example{{ end }}\n")}
	if got := hashChartFS(withComments); got != baseline {
		t.Fatalf("comment-only changes changed hash: %q != %q", got, baseline)
	}

	for name, changed := range map[string]fstest.MapFS{
		"values.yaml value": func() fstest.MapFS {
			m := copyChartFS(t, base)
			m["values.yaml"] = &fstest.MapFile{Data: []byte("replicas: 3\n")}
			return m
		}(),
		"template line": func() fstest.MapFS {
			m := copyChartFS(t, base)
			m["templates/resource.yaml"] = &fstest.MapFile{Data: []byte("kind: Secret\nmetadata:\n  name: example\n")}
			return m
		}(),
		"script comment": func() fstest.MapFS {
			m := copyChartFS(t, base)
			m["files/entrypoint.sh"] = &fstest.MapFile{Data: []byte("#!/bin/sh\n# changed comment\necho ok\n")}
			return m
		}(),
	} {
		if got := hashChartFS(changed); got == baseline {
			t.Errorf("%s change did not change hash", name)
		}
	}
}

func TestChartVersionDoesNotAppearInPodTemplateMetadata(t *testing.T) {
	chart, err := fs.ReadFile(charts.AgentHiveInstanceFS, "agenthive-instance/Chart.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var chartMetadata struct {
		Version string `yaml:"version"`
	}
	if err := yaml.Unmarshal(chart, &chartMetadata); err != nil {
		t.Fatal(err)
	}
	chartVersion := chartMetadata.Version
	rendered := renderInstanceChart(t, baseValues())
	for name, manifest := range rendered {
		if !strings.HasSuffix(name, ".yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		if !strings.HasSuffix(name, "/statefulset.yaml") && !strings.HasSuffix(name, "/task-job.yaml") {
			continue
		}
		var object struct {
			Spec struct {
				Template struct {
					Metadata struct {
						Labels      map[string]string `json:"labels"`
						Annotations map[string]string `json:"annotations"`
					} `json:"metadata"`
				} `json:"template"`
			} `json:"spec"`
		}
		if err := yaml.Unmarshal([]byte(manifest), &object); err != nil {
			t.Fatalf("decode %s: %v", name, err)
		}
		for _, values := range []map[string]string{object.Spec.Template.Metadata.Labels, object.Spec.Template.Metadata.Annotations} {
			if _, exists := values["helm.sh/chart"]; exists {
				t.Errorf("%s pod template has helm.sh/chart key", name)
			}
			for key, value := range values {
				if strings.Contains(value, chartVersion) {
					t.Errorf("%s pod template metadata %q contains chart version %q", name, key, chartVersion)
				}
			}
		}
	}
}

func TestHarnessHashesAreRelevantPerAgent(t *testing.T) {
	base := renderInputs{
		harness:       HarnessCapabilityImages{BrowserRepository: "browser", BrowserTag: "v1"},
		capResources:  HarnessCapabilityResources{BrowserRequestsCPU: "100m"},
		runtimeImage:  RuntimeImage{Repository: "runtime", Tag: "v1"},
		routing:       RoutingSettings{Type: RouteTypeIngress, IngressClassName: "nginx"},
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
	return HarnessHashesFromSpec(spec, inputs.harness, inputs.capResources, inputs.runtimeImage, inputs.routing, inputs.builtinSkills, inputs.buildkitIsolation)
}

func TestComputeUpdateAvailableOlderAndTask(t *testing.T) {
	if got := computeUpdateAvailable(StoredSpec{}, renderInputs{}, nil, "chart"); got == nil || !contains(got.Reasons, "rendered by an older AgentHive") {
		t.Fatalf("missing fingerprint update = %#v", got)
	}
	if got := computeUpdateAvailable(StoredSpec{Mode: "task"}, renderInputs{}, nil, "chart"); got != nil {
		t.Fatalf("task-mode update = %#v, want nil", got)
	}
	if got := computeUpdateAvailable(StoredSpec{Provisioning: true}, renderInputs{}, nil, "chart"); got != nil {
		t.Fatalf("unfinished create update = %#v, want nil", got)
	}
	stored := &v1alpha1.RenderedWithStatus{ChartHash: "chart", HarnessHashes: map[string]string{"runtimeImage": "runtime"}}
	if got := computeUpdateAvailable(StoredSpec{RenderedWithCR: stored}, renderInputs{}, context.Canceled, "chart"); got == nil || !contains(got.Reasons, "could not compare (settings unavailable)") || len(got.Reasons) != 1 {
		t.Fatalf("settings error update = %#v, want single unavailable reason", got)
	}
}

func TestCredentialUpdateFingerprintAndLegacyCompatibility(t *testing.T) {
	legacy := &v1alpha1.RenderedWithStatus{ChartHash: "chart", HarnessHashes: map[string]string{"runtimeImage": "runtime"}}
	if reasons := computeUpdateReasonsFromCR(legacy, "chart", map[string]string{"runtimeImage": "runtime", "credentialStamp.abc.token": "2026-01-02T00:00:00Z"}); len(reasons) != 0 {
		t.Fatalf("legacy instance reasons = %v", reasons)
	}
	stored := &v1alpha1.RenderedWithStatus{ChartHash: "chart", HarnessHashes: map[string]string{"credentialStamp.abc.token": "old"}}
	reasons := computeUpdateReasonsFromCR(stored, "chart", map[string]string{"credentialStamp.abc.token": "new"})
	if len(reasons) != 1 || reasons[0] != "credential token changed" {
		t.Fatalf("credential change reasons = %v", reasons)
	}
	if reasons := computeUpdateReasonsFromCR(stored, "chart", map[string]string{"credentialStamp.abc.token": "old"}); len(reasons) != 0 {
		t.Fatalf("after sync reasons = %v", reasons)
	}
}

func TestAgentResourcesFingerprintLegacyCompatibility(t *testing.T) {
	current := map[string]string{"runtimeImage": "runtime", "agentResources": "new"}
	legacy := &RenderedWith{HarnessHashes: map[string]string{"runtimeImage": "runtime"}}
	if reasons := ComputeUpdateReasons(legacy, "chart", current); len(reasons) != 0 {
		t.Fatalf("legacy fingerprint reasons = %v", reasons)
	}
	current["agentResources"] = "changed"
	legacy.HarnessHashes["agentResources"] = "old"
	if reasons := ComputeUpdateReasons(legacy, "chart", current); len(reasons) != 1 || reasons[0] != "agent resources" {
		t.Fatalf("recorded resource change reasons = %v", reasons)
	}
	cr := &v1alpha1.RenderedWithStatus{HarnessHashes: map[string]string{"runtimeImage": "runtime"}}
	if reasons := computeUpdateReasonsFromCR(cr, "chart", current); len(reasons) != 0 {
		t.Fatalf("legacy CR fingerprint reasons = %v", reasons)
	}
}

func TestHomeFolderSizeFingerprintTracksOnlyFleetDefaultUsers(t *testing.T) {
	base := StoredSpec{AgentType: AgentClaude, Mode: "persistent"}
	one := computeRenderedWith(base, renderInputs{storageHomeDefault: "10Gi"})
	base.RenderedWithCR = &v1alpha1.RenderedWithStatus{AgentHiveVersion: one.AgentHiveVersion, ChartHash: one.ChartHash, HarnessHashes: one.HarnessHashes}
	updated := computeUpdateAvailable(base, renderInputs{storageHomeDefault: "12Gi"}, nil, one.ChartHash)
	if updated == nil || !contains(updated.Reasons, "home folder size") {
		t.Fatalf("fleet default change update = %+v, want home folder size", updated)
	}
	base.StorageHomeSize = "8Gi"
	one = computeRenderedWith(base, renderInputs{storageHomeDefault: "10Gi"})
	base.RenderedWithCR = &v1alpha1.RenderedWithStatus{AgentHiveVersion: one.AgentHiveVersion, ChartHash: one.ChartHash, HarnessHashes: one.HarnessHashes}
	if updated := computeUpdateAvailable(base, renderInputs{storageHomeDefault: "12Gi"}, nil, one.ChartHash); updated != nil {
		t.Fatalf("explicit home size changed with fleet default: %+v", updated)
	}
	legacy := &RenderedWith{HarnessHashes: map[string]string{"runtimeImage": "runtime"}}
	if reasons := ComputeUpdateReasons(legacy, "chart", map[string]string{"runtimeImage": "runtime", "homeFolderSize": "new"}); len(reasons) != 0 {
		t.Fatalf("legacy fingerprint reasons = %v", reasons)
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

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

// TestClaudeTerminalNoUpdateBadge: synthesizing terminal in the claude/codex
// capabilities map must not change the fingerprint (no update badge, no restart).
func TestClaudeTerminalNoUpdateBadge(t *testing.T) {
	// Build a claude spec the way the previous code stored it:
	// no terminal key in capabilities, ingressHost set.
	spec := StoredSpec{
		ID:          "aaaaaaaa",
		Name:        "claude-test",
		Namespace:   "hive-aaaaaaaa",
		AgentType:   AgentClaude,
		Mode:        "persistent",
		IngressHost: "ui.example.com",
		Capabilities: map[string]json.RawMessage{
			"toolbox": json.RawMessage(`{"delivery":"copy"}`),
		},
	}

	// Normalize: this will synthesize terminal from ingressHost.
	normalizeCapabilities(&spec)

	// The terminal entry should be present.
	if _, ok := spec.Capabilities["terminal"]; !ok {
		t.Fatal("terminal should be synthesized for claude")
	}

	// HarnessHashesFromSpec should produce the same hashes as before the change
	// (opencodeTerminal.enabled is false, ingressHost is unchanged).
	inputs := renderInputs{
		runtimeImage: RuntimeImage{Repository: "example/agent", Tag: "v1"},
		routing:      RoutingSettings{Type: "httproute"},
	}
	hashes := HarnessHashesFromSpec(spec, inputs.harness, inputs.capResources, inputs.runtimeImage, inputs.routing, inputs.builtinSkills, inputs.buildkitIsolation)

	// Routing hash should be present (ingressHost is set).
	if hashes["routing"] == "" {
		t.Error("routing hash should be present when ingressHost is set")
	}

	// No opencodeTerminal-related hashes should appear.
	for k := range hashes {
		if strings.Contains(k, "terminal") {
			t.Errorf("unexpected terminal-related hash key: %s", k)
		}
	}

	// Verify that computeUpdateAvailable returns nil (no update) when
	// renderedWith matches current hashes.
	renderedWith := computeRenderedWith(spec, inputs)
	if renderedWith == nil {
		t.Fatal("renderedWith should not be nil for persistent mode")
	}
	spec.RenderedWithCR = renderedWith.toCR()
	if got := computeUpdateAvailable(spec, inputs, nil, ChartHash()); got != nil {
		t.Errorf("expected no update available, got: %v", got.Reasons)
	}
}

// TestStoppedExcludedFromFingerprint verifies that the `stopped` field does
// not affect the fingerprint: toggling stopped should not trigger an update
// badge or a Helm re-render beyond the stop/start flow itself.
func TestStoppedExcludedFromFingerprint(t *testing.T) {
	spec := StoredSpec{
		Name: "dev", ID: "abc123", Namespace: "hive-abc123",
		AgentType: AgentOpenCode,
	}
	inputs := renderInputs{
		runtimeImage: RuntimeImage{Repository: "example/agent", Tag: "v1"},
	}
	hashesRunning := HarnessHashesFromSpec(spec, inputs.harness, inputs.capResources, inputs.runtimeImage, inputs.routing, inputs.builtinSkills, inputs.buildkitIsolation)

	spec.Stopped = true
	hashesStopped := HarnessHashesFromSpec(spec, inputs.harness, inputs.capResources, inputs.runtimeImage, inputs.routing, inputs.builtinSkills, inputs.buildkitIsolation)

	if len(hashesRunning) != len(hashesStopped) {
		t.Fatalf("hash count differs: running=%d, stopped=%d", len(hashesRunning), len(hashesStopped))
	}
	for k, v := range hashesRunning {
		if hashesStopped[k] != v {
			t.Errorf("hash[%q] differs: running=%q, stopped=%q", k, v, hashesStopped[k])
		}
	}
}

// TestUpdateAvailableSuppressedWhileStopped verifies that updateAvailable
// returns nil while the agent is stopped, so no "Update available" badge
// appears during the stopped period.
func TestUpdateAvailableSuppressedWhileStopped(t *testing.T) {
	spec := StoredSpec{
		Name: "dev", ID: "abc123", Namespace: "hive-abc123",
		AgentType: AgentOpenCode,
		Stopped:   true,
	}
	inputs := renderInputs{
		runtimeImage: RuntimeImage{Repository: "example/agent", Tag: "v1"},
	}
	renderedWith := computeRenderedWith(spec, inputs)
	if renderedWith != nil {
		spec.RenderedWithCR = renderedWith.toCR()
	}
	got := computeUpdateAvailable(spec, inputs, nil, ChartHash())
	if got != nil {
		t.Errorf("updateAvailable while stopped = %v, want nil", got.Reasons)
	}
}

func TestPullCredentialChangeMakesUpdateAvailable(t *testing.T) {
	spec := StoredSpec{ID: "abc123", Name: "dev", Namespace: "hive-abc123", AgentType: AgentOpenCode, BrowserEnabled: true}
	before := renderInputs{harness: HarnessCapabilityImages{BrowserRepository: "browser/image", BrowserTag: "v1"}}
	rendered := computeRenderedWith(spec, before)
	if rendered == nil {
		t.Fatal("computeRenderedWith returned nil")
	}
	spec.RenderedWithCR = rendered.toCR()
	after := before
	after.harness.BrowserPullCredential = "credential123"
	got := computeUpdateAvailable(spec, after, nil, rendered.ChartHash)
	if got == nil || !contains(got.Reasons, "browser image") {
		t.Fatalf("computeUpdateAvailable = %v, want browser image change", got)
	}
}

func TestToolboxPullCredentialChangeMakesUpdateAvailable(t *testing.T) {
	spec := StoredSpec{ID: "abc123", Name: "dev", Namespace: "hive-abc123", AgentType: AgentOpenCode, Mode: "persistent", ToolsImageRepository: "tools/image", ToolsImageTag: "v1"}
	before := renderInputs{toolboxPullCredentials: map[string]string{"tools/image:v1": "credential-old"}}
	rendered := computeRenderedWith(spec, before)
	spec.RenderedWithCR = rendered.toCR()
	after := before
	after.toolboxPullCredentials = map[string]string{"tools/image:v1": "credential-new"}
	if got := computeUpdateAvailable(spec, after, nil, rendered.ChartHash); got == nil || !contains(got.Reasons, "toolboxPullCredential") {
		t.Fatalf("computeUpdateAvailable = %v, want toolbox pull credential change", got)
	}
}

func TestFollowedToolboxCatalogImageUpdateReason(t *testing.T) {
	spec := StoredSpec{FollowedToolboxImageID: "catalog-id", ToolsImageRepository: "tools", ToolsImageTag: "v1", Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`), "buildkit": json.RawMessage(`{}`), "agenthive-docs": json.RawMessage(`{}`)}}
	images := []HarnessToolImage{{ID: "catalog-id", Name: "Developer", Repository: "new-tools", Tag: "v1", Tools: []string{"git"}}}
	requires := []CapabilityInfo{
		{ID: "buildkit", Requires: &CapabilityRequires{Tools: []string{"buildctl", "jq"}}},
		{ID: "agenthive-docs", Requires: &CapabilityRequires{Tools: []string{"curl"}}},
	}
	if got := followedToolboxImageUpdateReason(spec, images, requires); got != "toolbox image changed: tools:v1 to new-tools:v1 (missing curl required by agenthive-docs, jq required by agenthive-docs, buildctl required by buildkit)" {
		t.Fatalf("reason = %q", got)
	}
	spec.ToolboxDisabled = true
	if got := followedToolboxImageUpdateReason(spec, images, requires); got != "" {
		t.Fatalf("toolbox-off reason = %q", got)
	}
	spec.ToolboxDisabled = false
	spec.FollowedToolboxImageID = ""
	if got := followedToolboxImageUpdateReason(spec, images, requires); got != "" {
		t.Fatalf("pinned reason = %q", got)
	}
}

func TestRuntimeAndExtensionPullCredentialChangesMakeUpdateAvailable(t *testing.T) {
	spec := StoredSpec{ID: "abc123", Name: "dev", Namespace: "hive-abc123", AgentType: AgentOpenCode, Mode: "persistent", Capabilities: map[string]json.RawMessage{"web-share": json.RawMessage(`{}`)}}
	tests := []struct {
		name          string
		before, after renderInputs
		want          string
	}{
		{name: "runtime", before: renderInputs{runtimeImage: RuntimeImage{Repository: "runtime", Tag: "v1"}}, after: renderInputs{runtimeImage: RuntimeImage{Repository: "runtime", Tag: "v1", PullCredential: "credential"}}, want: "runtime image"},
		{name: "extension", before: renderInputs{capabilityHashes: map[string]string{"web-share": "old"}}, after: renderInputs{capabilityHashes: map[string]string{"web-share": "new"}}, want: "capability web-share changed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rendered := computeRenderedWith(spec, tc.before)
			spec.RenderedWithCR = rendered.toCR()
			if got := computeUpdateAvailable(spec, tc.after, nil, rendered.ChartHash); got == nil || !contains(got.Reasons, tc.want) {
				t.Fatalf("computeUpdateAvailable = %v, want %q", got, tc.want)
			}
		})
	}
}

func TestAgentDefinitionPullCredentialMakesUpdateAvailable(t *testing.T) {
	def := &v1alpha1.AgentDefinition{Spec: v1alpha1.AgentDefinitionSpec{Install: v1alpha1.AgentInstallSpec{Image: "agent:v1"}}}
	beforeType, cleanup, err := registerDraftDefinition(def)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	spec := StoredSpec{ID: "abc123", Name: "dev", Namespace: "hive-abc123", AgentType: beforeType, Mode: "persistent"}
	rendered := computeRenderedWith(spec, renderInputs{})
	spec.RenderedWithCR = rendered.toCR()
	def.Spec.Install.PullCredential = "credential"
	afterType, cleanupAfter, err := registerDraftDefinition(def)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupAfter()
	spec.AgentType = afterType
	if got := computeUpdateAvailable(spec, renderInputs{}, nil, rendered.ChartHash); got == nil || !contains(got.Reasons, "agent definition changed") {
		t.Fatalf("computeUpdateAvailable = %v, want agent definition change", got)
	}
}

func TestUnsetPullCredentialsDoNotAddRenderHashes(t *testing.T) {
	spec := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent"}
	withoutCatalog := renderHashes(spec, renderInputs{})
	withEmptyCatalog := renderHashes(spec, renderInputs{toolboxPullCredentials: map[string]string{}})
	if !reflect.DeepEqual(withoutCatalog, withEmptyCatalog) {
		t.Fatalf("empty pull credential catalog changed hashes: %#v != %#v", withoutCatalog, withEmptyCatalog)
	}
}

// The real embedded agent chart: a comment-only change in every template
// and in values.yaml (like #585's docs-link edit) must not change the hash.
func TestChartHashRealChartIgnoresCommentOnlyEdits(t *testing.T) {
	chart := copyChartFS(t, charts.AgentHiveInstanceFS)
	baseline := hashChartFS(chart)
	edited := 0
	for path, file := range chart {
		rel := strings.TrimPrefix(path, "agenthive-instance/")
		if rel == "values.yaml" || (strings.HasPrefix(rel, "templates/") && strings.HasSuffix(rel, ".yaml")) {
			chart[path] = &fstest.MapFile{Data: append([]byte("# docs moved: see the AgentHive documentation\n{{/* reviewer note */}}\n\n"), file.Data...)}
			edited++
		}
	}
	if edited < 5 {
		t.Fatalf("edited only %d chart files; expected the agent chart's templates and values.yaml", edited)
	}
	if got := hashChartFS(chart); got != baseline {
		t.Fatalf("comment-only edits to %d files changed the chart hash", edited)
	}
}

func TestNodeSchedulingFingerprintTracksEffectiveValues(t *testing.T) {
	spec := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", NodeSelector: map[string]string{"pool.example.com/type": "agents"}, Tolerations: []Toleration{{Key: "dedicated", Operator: "Equal", Value: "agents", Effect: "NoSchedule"}}}
	on := computeRenderedWith(spec, renderInputs{allowNodeScheduling: true})
	if on == nil || on.HarnessHashes["nodeScheduling"] == "" {
		t.Fatal("enabled scheduling values must be fingerprinted")
	}
	off := computeRenderedWith(spec, renderInputs{allowNodeScheduling: false})
	if off == nil {
		t.Fatal("persistent render fingerprint missing")
	}
	if _, ok := off.HarnessHashes["nodeScheduling"]; ok {
		t.Fatal("disabled setting must omit nodeScheduling fingerprint")
	}
	if got := ComputeUpdateReasons(on, on.ChartHash, off.HarnessHashes); !contains(got, "node scheduling") {
		t.Fatalf("setting transition reasons = %v, want node scheduling", got)
	}
	for _, inputs := range []renderInputs{{allowNodeScheduling: false}, {allowNodeScheduling: true}} {
		empty := computeRenderedWith(StoredSpec{AgentType: AgentOpenCode, Mode: "persistent"}, inputs)
		if _, ok := empty.HarnessHashes["nodeScheduling"]; ok {
			t.Errorf("empty values with allow=%v were fingerprinted", inputs.allowNodeScheduling)
		}
	}
	withoutValues := computeRenderedWith(StoredSpec{AgentType: AgentOpenCode, Mode: "persistent"}, renderInputs{allowNodeScheduling: true})
	if got := ComputeUpdateReasons(withoutValues, withoutValues.ChartHash, computeRenderedWith(StoredSpec{AgentType: AgentOpenCode, Mode: "persistent"}, renderInputs{}).HarnessHashes); len(got) != 0 {
		t.Fatalf("agent without scheduling values reported update: %v", got)
	}
}

// TestNodeSchedulingUpdateAvailableRoundTrip checks the status path: an agent
// rendered with scheduling values while the setting is on reports nothing
// while it stays on, "node scheduling" once it's off, and nothing again
// after it's turned back on. The rendered and current fingerprints must be
// built the same way for this to hold.
func TestNodeSchedulingUpdateAvailableRoundTrip(t *testing.T) {
	spec := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", NodeSelector: map[string]string{"pool.example.com/type": "agents"}, Tolerations: []Toleration{{Key: "dedicated", Operator: "Equal", Value: "agents", Effect: "NoSchedule"}}}
	on := renderInputs{allowNodeScheduling: true}
	rendered := computeRenderedWith(spec, on)
	spec.RenderedWithCR = &v1alpha1.RenderedWithStatus{AgentHiveVersion: rendered.AgentHiveVersion, ChartHash: rendered.ChartHash, HarnessHashes: rendered.HarnessHashes}

	if ua := computeUpdateAvailable(spec, on, nil, rendered.ChartHash); ua != nil {
		t.Fatalf("setting on, values unchanged: update available %v, want none", ua.Reasons)
	}
	ua := computeUpdateAvailable(spec, renderInputs{allowNodeScheduling: false}, nil, rendered.ChartHash)
	if ua == nil || !contains(ua.Reasons, "node scheduling") {
		t.Fatalf("setting off: update available = %+v, want reason node scheduling", ua)
	}
	if ua := computeUpdateAvailable(spec, on, nil, rendered.ChartHash); ua != nil {
		t.Fatalf("setting back on: update available %v, want none", ua.Reasons)
	}
}

func TestCustomPodLabelsToggleUpdateAvailableReason(t *testing.T) {
	spec := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", Labels: map[string]string{"team": "payments"}}
	on := renderInputs{allowCustomPodLabels: true}
	rendered := computeRenderedWith(spec, on)
	spec.RenderedWithCR = &v1alpha1.RenderedWithStatus{AgentHiveVersion: rendered.AgentHiveVersion, ChartHash: rendered.ChartHash, HarnessHashes: rendered.HarnessHashes}
	if ua := computeUpdateAvailable(spec, on, nil, rendered.ChartHash); ua != nil {
		t.Fatalf("setting on, values unchanged: update available %v, want none", ua.Reasons)
	}
	ua := computeUpdateAvailable(spec, renderInputs{allowCustomPodLabels: false}, nil, rendered.ChartHash)
	if ua == nil || !contains(ua.Reasons, "custom pod labels") {
		t.Fatalf("setting off: update available = %+v, want custom pod labels reason", ua)
	}
}

func TestAgentEgressPresetSelectionDoesNotAffectFingerprint(t *testing.T) {
	base := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", Capabilities: map[string]json.RawMessage{"buildkit": json.RawMessage(`{"buildEgressPresets":[]}`)}}
	selected := base
	selected.EgressPresets = []string{"internet-only"}
	before := computeRenderedWith(base, renderInputs{})
	base.RenderedWithCR = &v1alpha1.RenderedWithStatus{AgentHiveVersion: before.AgentHiveVersion, ChartHash: before.ChartHash, HarnessHashes: before.HarnessHashes}
	after := computeRenderedWith(selected, renderInputs{})
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("egress-only change altered rendered fingerprint: before=%#v after=%#v", before, after)
	}
	selected.Capabilities = map[string]json.RawMessage{"buildkit": json.RawMessage(`{"buildEgressPresets":["internet-only"]}`)}
	after = computeRenderedWith(selected, renderInputs{})
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("build egress-only change altered rendered fingerprint: before=%#v after=%#v", before, after)
	}
	selected.RenderedWithCR = base.RenderedWithCR
	if update := computeUpdateAvailable(selected, renderInputs{}, nil, before.ChartHash); update != nil {
		t.Fatalf("build egress-only change reported Update available: %+v", update)
	}
}

func TestChangingToolsDeliveryDefaultDoesNotMarkExistingAgentUpdated(t *testing.T) {
	spec := StoredSpec{
		AgentType: AgentOpenCode, Mode: "persistent", ToolsDeliveryMode: "copy",
		Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{"delivery":"copy"}`)},
	}
	inputs := renderInputs{}
	rendered := computeRenderedWith(spec, inputs)
	if rendered == nil {
		t.Fatal("persistent agent fingerprint is missing")
	}
	spec.RenderedWithCR = rendered.toCR()
	for _, defaultMode := range []string{"copy", "image-volume"} {
		cfg := DefaultConfig()
		cfg.DefaultToolsDeliveryMode = defaultMode
		if got := computeUpdateAvailable(spec, inputs, nil, rendered.ChartHash); got != nil {
			t.Errorf("default %q marked existing mode copy updated: %v", cfg.DefaultToolsDeliveryMode, got.Reasons)
		}
	}
}

func TestAHCLIFingerprintUpdateReasons(t *testing.T) {
	for _, tc := range []struct {
		name string
		old  map[string]string
		new  map[string]string
		want string
	}{
		{name: "missing", old: map[string]string{}, new: map[string]string{"ahCLI": "1.0.0"}, want: "AgentHive CLI 1.0.0"},
		{name: "equal", old: map[string]string{"ahCLI": "1.0.0"}, new: map[string]string{"ahCLI": "1.0.0"}},
		{name: "older patch", old: map[string]string{"ahCLI": "1.0.0"}, new: map[string]string{"ahCLI": "1.0.1"}},
		{name: "older minor", old: map[string]string{"ahCLI": "1.0.0"}, new: map[string]string{"ahCLI": "1.1.1"}, want: "AgentHive CLI 1.0.0 → 1.1.1"},
		{name: "older major", old: map[string]string{"ahCLI": "1.0.0"}, new: map[string]string{"ahCLI": "2.0.0"}, want: "AgentHive CLI 1.0.0 → 2.0.0"},
		{name: "newer after downgrade", old: map[string]string{"ahCLI": "2.0.0"}, new: map[string]string{"ahCLI": "1.0.0"}, want: "AgentHive CLI 2.0.0 → 1.0.0"},
		{name: "invalid stored version", old: map[string]string{"ahCLI": "unknown"}, new: map[string]string{"ahCLI": "1.0.0"}, want: "AgentHive CLI 1.0.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plain := ComputeUpdateReasons(&RenderedWith{ChartHash: "chart", HarnessHashes: tc.old}, "chart", tc.new)
			cr := computeUpdateReasonsFromCR(&v1alpha1.RenderedWithStatus{ChartHash: "chart", HarnessHashes: tc.old}, "chart", tc.new)
			for label, got := range map[string][]string{"rendered": plain, "CR": cr} {
				if tc.want == "" {
					if len(got) != 0 {
						t.Errorf("%s reasons = %v, want none", label, got)
					}
				} else if len(got) != 1 || got[0] != tc.want {
					t.Errorf("%s reasons = %v, want [%q]", label, got, tc.want)
				}
			}
		})
	}
}

func TestAHCLIIsFingerprintedOnlyForAgentsThatGetIt(t *testing.T) {
	inputs := renderInputs{}
	without := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent"}
	with := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{}`)}}
	if _, ok := renderHashes(without, inputs)["ahCLI"]; ok {
		t.Fatal("agent without ah has an ahCLI fingerprint")
	}
	if got := renderHashes(with, inputs)["ahCLI"]; got != "1.2.0" {
		t.Fatalf("agent with ah fingerprint = %q, want 1.2.0", got)
	}
	withoutRendered := computeRenderedWith(without, inputs)
	without.RenderedWithCR = withoutRendered.toCR()
	if got := computeUpdateAvailable(without, inputs, nil, withoutRendered.ChartHash); got != nil {
		t.Fatalf("agent without ah has update available: %#v", got)
	}
	updated := computeRenderedWith(with, inputs)
	without.RenderedWithCR = updated.toCR()
	updatedWithout := computeRenderedWith(without, inputs)
	if _, ok := updatedWithout.HarnessHashes["ahCLI"]; ok {
		t.Fatal("agent that lost ah retained its ahCLI fingerprint")
	}
	oldCLI := &v1alpha1.RenderedWithStatus{ChartHash: ChartHash(), HarnessHashes: map[string]string{"ahCLI": "0.9.0"}}
	with.RenderedWithCR = oldCLI
	if got := computeUpdateAvailable(with, inputs, nil, ChartHash()); got == nil || !contains(got.Reasons, "AgentHive CLI 0.9.0 → 1.2.0") {
		t.Fatalf("running agent with ah update = %#v, want CLI reason", got)
	}
	task := with
	task.Mode = "task"
	if got := computeUpdateAvailable(task, inputs, nil, ChartHash()); got != nil {
		t.Fatalf("task agent with ah update = %#v, want nil as for other update reasons", got)
	}
	stopped := with
	stopped.Stopped = true
	if got := computeUpdateAvailable(stopped, inputs, nil, ChartHash()); got != nil {
		t.Fatalf("stopped agent with ah update = %#v, want nil: Start renders it with the current ah", got)
	}
}
