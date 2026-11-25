package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

// MigrateCapabilitiesMap adds spec.capabilities to every CR that doesn't
// have one yet, building the map from the flat fields. It keeps the flat
// fields for backward compatibility (dual-write).
//
// For a CR that was in sync before the migration (observedGeneration ==
// generation, observedRequest == request annotation, no reconcileError,
// not provisioning), the migration advances status.observedGeneration to
// the new generation so the controller's skip condition still holds.
//
// It is idempotent: CRs that already have spec.capabilities are skipped.
func (s *Store) MigrateCapabilitiesMap(ctx context.Context) error {
	list, err := s.crs().List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("listing instances for capabilities migration: %w", err)
	}

	var migrated, synced int
	for i := range list.Items {
		cr, err := fromUnstructured(&list.Items[i])
		if err != nil {
			log.Printf("store: migration: could not decode CR %q: %v", list.Items[i].GetName(), err)
			continue
		}
		if cr.Spec.Capabilities != nil {
			continue
		}

		spec := crToSpec(cr)
		capMap := buildCapabilitiesMap(&spec)
		if capMap == nil {
			capMap = map[string]json.RawMessage{}
		}

		wasSync := !cr.Status.Provisioning &&
			cr.Generation == cr.Status.ObservedGeneration &&
			cr.Annotations[requestAnnotation] == cr.Status.ObservedRequest &&
			cr.Status.ReconcileError == ""

		patch, err := json.Marshal([]map[string]any{{"op": "add", "path": "/spec/capabilities", "value": capMap}})
		if err != nil {
			return fmt.Errorf("marshalling capabilities migration patch for %q: %w", cr.Spec.Name, err)
		}
		migratedCR, err := s.crs().Patch(ctx, cr.Name, types.JSONPatchType, patch, metav1.PatchOptions{})
		if err != nil {
			return fmt.Errorf("patching capabilities map for %q: %w", cr.Spec.Name, err)
		}
		migrated++

		if wasSync {
			if err := s.UpdateStatus(ctx, cr.Name, func(st *v1alpha1.AgentInstanceStatus) {
				st.ObservedGeneration = migratedCR.GetGeneration()
			}); err != nil {
				return fmt.Errorf("updating observed generation for migrated instance %q: %w", cr.Spec.Name, err)
			}
			synced++
		}
	}
	log.Printf("store: capabilities migration complete: %d instances scanned, %d migrated, %d kept in sync", len(list.Items), migrated, synced)
	return nil
}
