package instances

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestHarnessToolImageSourceBuildRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	images := []HarnessToolImage{{Name: "custom", Repository: "registry.example/tools", Tag: "test", SourceBuild: "build-123", IsDefault: true}}
	if _, _, err := s.SetHarnessToolImages(ctx, images, nil); err != nil {
		t.Fatal(err)
	}
	got, _, err := s.GetHarnessToolImages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) < 1 || got[0].SourceBuild != "build-123" {
		t.Fatalf("catalog round trip = %#v", got)
	}
	raw, err := json.Marshal(got[0])
	if err != nil {
		t.Fatal(err)
	}
	var decoded HarnessToolImage
	if err = json.Unmarshal(raw, &decoded); err != nil || decoded.SourceBuild != "build-123" {
		t.Fatalf("JSON round trip = %#v err=%v", decoded, err)
	}
}

func TestSurfaceAuthDefaultInitializedOnce(t *testing.T) {
	ctx := context.Background()
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	if err := s.EnsureSurfaceAuthDefault(ctx, true); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetSurfaceAuthDefault(ctx)
	if err != nil || got != "password" {
		t.Fatalf("existing install default = %q, %v", got, err)
	}
	if err := s.EnsureSurfaceAuthDefault(ctx, false); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetSurfaceAuthDefault(ctx)
	if err != nil || got != "password" {
		t.Fatalf("default changed on restart = %q, %v", got, err)
	}
	if err := s.SetSurfaceAuthDefault(ctx, "agenthive"); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetSurfaceAuthDefault(ctx)
	if err != nil || got != "agenthive" {
		t.Fatalf("saved default = %q, %v", got, err)
	}
}

func TestSurfaceAuthDefaultForFreshAndSettingsOnlyInstall(t *testing.T) {
	ctx := context.Background()
	fresh := NewAgentSettingsStore(fake.NewSimpleClientset(), "fresh")
	hasSettings, err := fresh.HasStoredSettings(ctx)
	if err != nil || hasSettings {
		t.Fatalf("fresh settings detection = %v, %v", hasSettings, err)
	}
	if err := fresh.EnsureSurfaceAuthDefault(ctx, false); err != nil {
		t.Fatal(err)
	}
	if got, err := fresh.GetSurfaceAuthDefault(ctx); err != nil || got != "agenthive" {
		t.Fatalf("fresh install default = %q, %v", got, err)
	}

	upgraded := NewAgentSettingsStore(fake.NewSimpleClientset(), "upgraded")
	if err := upgraded.SetDomain(ctx, "saved.example.com"); err != nil {
		t.Fatal(err)
	}
	hasSettings, err = upgraded.HasStoredSettings(ctx)
	if err != nil || !hasSettings {
		t.Fatalf("settings-only install detection = %v, %v", hasSettings, err)
	}
	if err := upgraded.EnsureSurfaceAuthDefault(ctx, hasSettings); err != nil {
		t.Fatal(err)
	}
	if got, err := upgraded.GetSurfaceAuthDefault(ctx); err != nil || got != "password" {
		t.Fatalf("settings-only upgrade default = %q, %v", got, err)
	}
}

func TestSurfaceAuthDefaultInstallDataSignals(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		agents, settings, definitions bool
		wantPassword                  bool
	}{
		{name: "fresh", wantPassword: false},
		{name: "existing agent", agents: true, wantPassword: true},
		{name: "stored setting", settings: true, wantPassword: true},
		{name: "agent definition", definitions: true, wantPassword: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := SurfaceAuthDefaultIsPassword(tc.agents, tc.settings, tc.definitions); got != tc.wantPassword {
				t.Fatalf("SurfaceAuthDefaultIsPassword() = %v, want %v", got, tc.wantPassword)
			}
		})
	}
}

func TestRemoveCapabilityFleetSettingsPreservesOtherKeys(t *testing.T) {
	ctx := context.Background()
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	if err := s.PatchCapabilityFleetSettings(ctx, map[string]string{
		"capability.registry.image.repository": "custom/repo",
		"capability.registry.image.tag":        "custom-tag",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveCapabilityFleetSettings(ctx, []string{"capability.registry.image.tag"}); err != nil {
		t.Fatal(err)
	}
	data, err := s.rawOverrides(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := data["capability.registry.image.tag"]; ok {
		t.Fatal("reset tag remains stored")
	}
	if data["capability.registry.image.repository"] != "custom/repo" {
		t.Fatalf("repository = %q", data["capability.registry.image.repository"])
	}
}

func TestResetK8sSandboxExtensionClearsLegacyAlias(t *testing.T) {
	ctx := context.Background()
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	if err := s.updateConfigMapData(ctx, func(data map[string]string) {
		data[k8sSandboxPodSecurityLevelKey] = "baseline"
		data["capability.k8s-sandbox.podSecurity"] = "baseline"
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetExtensionFleetSettings(ctx, "k8s-sandbox", nil, []string{"podSecurity"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetExtensionFleetSettings(ctx, "k8s-sandbox")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got["podSecurity"]; ok {
		t.Fatalf("legacy override returned after reset: %v", got)
	}
}

func TestFleetSettingResetChangesHashFromStoredOverride(t *testing.T) {
	ctx := context.Background()
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	if err := s.SetExtensionFleetSettings(ctx, "k8s-awareness", map[string]string{"label": "CUSTOM"}); err != nil {
		t.Fatal(err)
	}
	beforeValues, err := s.GetExtensionFleetSettings(ctx, "k8s-awareness")
	if err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(map[string]interface{}{"spec": json.RawMessage(`{}`), "fleetValues": beforeValues})
	if err := s.SetExtensionFleetSettings(ctx, "k8s-awareness", nil, []string{"label"}); err != nil {
		t.Fatal(err)
	}
	afterValues, err := s.GetExtensionFleetSettings(ctx, "k8s-awareness")
	if err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(map[string]interface{}{"spec": json.RawMessage(`{}`), "fleetValues": afterValues})
	if harnessHashOf(before) == harnessHashOf(after) {
		t.Fatal("reset did not change the fleet settings hash")
	}
}

func TestHarnessToolImageToolsNormalizeAndValidate(t *testing.T) {
	ctx := context.Background()
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	images := []HarnessToolImage{{Name: "custom", Repository: "repo", Tag: "tag", IsDefault: true, Tools: []string{" jq ", "jq", "curl"}}}
	if _, _, err := s.SetHarnessToolImages(ctx, images, nil); err != nil {
		t.Fatal(err)
	}
	got, _, err := s.GetHarnessToolImages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got[0].Tools, []string{"jq", "curl"}) {
		t.Fatalf("tools = %#v", got[0].Tools)
	}
	for _, bad := range []string{"two words", "path/tool"} {
		images[0].Tools = []string{bad}
		if _, _, err := s.SetHarnessToolImages(ctx, images, nil); err == nil {
			t.Errorf("SetHarnessToolImages accepted %q", bad)
		}
	}
}

func TestHarnessToolCatalogSeedsShippedEntriesOnce(t *testing.T) {
	ctx := context.Background()
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	s.SetDefaultToolsImage("developer", "tag")
	got, _, err := s.GetHarnessToolImages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || !got[0].IsDefault || got[0].Name != "Developer" {
		t.Fatalf("initial catalog = %#v", got)
	}
	if _, _, err := s.SetHarnessToolImages(ctx, got[:1], nil); err != nil {
		t.Fatal(err)
	}
	got, _, err = s.GetHarnessToolImages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("deleted shipped entries returned: %#v", got)
	}
}

func TestHarnessToolCatalogMigrationSkipsMatchingNamesAndRepositories(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ name, repo, tag string }{
		{"Minimal", "custom/minimal", "v1"},
		{"Custom minimal", defaultToolboxMinimalRepository, "old"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
			if _, _, err := s.SetHarnessToolImages(ctx, []HarnessToolImage{{Name: tc.name, Repository: tc.repo, Tag: tc.tag, IsDefault: true}}, nil); err != nil {
				t.Fatal(err)
			}
			got, _, err := s.GetHarnessToolImages(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 2 || got[0].Name != tc.name || got[1].Name != "Kubernetes" {
				t.Fatalf("catalog = %#v", got)
			}
			data, err := s.rawOverrides(ctx)
			if err != nil || data[harnessToolboxShippedSeededKey] != "true" {
				t.Fatalf("seed marker = %q err=%v", data[harnessToolboxShippedSeededKey], err)
			}
		})
	}
}

func TestHarnessToolCatalogDoesNothingWithoutDefault(t *testing.T) {
	ctx := context.Background()
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	got, _, err := s.GetHarnessToolImages(ctx)
	if err != nil || len(got) != 0 {
		t.Fatalf("catalog = %#v err=%v", got, err)
	}
	if data, err := s.rawOverrides(ctx); err != nil || data[harnessToolboxShippedSeededKey] != "" {
		t.Fatalf("unexpected seed marker: %#v err=%v", data, err)
	}
	if _, _, err := s.SetHarnessToolImages(ctx, []HarnessToolImage{{Name: "non-default", Repository: "repo", Tag: "tag", IsDefault: true}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SetHarnessToolImages(ctx, []HarnessToolImage{{Name: "no-default", Repository: "repo", Tag: "tag", IsDefault: false}}, nil); err == nil {
		t.Fatal("invalid no-default catalog was accepted")
	}
}

func TestHarnessToolCatalogMigrationFailureDoesNotHideSavedCatalog(t *testing.T) {
	ctx := context.Background()
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	bad := []HarnessToolImage{{Name: "Developer", Repository: "repo/dev", Tag: "v1", IsDefault: true, Tools: []string{"bad tool"}}}
	raw, _ := json.Marshal(bad)
	if err := s.updateConfigMapData(ctx, func(data map[string]string) { data[harnessToolImagesKey] = string(raw) }); err != nil {
		t.Fatal(err)
	}
	got, _, err := s.GetHarnessToolImages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Tools[0] != "bad tool" {
		t.Fatalf("saved catalog hidden or changed: %#v", got)
	}
	data, _ := s.rawOverrides(ctx)
	if data[harnessToolboxShippedSeededKey] != "" {
		t.Fatalf("failed migration marked complete: %q", data[harnessToolboxShippedSeededKey])
	}
}

func TestBuiltInCapabilityToolsAreDeclaredByDeveloperToolbox(t *testing.T) {
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	s.SetDefaultToolsImage("repo/dev", "v1")
	images, _, err := s.GetHarnessToolImages(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var developer *HarnessToolImage
	for i := range images {
		if images[i].Name == "Developer" {
			developer = &images[i]
		}
	}
	if developer == nil {
		t.Fatal("Developer toolbox was not seeded")
	}
	provided := map[string]bool{}
	for _, tool := range developer.Tools {
		provided[tool] = true
	}
	for _, capability := range AllCatalogCapabilities() {
		info := capability.DescribeForCatalog(true, UserFieldGatingSettings{}, HarnessCapabilityLabels{}, nil)
		if info.Requires == nil {
			continue
		}
		for _, tool := range info.Requires.Tools {
			if !provided[tool] {
				t.Errorf("Developer toolbox omits %q required by %s", tool, info.ID)
			}
		}
	}
}

func TestStorageDefaultsRoundTripAndValidation(t *testing.T) {
	ctx := context.Background()
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	got, err := s.GetStorageDefaults(ctx)
	if err != nil || got != defaultStorageDefaults {
		t.Fatalf("defaults = %#v, %v", got, err)
	}
	want := StorageDefaults{StorageConfigSize: "12Gi", StorageDataSize: "80Gi", StorageWorkspaceSize: "120Gi", TemporaryWorkspaceSize: "20Gi", StorageHomeSize: "6Gi"}
	if err := ValidateStorageDefaults(want); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStorageDefaults(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetStorageDefaults(ctx)
	if err != nil || got != want {
		t.Fatalf("round trip = %#v, %v", got, err)
	}
	for _, bad := range []StorageDefaults{
		{StorageConfigSize: "0Gi", StorageDataSize: "1Gi", StorageWorkspaceSize: "1Gi", TemporaryWorkspaceSize: "1Gi"},
		{StorageConfigSize: "bogus", StorageDataSize: "1Gi", StorageWorkspaceSize: "1Gi", TemporaryWorkspaceSize: "1Gi"},
		{StorageConfigSize: "1Gi", StorageDataSize: "1Gi", StorageWorkspaceSize: "1Gi", TemporaryWorkspaceSize: "bad"},
		{StorageConfigSize: "1Gi", StorageDataSize: "1Gi", StorageWorkspaceSize: "1Gi", StorageHomeSize: "0Gi"},
	} {
		if err := ValidateStorageDefaults(bad); err == nil {
			t.Errorf("ValidateStorageDefaults(%#v) succeeded", bad)
		}
	}
}

// A terminal label customized before issue #34 (stored under the legacy
// opencode-only key) must survive the rename, and the first save under
// the new key must retire the legacy one.
func TestAPIKeyExpirySettingsValidateBounds(t *testing.T) {
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	for _, tc := range []struct{ defaultDays, maxDays int }{{0, 1}, {1, 0}, {2, 1}} {
		if err := s.SetAPIKeyExpirySettings(context.Background(), tc.defaultDays, tc.maxDays); err == nil {
			t.Errorf("SetAPIKeyExpirySettings(%d, %d) unexpectedly succeeded", tc.defaultDays, tc.maxDays)
		}
	}
	if err := s.SetAPIKeyExpirySettings(context.Background(), 1, 1); err != nil {
		t.Fatalf("SetAPIKeyExpirySettings(1, 1): %v", err)
	}
}

func TestSetHarnessSkillRetriesAgainstLatestOverrides(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "ns"}, Data: map[string]string{harnessSkillsKey: `{}`}})
	s := NewAgentSettingsStore(client, "ns")
	injected := false
	client.PrependReactor("update", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if injected {
			return false, nil, nil
		}
		injected = true
		cm, err := client.Tracker().Get(corev1.SchemeGroupVersion.WithResource("configmaps"), "ns", agentSettingsConfigMapName)
		if err != nil {
			t.Fatal(err)
		}
		latest := cm.(*corev1.ConfigMap).DeepCopy()
		var overrides map[string]string
		if err := json.Unmarshal([]byte(latest.Data[harnessSkillsKey]), &overrides); err != nil {
			t.Fatal(err)
		}
		overrides["browser"] = "concurrent browser edit"
		raw, _ := json.Marshal(overrides)
		latest.Data[harnessSkillsKey] = string(raw)
		if err := client.Tracker().Update(corev1.SchemeGroupVersion.WithResource("configmaps"), latest, "ns"); err != nil {
			t.Fatal(err)
		}
		return true, nil, apierrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, agentSettingsConfigMapName, nil)
	})
	if err := s.SetHarnessSkill(ctx, "buildkitd", "buildkit concurrent-safe edit"); err != nil {
		t.Fatalf("SetHarnessSkill after conflict: %v", err)
	}
	if !injected {
		t.Fatal("expected simulated conflict")
	}
	got, err := s.GetHarnessSkills(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got["browser"].Content != "concurrent browser edit" || !got["browser"].IsOverride {
		t.Errorf("browser override lost: %#v", got["browser"])
	}
	if got["buildkitd"].Content != "buildkit concurrent-safe edit" || !got["buildkitd"].IsOverride {
		t.Errorf("target override missing: %#v", got["buildkitd"])
	}
}

func TestSetHarnessSkillResetAndInvalidName(t *testing.T) {
	ctx := context.Background()
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	if err := s.SetHarnessSkill(ctx, "browser", "custom browser"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHarnessSkill(ctx, "browser", ""); err != nil {
		t.Fatalf("reset skill: %v", err)
	}
	got, err := s.GetHarnessSkills(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got["browser"].IsOverride {
		t.Errorf("reset retained override: %#v", got["browser"])
	}
	if err := s.SetHarnessSkill(ctx, "not-a-built-in-skill", "content"); err == nil {
		t.Fatal("invalid skill name unexpectedly succeeded")
	}
}

func TestHarnessSkillBasesAndStartupCleanup(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "ns"}, Data: map[string]string{}})
	s := NewAgentSettingsStore(client, "ns")
	if err := s.SetHarnessSkill(ctx, "browser", "edited browser"); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetHarnessSkills(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got["browser"].BaseHash != skillHash(got["browser"].Default) {
		t.Fatalf("base hash = %q", got["browser"].BaseHash)
	}
	if err := s.SetHarnessSkill(ctx, "browser", got["browser"].Default); err != nil {
		t.Fatal(err)
	}
	data, err := s.rawOverrides(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var bases map[string]string
	if err := json.Unmarshal([]byte(data[harnessSkillBasesKey]), &bases); err != nil {
		t.Fatal(err)
	}
	if _, ok := bases["browser"]; ok {
		t.Fatal("base remained after reverting to default")
	}
	cm, err := client.CoreV1().ConfigMaps("ns").Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var overrides map[string]string
	if err := json.Unmarshal([]byte(cm.Data[harnessSkillsKey]), &overrides); err != nil {
		t.Fatal(err)
	}
	overrides["browser"] = got["browser"].Default
	overrideRaw, _ := json.Marshal(overrides)
	cm.Data[harnessSkillsKey] = string(overrideRaw)
	if _, err := client.CoreV1().ConfigMaps("ns").Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := s.DropMatchingHarnessSkillOverrides(ctx); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetHarnessSkills(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got["browser"].IsOverride {
		t.Fatal("matching override was not dropped")
	}
	cm, err = client.CoreV1().ConfigMaps("ns").Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cm.Data[harnessSkillBasesKey]; ok {
		t.Fatalf("skill bases remained after startup cleanup: %q", cm.Data[harnessSkillBasesKey])
	}
}

func TestTerminalLabelLegacyMigration(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "ns"},
		Data:       map[string]string{harnessLegacyOpencodeTerminalLabelKey: "SHELL"},
	})
	s := NewAgentSettingsStore(client, "ns")

	got, err := s.GetHarnessCapabilityLabels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.TerminalLabel != "SHELL" {
		t.Fatalf("legacy label not carried forward: got %q, want SHELL", got.TerminalLabel)
	}

	got.TerminalLabel = "TERM"
	if err := s.SetHarnessCapabilityLabels(ctx, got); err != nil {
		t.Fatal(err)
	}
	cm, err := client.CoreV1().ConfigMaps("ns").Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cm.Data[harnessLegacyOpencodeTerminalLabelKey]; ok {
		t.Fatalf("legacy key still present after save: %v", cm.Data)
	}
	if got, _ := s.GetHarnessCapabilityLabels(ctx); got.TerminalLabel != "TERM" {
		t.Fatalf("after save: got %q, want TERM", got.TerminalLabel)
	}

	// Clearing the field means "default", not "fall back to legacy".
	got.TerminalLabel = ""
	if err := s.SetHarnessCapabilityLabels(ctx, got); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetHarnessCapabilityLabels(ctx); got.TerminalLabel != defaultTerminalLabel {
		t.Fatalf("after clearing: got %q, want %q", got.TerminalLabel, defaultTerminalLabel)
	}
}

func TestCodeServerFleetSettingsNewKeysOnly(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "ns"},
		Data:       map[string]string{},
	})
	s := NewAgentSettingsStore(client, "ns")
	// Write code-server fleet settings.
	if err := s.SetHarnessCapabilityImages(ctx, HarnessCapabilityImages{
		CodeServerRepository: "myrepo/code-server",
		CodeServerTag:        "4.99.0",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHarnessCapabilityResources(ctx, HarnessCapabilityResources{
		CodeServerRequestsCPU:    "200m",
		CodeServerRequestsMemory: "512Mi",
		CodeServerLimitsMemory:   "2Gi",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHarnessCapabilityLabels(ctx, HarnessCapabilityLabels{
		CodeServerLabel: "EDT",
	}); err != nil {
		t.Fatal(err)
	}
	// Verify values are read back correctly.
	img, _ := s.GetHarnessCapabilityImages(ctx)
	if img.CodeServerRepository != "myrepo/code-server" {
		t.Errorf("repo = %q, want myrepo/code-server", img.CodeServerRepository)
	}
	if img.CodeServerTag != "4.99.0" {
		t.Errorf("tag = %q, want 4.99.0", img.CodeServerTag)
	}
	res, _ := s.GetHarnessCapabilityResources(ctx)
	if res.CodeServerRequestsCPU != "200m" {
		t.Errorf("cpu = %q, want 200m", res.CodeServerRequestsCPU)
	}
	lab, _ := s.GetHarnessCapabilityLabels(ctx)
	if lab.CodeServerLabel != "EDT" {
		t.Errorf("label = %q, want EDT", lab.CodeServerLabel)
	}
	// Verify only new keys are written (no dual-write to old keys).
	cm, err := client.CoreV1().ConfigMaps("ns").Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cm.Data[harnessCodeServerRepositoryKey]; ok {
		t.Error("old harness.codeServer.repository key should not be written")
	}
	if cm.Data["capability.code-server.image.repository"] != "myrepo/code-server" {
		t.Error("new key not written")
	}
}

func TestResolvedCodeServerImageSignInSupport(t *testing.T) {
	for _, tc := range []struct {
		name, repository, tag string
		want                  bool
	}{
		{name: "older tag override", tag: "v0.1.2", want: false},
		{name: "tag override", tag: "v0.1.3", want: true},
		{name: "both overrides", repository: "mirror/agenthive-code-server", tag: "sha-abcd", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			client := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "ns"}, Data: map[string]string{
				// Leftovers from before v0.6.5 must not win over the current keys.
				harnessCodeServerRepositoryKey: "codercom/code-server",
				harnessCodeServerTagKey:        "4.140.0",
			}})
			store := NewAgentSettingsStore(client, "ns")
			if tc.repository != "" || tc.tag != "" {
				if err := store.SetHarnessCapabilityImages(ctx, HarnessCapabilityImages{CodeServerRepository: tc.repository, CodeServerTag: tc.tag}); err != nil {
					t.Fatal(err)
				}
			}
			image, err := store.ResolvedCodeServerImage(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if got := CodeServerImageSupportsSignIn(image); got != tc.want {
				t.Fatalf("resolved image %s support = %v, want %v", image, got, tc.want)
			}
		})
	}
}

func TestCapabilityNamespaceDefaultsDefaults(t *testing.T) {
	ctx := context.Background()
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	got, err := s.GetCapabilityNamespaceDefaults(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.QuotaMaxPods != "10" {
		t.Errorf("quotaMaxPods = %q, want 10", got.QuotaMaxPods)
	}
	if got.QuotaCPURequests != "4" {
		t.Errorf("quotaCpuRequests = %q, want 4", got.QuotaCPURequests)
	}
	if got.DefaultRequestCPU != "250m" {
		t.Errorf("defaultRequestCpu = %q, want 250m", got.DefaultRequestCPU)
	}
	if got.DefaultRequestMemory != "512Mi" {
		t.Errorf("defaultRequestMemory = %q, want 512Mi", got.DefaultRequestMemory)
	}
	if got.DefaultLimitMemory != "2Gi" {
		t.Errorf("defaultLimitMemory = %q, want 2Gi", got.DefaultLimitMemory)
	}
}

func TestCapabilityNamespaceDefaultsRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	in := CapabilityNamespaceDefaults{
		QuotaMaxPods:         "20",
		QuotaCPURequests:     "8",
		QuotaMemoryRequests:  "16Gi",
		QuotaMemoryLimits:    "32Gi",
		QuotaStorageRequests: "100Gi",
		QuotaMaxPVCs:         "20",
		DefaultRequestCPU:    "500m",
		DefaultRequestMemory: "1Gi",
		DefaultLimitMemory:   "4Gi",
	}
	if err := s.SetCapabilityNamespaceDefaults(ctx, in); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got, err := s.GetCapabilityNamespaceDefaults(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got != in {
		t.Errorf("round trip mismatch:\ngot  %+v\nwant %+v", got, in)
	}
}

func TestCapabilityNamespaceDefaultsInvalidValue(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "ns"},
		Data:       map[string]string{},
	})
	s := NewAgentSettingsStore(client, "ns")

	// Invalid quota value
	if err := s.SetCapabilityNamespaceDefaults(ctx, CapabilityNamespaceDefaults{
		QuotaMaxPods: "abc",
	}); err == nil {
		t.Fatal("expected error for invalid quotaMaxPods")
	}

	// Negative pods
	if err := s.SetCapabilityNamespaceDefaults(ctx, CapabilityNamespaceDefaults{
		QuotaMaxPods: "-1",
	}); err == nil {
		t.Fatal("expected error for negative quotaMaxPods")
	}

	// Non-integer pods
	if err := s.SetCapabilityNamespaceDefaults(ctx, CapabilityNamespaceDefaults{
		QuotaMaxPods: "1.5",
	}); err == nil {
		t.Fatal("expected error for non-integer quotaMaxPods")
	}

	// Invalid limitRange value
	if err := s.SetCapabilityNamespaceDefaults(ctx, CapabilityNamespaceDefaults{
		DefaultRequestCPU: "abc",
	}); err == nil {
		t.Fatal("expected error for invalid defaultRequestCpu")
	}

	// Nothing written to ConfigMap on failure
	cm, err := client.CoreV1().ConfigMaps("ns").Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cm.Data[capNSQuotaMaxPodsKey]; ok {
		t.Error("ConfigMap should not have been modified after validation failure")
	}
}

func TestRegistryFleetSettingsNewKeysOnly(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "ns"},
		Data:       map[string]string{},
	})
	s := NewAgentSettingsStore(client, "ns")
	// Write registry fleet settings.
	if err := s.SetHarnessCapabilityImages(ctx, HarnessCapabilityImages{
		RegistryRepository: "myregistry/registry",
		RegistryTag:        "3",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHarnessCapabilityResources(ctx, HarnessCapabilityResources{
		RegistryRequestsCPU:    "100m",
		RegistryRequestsMemory: "128Mi",
		RegistryLimitsMemory:   "1Gi",
	}); err != nil {
		t.Fatal(err)
	}
	// Verify values are read back correctly.
	img, _ := s.GetHarnessCapabilityImages(ctx)
	if img.RegistryRepository != "myregistry/registry" {
		t.Errorf("repo = %q, want myregistry/registry", img.RegistryRepository)
	}
	if img.RegistryTag != "3" {
		t.Errorf("tag = %q, want 3", img.RegistryTag)
	}
	res, _ := s.GetHarnessCapabilityResources(ctx)
	if res.RegistryRequestsCPU != "100m" {
		t.Errorf("cpu = %q, want 100m", res.RegistryRequestsCPU)
	}
	if res.RegistryRequestsMemory != "128Mi" {
		t.Errorf("memory = %q, want 128Mi", res.RegistryRequestsMemory)
	}
	if res.RegistryLimitsMemory != "1Gi" {
		t.Errorf("limits = %q, want 1Gi", res.RegistryLimitsMemory)
	}
	// Verify new keys are written.
	cm, err := client.CoreV1().ConfigMaps("ns").Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cm.Data["capability.registry.image.repository"] != "myregistry/registry" {
		t.Error("new image.repository key not written")
	}
	if cm.Data["capability.registry.resources.requests.cpu"] != "100m" {
		t.Error("new resources.requests.cpu key not written")
	}
}

func TestRegistryMigrationOldToNew(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "ns"},
		Data: map[string]string{
			harnessRegistryRepositoryKey:  "myregistry/registry",
			harnessRegistryTagKey:         "3",
			harnessRegistryRequestsCPUKey: "100m",
		},
	})
	s := NewAgentSettingsStore(client, "ns")
	// Before migration, old keys are read.
	img, _ := s.GetHarnessCapabilityImages(ctx)
	if img.RegistryRepository != "myregistry/registry" {
		t.Errorf("before migration repo = %q", img.RegistryRepository)
	}
	// Run migration.
	if err := s.MigrateRegistrySettingsAliases(ctx); err != nil {
		t.Fatal(err)
	}
	// After migration, new keys should exist and old values preserved.
	cm, err := client.CoreV1().ConfigMaps("ns").Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cm.Data["capability.registry.image.repository"] != "myregistry/registry" {
		t.Error("migration did not copy image.repository")
	}
	if cm.Data["capability.registry.image.tag"] != "3" {
		t.Error("migration did not copy image.tag")
	}
	if cm.Data["capability.registry.resources.requests.cpu"] != "100m" {
		t.Error("migration did not copy resources.requests.cpu")
	}
	// Getters should now read new keys.
	img2, _ := s.GetHarnessCapabilityImages(ctx)
	if img2.RegistryRepository != "myregistry/registry" {
		t.Errorf("after migration repo = %q", img2.RegistryRepository)
	}
}

func TestRegistryMigrationDoesNotOverwriteNew(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "ns"},
		Data: map[string]string{
			harnessRegistryRepositoryKey:           "old/registry",
			"capability.registry.image.repository": "new/registry",
		},
	})
	s := NewAgentSettingsStore(client, "ns")
	// Migration should not overwrite existing new key.
	if err := s.MigrateRegistrySettingsAliases(ctx); err != nil {
		t.Fatal(err)
	}
	img, _ := s.GetHarnessCapabilityImages(ctx)
	if img.RegistryRepository != "new/registry" {
		t.Errorf("new key was overwritten: got %q, want new/registry", img.RegistryRepository)
	}
}

func TestMigrateLegacyBrowserImage(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		repo     string
		wantKept bool
	}{
		{"jlesage/chromium", false},
		{"registry.example.com/team/browser", true},
	} {
		client := fake.NewSimpleClientset(&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "ns"},
			Data:       map[string]string{harnessBrowserRepositoryKey: tc.repo, harnessBrowserTagKey: "v1", "harness.labels.browser": "Web"},
		})
		s := NewAgentSettingsStore(client, "ns")
		for i := 0; i < 2; i++ { // idempotent
			if err := s.MigrateLegacyBrowserImage(ctx); err != nil {
				t.Fatal(err)
			}
		}
		cm, _ := client.CoreV1().ConfigMaps("ns").Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
		_, kept := cm.Data[harnessBrowserRepositoryKey]
		_, tagKept := cm.Data[harnessBrowserTagKey]
		if kept != tc.wantKept || tagKept != tc.wantKept {
			t.Errorf("%s: repo kept=%v tag kept=%v, want %v", tc.repo, kept, tagKept, tc.wantKept)
		}
		if cm.Data["harness.labels.browser"] != "Web" {
			t.Errorf("%s: unrelated key lost", tc.repo)
		}
	}
}

func TestMigrateLegacyCodeServerImage(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		repo, tag string
		wantKept  bool
	}{
		{"codercom/code-server", "4.140.0", false},
		{"docker.io/codercom/code-server", "4.140.0", false},
		{"ghcr.io/vadimzharov/agenthive-code-server", "v0.1.0", false},
		{"codercom/code-server", "4.150.0", true},
		{"ghcr.io/vadimzharov/agenthive-code-server", "v0.1.1", true},
		{"registry.example.com/team/code-server", "4.140.0", true},
	} {
		client := fake.NewSimpleClientset(&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "ns"},
			Data: map[string]string{
				"capability.code-server.image.repository":     tc.repo,
				"capability.code-server.image.tag":            tc.tag,
				"capability.code-server.image.pullCredential": "cred1",
				"capability.code-server.label":                "IDE",
			},
		})
		s := NewAgentSettingsStore(client, "ns")
		for i := 0; i < 2; i++ { // idempotent
			if err := s.MigrateLegacyCodeServerImage(ctx); err != nil {
				t.Fatal(err)
			}
		}
		cm, _ := client.CoreV1().ConfigMaps("ns").Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
		_, repoKept := cm.Data["capability.code-server.image.repository"]
		_, tagKept := cm.Data["capability.code-server.image.tag"]
		if repoKept != tc.wantKept || tagKept != tc.wantKept {
			t.Errorf("%s:%s: repo kept=%v tag kept=%v, want %v", tc.repo, tc.tag, repoKept, tagKept, tc.wantKept)
		}
		if cm.Data["capability.code-server.label"] != "IDE" || cm.Data["capability.code-server.image.pullCredential"] != "cred1" {
			t.Errorf("%s:%s: unrelated key lost", tc.repo, tc.tag)
		}
	}
	// Nothing saved: no error, nothing created.
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	if err := s.MigrateLegacyCodeServerImage(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestTaskHandoffMaxBytesSetting(t *testing.T) {
	ctx := context.Background()
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	got, err := s.GetTaskHandoffMaxBytes(ctx)
	if err != nil || got != DefaultTaskHandoffMaxBytes {
		t.Fatalf("default = %d, %v", got, err)
	}
	for _, value := range []int{8192, 16384} {
		if err := s.SetTaskHandoffMaxBytes(ctx, value); err != nil {
			t.Fatal(err)
		}
		got, err = s.GetTaskHandoffMaxBytes(ctx)
		if err != nil || got != value {
			t.Fatalf("round trip %d = %d, %v", value, got, err)
		}
	}
	if err := s.SetTaskHandoffMaxBytes(ctx, 4096); err == nil {
		t.Fatal("invalid setting value accepted")
	}
}

func TestHarnessToolImageETagStable(t *testing.T) {
	ctx := context.Background()
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	s.SetDefaultToolsImage("repo/dev", "v1")

	images1, etag1, err := s.GetHarnessToolImages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(images1) == 0 {
		t.Fatal("catalog should not be empty after seeding")
	}
	// Reading again without changes must return the same ETag.
	_, etag2, err := s.GetHarnessToolImages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if etag1 != etag2 {
		t.Fatalf("ETag changed without catalog change: %q vs %q", etag1, etag2)
	}
	if etag1 == "" {
		t.Fatal("ETag should not be empty")
	}

	// After a write, ETag must change.
	images1[0].Tag = "changed"
	_, _, err = s.SetHarnessToolImages(ctx, images1, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, etag3, err := s.GetHarnessToolImages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if etag3 == etag1 {
		t.Fatal("ETag did not change after catalog modification")
	}
}

func TestHarnessToolImageETagConflictDetection(t *testing.T) {
	ctx := context.Background()
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	s.SetDefaultToolsImage("repo/dev", "v1")

	// Seed a catalog.
	images, etag, err := s.GetHarnessToolImages(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// Modify with matching ETag — should succeed.
	images[0].Tag = "v2"
	_, newETag, err := s.SetHarnessToolImages(ctx, images, &etag)
	if err != nil {
		t.Fatalf("matching If-Match should succeed: %v", err)
	}
	if newETag == etag {
		t.Fatal("ETag should change after successful write")
	}

	// Modify with stale ETag — should fail.
	images[0].Tag = "v3"
	_, _, err = s.SetHarnessToolImages(ctx, images, &etag)
	if err != ErrCatalogChanged {
		t.Fatalf("stale If-Match should return ErrCatalogChanged, got %v", err)
	}

	// Modify without If-Match — should succeed (backward compat).
	images[0].Tag = "v4"
	_, _, err = s.SetHarnessToolImages(ctx, images, nil)
	if err != nil {
		t.Fatalf("no If-Match should succeed: %v", err)
	}

	// Modify with wildcard * — should succeed.
	images[0].Tag = "v5"
	wildcard := "*"
	_, _, err = s.SetHarnessToolImages(ctx, images, &wildcard)
	if err != nil {
		t.Fatalf("wildcard If-Match should succeed: %v", err)
	}
}

func TestHarnessToolImageETagAnotherSettingDoesNotCauseConflict(t *testing.T) {
	ctx := context.Background()
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	s.SetDefaultToolsImage("repo/dev", "v1")

	images, etag, err := s.GetHarnessToolImages(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// Change an unrelated setting — should not affect the catalog ETag.
	if err := s.SetDomain(ctx, "example.com"); err != nil {
		t.Fatal(err)
	}

	// ETag should still match.
	_, etag2, err := s.GetHarnessToolImages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if etag2 != etag {
		t.Fatalf("ETag changed after unrelated setting change: %q vs %q", etag, etag2)
	}

	// PUT with original ETag should still succeed.
	images[0].Tag = "v2"
	_, _, err = s.SetHarnessToolImages(ctx, images, &etag)
	if err != nil {
		t.Fatalf("If-Match should still succeed after unrelated setting change: %v", err)
	}
}

func TestMatchETag(t *testing.T) {
	etag := `"abc123"`

	tests := []struct {
		name    string
		ifMatch string
		current string
		want    bool
	}{
		{
			name:    "exact match",
			ifMatch: etag,
			current: etag,
			want:    true,
		},
		{
			name:    "no match",
			ifMatch: `"different"`,
			current: etag,
			want:    false,
		},
		{
			name:    "wildcard",
			ifMatch: "*",
			current: etag,
			want:    true,
		},
		{
			name:    "weak ETag prefix",
			ifMatch: `W/"abc123"`,
			current: etag,
			want:    true,
		},
		{
			name:    "weak ETag no match",
			ifMatch: `W/"different"`,
			current: etag,
			want:    false,
		},
		{
			name:    "comma-separated list with match",
			ifMatch: `"other", "abc123"`,
			current: etag,
			want:    true,
		},
		{
			name:    "comma-separated list no match",
			ifMatch: `"other", "another"`,
			current: etag,
			want:    false,
		},
		{
			name:    "weak in comma-separated list",
			ifMatch: `"other", W/"abc123"`,
			current: etag,
			want:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := MatchETag(tt.ifMatch, tt.current)
			if got != tt.want {
				t.Errorf("MatchETag(%q, %q) = %v, want %v", tt.ifMatch, tt.current, got, tt.want)
			}
		})
	}
}
