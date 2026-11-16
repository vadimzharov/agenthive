package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"sync"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// managedByLabel/managedByValue mark every object AgentHive owns
// (store records here, plus namespaces/quotas/secrets in provisioner.go) --
// both so `kubectl get ns -l app.kubernetes.io/managed-by=agenthive`
// gives a human an honest inventory, and so AgentHive's own ClusterRole
// can in principle be scoped down further later (e.g. a validating policy
// that only lets it touch objects carrying this label).
const (
	managedByLabel     = "app.kubernetes.io/managed-by"
	managedByValue     = "agenthive"
	instanceNameLabel  = "agenthive.io/instance"
	instanceIDLabel    = "agenthive.io/instance-id"
	storeConfigMapKind = "spec.json"
)

// Store persists StoredSpec records as ConfigMaps in AgentHive's own
// namespace -- "the cluster is the database": no separate DB dependency to
// run/back up, every record is kubectl-describable, and an etcd backup
// already covers it. One ConfigMap per instance, named
// "instance-<name>", holding the JSON-encoded StoredSpec under the
// "spec.json" key.
//
// This never stores secret material (see StoredSpec's doc comment) --
// Provisioner is responsible for keeping that out of what it passes here.
type Store struct {
	client    kubernetes.Interface
	namespace string
}

func NewStore(client kubernetes.Interface, namespace string) *Store {
	return &Store{client: client, namespace: namespace}
}

func configMapName(instanceName string) string {
	return "instance-" + instanceName
}

// ErrLegacyInstance means a store record predates issue #110: it has no
// Namespace, because its namespace was its name. AgentHive no longer
// manages those -- see docs for the migration runbook. The record (and the
// namespace and volumes it points at) is left untouched so it can be
// migrated; List skips it and every by-name operation refuses it.
var loggedLegacyRecords sync.Map

var ErrLegacyInstance = fmt.Errorf("this instance was created by an AgentHive version before namespaces were decoupled from names (issue #110) and is no longer managed -- migrate it, or remove its record manually")

func (s *Store) configMap(spec StoredSpec) (*corev1.ConfigMap, error) {
	data, err := json.Marshal(spec)
	if err != nil {
		return nil, fmt.Errorf("encoding stored spec: %w", err)
	}
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      configMapName(spec.Name),
			Namespace: s.namespace,
			Labels: map[string]string{
				managedByLabel:    managedByValue,
				instanceNameLabel: spec.Name,
				instanceIDLabel:   spec.ID,
			},
		},
		Data: map[string]string{storeConfigMapKind: string(data)},
	}, nil
}

// Reserve writes spec as a brand-new record, failing with ErrAlreadyExists
// if any record (current or legacy) already has this name. The ConfigMap
// create is atomic, so of two concurrent Creates for the same name exactly
// one wins -- this is what makes names unique now that namespaces no
// longer collide on their own (issue #110).
func (s *Store) Reserve(ctx context.Context, spec StoredSpec) error {
	cm, err := s.configMap(spec)
	if err != nil {
		return err
	}
	_, err = s.client.CoreV1().ConfigMaps(s.namespace).Create(ctx, cm, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		return ErrAlreadyExists
	}
	if err != nil {
		return fmt.Errorf("reserving store record for %q: %w", spec.Name, err)
	}
	return nil
}

// Save overwrites an existing record. It never creates one: a record that
// vanished (an instance deleted while its Create or Update was still
// running) returns ErrNotFound instead of being resurrected. It also
// refuses to overwrite a record that now belongs to a different instance
// ID (deleted and re-created under the same name in the meantime).
func (s *Store) Save(ctx context.Context, spec StoredSpec) error {
	cm, err := s.configMap(spec)
	if err != nil {
		return err
	}
	existing, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, cm.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("fetching existing store record: %w", err)
	}
	if existing.Labels[instanceIDLabel] != spec.ID {
		return ErrNotFound
	}
	existing.Data = cm.Data
	existing.Labels = cm.Labels
	if _, err := s.client.CoreV1().ConfigMaps(s.namespace).Update(ctx, existing, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("writing store record for %q: %w", spec.Name, err)
	}
	return nil
}

func (s *Store) Get(ctx context.Context, name string) (*StoredSpec, error) {
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, configMapName(name), metav1.GetOptions{})
	if err != nil {
		return nil, err // callers check apierrors.IsNotFound
	}
	spec, err := decodeStoredSpec(cm)
	if err != nil {
		return nil, err
	}
	if spec.Namespace == "" {
		return nil, ErrLegacyInstance
	}
	return spec, nil
}

func (s *Store) Delete(ctx context.Context, name string) error {
	err := s.client.CoreV1().ConfigMaps(s.namespace).Delete(ctx, configMapName(name), metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

func (s *Store) List(ctx context.Context) ([]StoredSpec, error) {
	list, err := s.client.CoreV1().ConfigMaps(s.namespace).List(ctx, metav1.ListOptions{
		LabelSelector: managedByLabel + "=" + managedByValue,
	})
	if err != nil {
		return nil, err
	}

	specs := make([]StoredSpec, 0, len(list.Items))
	for i := range list.Items {
		spec, err := decodeStoredSpec(&list.Items[i])
		if err != nil {
			// A corrupt/manually-edited record shouldn't take the whole
			// list down for every other instance.
			continue
		}
		if spec.Namespace == "" {
			// Pre-#110 record -- see ErrLegacyInstance. Logged once per
			// record per process, not on every (frequent) List.
			if _, seen := loggedLegacyRecords.LoadOrStore(list.Items[i].Name, true); !seen {
				log.Printf("store: skipping legacy instance record %q (created before issue #110; migrate it)", list.Items[i].Name)
			}
			continue
		}
		specs = append(specs, *spec)
	}
	sort.Slice(specs, func(i, j int) bool { return specs[i].Name < specs[j].Name })
	return specs, nil
}

func decodeStoredSpec(cm *corev1.ConfigMap) (*StoredSpec, error) {
	raw, ok := cm.Data[storeConfigMapKind]
	if !ok {
		return nil, fmt.Errorf("store record %q missing %q key", cm.Name, storeConfigMapKind)
	}
	var spec StoredSpec
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return nil, fmt.Errorf("decoding store record %q: %w", cm.Name, err)
	}
	return &spec, nil
}
