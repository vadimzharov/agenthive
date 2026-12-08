// Package crdseed contains the common startup reconciliation for embedded
// Kubernetes custom-resource seeds.
package crdseed

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const SeededSpecHashAnnotation = "agenthive.io/seeded-spec-hash"

// Accessors describes the kind-specific spec and status fields used by SeedOne.
type Accessors[T client.Object] struct {
	SpecHash                   func(T) (string, error)
	SetSpec                    func(object, desired T)
	SeedHash                   func(T) string
	SetSeedHash                func(T, string)
	Newer                      func(T) bool
	SetNewer                   func(T, bool)
	IncrementBuiltInGeneration func(T)
}

// SeedOne creates or reconciles one embedded seed. The stored baseline is the
// hash returned by the API server, so schema-pruned fields are recognized and
// restored on the next startup.
func SeedOne[T client.Object](ctx context.Context, c client.Client, desired T, seedHash string, a Accessors[T]) error {
	baselineSpecHash, err := a.SpecHash(desired)
	if err != nil {
		return fmt.Errorf("hashing embedded spec: %w", err)
	}
	key := types.NamespacedName{Namespace: desired.GetNamespace(), Name: desired.GetName()}
	existing := desired.DeepCopyObject().(T)
	err = c.Get(ctx, key, existing)
	if apierrors.IsNotFound(err) {
		annotations := desired.GetAnnotations()
		if annotations == nil {
			annotations = map[string]string{}
		}
		annotations[SeededSpecHashAnnotation] = baselineSpecHash
		desired.SetAnnotations(annotations)
		if err := c.Create(ctx, desired); err != nil {
			return err
		}
		return updateStoredState(ctx, c, desired, key, seedHash, baselineSpecHash, a, true)
	}
	if err != nil {
		return err
	}
	if !existing.GetDeletionTimestamp().IsZero() {
		return nil
	}

	liveHash, err := a.SpecHash(existing)
	if err != nil {
		return fmt.Errorf("hashing existing spec: %w", err)
	}
	annotations := existing.GetAnnotations()
	baseline := annotations[SeededSpecHashAnnotation]
	if baseline == "" && a.SeedHash(existing) == seedHash {
		baseline = baselineSpecHash
	}

	if baseline != "" && liveHash == baseline {
		return updateToDesired(ctx, c, existing, desired, key, seedHash, baselineSpecHash, a)
	}

	// Ask the API server which fields from the embedded spec survive its
	// structural schema. A failed/unsupported dry run must never overwrite an
	// object whose live spec could not be compared safely.
	projected := existing.DeepCopyObject().(T)
	a.SetSpec(projected, desired)
	if err := c.Update(ctx, projected, &client.UpdateOptions{DryRun: []string{metav1.DryRunAll}}); err != nil {
		ctrl.LoggerFrom(ctx).Error(err, "could not compare seeded object with API-server projection; preserving live object", "name", key.Name, "namespace", key.Namespace)
		return nil
	}
	projectedHash, err := a.SpecHash(projected)
	if err != nil {
		return fmt.Errorf("hashing API-server projection: %w", err)
	}
	if liveHash == projectedHash {
		return updateToDesired(ctx, c, existing, desired, key, seedHash, baselineSpecHash, a)
	}
	return setNewerStatus(ctx, c, existing, a, baseline != baselineSpecHash && liveHash != projectedHash)
}

func updateToDesired[T client.Object](ctx context.Context, c client.Client, existing, desired T, key types.NamespacedName, seedHash, baseline string, a Accessors[T]) error {
	oldHash, err := a.SpecHash(existing)
	if err != nil {
		return err
	}
	annotations := existing.GetAnnotations()
	oldBaseline := annotations[SeededSpecHashAnnotation]
	a.SetSpec(existing, desired)
	if annotations == nil {
		annotations = map[string]string{}
	}
	annotations[SeededSpecHashAnnotation] = baseline
	existing.SetAnnotations(annotations)
	newHash, err := a.SpecHash(existing)
	if err != nil {
		return err
	}
	specChanged := oldHash != newHash
	if specChanged || oldBaseline != baseline {
		if err := c.Update(ctx, existing); err != nil {
			return err
		}
	}
	return updateStoredState(ctx, c, existing, key, seedHash, baseline, a, specChanged)
}

func updateStoredState[T client.Object](ctx context.Context, c client.Client, prototype T, key types.NamespacedName, seedHash, baseline string, a Accessors[T], specChanged bool) error {
	obj := prototype.DeepCopyObject().(T)
	if err := c.Get(ctx, key, obj); err != nil {
		return fmt.Errorf("reading seeded object %s/%s after write: %w", key.Namespace, key.Name, err)
	}
	liveHash, err := a.SpecHash(obj)
	if err != nil {
		return err
	}
	annotations := obj.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	oldLiveHash := annotations[SeededSpecHashAnnotation]
	annotations[SeededSpecHashAnnotation] = liveHash
	obj.SetAnnotations(annotations)
	statusChanged := a.SeedHash(obj) != seedHash || a.Newer(obj) || specChanged
	if oldLiveHash != liveHash {
		if err := c.Update(ctx, obj); err != nil {
			return err
		}
		if err := c.Get(ctx, key, obj); err != nil {
			return err
		}
	}
	if statusChanged {
		if specChanged {
			a.IncrementBuiltInGeneration(obj)
		}
		a.SetSeedHash(obj, seedHash)
		a.SetNewer(obj, false)
		return c.Status().Update(ctx, obj)
	}
	return nil
}

func setNewerStatus[T client.Object](ctx context.Context, c client.Client, obj T, a Accessors[T], newer bool) error {
	if a.Newer(obj) == newer {
		return nil
	}
	a.SetNewer(obj, newer)
	return c.Status().Update(ctx, obj)
}
