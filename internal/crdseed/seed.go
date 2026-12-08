// Package crdseed contains the common startup reconciliation for embedded
// Kubernetes custom-resource seeds.
package crdseed

import (
	"context"
	"encoding/json"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const SeededSpecHashAnnotation = "agenthive.io/seeded-spec-hash"
const SeededSpecHashSourceAnnotation = "agenthive.io/seeded-spec-hash-source"

// Accessors describes the kind-specific spec and status fields used by SeedOne.
type Accessors[T client.Object] struct {
	SpecHash func(T) (string, error)
	// SpecWriteHash detects actual spec writes even when SpecHash intentionally
	// omits user-overridable fields from the seeded/edit baseline.
	SpecWriteHash func(T) (string, error)
	// NewerOnSeedDrift opts a kind into comparing the live spec projection
	// when only seed content changes. Existing kinds retain baseline behavior.
	NewerOnSeedDrift           bool
	SpecValue                  func(T) any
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
		annotations[SeededSpecHashSourceAnnotation] = "live"
		desired.SetAnnotations(annotations)
		if err := c.Create(ctx, desired); err != nil {
			return err
		}
		return updateStoredState(ctx, c, desired, key, seedHash, baselineSpecHash, a, "", true)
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
	markedLive := annotations[SeededSpecHashSourceAnnotation] == "live"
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
	if !markedLive && baseline == baselineSpecHash && isPureSubset(existing, desired, a) {
		return updateToDesired(ctx, c, existing, desired, key, seedHash, baselineSpecHash, a)
	}
	// An admin edit: keep it. A newer built-in is available when the current
	// seed differs from the recorded seed and the live spec differs from the
	// current seed projection. This also covers fields excluded from the edit
	// hash (for example a version pin) without confusing them with a pin.
	newer := baseline != baselineSpecHash
	if a.NewerOnSeedDrift {
		newer = newer || (a.SeedHash(existing) != seedHash && liveHash != projectedHash)
	}
	return setNewerStatus(ctx, c, existing, a, newer)
}

func isPureSubset[T client.Object](live, desired T, a Accessors[T]) bool {
	var ls, ds any
	if json.Unmarshal(mustJSON(a.SpecValue(live)), &ls) != nil || json.Unmarshal(mustJSON(a.SpecValue(desired)), &ds) != nil {
		return false
	}
	return subset(ls, ds)
}
func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }
func subset(live, desired any) bool {
	lm, lok := live.(map[string]any)
	dm, dok := desired.(map[string]any)
	if lok && dok {
		for k, v := range lm {
			dv, ok := dm[k]
			if !ok || !subset(v, dv) {
				return false
			}
		}
		return true
	}
	la, lok := live.([]any)
	da, dok := desired.([]any)
	if lok && dok {
		if len(la) != len(da) {
			return false
		}
		for i := range la {
			if !subset(la[i], da[i]) {
				return false
			}
		}
		return true
	}
	return fmt.Sprint(live) == fmt.Sprint(desired)
}

func updateToDesired[T client.Object](ctx context.Context, c client.Client, existing, desired T, key types.NamespacedName, seedHash, baseline string, a Accessors[T]) error {
	oldHash, err := writeHash(existing, a)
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
	annotations[SeededSpecHashSourceAnnotation] = "live"
	existing.SetAnnotations(annotations)
	newHash, err := writeHash(existing, a)
	if err != nil {
		return err
	}
	specChanged := oldHash != newHash
	if specChanged || oldBaseline != baseline {
		if err := c.Update(ctx, existing); err != nil {
			return err
		}
	}
	return updateStoredState(ctx, c, existing, key, seedHash, baseline, a, oldHash, specChanged)
}

func updateStoredState[T client.Object](ctx context.Context, c client.Client, prototype T, key types.NamespacedName, seedHash, baseline string, a Accessors[T], oldHash string, specChanged bool) error {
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
	oldSource := annotations[SeededSpecHashSourceAnnotation]
	annotations[SeededSpecHashAnnotation] = liveHash
	annotations[SeededSpecHashSourceAnnotation] = "live"
	obj.SetAnnotations(annotations)
	writeLiveHash, err := writeHash(obj, a)
	if err != nil {
		return err
	}
	specChanged = oldHash != writeLiveHash
	statusChanged := a.SeedHash(obj) != seedHash || a.Newer(obj) || specChanged
	if oldLiveHash != liveHash || oldSource != "live" {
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

func writeHash[T client.Object](obj T, a Accessors[T]) (string, error) {
	if a.SpecWriteHash != nil {
		return a.SpecWriteHash(obj)
	}
	return a.SpecHash(obj)
}

func setNewerStatus[T client.Object](ctx context.Context, c client.Client, obj T, a Accessors[T], newer bool) error {
	if a.Newer(obj) == newer {
		return nil
	}
	a.SetNewer(obj, newer)
	return c.Status().Update(ctx, obj)
}
