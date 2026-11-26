package capabilityseeds

import (
	"context"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/yaml"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

func newFakeSeedClient(t *testing.T, objs ...runtime.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	b := fakeclient.NewClientBuilder().WithScheme(scheme).WithRuntimeObjects(objs...)
	for _, o := range objs {
		if cap, ok := o.(*v1alpha1.AgentCapability); ok {
			_ = b.WithStatusSubresource(cap)
		}
	}
	return b.Build()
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
	seedHash := hash(seed.YAML)
	baselineSpecHash, _ := SpecHash(desired.Spec)
	desired.Status.SeededHash = seedHash
	desired.Annotations = map[string]string{seededSpecHashAnnotation: baselineSpecHash}

	// Pre-create with seeded status so status subresource is registered.
	c := newFakeSeedClient(t, &desired)

	// Verify the CR was created correctly.
	var cap v1alpha1.AgentCapability
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: seed.ID}, &cap); err != nil {
		t.Fatal(err)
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
	if cap.Annotations == nil {
		cap.Annotations = map[string]string{}
	}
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
