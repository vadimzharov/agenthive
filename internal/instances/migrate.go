package instances

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// MigrateConfigMapRecords moves every pre-CR instance record (a ConfigMap
// "instance-<name>" with spec.json) into an AgentInstance plus its name
// claim (issue #139). Run once at startup, before serving.
//
//   - Same ID and namespace, so nothing in the instance's namespace
//     changes and no pod restarts.
//   - Idempotent: an interrupted run picks up where it stopped. A record
//     is only labelled agenthive.io/migrated once its CR, claim and task
//     output all exist.
//   - The old ConfigMap is kept, labelled, as the downgrade fallback for
//     one release (#142 removes them).
//   - Pre-v0.3.0 records (no namespace) stay as they are: AgentHive
//     doesn't manage them (ErrLegacyInstance).
//
// A record that can't be migrated is logged and skipped, and the run
// returns errMigrationIncomplete, so the rest still work. Any other error
// (the CRD missing, no RBAC) is returned as is.
func (s *Store) MigrateConfigMapRecords(ctx context.Context) error {
	list, err := s.client.CoreV1().ConfigMaps(s.namespace).List(ctx, metav1.ListOptions{
		LabelSelector: managedByLabel + "=" + managedByValue + "," + migratedLabel + "!=true",
	})
	if err != nil {
		return fmt.Errorf("listing ConfigMap records to migrate: %w", err)
	}
	migrated, failed := 0, 0
	for i := range list.Items {
		cm := &list.Items[i]
		if !strings.HasPrefix(cm.Name, "instance-") {
			continue
		}
		spec, err := decodeStoredSpec(cm)
		if err != nil {
			continue // not a store record
		}
		if spec.Namespace == "" {
			log.Printf("store: legacy instance record %q (created before issue #110) is not migrated; migrate it with agentic-migrate-v0.3.md", cm.Name)
			continue
		}
		if err := s.migrateRecord(ctx, *spec); err != nil {
			log.Printf("store: ERROR migrating instance record %q (ID %s) to an AgentInstance: %v -- the instance is hidden until this is fixed and AgentHive restarted", cm.Name, spec.ID, err)
			failed++
			continue
		}
		patch, _ := json.Marshal(map[string]any{"metadata": map[string]any{"labels": map[string]string{migratedLabel: "true"}}})
		if _, err := s.client.CoreV1().ConfigMaps(s.namespace).Patch(ctx, cm.Name, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
			log.Printf("store: ERROR labelling migrated record %q: %v (it will be re-checked on the next start)", cm.Name, err)
			failed++
			continue
		}
		log.Printf("store: migrated instance %q (ID %s) to AgentInstance/%s", spec.Name, spec.ID, spec.ID)
		migrated++
	}
	if migrated > 0 || failed > 0 {
		log.Printf("store: migration to AgentInstance done: %d migrated, %d failed", migrated, failed)
	}
	if failed > 0 {
		return errMigrationIncomplete
	}
	return nil
}

var errMigrationIncomplete = errors.New("some instance records could not be migrated")

// IsMigrationIncomplete reports whether err only means some records were
// skipped (logged individually), so startup can go on.
func IsMigrationIncomplete(err error) bool { return errors.Is(err, errMigrationIncomplete) }

func (s *Store) migrateRecord(ctx context.Context, spec StoredSpec) error {
	if err := s.ensureClaim(ctx, spec); err != nil {
		return err
	}
	u, err := s.crs().Get(ctx, spec.ID, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		if _, err := s.createCR(ctx, spec, ""); err != nil {
			return fmt.Errorf("creating AgentInstance: %w", err)
		}
		u, err = s.crs().Get(ctx, spec.ID, metav1.GetOptions{})
	}
	if err != nil {
		return fmt.Errorf("reading AgentInstance: %w", err)
	}
	cr, err := fromUnstructured(u)
	if err != nil {
		return err
	}
	if cr.Spec.Name != spec.Name {
		return fmt.Errorf("AgentInstance/%s already exists for another name (%q)", spec.ID, cr.Spec.Name)
	}
	if err := s.ownClaim(ctx, spec.Name, cr); err != nil {
		return fmt.Errorf("linking name claim: %w", err)
	}
	if spec.TaskOutput != "" {
		if err := s.writeTaskOutput(ctx, cr, spec.TaskOutput); err != nil {
			return fmt.Errorf("writing task output: %w", err)
		}
	}
	return nil
}

// ensureClaim claims spec.Name for spec.ID, or accepts a claim that
// already names spec.ID (a re-run).
func (s *Store) ensureClaim(ctx context.Context, spec StoredSpec) error {
	err := s.claimName(ctx, spec)
	if !errors.Is(err, ErrAlreadyExists) {
		return err
	}
	claim, gerr := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, nameClaimName(spec.Name), metav1.GetOptions{})
	if gerr != nil {
		return fmt.Errorf("reading name claim: %w", gerr)
	}
	if id := claim.Data[nameClaimIDKey]; id != spec.ID {
		return fmt.Errorf("name %q is already claimed by instance ID %q", spec.Name, id)
	}
	return nil
}
