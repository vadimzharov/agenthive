package egresspresetseeds

import (
	"context"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestSeedLifecycleAndReset(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.EgressPreset{}).Build()
	if err := Seed(ctx, c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	var initial v1alpha1.EgressPreset
	key := client.ObjectKey{Namespace: "agenthive", Name: "internet-only"}
	if err := c.Get(ctx, key, &initial); err != nil {
		t.Fatal(err)
	}
	if initial.Spec.Attach != "optional" || initial.Status.SeededHash == "" || len(initial.Spec.Egress) != 2 {
		t.Fatalf("initial built-in = %#v", initial)
	}
	initialHash := initial.Status.SeededHash
	if err := Seed(ctx, c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	var upgraded v1alpha1.EgressPreset
	if err := c.Get(ctx, key, &upgraded); err != nil {
		t.Fatal(err)
	}
	if upgraded.Status.SeededHash != initialHash || upgraded.Status.NewerBuiltInAvailable {
		t.Fatalf("unchanged seed state = %#v", upgraded.Status)
	}
	upgraded.Spec.DisplayName = "Local edit"
	if err := c.Update(ctx, &upgraded); err != nil {
		t.Fatal(err)
	}
	newSeed := Builtins("agenthive")[0]
	newSeed.Spec.Description = "Updated embedded seed"
	if err := seedOne(ctx, c, newSeed); err != nil {
		t.Fatal(err)
	}
	var edited v1alpha1.EgressPreset
	if err := c.Get(ctx, key, &edited); err != nil {
		t.Fatal(err)
	}
	if edited.Spec.DisplayName != "Local edit" || !edited.Status.NewerBuiltInAvailable {
		t.Fatalf("edited seed was not preserved and marked newer: spec=%#v status=%#v", edited.Spec, edited.Status)
	}
	if err := Reset(ctx, c, "agenthive", "internet-only"); err != nil {
		t.Fatal(err)
	}
	var reset v1alpha1.EgressPreset
	if err := c.Get(ctx, key, &reset); err != nil {
		t.Fatal(err)
	}
	if reset.Spec.DisplayName != "Internet only" || reset.Status.NewerBuiltInAvailable {
		t.Fatalf("reset did not restore built-in: spec=%#v status=%#v", reset.Spec, reset.Status)
	}
}
