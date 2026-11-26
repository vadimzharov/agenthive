package capabilityseeds

import (
	"context"
	"fmt"
	"slices"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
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
	liveHash, err := specHash(cap.Spec)
	if err != nil {
		return false, false, inUse
	}
	modified = liveHash != baseline
	if !modified {
		return false, false, inUse
	}
	// Check whether the current seed's spec hash differs from the baseline.
	currentHash, err := specHash(*BuiltInSpec(cap.Name))
	if err != nil {
		return modified, false, inUse
	}
	newerBuiltInAvailable = currentHash != baseline
	return modified, newerBuiltInAvailable, inUse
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
	baselineHash, err := specHash(cap.Spec)
	if err != nil {
		return nil, fmt.Errorf("hashing spec: %w", err)
	}
	cap.Annotations[seededSpecHashAnnotation] = baselineHash
	cap.Status.NewerBuiltInAvailable = false
	cap.Status.SeededHash = SeedHash(id)

	if err := c.Update(ctx, &cap); err != nil {
		return nil, err
	}
	return &cap, nil
}
