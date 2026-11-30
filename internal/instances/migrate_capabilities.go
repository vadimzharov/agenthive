package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

// MigrateCapabilitiesMap adds spec.capabilities to every CR that doesn't
// have one yet, building the map from the compatibility flat fields.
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
		name := list.Items[i].GetName()
		var migratedCR *unstructured.Unstructured
		var wasSync bool
		var recordName string
		for attempt := 0; attempt < 5; attempt++ {
			current, getErr := s.crs().Get(ctx, name, metav1.GetOptions{})
			if getErr != nil {
				return fmt.Errorf("reading instance %q for capabilities migration: %w", name, getErr)
			}
			cr, decodeErr := fromUnstructured(current)
			if decodeErr != nil {
				return fmt.Errorf("decoding instance %q for capabilities migration: %w", name, decodeErr)
			}
			if cr.Spec.Capabilities != nil {
				break
			}
			recordName = cr.Spec.Name

			spec := crToSpec(cr)
			capMap := buildCapabilitiesMap(&spec)
			if capMap == nil {
				capMap = map[string]json.RawMessage{}
			}

			wasSync = !cr.Status.Provisioning &&
				cr.Generation == cr.Status.ObservedGeneration &&
				cr.Annotations[requestAnnotation] == cr.Status.ObservedRequest &&
				cr.Status.ReconcileError == ""

			operations := []map[string]any{}
			if current.GetResourceVersion() != "" {
				operations = append(operations, map[string]any{"op": "test", "path": "/metadata/resourceVersion", "value": current.GetResourceVersion()})
			}
			operations = append(operations, map[string]any{"op": "add", "path": "/spec/capabilities", "value": capMap})
			patch, marshalErr := json.Marshal(operations)
			if marshalErr != nil {
				return fmt.Errorf("marshalling capabilities migration patch for %q: %w", cr.Spec.Name, marshalErr)
			}
			migratedCR, err = s.crs().Patch(ctx, cr.Name, types.JSONPatchType, patch, metav1.PatchOptions{})
			if err == nil {
				break
			}
			if attempt == 4 {
				return fmt.Errorf("patching capabilities map for %q after retries: %w", cr.Spec.Name, err)
			}
		}
		if migratedCR == nil { // A concurrent writer completed the migration.
			continue
		}
		migrated++

		if wasSync {
			if err := s.UpdateStatus(ctx, name, func(st *v1alpha1.AgentInstanceStatus) {
				st.ObservedGeneration = migratedCR.GetGeneration()
			}); err != nil {
				return fmt.Errorf("updating observed generation for migrated instance %q: %w", recordName, err)
			}
			synced++
		}
	}
	log.Printf("store: capabilities migration complete: %d instances scanned, %d migrated, %d kept in sync", len(list.Items), migrated, synced)
	return nil
}
