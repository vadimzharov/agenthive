package imagebuilds

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8sTesting "k8s.io/client-go/testing"
)

func TestValidateRecipe(t *testing.T) {
	empty := Recipe{}
	if err := ValidateRecipe(empty); err == nil {
		t.Fatal("empty recipe must fail")
	}

	// Valid recipe
	r := Recipe{
		Name:        "my-toolbox",
		Description: "test toolbox",
		Repository:  "toolbox",
		Dockerfile:  "FROM alpine:3.24",
		BaseToolbox: BaseToolbox{Source: BaseToolboxBuiltin},
	}
	if err := ValidateRecipe(r); err != nil {
		t.Fatalf("valid recipe: %v", err)
	}

	// Name too long (>63 chars)
	long := Recipe{
		Name:        "a",
		Description: "x",
		Repository:  "t",
		Dockerfile:  "FROM alpine",
		BaseToolbox: BaseToolbox{Source: BaseToolboxBuiltin},
	}
	for i := 0; i < 63; i++ {
		long.Name += "a"
	}
	if err := ValidateRecipe(long); err == nil {
		t.Fatal("long name must fail")
	}

	// Description is optional
	ed := Recipe{Name: "a", Repository: "t", Dockerfile: "x", BaseToolbox: BaseToolbox{Source: BaseToolboxBuiltin}}
	if err := ValidateRecipe(ed); err != nil {
		t.Fatalf("empty description should be valid: %v", err)
	}

	// Empty dockerfile
	edf := Recipe{Name: "a", Description: "x", Repository: "t", Dockerfile: "", BaseToolbox: BaseToolbox{Source: BaseToolboxBuiltin}}
	if err := ValidateRecipe(edf); err == nil {
		t.Fatal("empty dockerfile must fail")
	}

	// Too large dockerfile
	large := Recipe{Name: "a", Description: "x", Repository: "t", Dockerfile: string(make([]byte, MaxDockerfileBytes+1)), BaseToolbox: BaseToolbox{Source: BaseToolboxBuiltin}}
	if err := ValidateRecipe(large); err == nil {
		t.Fatal("large dockerfile must fail")
	}

	// Invalid repository
	inv := Recipe{Name: "a", Description: "x", Repository: "UPPER", Dockerfile: "x", BaseToolbox: BaseToolbox{Source: BaseToolboxBuiltin}}
	if err := ValidateRecipe(inv); err == nil {
		t.Fatal("uppercase repo must fail")
	}

	// Invalid baseToolbox source
	invSrc := Recipe{Name: "a", Description: "x", Repository: "t", Dockerfile: "x", BaseToolbox: BaseToolbox{Source: "invalid"}}
	if err := ValidateRecipe(invSrc); err == nil {
		t.Fatal("invalid baseToolbox source must fail")
	}

	// Catalog without catalogEntry
	invCat := Recipe{Name: "a", Description: "x", Repository: "t", Dockerfile: "x", BaseToolbox: BaseToolbox{Source: BaseToolboxCatalog}}
	if err := ValidateRecipe(invCat); err == nil {
		t.Fatal("catalog without catalogEntry must fail")
	}

	// Image without image
	invImg := Recipe{Name: "a", Description: "x", Repository: "t", Dockerfile: "x", BaseToolbox: BaseToolbox{Source: BaseToolboxImage}}
	if err := ValidateRecipe(invImg); err == nil {
		t.Fatal("image without image must fail")
	}
}

func TestRecipeSeedsHaveNames(t *testing.T) {
	names := make(map[string]bool)
	for _, seed := range Seeds() {
		if names[seed.Name] {
			t.Fatalf("duplicate seed name %q", seed.Name)
		}
		names[seed.Name] = true
	}
	for _, seed := range Seeds() {
		if err := ValidateRecipe(seed); err != nil {
			t.Errorf("seed %q: %v", seed.Name, err)
		}
	}
}

func TestStoreCRUD(t *testing.T) {
	ns := "agenthive"
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: ImageRecipesConfigMapName, Namespace: ns, ResourceVersion: "1"},
		Data:       map[string]string{},
	}
	k8s := fake.NewSimpleClientset(cm)
	store := NewStore(k8s, ns)

	ctx := context.Background()

	// Seed
	if err := store.Seed(ctx); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// List
	all, err := store.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(all) != len(Seeds()) {
		t.Fatalf("want %d, got %d", len(Seeds()), len(all))
	}

	// Get
	for _, seed := range Seeds() {
		r, err := store.Get(ctx, seed.Name)
		if err != nil {
			t.Fatalf("get %s: %v", seed.Name, err)
		}
		if r.Name != seed.Name {
			t.Fatalf("name = %q, want %q", r.Name, seed.Name)
		}
		if !r.BuiltIn {
			t.Error("builtIn must be true for seeds")
		}
		if r.Edited {
			t.Error("edited must be false after seed")
		}
	}

	// Create new recipe
	newRecipe := Recipe{
		Name:        "custom",
		Description: "my custom recipe",
		Repository:  "custom",
		Dockerfile:  "FROM alpine:3.24",
		BaseToolbox: BaseToolbox{Source: BaseToolboxBuiltin},
	}
	if err := store.Create(ctx, newRecipe); err != nil {
		t.Fatalf("create: %v", err)
	}

	// Update
	updated := newRecipe
	updated.Description = "updated"
	if err := store.Update(ctx, updated); err != nil {
		t.Fatalf("update: %v", err)
	}
	r, err := store.Get(ctx, "custom")
	if err != nil {
		t.Fatalf("get after update: %v", err)
	}
	if r.Description != "updated" {
		t.Fatalf("desc = %q, want updated", r.Description)
	}

	// Delete
	if err := store.Delete(ctx, "custom"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	_, err = store.Get(ctx, "custom")
	if err == nil {
		t.Fatal("get after delete must fail")
	}
}

func TestStoreConcurrentUpdate(t *testing.T) {
	ns := "agenthive"
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: ImageRecipesConfigMapName, Namespace: ns, ResourceVersion: "1"},
		Data:       map[string]string{},
	}
	k8s := fake.NewSimpleClientset(cm)
	// Simulate a 409 Conflict on Update.
	k8s.PrependReactor("update", "configmaps", func(action k8sTesting.Action) (bool, runtime.Object, error) {
		return true, nil, fmt.Errorf("Operation cannot be fulfilled: the object has been modified; please apply your changes to the latest version and try again")
	})
	store := NewStore(k8s, ns)
	ctx := context.Background()
	if err := store.Seed(ctx); err == nil {
		t.Fatal("seed must fail on conflict")
	}
}

func TestEditedFlag(t *testing.T) {
	ns := "agenthive"
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: ImageRecipesConfigMapName, Namespace: ns, ResourceVersion: "1"},
		Data:       map[string]string{},
	}
	k8s := fake.NewSimpleClientset(cm)
	store := NewStore(k8s, ns)
	ctx := context.Background()

	if err := store.Seed(ctx); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// Edit a seed recipe
	seed := Seeds()[0]
	edited := seed
	edited.Description = "edited"
	if err := store.Update(ctx, edited); err != nil {
		t.Fatalf("update: %v", err)
	}

	r, err := store.Get(ctx, seed.Name)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !r.Edited {
		t.Error("edited must be true after modifying a seed")
	}

	// Reset
	if err := store.Reset(ctx, seed.Name); err != nil {
		t.Fatalf("reset: %v", err)
	}
	r, err = store.Get(ctx, seed.Name)
	if err != nil {
		t.Fatalf("get after reset: %v", err)
	}
	if r.Edited {
		t.Error("edited must be false after reset")
	}
}

func TestSeedDrift(t *testing.T) {
	// This test ensures the embedded Dockerfile copies match the source of
	// truth (agents/agent-tools/Dockerfile). If they diverge, the test
	// fails and the copy must be updated.
	repoRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("abs: %v", err)
	}
	agentToolsDockerfile, err := os.ReadFile(filepath.Join(repoRoot, "..", "agents", "agent-tools", "Dockerfile"))
	if err != nil {
		t.Fatalf("read agents/agent-tools/Dockerfile: %v", err)
	}
	if string(agentToolsDockerfile) != fullAgentToolsDockerfile {
		t.Error("seed_full_agent_tools.Dockerfile differs from agents/agent-tools/Dockerfile")
	}
}

func TestStoreListSorts(t *testing.T) {
	ns := "agenthive"
	k8s := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: ImageRecipesConfigMapName, Namespace: ns, ResourceVersion: "1"},
		Data: map[string]string{
			"b": `{"name":"b","description":"b","repository":"b","dockerfile":"x","baseToolbox":{"source":"builtin"}}`,
			"a": `{"name":"a","description":"a","repository":"a","dockerfile":"x","baseToolbox":{"source":"builtin"}}`,
		},
	})
	store := NewStore(k8s, ns)
	ctx := context.Background()
	all, err := store.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("want 2, got %d", len(all))
	}
	if all[0].Name != "a" || all[1].Name != "b" {
		t.Errorf("not sorted: %v, %v", all[0].Name, all[1].Name)
	}
}

func TestSeedAddsMissingAgentRecipes(t *testing.T) {
	// Simulates an upgrade: existing ConfigMap has only the two original
	// toolbox recipes, but Seeds() now also returns agent recipes.
	ns := "agenthive"
	k8s := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: ImageRecipesConfigMapName, Namespace: ns, ResourceVersion: "1"},
		Data: map[string]string{
			"extend-default-toolbox": `{"name":"extend-default-toolbox","description":"old","repository":"agent-tools-extended","dockerfile":"FROM x","baseToolbox":{"source":"builtin"}}`,
			"full-agent-tools":       `{"name":"full-agent-tools","description":"old","repository":"agent-tools","dockerfile":"FROM y","baseToolbox":{"source":"builtin"}}`,
		},
	})
	store := NewStore(k8s, ns)
	ctx := context.Background()
	if err := store.Seed(ctx); err != nil {
		t.Fatalf("seed: %v", err)
	}
	all, err := store.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	byName := make(map[string]Recipe, len(all))
	for _, r := range all {
		byName[r.Name] = r
	}
	// Original recipes preserved
	if _, ok := byName["extend-default-toolbox"]; !ok {
		t.Error("missing extend-default-toolbox")
	}
	if _, ok := byName["full-agent-tools"]; !ok {
		t.Error("missing full-agent-tools")
	}
	// New agent recipes added
	for _, want := range []string{ClaudeCodeAgentSeed, CodexAgentSeed, PiAgentSeed} {
		r, ok := byName[want]
		if !ok {
			t.Errorf("missing agent recipe %q after seed", want)
			continue
		}
		if r.DefinitionID == "" {
			t.Errorf("%q has empty DefinitionID", want)
		}
	}
}
