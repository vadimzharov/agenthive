package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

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

func (s *Store) Save(ctx context.Context, spec StoredSpec) error {
	data, err := json.Marshal(spec)
	if err != nil {
		return fmt.Errorf("encoding stored spec: %w", err)
	}

	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      configMapName(spec.Name),
			Namespace: s.namespace,
			Labels: map[string]string{
				managedByLabel:    managedByValue,
				instanceNameLabel: spec.Name,
			},
		},
		Data: map[string]string{storeConfigMapKind: string(data)},
	}

	_, err = s.client.CoreV1().ConfigMaps(s.namespace).Create(ctx, cm, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		existing, getErr := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, cm.Name, metav1.GetOptions{})
		if getErr != nil {
			return fmt.Errorf("fetching existing store record: %w", getErr)
		}
		existing.Data = cm.Data
		_, err = s.client.CoreV1().ConfigMaps(s.namespace).Update(ctx, existing, metav1.UpdateOptions{})
	}
	if err != nil {
		return fmt.Errorf("writing store record for %q: %w", spec.Name, err)
	}
	return nil
}

func (s *Store) Get(ctx context.Context, name string) (*StoredSpec, error) {
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, configMapName(name), metav1.GetOptions{})
	if err != nil {
		return nil, err // callers check apierrors.IsNotFound
	}
	return decodeStoredSpec(cm)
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
