package builtintemplates

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/crdseed"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/yaml"
)

func TestSeedTemplatesCreateEditHiddenRestartAndReset(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentTemplate{}).Build()
	ctx := context.Background()
	if err := SeedTemplates(ctx, c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	var list v1alpha1.AgentTemplateList
	if err := c.List(ctx, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 4 {
		t.Fatalf("seeded %d built-ins, want 4", len(list.Items))
	}
	key := list.Items[0].DeepCopy()
	if !IsBuiltIn(key) {
		t.Fatalf("template %s missing built-in marker", key.Name)
	}
	key.Spec.Description = "admin edit"
	key.Annotations[HiddenAnnotation] = "true"
	if err := c.Update(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err := SeedTemplates(ctx, c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, clientKey(key), key); err != nil {
		t.Fatal(err)
	}
	if key.Spec.Description != "admin edit" || !IsHidden(key) {
		t.Fatalf("restart overwrote edit or hidden state: %+v", key.Spec)
	}
	spec, baseline, ok := ResetTemplateSpec(strings.TrimPrefix(key.Name, "tpl-builtin-"))
	if !ok {
		t.Fatal("seed reset spec missing")
	}
	key.Spec = spec
	key.Annotations[crdseed.SeededSpecHashAnnotation] = baseline
	if IsEdited(key) {
		t.Fatal("reset seed marked edited")
	}
}

func TestSeededSpecHashIgnoresJSONObjectKeyOrder(t *testing.T) {
	seed := &v1alpha1.AgentTemplate{Spec: v1alpha1.AgentTemplateSpec{
		Name: "Developer", Owner: "agenthive:builtin", Shared: true,
		Instance: apiextensionsv1.JSON{Raw: []byte(`{"agentType":"opencode","mode":"persistent","capabilities":{"toolbox":{"image":"Minimal"}}}`)},
	}}
	seed.Annotations = map[string]string{BuiltInAnnotation: "true", crdseed.SeededSpecHashAnnotation: specHash(seed)}
	returned := seed.DeepCopy()
	returned.Spec.Instance = apiextensionsv1.JSON{Raw: []byte(`{"capabilities":{"toolbox":{"image":"Minimal"}},"mode":"persistent","agentType":"opencode"}`)}
	if specHash(seed) != specHash(returned) {
		t.Fatal("reordered JSON object keys changed the seeded spec hash")
	}
	if IsEdited(returned) {
		t.Fatal("seeded template read back with reordered JSON keys was reported as edited")
	}
}

func TestBuiltInSeedCredentialKeysAndTriagePrompt(t *testing.T) {
	for _, id := range []string{"developer", "agenthive-helper"} {
		seed := seedByID(t, id)
		if !strings.Contains(seed.YAML, "anyKeys: [LLM_API_KEY, ANTHROPIC_API_KEY, OPENAI_API_KEY]") || !strings.Contains(seed.YAML, "LLM gateway") {
			t.Errorf("%s seed is missing LLM gateway credentials/help", id)
		}
	}
	triage := seedByID(t, "k8s-triage")
	if !strings.Contains(triage.YAML, "read-only with kubectl") || !strings.Contains(triage.YAML, "Change nothing unless the task below says so") || !strings.Contains(triage.YAML, "Problem:\n") {
		t.Fatal("K8s triage seed does not retain read-only guidance and a Problem: prompt")
	}
}

func TestPersistentOpencodeBuiltInSeedsIncludeTerminal(t *testing.T) {
	for _, seed := range Seeds() {
		var template v1alpha1.AgentTemplate
		if err := yaml.Unmarshal([]byte(seed.YAML), &template); err != nil {
			t.Fatalf("parse %s: %v", seed.ID, err)
		}
		var instance struct {
			AgentType    string                     `json:"agentType"`
			Mode         string                     `json:"mode"`
			Capabilities map[string]json.RawMessage `json:"capabilities"`
		}
		if err := json.Unmarshal(template.Spec.Instance.Raw, &instance); err != nil {
			t.Fatalf("parse instance for %s: %v", seed.ID, err)
		}
		if instance.AgentType == "opencode" && instance.Mode == "persistent" {
			if _, ok := instance.Capabilities["terminal"]; !ok {
				t.Errorf("persistent opencode seed %s has no terminal capability", seed.ID)
			}
		}
	}
}

func seedByID(t *testing.T, id string) Seed {
	t.Helper()
	for _, seed := range Seeds() {
		if seed.ID == id {
			return seed
		}
	}
	t.Fatalf("seed %q not found", id)
	return Seed{}
}

func clientKey(t *v1alpha1.AgentTemplate) client.ObjectKey {
	return client.ObjectKey{Namespace: t.Namespace, Name: t.Name}
}

func TestSeedTemplatesUpgradePreservesEditsAndMarksNewerDefault(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentTemplate{}).Build()
	ctx := context.Background()
	if err := SeedTemplates(ctx, c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	// An untouched seed adopts the current embedded revision during upgrade.
	var untouched v1alpha1.AgentTemplate
	key := client.ObjectKey{Namespace: "agenthive", Name: "tpl-builtin-developer"}
	if err := c.Get(ctx, key, &untouched); err != nil {
		t.Fatal(err)
	}
	untouched.Status.SeededHash = "previous-seed-hash"
	if err := c.Status().Update(ctx, &untouched); err != nil {
		t.Fatal(err)
	}
	if err := SeedTemplates(ctx, c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, key, &untouched); err != nil {
		t.Fatal(err)
	}
	if untouched.Status.SeededHash == "previous-seed-hash" || untouched.Status.NewerBuiltInAvailable {
		t.Fatalf("un-edited template did not adopt current seed: %+v", untouched.Status)
	}
	// An edited seed whose baseline is older keeps its setup and gets the marker.
	var edited v1alpha1.AgentTemplate
	key = client.ObjectKey{Namespace: "agenthive", Name: "tpl-builtin-orchestrator"}
	if err := c.Get(ctx, key, &edited); err != nil {
		t.Fatal(err)
	}
	edited.Spec.Description = "admin customization"
	edited.Annotations[crdseed.SeededSpecHashAnnotation] = "previous-spec-hash"
	edited.Status.SeededHash = "previous-seed-hash"
	if err := c.Update(ctx, &edited); err != nil {
		t.Fatal(err)
	}
	if err := c.Status().Update(ctx, &edited); err != nil {
		t.Fatal(err)
	}
	if err := SeedTemplates(ctx, c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, key, &edited); err != nil {
		t.Fatal(err)
	}
	if edited.Spec.Description != "admin customization" || !edited.Status.NewerBuiltInAvailable {
		t.Fatalf("edited template was overwritten or not marked newer: desc=%q status=%+v", edited.Spec.Description, edited.Status)
	}
}

func TestHelperTemplateUpgradeAddsTerminal(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	seed := seedByID(t, "agenthive-helper")
	var desired v1alpha1.AgentTemplate
	if err := yaml.Unmarshal([]byte(seed.YAML), &desired); err != nil {
		t.Fatal(err)
	}
	var instance map[string]any
	if err := json.Unmarshal(desired.Spec.Instance.Raw, &instance); err != nil {
		t.Fatal(err)
	}
	caps := instance["capabilities"].(map[string]any)
	delete(caps, "terminal") // installed spec from before the terminal capability was seeded
	oldRaw, err := json.Marshal(instance)
	if err != nil {
		t.Fatal(err)
	}
	old := desired.DeepCopy()
	old.Spec.Instance.Raw = oldRaw
	oldHash := specHash(old)
	old.Annotations = map[string]string{BuiltInAnnotation: "true", crdseed.SeededSpecHashAnnotation: oldHash, crdseed.SeededSpecHashSourceAnnotation: "live"}
	old.Status.SeededHash = "previous-seed-hash"
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentTemplate{}).WithObjects(old).Build()
	if err := SeedTemplates(ctx, fakeClient, "agenthive"); err != nil {
		t.Fatal(err)
	}
	var upgraded v1alpha1.AgentTemplate
	key := client.ObjectKey{Namespace: "agenthive", Name: desired.Name}
	if err := fakeClient.Get(ctx, key, &upgraded); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(upgraded.Spec.Instance.Raw), `"terminal"`) {
		t.Fatalf("unedited old helper did not gain terminal: %s", upgraded.Spec.Instance.Raw)
	}

}
