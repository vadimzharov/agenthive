package builtintemplates

import (
	"context"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/crdseed"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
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
	returned := seed.DeepCopy()
	returned.Spec.Instance = apiextensionsv1.JSON{Raw: []byte(`{"capabilities":{"toolbox":{"image":"Minimal"}},"mode":"persistent","agentType":"opencode"}`)}
	if specHash(seed) != specHash(returned) {
		t.Fatal("reordered JSON object keys changed the seeded spec hash")
	}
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
