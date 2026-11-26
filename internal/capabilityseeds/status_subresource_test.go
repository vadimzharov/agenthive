package capabilityseeds

import (
	"context"
	"errors"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// These tests use newTestClient, whose fake client has the status
// subresource like the real CRD: status written with a plain Update is
// dropped, so they catch status changes that would never persist.

const testNS = "agenthive"

func TestSeedWritesStatusAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	c := newTestClient()
	if err := SeedCapabilities(ctx, c, testNS); err != nil {
		t.Fatal(err)
	}
	var first v1alpha1.AgentCapability
	if err := c.Get(ctx, types.NamespacedName{Namespace: testNS, Name: "code-server"}, &first); err != nil {
		t.Fatal(err)
	}
	if first.Status.SeededHash != SeedHash("code-server") {
		t.Fatalf("status.seededHash = %q after create, want the seed hash (status must be written via the status subresource)", first.Status.SeededHash)
	}

	// A second startup with the same built-ins writes nothing.
	if err := SeedCapabilities(ctx, c, testNS); err != nil {
		t.Fatal(err)
	}
	var second v1alpha1.AgentCapability
	if err := c.Get(ctx, types.NamespacedName{Namespace: testNS, Name: "code-server"}, &second); err != nil {
		t.Fatal(err)
	}
	if second.ResourceVersion != first.ResourceVersion {
		t.Errorf("resourceVersion changed %s -> %s on an idempotent re-seed", first.ResourceVersion, second.ResourceVersion)
	}
	if second.Status.BuiltInGeneration != first.Status.BuiltInGeneration {
		t.Errorf("builtInGeneration bumped %d -> %d although the built-in did not change", first.Status.BuiltInGeneration, second.Status.BuiltInGeneration)
	}
}

func TestResetPersistsStatus(t *testing.T) {
	ctx := context.Background()
	c := newTestClient()
	if err := SeedCapabilities(ctx, c, testNS); err != nil {
		t.Fatal(err)
	}
	var cap v1alpha1.AgentCapability
	key := types.NamespacedName{Namespace: testNS, Name: "code-server"}
	if err := c.Get(ctx, key, &cap); err != nil {
		t.Fatal(err)
	}
	cap.Spec.DisplayName = "Edited by admin"
	if err := c.Update(ctx, &cap); err != nil {
		t.Fatal(err)
	}
	cap.Status.NewerBuiltInAvailable = true
	cap.Status.SeededHash = "stale"
	// The edit made it invalid (as the controller would have recorded).
	apiMeta.SetStatusCondition(&cap.Status.Conditions, metav1.Condition{Type: validConditionType, Status: metav1.ConditionFalse, Reason: "SchemaInvalid", Message: "edited spec is invalid"})
	if err := c.Status().Update(ctx, &cap); err != nil {
		t.Fatal(err)
	}

	returned, err := Reset(ctx, c, testNS, "code-server")
	if err != nil {
		t.Fatal(err)
	}
	if cond := apiMeta.FindStatusCondition(returned.Status.Conditions, validConditionType); cond == nil || cond.Status != metav1.ConditionTrue {
		t.Errorf("Reset returned Valid condition %+v, want True (the built-in passed validation)", cond)
	}

	var got v1alpha1.AgentCapability
	if err := c.Get(ctx, key, &got); err != nil {
		t.Fatal(err)
	}
	if got.Spec.DisplayName != BuiltInSpec("code-server").DisplayName {
		t.Errorf("spec not reset: displayName %q", got.Spec.DisplayName)
	}
	if got.Status.NewerBuiltInAvailable {
		t.Error("status.newerBuiltInAvailable still true after reset")
	}
	if got.Status.SeededHash != SeedHash("code-server") {
		t.Errorf("status.seededHash = %q after reset, want the seed hash", got.Status.SeededHash)
	}
	if modified, newer, _ := DefinitionStatus(&got); modified || newer {
		t.Errorf("after reset: modified=%v newerBuiltInAvailable=%v, want both false", modified, newer)
	}
	if cond := apiMeta.FindStatusCondition(got.Status.Conditions, validConditionType); cond == nil || cond.Status != metav1.ConditionTrue || cond.ObservedGeneration != got.Generation {
		t.Errorf("stored Valid condition after reset = %+v, want True at generation %d", cond, got.Generation)
	}
}

func TestResetValidationFailureWritesNothing(t *testing.T) {
	ctx := context.Background()
	c := newTestClient()
	if err := SeedCapabilities(ctx, c, testNS); err != nil {
		t.Fatal(err)
	}
	sandboxShort := BuiltInSpec("k8s-sandbox").ShortName
	if sandboxShort == "" {
		t.Fatal("k8s-sandbox seed has no shortName")
	}

	// The admin renames k8s-sandbox's shortName, then gives code-server
	// k8s-sandbox's built-in shortName. Resetting k8s-sandbox would now
	// collide with code-server, so the reset must fail and change nothing.
	sandbox := v1alpha1.AgentCapability{}
	if err := c.Get(ctx, types.NamespacedName{Namespace: testNS, Name: "k8s-sandbox"}, &sandbox); err != nil {
		t.Fatal(err)
	}
	sandbox.Spec.ShortName = "sandbox-renamed"
	if err := c.Update(ctx, &sandbox); err != nil {
		t.Fatal(err)
	}
	codeServer := v1alpha1.AgentCapability{}
	if err := c.Get(ctx, types.NamespacedName{Namespace: testNS, Name: "code-server"}, &codeServer); err != nil {
		t.Fatal(err)
	}
	codeServer.Spec.ShortName = sandboxShort
	if err := c.Update(ctx, &codeServer); err != nil {
		t.Fatal(err)
	}
	before := v1alpha1.AgentCapability{}
	if err := c.Get(ctx, types.NamespacedName{Namespace: testNS, Name: "k8s-sandbox"}, &before); err != nil {
		t.Fatal(err)
	}

	_, err := Reset(ctx, c, testNS, "k8s-sandbox")
	var vErr *ResetValidationError
	if !errors.As(err, &vErr) {
		t.Fatalf("Reset error = %v, want a *ResetValidationError", err)
	}

	after := v1alpha1.AgentCapability{}
	if err := c.Get(ctx, types.NamespacedName{Namespace: testNS, Name: "k8s-sandbox"}, &after); err != nil {
		t.Fatal(err)
	}
	if after.ResourceVersion != before.ResourceVersion || after.Spec.ShortName != "sandbox-renamed" {
		t.Errorf("a failed reset wrote the object: resourceVersion %s -> %s, shortName %q", before.ResourceVersion, after.ResourceVersion, after.Spec.ShortName)
	}
}

func TestListDefinitionStatusAlwaysSet(t *testing.T) {
	ctx := context.Background()
	c := newTestClient()
	if err := SeedCapabilities(ctx, c, testNS); err != nil {
		t.Fatal(err)
	}
	var cap v1alpha1.AgentCapability
	if err := c.Get(ctx, types.NamespacedName{Namespace: testNS, Name: "code-server"}, &cap); err != nil {
		t.Fatal(err)
	}
	ds := ListDefinitionStatus(&cap)
	if ds == nil {
		t.Fatal("ListDefinitionStatus is nil for an unmodified definition; the list could not show Invalid for it")
	}
	if ds.Modified || ds.NewerBuiltInAvailable {
		t.Errorf("unmodified definition: %+v", ds)
	}
}
