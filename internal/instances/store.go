package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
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

	// nameClaimPrefix names the ConfigMap that reserves an instance name
	// (see Store). Not "instance-": a legacy record "instance-<name>"
	// for an instance called "name-x" would collide with it.
	nameClaimPrefix = "agenthive-name-"
	nameClaimIDKey  = "id"
	nameClaimLabel  = "agenthive.io/name-claim"

	// taskOutputPrefix names the ConfigMap holding a task-mode
	// instance's captured output, kept out of the CR (issue #139).
	taskOutputPrefix = "agenthive-task-output-"
	taskOutputKey    = "output"
	taskOutputLabel  = "agenthive.io/task-output"

	// migratedLabel marks a pre-CR "instance-<name>" ConfigMap whose
	// record now lives in an AgentInstance. Kept for one release as the
	// downgrade fallback (issue #142 removes them).
	migratedLabel = "agenthive.io/migrated"

	// staleClaimAge is how old a name claim with no AgentInstance must be
	// before Reserve treats it as left over from a Create that died
	// between claiming the name and creating the CR.
	staleClaimAge = time.Minute
)

// agentInstanceGVR is the AgentInstance resource, for the dynamic client.
var agentInstanceGVR = schema.GroupVersionResource{Group: v1alpha1.GroupVersion.Group, Version: v1alpha1.GroupVersion.Version, Resource: "agentinstances"}

// Store persists StoredSpec records as AgentInstance custom resources in
// AgentHive's own namespace (issue #139, docs/design/operator.md) --
// still "the cluster is the database", now with a schema.
//
//   - The CR's name is the instance ID. spec holds the desired state,
//     status what AgentHive records about it (see specToCR).
//   - Names are unique through a name claim: a ConfigMap
//     "agenthive-name-<name>" holding the ID. Creating it is atomic, so
//     of two concurrent Creates for one name exactly one wins. Once the
//     CR exists the claim gets an ownerReference to it, so deleting the CR
//     frees the name even if nothing else cleans up.
//   - A task's captured output lives in "agenthive-task-output-<id>",
//     also owned by the CR.
//
// Records from before CRs (ConfigMaps "instance-<name>") are moved over
// once, at startup, by MigrateConfigMapRecords. Pre-v0.3.0 records (no
// namespace) stay ConfigMaps and keep their names reserved
// (ErrLegacyInstance).
//
// This never stores secret material (see StoredSpec's doc comment).
type Store struct {
	client    kubernetes.Interface
	dyn       dynamic.Interface
	namespace string
}

func NewStore(client kubernetes.Interface, dyn dynamic.Interface, namespace string) *Store {
	return &Store{client: client, dyn: dyn, namespace: namespace}
}

func (s *Store) crs() dynamic.ResourceInterface {
	return s.dyn.Resource(agentInstanceGVR).Namespace(s.namespace)
}

// configMapName is the pre-CR record's name, still read for migration and
// for legacy (pre-v0.3.0) records.
func configMapName(instanceName string) string {
	return "instance-" + instanceName
}

func nameClaimName(instanceName string) string { return nameClaimPrefix + instanceName }
func taskOutputName(id string) string          { return taskOutputPrefix + id }

// ErrLegacyInstance means a store record predates issue #110: it has no
// Namespace, because its namespace was its name. AgentHive no longer
// manages those -- see docs for the migration runbook. The record (and the
// namespace and volumes it points at) is left untouched so it can be
// migrated; List skips it and every by-name operation refuses it.
var loggedLegacyRecords sync.Map

var ErrLegacyInstance = fmt.Errorf("this instance was created by an AgentHive version before namespaces were decoupled from names (issue #110) and is no longer managed -- migrate it, or remove its record manually")

// ---- AgentInstance encode/decode ----

func toUnstructured(cr *v1alpha1.AgentInstance) (*unstructured.Unstructured, error) {
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(cr)
	if err != nil {
		return nil, fmt.Errorf("encoding AgentInstance: %w", err)
	}
	u := &unstructured.Unstructured{Object: m}
	u.SetAPIVersion(v1alpha1.GroupVersion.String())
	u.SetKind("AgentInstance")
	return u, nil
}

func fromUnstructured(u *unstructured.Unstructured) (*v1alpha1.AgentInstance, error) {
	var cr v1alpha1.AgentInstance
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(u.Object, &cr); err != nil {
		return nil, fmt.Errorf("decoding AgentInstance %q: %w", u.GetName(), err)
	}
	return &cr, nil
}

func ownerRefTo(cr *v1alpha1.AgentInstance) metav1.OwnerReference {
	return metav1.OwnerReference{
		APIVersion: v1alpha1.GroupVersion.String(),
		Kind:       "AgentInstance",
		Name:       cr.Name,
		UID:        cr.UID,
	}
}

// ---- Store API ----

// Reserve writes spec as a brand-new record, failing with ErrAlreadyExists
// if the name is taken (by a current or a legacy record).
func (s *Store) Reserve(ctx context.Context, spec StoredSpec) error {
	if legacy, err := s.legacyRecord(ctx, spec.Name); err != nil {
		return err
	} else if legacy {
		return ErrAlreadyExists
	}
	if err := s.claimName(ctx, spec); err != nil {
		return err
	}
	cr, err := s.createCR(ctx, spec)
	if err != nil {
		// Free the name again; this create never happened.
		_ = s.releaseClaim(context.WithoutCancel(ctx), spec.Name, spec.ID)
		return fmt.Errorf("reserving store record for %q: %w", spec.Name, err)
	}
	if err := s.ownClaim(ctx, spec.Name, cr); err != nil {
		// Not fatal: the claim still names this ID, and Delete removes
		// it. Only the GC safety net is missing.
		log.Printf("store: claim for %q not linked to its AgentInstance: %v", spec.Name, err)
	}
	return nil
}

// Save overwrites an existing record. It never creates one: a record that
// vanished (an instance deleted while its Create or Update was still
// running) returns ErrNotFound instead of being resurrected. Records are
// keyed by ID, so a late write for a deleted instance can't land on a
// newer instance that reused its name either.
func (s *Store) Save(ctx context.Context, spec StoredSpec) error {
	u, err := s.crs().Get(ctx, spec.ID, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("fetching existing store record: %w", err)
	}
	existing, err := fromUnstructured(u)
	if err != nil {
		return err
	}
	if existing.Spec.Name != spec.Name || existing.DeletionTimestamp != nil {
		return ErrNotFound
	}
	want := specToCR(spec, s.namespace)
	existing.Labels = mergeLabels(existing.Labels, want.Labels)
	existing.Spec = want.Spec
	existing.Status = mergeStatus(existing.Status, want.Status)
	saved, err := s.writeCR(ctx, existing)
	if err != nil {
		return fmt.Errorf("writing store record for %q: %w", spec.Name, err)
	}
	if spec.TaskOutput != "" {
		if err := s.writeTaskOutput(ctx, saved, spec.TaskOutput); err != nil {
			return fmt.Errorf("writing task output for %q: %w", spec.Name, err)
		}
	}
	return nil
}

// Get returns the record named name. A missing record is a Kubernetes
// NotFound error (callers check apierrors.IsNotFound).
func (s *Store) Get(ctx context.Context, name string) (*StoredSpec, error) {
	cr, err := s.getCR(ctx, name)
	if apierrors.IsNotFound(err) {
		if legacy, lerr := s.legacyRecord(ctx, name); lerr != nil {
			return nil, lerr
		} else if legacy {
			return nil, ErrLegacyInstance
		}
	}
	if err != nil {
		return nil, err
	}
	spec := crToSpec(cr)
	if spec.Mode == "task" {
		out, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, taskOutputName(spec.ID), metav1.GetOptions{})
		if err == nil {
			spec.TaskOutput = out.Data[taskOutputKey]
		} else if !apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("reading task output for %q: %w", name, err)
		}
	}
	return &spec, nil
}

// Delete removes the record and frees its name. A missing record is not
// an error.
func (s *Store) Delete(ctx context.Context, name string) error {
	cr, err := s.getCR(ctx, name)
	if apierrors.IsNotFound(err) {
		// No record; drop a claim left without one, if any.
		return s.releaseClaim(ctx, name, "")
	}
	if err != nil {
		return err
	}
	// Owned objects (claim, task output) would also go through GC, but
	// the name is freed right away so a quick re-create doesn't 409.
	if err := s.crs().Delete(ctx, cr.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &cr.UID}}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if err := s.client.CoreV1().ConfigMaps(s.namespace).Delete(ctx, taskOutputName(cr.Name), metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if err := s.deleteMigratedRecord(ctx, name, cr.Name); err != nil {
		return err
	}
	return s.releaseClaim(ctx, name, cr.Name)
}

// deleteMigratedRecord removes the pre-CR ConfigMap a migrated instance
// came from, so a downgrade can't bring back an instance deleted since.
// Only a record labelled migrated and carrying the same ID is removed.
func (s *Store) deleteMigratedRecord(ctx context.Context, name, id string) error {
	cms := s.client.CoreV1().ConfigMaps(s.namespace)
	cm, err := cms.Get(ctx, configMapName(name), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if cm.Labels[migratedLabel] != "true" {
		return nil
	}
	if spec, err := decodeStoredSpec(cm); err != nil || spec.ID != id {
		return nil
	}
	uid := cm.UID
	err = cms.Delete(ctx, cm.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}})
	if apierrors.IsNotFound(err) || apierrors.IsConflict(err) {
		return nil
	}
	return err
}

// List returns every current record, sorted by name.
func (s *Store) List(ctx context.Context) ([]StoredSpec, error) {
	list, err := s.crs().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	outputs, err := s.client.CoreV1().ConfigMaps(s.namespace).List(ctx, metav1.ListOptions{LabelSelector: taskOutputLabel + "=true"})
	if err != nil {
		return nil, fmt.Errorf("listing task outputs: %w", err)
	}
	outputByID := make(map[string]string, len(outputs.Items))
	for _, cm := range outputs.Items {
		outputByID[cm.Labels[instanceIDLabel]] = cm.Data[taskOutputKey]
	}

	specs := make([]StoredSpec, 0, len(list.Items))
	for i := range list.Items {
		cr, err := fromUnstructured(&list.Items[i])
		if err != nil {
			// A record that doesn't decode shouldn't take the whole list
			// down for every other instance.
			log.Printf("store: skipping %v", err)
			continue
		}
		if cr.DeletionTimestamp != nil {
			continue
		}
		spec := crToSpec(cr)
		spec.TaskOutput = outputByID[spec.ID]
		specs = append(specs, spec)
	}
	sort.Slice(specs, func(i, j int) bool { return specs[i].Name < specs[j].Name })
	return specs, nil
}

// ---- helpers ----

// getCR finds the AgentInstance whose display name is name, by label.
// Returns a NotFound error when there is none.
func (s *Store) getCR(ctx context.Context, name string) (*v1alpha1.AgentInstance, error) {
	list, err := s.crs().List(ctx, metav1.ListOptions{LabelSelector: instanceNameLabel + "=" + name})
	if err != nil {
		return nil, err
	}
	var found []*v1alpha1.AgentInstance
	for i := range list.Items {
		cr, err := fromUnstructured(&list.Items[i])
		if err != nil {
			return nil, err
		}
		if cr.Spec.Name == name && cr.DeletionTimestamp == nil {
			found = append(found, cr)
		}
	}
	switch len(found) {
	case 0:
		return nil, apierrors.NewNotFound(agentInstanceGVR.GroupResource(), name)
	case 1:
		return found[0], nil
	default:
		return nil, fmt.Errorf("%d AgentInstance objects are named %q -- remove the extra ones", len(found), name)
	}
}

// createCR creates spec's AgentInstance and writes its status. The API
// server drops status on create (it's a subresource), so that's a second
// write.
func (s *Store) createCR(ctx context.Context, spec StoredSpec) (*v1alpha1.AgentInstance, error) {
	want := specToCR(spec, s.namespace)
	u, err := toUnstructured(want)
	if err != nil {
		return nil, err
	}
	created, err := s.crs().Create(ctx, u, metav1.CreateOptions{})
	if err != nil {
		return nil, err
	}
	cr, err := fromUnstructured(created)
	if err != nil {
		return nil, err
	}
	cr.Status = want.Status
	if cr, err = s.updateStatus(ctx, cr); err != nil {
		// Roll the CR back: a record without its status (provisioning
		// flag, timestamps) shouldn't stay behind.
		_ = s.crs().Delete(context.WithoutCancel(ctx), want.Name, metav1.DeleteOptions{})
		return nil, err
	}
	return cr, nil
}

// writeCR writes cr's spec and labels, then its status.
func (s *Store) writeCR(ctx context.Context, cr *v1alpha1.AgentInstance) (*v1alpha1.AgentInstance, error) {
	status := cr.Status
	u, err := toUnstructured(cr)
	if err != nil {
		return nil, err
	}
	updated, err := s.crs().Update(ctx, u, metav1.UpdateOptions{})
	if err != nil {
		return nil, err
	}
	out, err := fromUnstructured(updated)
	if err != nil {
		return nil, err
	}
	out.Status = status
	return s.updateStatus(ctx, out)
}

func (s *Store) updateStatus(ctx context.Context, cr *v1alpha1.AgentInstance) (*v1alpha1.AgentInstance, error) {
	u, err := toUnstructured(cr)
	if err != nil {
		return nil, err
	}
	updated, err := s.crs().UpdateStatus(ctx, u, metav1.UpdateOptions{})
	if err != nil {
		return nil, fmt.Errorf("writing AgentInstance status: %w", err)
	}
	return fromUnstructured(updated)
}

// mergeStatus keeps the parts of status the Store doesn't own (conditions,
// phase, observedGeneration -- the controller's, from #140) and replaces
// the rest.
func mergeStatus(existing, want v1alpha1.AgentInstanceStatus) v1alpha1.AgentInstanceStatus {
	want.Conditions = existing.Conditions
	want.Phase = existing.Phase
	want.Message = existing.Message
	want.ObservedGeneration = existing.ObservedGeneration
	if want.CreatedAt == nil {
		want.CreatedAt = existing.CreatedAt
	}
	return want
}

func mergeLabels(existing, want map[string]string) map[string]string {
	out := make(map[string]string, len(existing)+len(want))
	for k, v := range existing {
		out[k] = v
	}
	for k, v := range want {
		out[k] = v
	}
	return out
}

// claimName atomically reserves spec.Name for spec.ID. An existing claim
// whose AgentInstance doesn't exist and that's older than staleClaimAge is
// left over from an interrupted Create, and is replaced.
func (s *Store) claimName(ctx context.Context, spec StoredSpec) error {
	labels := recordLabels(spec)
	labels[nameClaimLabel] = "true"
	claim := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: nameClaimName(spec.Name), Namespace: s.namespace, Labels: labels},
		Data:       map[string]string{nameClaimIDKey: spec.ID},
	}
	for attempt := 0; attempt < 2; attempt++ {
		_, err := s.client.CoreV1().ConfigMaps(s.namespace).Create(ctx, claim, metav1.CreateOptions{})
		if err == nil {
			return nil
		}
		if !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("claiming name %q: %w", spec.Name, err)
		}
		existing, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, claim.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue // released meanwhile; try again
		}
		if err != nil {
			return fmt.Errorf("checking name claim %q: %w", spec.Name, err)
		}
		stale, err := s.claimIsStale(ctx, existing)
		if err != nil {
			return err
		}
		if !stale {
			return ErrAlreadyExists
		}
		log.Printf("store: name %q: removing a stale claim for ID %q (its create never finished)", spec.Name, existing.Data[nameClaimIDKey])
		uid := existing.UID
		if err := s.client.CoreV1().ConfigMaps(s.namespace).Delete(ctx, existing.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}}); err != nil && !apierrors.IsNotFound(err) && !apierrors.IsConflict(err) {
			return fmt.Errorf("removing stale name claim %q: %w", spec.Name, err)
		}
	}
	return ErrAlreadyExists
}

// claimIsStale reports whether claim points at no AgentInstance and is old
// enough that its create can't still be running. A claim with no creation
// time (only fake clients do that) counts as fresh.
func (s *Store) claimIsStale(ctx context.Context, claim *corev1.ConfigMap) (bool, error) {
	if len(claim.OwnerReferences) > 0 {
		return false, nil // linked: the CR existed; GC removes it with the CR
	}
	if ts := claim.CreationTimestamp; ts.IsZero() || time.Since(ts.Time) < staleClaimAge {
		return false, nil
	}
	id := claim.Data[nameClaimIDKey]
	if id != "" {
		_, err := s.crs().Get(ctx, id, metav1.GetOptions{})
		if err == nil {
			return false, nil
		}
		if !apierrors.IsNotFound(err) {
			return false, fmt.Errorf("checking AgentInstance %q for name claim %q: %w", id, claim.Name, err)
		}
	}
	return true, nil
}

// ownClaim links name's claim to cr, so GC frees the name with the CR.
func (s *Store) ownClaim(ctx context.Context, name string, cr *v1alpha1.AgentInstance) error {
	patch, err := json.Marshal(map[string]any{
		"metadata": map[string]any{"ownerReferences": []metav1.OwnerReference{ownerRefTo(cr)}},
	})
	if err != nil {
		return err
	}
	_, err = s.client.CoreV1().ConfigMaps(s.namespace).Patch(ctx, nameClaimName(name), types.MergePatchType, patch, metav1.PatchOptions{})
	return err
}

// releaseClaim deletes name's claim if it belongs to id (any claim when id
// is empty and no AgentInstance exists for it).
func (s *Store) releaseClaim(ctx context.Context, name, id string) error {
	claims := s.client.CoreV1().ConfigMaps(s.namespace)
	claim, err := claims.Get(ctx, nameClaimName(name), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	claimID := claim.Data[nameClaimIDKey]
	if id != "" && claimID != id {
		return nil // the name now belongs to another instance
	}
	if id == "" && claimID != "" {
		if _, err := s.crs().Get(ctx, claimID, metav1.GetOptions{}); err == nil {
			return nil
		} else if !apierrors.IsNotFound(err) {
			return err
		}
	}
	uid := claim.UID
	err = claims.Delete(ctx, claim.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}})
	if apierrors.IsNotFound(err) || apierrors.IsConflict(err) {
		return nil
	}
	return err
}

func (s *Store) writeTaskOutput(ctx context.Context, cr *v1alpha1.AgentInstance, output string) error {
	spec := crToSpec(cr)
	labels := recordLabels(spec)
	labels[taskOutputLabel] = "true"
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:            taskOutputName(cr.Name),
			Namespace:       s.namespace,
			Labels:          labels,
			OwnerReferences: []metav1.OwnerReference{ownerRefTo(cr)},
		},
		Data: map[string]string{taskOutputKey: output},
	}
	return upsert(ctx, func() error {
		_, err := s.client.CoreV1().ConfigMaps(s.namespace).Create(ctx, cm, metav1.CreateOptions{})
		return err
	}, func() error {
		_, err := s.client.CoreV1().ConfigMaps(s.namespace).Update(ctx, cm, metav1.UpdateOptions{})
		return err
	})
}

// legacyRecord reports whether name is held by a pre-v0.3.0 ConfigMap
// record (no namespace), which AgentHive no longer manages but whose name
// stays taken until it's migrated or removed.
func (s *Store) legacyRecord(ctx context.Context, name string) (bool, error) {
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, configMapName(name), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("checking for a legacy record %q: %w", name, err)
	}
	spec, err := decodeStoredSpec(cm)
	if err != nil {
		return false, nil // not a store record
	}
	return spec.Namespace == "", nil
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
