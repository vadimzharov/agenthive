package instances

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// RemoveConfigMapRecords deletes the pre-CR instance records, ConfigMaps
// "instance-<name>" with spec.json, that v0.4.0 migrated to AgentInstance
// and kept, labelled agenthive.io/migrated, as the downgrade fallback for
// one release (issue #142). Run once at startup, before serving.
//
// This version can no longer migrate a record (issue #139's
// MigrateConfigMapRecords is gone). So if any record was never migrated
// -- AgentHive v0.3.x or older upgraded straight past v0.4.0, or a
// pre-v0.3.0 record (no namespace) that was never migrated with
// agentic-migrate-v0.3.md -- it returns an error naming them, before
// deleting anything, and startup stops. Those instances would otherwise
// silently disappear from the API and their names would be free to
// reuse.
func (s *Store) RemoveConfigMapRecords(ctx context.Context) error {
	cms := s.client.CoreV1().ConfigMaps(s.namespace)
	list, err := cms.List(ctx, metav1.ListOptions{LabelSelector: managedByLabel + "=" + managedByValue})
	if err != nil {
		return fmt.Errorf("listing old instance records: %w", err)
	}
	var migrated, notMigrated, preV03 []string
	uids := map[string]*types.UID{}
	for i := range list.Items {
		cm := &list.Items[i]
		if !strings.HasPrefix(cm.Name, oldRecordPrefix) {
			continue
		}
		spec, err := decodeStoredSpec(cm)
		if err != nil {
			continue // not a store record
		}
		switch {
		case cm.Labels[migratedLabel] == "true":
			migrated = append(migrated, cm.Name)
			uid := cm.UID
			uids[cm.Name] = &uid
		case spec.Namespace == "":
			preV03 = append(preV03, cm.Name)
		default:
			notMigrated = append(notMigrated, cm.Name)
		}
	}
	if len(notMigrated) > 0 || len(preV03) > 0 {
		sort.Strings(notMigrated)
		sort.Strings(preV03)
		var b strings.Builder
		b.WriteString("found instance records in namespace " + s.namespace + " that were never migrated to AgentInstance, and this version can't migrate them. Nothing was changed.")
		if len(notMigrated) > 0 {
			fmt.Fprintf(&b, " Not migrated: %s -- install AgentHive v0.4.0 first (it migrates them on startup), then upgrade to this version.", strings.Join(notMigrated, ", "))
		}
		if len(preV03) > 0 {
			fmt.Fprintf(&b, " Created before v0.3.0 and never migrated: %s -- migrate them with agentic-migrate-v0.3.md on v0.3.x, or delete these ConfigMaps if the instances are gone.", strings.Join(preV03, ", "))
		}
		return fmt.Errorf("%s", b.String())
	}
	sort.Strings(migrated)
	for _, name := range migrated {
		err := cms.Delete(ctx, name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: uids[name]}})
		if err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("deleting old instance record %q: %w", name, err)
		}
		log.Printf("store: deleted old instance record %q (migrated to AgentInstance in v0.4.0)", name)
	}
	return nil
}
