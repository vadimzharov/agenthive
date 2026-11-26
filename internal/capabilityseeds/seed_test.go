package capabilityseeds

import (
	"context"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/apimachinery/pkg/types"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

func newFakeSeedClient(t *testing.T, objs ...runtime.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	return fakeclient.NewClientBuilder().WithScheme(scheme).WithRuntimeObjects(objs...).Build()
}

func TestSeedOneNewerBuiltInAvailable(t *testing.T) {
	ctx := context.Background()
	ns := "agenthive"

	seed := Seeds()[0] // k8s-awareness
	var desired v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(seed.YAML), &desired); err != nil {
		t.Fatal(err)
	}
	desired.Namespace = ns

	c := newFakeSeedClient(t)
	if err := seedOne(ctx, c, ns, seed); err != nil {
		t.Fatalf("initial seed: %v", err)
	}
	var cap v1alpha1.AgentCapability
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: seed.ID}, &cap); err != nil {
		t.Fatal(err)
	}
	if cap.Status.NewerBuiltInAvailable {
		t.Error("fresh seed must not set newerBuiltInAvailable")
	}

	// Re-seed with same built-in: should stay false.
	if err := seedOne(ctx, c, ns, seed); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: seed.ID}, &cap); err != nil {
		t.Fatal(err)
	}
	if cap.Status.NewerBuiltInAvailable {
		t.Error("re-seed with same built-in must not set newerBuiltInAvailable")
	}

	// --- admin edits spec (live hash ≠ baseline) ---
	cap.Spec.DisplayName = "Edited"
	if err := c.Update(ctx, &cap); err != nil {
		t.Fatal(err)
	}

	// Re-seed: built-in hasn't changed, so newerBuiltInAvailable must be false.
	if err := seedOne(ctx, c, ns, seed); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: seed.ID}, &cap); err != nil {
		t.Fatal(err)
	}
	if cap.Status.NewerBuiltInAvailable {
		t.Error("admin edit with same built-in must NOT set newerBuiltInAvailable")
	}

	// --- simulate built-in change: annotation baseline differs from current seed ---
	cap.Annotations[seededSpecHashAnnotation] = "old-hash"
	if err := c.Update(ctx, &cap); err != nil {
		t.Fatal(err)
	}

	if err := seedOne(ctx, c, ns, seed); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: seed.ID}, &cap); err != nil {
		t.Fatal(err)
	}
	if !cap.Status.NewerBuiltInAvailable {
		t.Error("admin edit with changed built-in MUST set newerBuiltInAvailable")
	}
}
