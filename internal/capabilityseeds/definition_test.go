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

func TestBuiltInSpec(t *testing.T) {
	spec := BuiltInSpec("code-server")
	if spec == nil {
		t.Fatal("BuiltInSpec(code-server) = nil")
	}
	if spec.DisplayName != "code-server" {
		t.Errorf("DisplayName = %q, want code-server", spec.DisplayName)
	}

	if BuiltInSpec("nonexistent") != nil {
		t.Error("BuiltInSpec(nonexistent) should be nil")
	}
}

func TestDefinitionStatus(t *testing.T) {
	ctx := context.Background()
	ns := "agenthive"
	seed := Seeds()[0] // k8s-awareness

	var cap v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(seed.YAML), &cap); err != nil {
		t.Fatal(err)
	}
	cap.Namespace = ns
	seedHash := hash(seed.YAML)
	baselineSpecHash, _ := specHash(cap.Spec)
	cap.Status.SeededHash = seedHash
	cap.Annotations = map[string]string{seededSpecHashAnnotation: baselineSpecHash}
	cap.Finalizers = []string{inUseFinalizer}

	c := newFakeSeedClient(t, &cap)

	// Unmodified.
	modified, newer, inUse := DefinitionStatus(&cap)
	if modified {
		t.Error("unmodified cap must have modified=false")
	}
	if newer {
		t.Error("unmodified cap must have newerBuiltInAvailable=false")
	}
	if !inUse {
		t.Error("cap with inUse finalizer must have inUse=true")
	}

	// Admin edits spec.
	cap.Spec.DisplayName = "Edited"
	if err := c.Update(ctx, &cap); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: seed.ID}, &cap); err != nil {
		t.Fatal(err)
	}
	modified, newer, inUse = DefinitionStatus(&cap)
	if !modified {
		t.Error("edited cap must have modified=true")
	}
	if newer {
		t.Error("edited cap with same built-in must have newerBuiltInAvailable=false")
	}
	if !inUse {
		t.Error("inUse must persist")
	}

	// Simulate built-in change: annotation baseline differs from current seed.
	cap.Annotations[seededSpecHashAnnotation] = "old-hash"
	if err := c.Update(ctx, &cap); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: seed.ID}, &cap); err != nil {
		t.Fatal(err)
	}
	modified, newer, inUse = DefinitionStatus(&cap)
	if !modified {
		t.Error("cap with changed baseline must have modified=true")
	}
	if !newer {
		t.Error("cap with changed baseline must have newerBuiltInAvailable=true")
	}
	if !inUse {
		t.Error("inUse must persist")
	}
}

func TestReset(t *testing.T) {
	ctx := context.Background()
	ns := "agenthive"
	seed := Seeds()[0] // k8s-awareness

	var cap v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(seed.YAML), &cap); err != nil {
		t.Fatal(err)
	}
	cap.Namespace = ns
	seedHash := hash(seed.YAML)
	baselineSpecHash, _ := specHash(cap.Spec)
	cap.Status.SeededHash = seedHash
	cap.Annotations = map[string]string{seededSpecHashAnnotation: baselineSpecHash}

	c := newFakeSeedClient(t, &cap)

	// Edit the spec.
	cap.Spec.DisplayName = "Edited"
	if err := c.Update(ctx, &cap); err != nil {
		t.Fatal(err)
	}

	// Reset.
	result, err := Reset(ctx, c, ns, seed.ID)
	if err != nil {
		t.Fatalf("Reset: %v", err)
	}
	if result.Spec.DisplayName != "K8s Awareness" {
		t.Errorf("after reset DisplayName = %q", result.Spec.DisplayName)
	}
	if result.Status.NewerBuiltInAvailable {
		t.Error("reset must clear newerBuiltInAvailable")
	}

	// Verify annotation is updated.
	var updated v1alpha1.AgentCapability
	if err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: seed.ID}, &updated); err != nil {
		t.Fatal(err)
	}
	newBaseline, _ := specHash(updated.Spec)
	if updated.Annotations[seededSpecHashAnnotation] != newBaseline {
		t.Error("reset must update baseline annotation")
	}

	// Reset non-seeded id.
	_, err = Reset(ctx, c, ns, "nonexistent")
	if err == nil {
		t.Error("Reset of non-seeded id must error")
	}
}
