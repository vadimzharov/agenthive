package capabilityseeds

import (
	"context"
	"fmt"
	"slices"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

// BuiltInSpec returns the spec from the embedded seed for the given id,
// or nil if the id is not a seeded built-in.
func BuiltInSpec(id string) *v1alpha1.AgentCapabilitySpec {
	for _, seed := range Seeds() {
		if seed.ID != id {
			continue
		}
		var cap v1alpha1.AgentCapability
		if err := yaml.Unmarshal([]byte(seed.YAML), &cap); err != nil {
			return nil
		}
		return &cap.Spec
	}
	return nil
}

// DefinitionStatus computes the definition status for a live AgentCapability.
// modified is true when the live spec differs from the baseline (annotation).
// newerBuiltInAvailable is true when modified AND the baseline differs from
// the current embedded seed, i.e. this binary ships a different built-in.
// inUse is true when the CR has the agenthive.io/in-use finalizer.
func DefinitionStatus(cap *v1alpha1.AgentCapability) (modified, newerBuiltInAvailable, inUse bool) {
	inUse = slices.Contains(cap.Finalizers, inUseFinalizer)
	baseline := cap.Annotations[seededSpecHashAnnotation]
	if baseline == "" {
		// Not seeded or migration path; nothing to compare against.
		return false, false, inUse
	}
	liveHash, err := SpecHash(cap.Spec)
	if err != nil {
		return false, false, inUse
	}
	modified = liveHash != baseline
	if !modified {
		return false, false, inUse
	}
	// Check whether the current seed's spec hash differs from the baseline.
	builtIn := BuiltInSpec(cap.Name)
	if builtIn == nil {
		return modified, false, inUse
	}
	currentHash, err := SpecHash(*builtIn)
	if err != nil {
		return modified, false, inUse
	}
	newerBuiltInAvailable = currentHash != baseline
	return modified, newerBuiltInAvailable, inUse
}

// CapabilityListDefinitionStatus holds the compact definition status for a
// catalog list entry (admins only).
type CapabilityListDefinitionStatus struct {
	Valid                 bool   `json:"valid"`
	Modified              bool   `json:"modified"`
	NewerBuiltInAvailable bool   `json:"newerBuiltInAvailable"`
	Message               string `json:"message,omitempty"`
}

// ListDefinitionStatus returns the compact definition status for a catalog
// list entry. It is always set, so the list can show an unmodified but
// invalid definition too.
func ListDefinitionStatus(cap *v1alpha1.AgentCapability) *CapabilityListDefinitionStatus {
	modified, newerBuiltInAvailable, _ := DefinitionStatus(cap)
	cond := apiMeta.FindStatusCondition(cap.Status.Conditions, "Valid")
	ds := &CapabilityListDefinitionStatus{
		Modified:              modified,
		NewerBuiltInAvailable: newerBuiltInAvailable,
	}
	if cond != nil {
		ds.Valid = cond.Status == "True"
		ds.Message = cond.Message
	} else {
		ds.Valid = false
		ds.Message = "no Valid condition"
	}
	return ds
}

// Reset replaces the live AgentCapability's spec with the embedded seed's
// spec, updates the baseline annotation, and clears newerBuiltInAvailable.
// Returns the updated CR or an error. 404-equivalent error for non-seeded ids.
func Reset(ctx context.Context, c client.Client, namespace, id string) (*v1alpha1.AgentCapability, error) {
	builtIn := BuiltInSpec(id)
	if builtIn == nil {
		return nil, fmt.Errorf("capability %q is not a seeded built-in", id)
	}

	key := types.NamespacedName{Namespace: namespace, Name: id}
	var cap v1alpha1.AgentCapability
	if err := c.Get(ctx, key, &cap); err != nil {
		return nil, err
	}

	cap.Spec = *builtIn
	if cap.Annotations == nil {
		cap.Annotations = map[string]string{}
	}
	baselineHash, err := SpecHash(cap.Spec)
	if err != nil {
		return nil, fmt.Errorf("hashing spec: %w", err)
	}
	cap.Annotations[seededSpecHashAnnotation] = baselineHash

	// Validate before writing anything, so a failed reset changes nothing.
	var all v1alpha1.AgentCapabilityList
	if err := c.List(ctx, &all, client.InNamespace(namespace)); err != nil {
		return nil, err
	}
	cond := ValidateCapability(&cap, all.Items)
	if cond.Status == metav1.ConditionFalse {
		return nil, &ResetValidationError{Reason: cond.Reason, Message: cond.Message}
	}

	if err := c.Update(ctx, &cap); err != nil {
		return nil, err
	}
	// Status is a subresource: Update ignores it, so write it separately
	// (after Update, which refreshes cap from the server).
	cap.Status.NewerBuiltInAvailable = false
	cap.Status.SeededHash = SeedHash(id)
	// The built-in just passed validation: record it now, so the response
	// (and the UI) doesn't carry a stale Invalid condition from the edited
	// spec until the controller revalidates.
	cond.ObservedGeneration = cap.Generation
	apiMeta.SetStatusCondition(&cap.Status.Conditions, cond)
	if err := c.Status().Update(ctx, &cap); err != nil {
		return nil, err
	}
	return &cap, nil
}

// ResetValidationError is returned by Reset when the built-in spec fails
// validation against the other capabilities (nothing was written).
type ResetValidationError struct {
	Reason  string
	Message string
}

func (e *ResetValidationError) Error() string { return e.Reason + ": " + e.Message }
