package agentseeds

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/yaml"
)

func TestSeedsValidateAndMatchProfiles(t *testing.T) {
	want := map[string]struct {
		name, image, tag, home, owner string
		excludes                      []string
		terminal                      bool
	}{
		"opencode": {"opencode", "ghcr.io/anomalyco/opencode", "2.6.7", "/home/opencode/.config/opencode", "opencode", []string{"./node_modules", "./lost+found"}, false},
		"claude":   {"Claude Code", "node", "22-alpine", "/home/claude/.claude", "claude", []string{"./lost+found", "./backups"}, true},
		"codex":    {"Codex CLI", "node", "22-alpine", "/home/codex/.codex", "codex", []string{"./lost+found", "./app-server-control", "./app-server-daemon"}, true},
		"pi":       {"pi", "node", "24-alpine", "/home/pi/.pi/agent", "pi", []string{"./lost+found"}, true},
	}
	for _, seed := range Seeds() {
		t.Run(seed.ID, func(t *testing.T) {
			var d v1alpha1.AgentDefinition
			if err := yaml.Unmarshal([]byte(seed.YAML), &d); err != nil {
				t.Fatal(err)
			}
			if c := ValidateDefinition(&d); c.Status != "True" {
				t.Fatalf("seed invalid: %s", c.Message)
			}
			if seed.ID == "opencode" {
				if len(d.Spec.Files) == 0 || d.Spec.Files[0].Mode != "seed" || !d.Spec.Files[0].FromAdapter {
					t.Fatalf("opencode config file must be an adapter seed: %+v", d.Spec.Files)
				}
			}
			w := want[seed.ID]
			image := d.Spec.Install.Image
			if d.Spec.Install.NPM != nil {
				image = d.Spec.Install.BaseImage // npm installs run on the base image (#640)
			}
			if d.Spec.DisplayName != w.name || image != w.image+":"+w.tag || d.Spec.Paths.Config != w.home || d.Spec.User.Name != w.owner || (d.Spec.Interactive.Terminal != nil) != w.terminal {
				t.Fatalf("seed profile fields mismatch: %+v", d.Spec)
			}
			if d.Spec.Interactive.Wake == nil || d.Spec.Interactive.Wake.SessionEnv == "" || len(d.Spec.Interactive.Wake.Check) == 0 || len(d.Spec.Interactive.Wake.Resume) == 0 {
				t.Fatalf("seed wake contract missing: %+v", d.Spec.Interactive.Wake)
			}
			if seed.ID == "pi" {
				if d.Spec.Install.NPM == nil || d.Spec.Install.NPM.Version != "1.12.0" || d.Spec.Install.NPM.Integrity != "sha512-DI7YaoRnLoudJD1Foj+eN1aqTuXowMkM8Biix+IAstlSNPOMSdcESqQO8/YGLenf/JZOBzt5Cgc4FZs+ZANtXQ==" {
					t.Fatalf("pi install pin mismatch: %+v", d.Spec.Install.NPM)
				}
				if d.Spec.Task == nil || d.Spec.Task.Output != "text" || d.Spec.Task.Session == nil {
					t.Fatalf("pi task contract mismatch: %+v", d.Spec.Task)
				}
				foundWakeExtension := false
				for _, file := range d.Spec.Files {
					if file.Path == "/home/pi/.pi/agent/extensions/agenthive-chat.js" {
						foundWakeExtension = strings.Contains(file.Content, ".chat.enabled") && strings.Contains(file.Content, "sendUserMessage") && strings.Contains(file.Content, "0o700")
					}
				}
				if !foundWakeExtension {
					t.Fatal("pi Chat extension must be gated by chat.enabled and use private inbox delivery")
				}
			}
			if len(d.Spec.SaveConfig.Excludes) != len(w.excludes) {
				t.Fatalf("excludes=%v want %v", d.Spec.SaveConfig.Excludes, w.excludes)
			}
			for i := range w.excludes {
				if d.Spec.SaveConfig.Excludes[i] != w.excludes[i] {
					t.Fatalf("exclude[%d]=%q want %q", i, d.Spec.SaveConfig.Excludes[i], w.excludes[i])
				}
			}
		})
	}
}

func TestDefinitionFinalizerTracksSeedReferences(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	ctx := context.Background()
	if err := SeedDefinitions(ctx, c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	inst := &v1alpha1.AgentInstance{ObjectMeta: metav1.ObjectMeta{Name: "agent-1", Namespace: "agenthive"}, Spec: v1alpha1.AgentInstanceSpec{AgentType: "opencode"}}
	if err := c.Create(ctx, inst); err != nil {
		t.Fatal(err)
	}
	r := &definitionFinalizer{Client: c, Namespace: "agenthive"}
	key := reconcile.Request{NamespacedName: types.NamespacedName{Namespace: "agenthive", Name: "opencode"}}
	if _, err := r.Reconcile(ctx, key); err != nil {
		t.Fatal(err)
	}
	var d v1alpha1.AgentDefinition
	if err := c.Get(ctx, key.NamespacedName, &d); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(d.Finalizers, inUseFinalizer) {
		t.Fatalf("referenced seed missing finalizer: %v", d.Finalizers)
	}
	if err := c.Delete(ctx, inst); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, key.NamespacedName, &d); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(d.Finalizers, inUseFinalizer) {
		t.Fatalf("unused seed retained finalizer: %v", d.Finalizers)
	}
}

func TestValidatorReconcilesBuiltInStatus(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	ctx := context.Background()
	if err := SeedDefinitions(ctx, c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	key := types.NamespacedName{Namespace: "agenthive", Name: "claude"}
	var d v1alpha1.AgentDefinition
	if err := c.Get(ctx, key, &d); err != nil {
		t.Fatal(err)
	}
	d.Spec.Summary = "changed outside the API"
	if err := c.Update(ctx, &d); err != nil {
		t.Fatal(err)
	}
	r := &Validator{Client: c}
	request := reconcile.Request{NamespacedName: key}
	if _, err := r.Reconcile(ctx, request); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, key, &d); err != nil {
		t.Fatal(err)
	}
	if !d.Status.Edited || d.Status.VersionPinnedByAdmin {
		t.Fatalf("reconciled status = edited %v pinned %v", d.Status.Edited, d.Status.VersionPinnedByAdmin)
	}
	d.Spec.Summary = "Anthropic's terminal coding agent."
	d.Spec.Install.NPM.Version = "2.1.336"
	if err := c.Update(ctx, &d); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(ctx, request); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, key, &d); err != nil {
		t.Fatal(err)
	}
	if d.Status.Edited || !d.Status.VersionPinnedByAdmin {
		t.Fatalf("reconciled pin status = edited %v pinned %v", d.Status.Edited, d.Status.VersionPinnedByAdmin)
	}
}

func TestSeedDefinitionsAndInstallPinBookkeeping(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	ctx := context.Background()
	if err := SeedDefinitions(ctx, c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	var d v1alpha1.AgentDefinition
	if err := c.Get(ctx, types.NamespacedName{Namespace: "agenthive", Name: "claude"}, &d); err != nil {
		t.Fatal(err)
	}
	if d.Annotations["agenthive.io/seeded-spec-hash"] == "" || d.Annotations[installHashAnnotation] == "" {
		t.Fatalf("seed bookkeeping missing: %#v", d.Annotations)
	}
	d.Spec.Install.Image = "registry.example/claude:admin-pin"
	if err := c.Update(ctx, &d); err != nil {
		t.Fatal(err)
	}
	if err := SeedDefinitions(ctx, c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: "agenthive", Name: "claude"}, &d); err != nil {
		t.Fatal(err)
	}
	if d.Spec.Install.Image != "registry.example/claude:admin-pin" || !d.Status.VersionPinnedByAdmin {
		t.Fatalf("install pin not preserved or reported: image=%q pinned=%v", d.Spec.Install.Image, d.Status.VersionPinnedByAdmin)
	}
}

func TestInstallOverrideReconciliationCases(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		edit, pin             bool
		wantNewer, wantPinned bool
	}{
		{"unedited", false, false, false, false},
		{"version-pinned-only", false, true, false, true},
		{"edited", true, false, true, false},
		{"edited-and-pinned", true, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scheme := runtime.NewScheme()
			if err := v1alpha1.AddToScheme(scheme); err != nil {
				t.Fatal(err)
			}
			c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
			ctx := context.Background()
			old := Seed{}
			for _, s := range Seeds() {
				if s.ID == "opencode" { // an image install: the pin bookkeeping under test
					old = s
				}
			}
			if err := seedOne(ctx, c, "agenthive", old); err != nil {
				t.Fatal(err)
			}
			var live v1alpha1.AgentDefinition
			if err := c.Get(ctx, types.NamespacedName{Namespace: "agenthive", Name: "opencode"}, &live); err != nil {
				t.Fatal(err)
			}
			if tc.edit {
				live.Spec.Summary = "admin description"
			}
			if tc.pin {
				live.Spec.Install.Image = "admin/image:pinned"
			}
			if tc.edit || tc.pin {
				if err := c.Update(ctx, &live); err != nil {
					t.Fatal(err)
				}
			}
			next := Seed{ID: old.ID, YAML: strings.Replace(old.YAML, "ghcr.io/anomalyco/opencode:2.6.7", "ghcr.io/anomalyco/opencode:1.20.0", 1)}
			if err := seedOne(ctx, c, "agenthive", next); err != nil {
				t.Fatal(err)
			}
			if err := c.Get(ctx, types.NamespacedName{Namespace: "agenthive", Name: "opencode"}, &live); err != nil {
				t.Fatal(err)
			}
			wantImage := "ghcr.io/anomalyco/opencode:1.20.0"
			if tc.pin || tc.edit {
				wantImage = "admin/image:pinned"
				if tc.edit && !tc.pin {
					wantImage = "ghcr.io/anomalyco/opencode:2.6.7"
				}
			}
			if live.Spec.Install.Image != wantImage || live.Status.NewerBuiltInAvailable != tc.wantNewer || live.Status.VersionPinnedByAdmin != tc.wantPinned {
				t.Fatalf("reconciled image=%q newer=%v pinned=%v", live.Spec.Install.Image, live.Status.NewerBuiltInAvailable, live.Status.VersionPinnedByAdmin)
			}
			if tc.edit && live.Spec.Summary != "admin description" {
				t.Fatalf("admin edit overwritten: %q", live.Spec.Summary)
			}
		})
	}
}

func TestTaskSessionValidationShapes(t *testing.T) {
	for _, seed := range Seeds() {
		var d v1alpha1.AgentDefinition
		if err := yaml.Unmarshal([]byte(seed.YAML), &d); err != nil {
			t.Fatal(err)
		}
		if c := ValidateDefinition(&d); c.Status != "True" {
			t.Errorf("%s: %s", seed.ID, c.Message)
		}
	}
	var d v1alpha1.AgentDefinition
	for _, seed := range Seeds() {
		if seed.ID == "claude" {
			_ = yaml.Unmarshal([]byte(seed.YAML), &d)
		}
	}
	d.Spec.Task.Session.FromOutput = "id ([a-z]+)"
	if c := ValidateDefinition(&d); c.Status == "True" {
		t.Fatal("accepted multiple task session capture methods")
	}
}

func TestValidateDefinitionRejectsInvalidFields(t *testing.T) {
	seed := Seeds()[1]
	for _, tc := range []struct {
		name string
		edit func(*v1alpha1.AgentDefinition)
	}{
		{"install-union", func(d *v1alpha1.AgentDefinition) {
			d.Spec.Install.Image = "example/cli:1" // both an image and npm
			d.Spec.Install.NPM = &v1alpha1.AgentNPMSpec{Package: "@scope/cli", Version: "1.2.3", Integrity: "sha512-" + base64.StdEncoding.EncodeToString(make([]byte, 64))}
			d.Spec.Install.BaseImage = "node:22-alpine"
		}},
		{"unsafe-path", func(d *v1alpha1.AgentDefinition) { d.Spec.Paths.Config = "/home/../etc" }},
		{"extra-path-relative", func(d *v1alpha1.AgentDefinition) { d.Spec.Install.ExtraPath = []string{"opt/cli"} }},
		{"extra-path-colon", func(d *v1alpha1.AgentDefinition) { d.Spec.Install.ExtraPath = []string{"/opt/cli:/tmp"} }},
		{"extra-path-expansion", func(d *v1alpha1.AgentDefinition) { d.Spec.Install.ExtraPath = []string{"/opt/$(id)"} }},
		{"extra-path-parent", func(d *v1alpha1.AgentDefinition) { d.Spec.Install.ExtraPath = []string{"/opt/../bin"} }},
		{"extra-path-duplicate", func(d *v1alpha1.AgentDefinition) { d.Spec.Install.ExtraPath = []string{"/opt/bin", "/opt/bin"} }},
		{"extra-path-limit", func(d *v1alpha1.AgentDefinition) { d.Spec.Install.ExtraPath = make([]string, 11) }},
		{"unknown-adapter", func(d *v1alpha1.AgentDefinition) { d.Spec.Adapter = "arbitrary" }},
		{"invalid-file-mode", func(d *v1alpha1.AgentDefinition) {
			d.Spec.Files = []v1alpha1.AgentFileSpec{{Path: "/tmp/x", Mode: "append", Content: "x"}}
		}},
		{"duplicate-file-path", func(d *v1alpha1.AgentDefinition) {
			d.Spec.Files = []v1alpha1.AgentFileSpec{{Path: "/tmp/x", Mode: "seed", Content: "x"}, {Path: "/tmp/x", Mode: "replace", Content: "y"}}
		}},
		{"staging-path", func(d *v1alpha1.AgentDefinition) {
			d.Spec.Files = []v1alpha1.AgentFileSpec{{Path: "/etc/agenthive/agent-files/x", Mode: "overlay", Content: "x"}}
		}},
		{"tab-path", func(d *v1alpha1.AgentDefinition) {
			d.Spec.Files = []v1alpha1.AgentFileSpec{{Path: "/tmp/a\tb", Mode: "seed", Content: "x"}}
		}},
		{"file-content-size", func(d *v1alpha1.AgentDefinition) {
			d.Spec.Files = []v1alpha1.AgentFileSpec{{Path: "/tmp/x", Mode: "seed", Content: strings.Repeat("x", 900*1024+1)}}
		}},
		{"bad-session-regex", func(d *v1alpha1.AgentDefinition) {
			d.Spec.Task.Session = &v1alpha1.AgentTaskSessionSpec{FromOutput: "no capture group"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var d v1alpha1.AgentDefinition
			if err := yaml.Unmarshal([]byte(seed.YAML), &d); err != nil {
				t.Fatal(err)
			}
			tc.edit(&d)
			if c := ValidateDefinition(&d); c.Status != "False" {
				t.Fatal("invalid definition was accepted")
			}
		})
	}
}

func TestValidateDefinitionRejectsPlatformEnvironmentNames(t *testing.T) {
	var d v1alpha1.AgentDefinition
	if err := yaml.Unmarshal([]byte(Seeds()[1].YAML), &d); err != nil {
		t.Fatal(err)
	}
	d.Spec.Env = append(d.Spec.Env, v1alpha1.AgentEnvSpec{Name: "AGENTHIVE_AGENT_NAME", Value: "override"})
	if condition := ValidateDefinition(&d); condition.Status != "False" || !strings.Contains(condition.Message, "AGENTHIVE_AGENT_NAME") {
		t.Fatalf("platform env accepted: %#v", condition)
	}
}

// Keep the API type import concrete so this test also ensures generated deep-copy support compiles.
var _ = (*v1alpha1.AgentDefinition)(nil).DeepCopy

func TestPiInstallPinBookkeeping(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	ctx := context.Background()
	if err := SeedDefinitions(ctx, c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	key := types.NamespacedName{Namespace: "agenthive", Name: "pi"}
	var d v1alpha1.AgentDefinition
	if err := c.Get(ctx, key, &d); err != nil {
		t.Fatal(err)
	}
	if d.Annotations["agenthive.io/seeded-spec-hash"] == "" || d.Annotations[installHashAnnotation] == "" {
		t.Fatalf("pi seed bookkeeping missing: %#v", d.Annotations)
	}
	d.Spec.Install.NPM.Version = "1.8.0"
	d.Spec.Install.NPM.Integrity = "sha512-admin-pin"
	if err := c.Update(ctx, &d); err != nil {
		t.Fatal(err)
	}
	if err := SeedDefinitions(ctx, c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, key, &d); err != nil {
		t.Fatal(err)
	}
	if d.Spec.Install.NPM.Version != "1.8.0" || d.Spec.Install.NPM.Integrity != "sha512-admin-pin" || !d.Status.VersionPinnedByAdmin {
		t.Fatalf("pi install pin not preserved or reported: version=%q pinned=%v", d.Spec.Install.NPM.Version, d.Status.VersionPinnedByAdmin)
	}
}

func TestSeedsLoadsEveryFileInStableOrder(t *testing.T) {
	entries, err := os.ReadDir("seeds")
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, entry := range entries {
		if !entry.IsDir() && filepath.Ext(entry.Name()) == ".yaml" {
			files = append(files, strings.TrimSuffix(entry.Name(), ".yaml"))
		}
	}
	seeds := Seeds()
	got := make([]string, len(seeds))
	for i, seed := range seeds {
		got[i] = seed.ID
		if seed.YAML == "" {
			t.Errorf("seed %q was not loaded", seed.ID)
		}
	}
	if len(got) != len(files) {
		t.Fatalf("loaded %d seeds from %d yaml files", len(got), len(files))
	}
	if !reflect.DeepEqual(got[:3], []string{"opencode", "claude", "codex"}) {
		t.Fatalf("priority seed order = %v, want [opencode claude codex]", got[:3])
	}
	rest := append([]string(nil), got[3:]...)
	sort.Strings(rest)
	if !reflect.DeepEqual(got[3:], rest) {
		t.Fatalf("remaining seed order = %v, want sorted order %v", got[3:], rest)
	}
	if !slices.Contains(got, "pi") {
		t.Fatalf("seed order %v does not include pi", got)
	}
}
