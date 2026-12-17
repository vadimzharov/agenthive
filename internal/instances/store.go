package instances

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/rand"
	"sort"
	"strings"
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
	"k8s.io/client-go/util/retry"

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
	ownerLabel         = "agenthive.io/owner"
	storeConfigMapKind = "spec.json"

	// nameClaimPrefix names the ConfigMap that reserves an instance name
	// (see Store). Not "instance-": a legacy record "instance-<name>"
	// for an instance called "name-x" would collide with it.
	nameClaimPrefix = "agenthive-name-"
	nameClaimIDKey  = "id"
	nameClaimLabel  = "agenthive.io/name-claim"

	// taskOutputPrefix names the ConfigMap holding a task-mode
	// instance's captured output, kept out of the CR (issue #139).
	taskOutputPrefix    = "agenthive-task-output-"
	taskOutputKey       = "output"
	taskOutputLabel     = "agenthive.io/task-output"
	taskHandoffPrefix   = "agenthive-task-handoff-"
	taskHandoffLabel    = "agenthive.io/task-handoff"
	taskHandoffRunLabel = "agenthive.io/task-handoff-run"

	// oldRecordPrefix/migratedLabel: a pre-CR record was a ConfigMap
	// "instance-<name>"; v0.4.0 migrated each to an AgentInstance and
	// labelled the ConfigMap migrated. RemoveConfigMapRecords deletes
	// them (issue #142).
	oldRecordPrefix = "instance-"
	migratedLabel   = "agenthive.io/migrated"

	// staleClaimAge is how old a name claim with no AgentInstance must be
	// before Reserve treats it as left over from a Create that died
	// between claiming the name and creating the CR.
	staleClaimAge = time.Minute

	// teardownFinalizer holds an AgentInstance until the controller has
	// torn the instance down (issue #140).
	teardownFinalizer = "agenthive.io/teardown"
	// requestAnnotation carries the ID of the latest change the API
	// asked for; the controller echoes it in status.observedRequest.
	requestAnnotation            = "agenthive.io/request"
	deletionProtectionAnnotation = "agenthive.io/deletion-protection"

	// updatedByAnnotation / updatedAtAnnotation stamp who last edited
	// the instance and when (issue #223).
	updatedByAnnotation = "agenthive.io/updated-by"
	updatedAtAnnotation = "agenthive.io/updated-at"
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
// Records from before CRs (ConfigMaps "instance-<name>") were migrated
// by v0.4.0; this version deletes them at startup and refuses to start if
// any was never migrated (RemoveConfigMapRecords).
//
// This never stores secret material (see StoredSpec's doc comment).
type Store struct {
	client    kubernetes.Interface
	dyn       dynamic.Interface
	namespace string
	changeMu  sync.RWMutex
	onChange  func(string)
}

func (s *Store) setOnChange(fn func(string)) {
	s.changeMu.Lock()
	s.onChange = fn
	s.changeMu.Unlock()
}

func (s *Store) notifyChange(id string) {
	s.changeMu.RLock()
	fn := s.onChange
	s.changeMu.RUnlock()
	if fn != nil {
		fn(id)
	}
}

// SetChangeNotifier registers a best-effort callback for AgentInstance status
// changes. Notifications may be coalesced; consumers should always re-read.
func (s *Store) SetChangeNotifier(fn func(string)) {
	s.changeMu.Lock()
	previous := s.onChange
	if previous == nil {
		s.onChange = fn
	} else {
		s.onChange = func(id string) { previous(id); fn(id) }
	}
	s.changeMu.Unlock()
}

func NewStore(client kubernetes.Interface, dyn dynamic.Interface, namespace string) *Store {
	return &Store{client: client, dyn: dyn, namespace: namespace}
}

func (s *Store) crs() dynamic.ResourceInterface {
	return s.dyn.Resource(agentInstanceGVR).Namespace(s.namespace)
}

func nameClaimName(instanceName string) string { return nameClaimPrefix + instanceName }

// relabelOwner sets the agenthive.io/owner label on an instance's CR and
// task-output ConfigMap after an owner change. Best effort: the label is
// informational (ownership checks read spec.owner), so a failure is
// logged, not returned.
func (s *Store) relabelOwner(ctx context.Context, id, key string) {
	patch := []byte(fmt.Sprintf(`{"metadata":{"labels":{%q:%q}}}`, ownerLabel, key))
	if _, err := s.crs().Patch(ctx, id, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
		log.Printf("store: relabeling owner of %s: %v", id, err)
	}
	_, err := s.client.CoreV1().ConfigMaps(s.namespace).Patch(ctx, taskOutputName(id), types.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		log.Printf("store: relabeling owner of %s's task output: %v", id, err)
	}
}

func taskOutputName(id string) string { return taskOutputPrefix + id }

// ownerNameClaimName returns the per-owner name claim ConfigMap name:
// "agenthive-name-<owner-key>-<name>".
func ownerNameClaimName(ownerKey, instanceName string) string {
	return nameClaimPrefix + ownerKey + "-" + instanceName
}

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
// if the name is taken. requestID is the
// change the controller should report back on (see SaveSpec).
func (s *Store) Reserve(ctx context.Context, spec StoredSpec, requestID string) error {
	if err := s.claimName(ctx, spec); err != nil {
		return err
	}
	cr, err := s.createCR(ctx, spec, requestID)
	if err != nil {
		// Free the name again; this create never happened.
		_ = s.releaseClaim(context.WithoutCancel(ctx), spec.Name, spec.Owner, spec.ID)
		return fmt.Errorf("reserving store record for %q: %w", spec.Name, err)
	}
	if err := s.ownClaim(ctx, spec.Name, cr); err != nil {
		// Not fatal: the claim still names this ID, and Delete removes
		// it. Only the GC safety net is missing.
		log.Printf("store: claim for %q not linked to its AgentInstance: %v", spec.Name, err)
	}
	return nil
}

// SaveSpec writes spec's desired state to an existing record, stamped with
// requestID so the caller can wait for the controller to handle it
// (WaitForRequest). Status is the controller's and isn't touched.
//
// It never creates a record: one that vanished, or is being deleted,
// returns ErrNotFound instead of being resurrected. Records are keyed by
// ID, so a late write for a deleted instance can't land on a newer
// instance that reused its name either.
func (s *Store) SaveSpec(ctx context.Context, spec StoredSpec, requestID string) error {
	existing, err := s.GetCR(ctx, spec.ID)
	if errors.Is(err, ErrNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("fetching existing store record: %w", err)
	}
	if existing.Spec.Name != spec.Name || existing.DeletionTimestamp != nil {
		return ErrNotFound
	}
	want := specToCR(spec, s.namespace)
	// One JSON patch, no resourceVersion: the controller's status writes
	// bump it constantly, and the spec is the API's alone. The uid test
	// keeps a write from landing on a re-created object with this ID.
	var ops []map[string]any
	if existing.UID != "" { // only fake clients leave it empty
		ops = append(ops, map[string]any{"op": "test", "path": "/metadata/uid", "value": string(existing.UID)})
	}
	ops = append(ops, map[string]any{"op": "replace", "path": "/spec", "value": want.Spec})
	ops = append(ops, map[string]any{"op": "add", "path": "/metadata/labels", "value": recordLabels(spec)})
	if existing.Annotations == nil {
		ops = append(ops, map[string]any{"op": "add", "path": "/metadata/annotations", "value": map[string]string{}})
	}
	ops = append(ops, map[string]any{"op": "add", "path": "/metadata/annotations/" + jsonPointerEscape(requestAnnotation), "value": requestID})
	// Stamp updatedBy/updatedAt (issue #223)
	if actor := ActorFrom(ctx); actor != "" {
		ops = append(ops, map[string]any{"op": "add", "path": "/metadata/annotations/" + jsonPointerEscape(updatedByAnnotation), "value": actor})
		ops = append(ops, map[string]any{"op": "add", "path": "/metadata/annotations/" + jsonPointerEscape(updatedAtAnnotation), "value": time.Now().UTC().Format(time.RFC3339)})
	}
	patch, err := json.Marshal(ops)
	if err != nil {
		return err
	}
	if _, err := s.crs().Patch(ctx, spec.ID, types.JSONPatchType, patch, metav1.PatchOptions{}); err != nil {
		if apierrors.IsNotFound(err) || isPatchTestFailure(err) {
			return ErrNotFound
		}
		return fmt.Errorf("writing store record for %q: %w", spec.Name, err)
	}
	return nil
}

// Get returns the record named name. A missing record is a Kubernetes
// NotFound error (callers check apierrors.IsNotFound).
func (s *Store) Get(ctx context.Context, name string) (*StoredSpec, error) {
	cr, err := s.getCR(ctx, name)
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

// GetByID returns the record with the given ID. Like Get, a missing
// record is a Kubernetes NotFound error, so callers can swap one for the
// other. Since #226 names are unique only per owner, so everything reached
// through an {id} route must look records up by ID, never by name.
func (s *Store) GetByID(ctx context.Context, id string) (*StoredSpec, error) {
	cr, err := s.GetCR(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil, apierrors.NewNotFound(agentInstanceGVR.GroupResource(), id)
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
			return nil, fmt.Errorf("reading task output for %q: %w", id, err)
		}
	}
	return &spec, nil
}

// RequestUpdate sets a new request annotation on the CR, triggering the
// controller to re-apply the stored spec with current chart/settings
// (#240). Unlike SaveSpec it does NOT modify the spec — only the request
// annotation changes, so the controller path in reconcile.go fires.
func (s *Store) RequestUpdate(ctx context.Context, id string, requestID string) error {
	cr, err := s.GetCR(ctx, id)
	if err != nil {
		return err
	}
	return s.patchMeta(ctx, cr, false, requestID)
}

// isPatchTestFailure reports whether err is the API server's answer to a
// JSON Patch whose "test" operation failed (a stale resourceVersion or a
// re-created object's uid). The server sends that as 422 Invalid with only
// the generic message "the server rejected our request due to an error in
// our request" and no details, so the error text never names the test.
// Schema and CEL validation failures (e.g. "mode is immutable") are also
// 422 Invalid, but they always carry details: the kind and the field
// causes. Treating every Invalid as a lost race would turn those into a
// misleading 404/409 (issue #508 review).
func isPatchTestFailure(err error) bool {
	if !apierrors.IsInvalid(err) {
		return false
	}
	var status apierrors.APIStatus
	if !errors.As(err, &status) {
		return false
	}
	d := status.Status().Details
	return d == nil || (d.Kind == "" && d.Name == "" && len(d.Causes) == 0)
}

// SetDeletionProtection changes only deletion-protection and editor stamps.
// The resourceVersion test prevents a toggle from being lost to concurrent writes.
func (s *Store) SetDeletionProtection(ctx context.Context, id string, enabled bool, actor string) error {
	value := "false"
	if enabled {
		value = "true"
	}
	for attempt := 0; attempt < 5; attempt++ {
		cr, err := s.GetCR(ctx, id)
		if err != nil {
			return err
		}
		if cr.DeletionTimestamp != nil {
			return ErrDeleting
		}
		var ops []map[string]any
		if cr.ResourceVersion != "" {
			ops = append(ops, map[string]any{"op": "test", "path": "/metadata/resourceVersion", "value": cr.ResourceVersion})
		}
		if cr.Annotations == nil {
			ops = append(ops, map[string]any{"op": "add", "path": "/metadata/annotations", "value": map[string]string{}})
		}
		ops = append(ops, map[string]any{"op": "add", "path": "/metadata/annotations/" + jsonPointerEscape(deletionProtectionAnnotation), "value": value})
		if actor != "" {
			ops = append(ops, map[string]any{"op": "add", "path": "/metadata/annotations/" + jsonPointerEscape(updatedByAnnotation), "value": actor}, map[string]any{"op": "add", "path": "/metadata/annotations/" + jsonPointerEscape(updatedAtAnnotation), "value": time.Now().UTC().Format(time.RFC3339)})
		}
		patch, err := json.Marshal(ops)
		if err != nil {
			return err
		}
		_, err = s.crs().Patch(ctx, id, types.JSONPatchType, patch, metav1.PatchOptions{})
		if err == nil {
			return nil
		}
		if apierrors.IsNotFound(err) {
			return ErrNotFound
		}
		// Only a failed resourceVersion test is retried; a validation
		// error is returned as is (see isPatchTestFailure).
		if !isPatchTestFailure(err) {
			return err
		}
		if attempt == 4 {
			return ErrConflict
		}
		// Short jitter spreads concurrent retries without delaying the API
		// request noticeably. Respect cancellation while waiting.
		delay := time.Duration(10+rand.Intn(21)) * time.Millisecond
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return ErrConflict
}

// RequestDelete starts deleting the record: the CR gets its
// deletionTimestamp, and the controller's finalizer tears the instance
// down and then calls FinalizeRecord. requestID stamps the request, so the
// caller can tell a failed teardown attempt apart (WaitForDeletion).
func (s *Store) RequestDelete(ctx context.Context, cr *v1alpha1.AgentInstance, requestID string) error {
	// The finalizer is set at create (and by the controller on every
	// reconcile), but make sure: without it the CR would vanish
	// with nothing torn down.
	if err := s.patchMeta(ctx, cr, true, ""); err != nil {
		return err
	}
	var latest *v1alpha1.AgentInstance
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var getErr error
		latest, getErr = s.GetCR(ctx, cr.Name)
		if getErr != nil {
			return getErr
		}
		if latest.Annotations[deletionProtectionAnnotation] == "true" {
			return ErrDeletionProtected
		}
		uid, rv := latest.UID, latest.ResourceVersion
		preconditions := &metav1.Preconditions{UID: &uid}
		if rv != "" {
			preconditions.ResourceVersion = &rv
		}
		return s.crs().Delete(ctx, cr.Name, metav1.DeleteOptions{Preconditions: preconditions})
	})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err == nil && requestID != "" {
		// Stamp the request only after the resource-version guarded DELETE
		// succeeds. A concurrent protection toggle then leaves no request
		// annotation behind to trigger a reconcile on a still-live instance.
		if patchErr := s.patchMeta(ctx, latest, false, requestID); patchErr != nil && !errors.Is(patchErr, ErrNotFound) {
			return fmt.Errorf("instance deletion accepted but request stamp failed: %w", patchErr)
		}
	}
	return err
}

// FinalizeRecord removes everything the record owns in AgentHive's
// namespace -- task output, pending credentials, the name claim -- and then the finalizer, letting the CR go. Called by
// the controller once the instance itself is torn down.
func (s *Store) FinalizeRecord(ctx context.Context, cr *v1alpha1.AgentInstance) error {
	cms := s.client.CoreV1().ConfigMaps(s.namespace)
	owned, err := cms.List(ctx, metav1.ListOptions{LabelSelector: instanceIDLabel + "=" + cr.Name})
	if err != nil {
		return err
	}
	for i := range owned.Items {
		name := owned.Items[i].Name
		if strings.HasPrefix(name, taskRequestPrefix) || strings.HasPrefix(name, taskOutputRecordName(cr.Name, "")) {
			if err := cms.Delete(ctx, name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
				return err
			}
		}
	}
	if err := cms.Delete(ctx, taskOutputName(cr.Name), metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if err := s.DeletePendingCredentials(ctx, cr.Name); err != nil {
		return err
	}
	if err := s.releaseClaim(ctx, cr.Spec.Name, cr.Spec.Owner, cr.Name); err != nil {
		return err
	}
	return s.removeFinalizer(ctx, cr)
}

// List returns every current record, sorted by name.
func (s *Store) List(ctx context.Context) ([]StoredSpec, error) {
	return s.list(ctx, true)
}

// ListSpecs returns current records without reading task-output ConfigMaps.
// Callers that only need desired-state metadata should use this lightweight path.
func (s *Store) ListSpecs(ctx context.Context) ([]StoredSpec, error) {
	return s.list(ctx, false)
}

// ListWebhookSpecs returns only instances carrying the webhook association label.
func (s *Store) ListWebhookSpecs(ctx context.Context, webhookID string) ([]StoredSpec, error) {
	list, err := s.crs().List(ctx, metav1.ListOptions{LabelSelector: "agenthive.io/webhook=" + webhookID})
	if err != nil {
		return nil, err
	}
	out := make([]StoredSpec, 0, len(list.Items))
	for i := range list.Items {
		cr, err := fromUnstructured(&list.Items[i])
		if err != nil {
			log.Printf("store: skipping webhook instance: %v", err)
			continue
		}
		out = append(out, crToSpec(cr))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// MarkWebhookProvisionFailed records a terminal task state when reconciliation
// has failed before the task Job could report its own status.
func (s *Store) MarkWebhookProvisionFailed(ctx context.Context, id string, at time.Time) error {
	cr, err := s.GetCR(ctx, id)
	if err != nil {
		return err
	}
	if cr.Status.TaskStatus == "Failed" && cr.Status.TaskCompletedAt != nil {
		return nil
	}
	cr.Status.TaskStatus = "Failed"
	completed := metav1.NewTime(at)
	cr.Status.TaskCompletedAt = &completed
	_, err = s.updateStatus(ctx, cr)
	return err
}

func (s *Store) list(ctx context.Context, includeTaskOutputs bool) ([]StoredSpec, error) {
	list, err := s.crs().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	outputByID := map[string]string{}
	if includeTaskOutputs {
		outputs, err := s.client.CoreV1().ConfigMaps(s.namespace).List(ctx, metav1.ListOptions{LabelSelector: taskOutputLabel + "=true"})
		if err != nil {
			return nil, fmt.Errorf("listing task outputs: %w", err)
		}
		for _, cm := range outputs.Items {
			outputByID[cm.Labels[instanceIDLabel]] = cm.Data[taskOutputKey]
		}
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
		if cr.Spec.Name == name {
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
func (s *Store) createCR(ctx context.Context, spec StoredSpec, requestID string) (*v1alpha1.AgentInstance, error) {
	want := specToCR(spec, s.namespace)
	want.Finalizers = []string{teardownFinalizer}
	want.Annotations = map[string]string{}
	if spec.DeletionProtection {
		want.Annotations[deletionProtectionAnnotation] = "true"
	}
	if requestID != "" {
		want.Annotations[requestAnnotation] = requestID
	}
	if spec.BackupFill != "" {
		want.Annotations[backupFillAnnotation] = spec.BackupFill
	}
	// Stamp updatedBy/updatedAt (issue #223)
	if actor := ActorFrom(ctx); actor != "" {
		want.Annotations[updatedByAnnotation] = actor
		want.Annotations[updatedAtAnnotation] = time.Now().UTC().Format(time.RFC3339)
	}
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

func (s *Store) updateStatus(ctx context.Context, cr *v1alpha1.AgentInstance) (*v1alpha1.AgentInstance, error) {
	u, err := toUnstructured(cr)
	if err != nil {
		return nil, err
	}
	updated, err := s.crs().UpdateStatus(ctx, u, metav1.UpdateOptions{})
	if err != nil {
		return nil, fmt.Errorf("writing AgentInstance status: %w", err)
	}
	result, err := fromUnstructured(updated)
	if err == nil {
		s.notifyChange(cr.Name)
	}
	return result, err
}

// claimName atomically reserves spec.Name for spec.ID using a per-owner
// claim (ownerNameClaimName). An existing claim whose AgentInstance doesn't
// exist and that's older than staleClaimAge is left over from an interrupted
// Create, and is replaced.
func (s *Store) claimName(ctx context.Context, spec StoredSpec) error {
	labels := recordLabels(spec)
	labels[nameClaimLabel] = "true"
	owner := effectiveOwner(spec.Owner)
	claimName := ownerNameClaimName(ownerKey(owner), spec.Name)
	claim := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: claimName, Namespace: s.namespace, Labels: labels},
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

// ownClaim links name's per-owner claim to cr, so GC frees the name with the CR.
func (s *Store) ownClaim(ctx context.Context, name string, cr *v1alpha1.AgentInstance) error {
	patch, err := json.Marshal(map[string]any{
		"metadata": map[string]any{"ownerReferences": []metav1.OwnerReference{ownerRefTo(cr)}},
	})
	if err != nil {
		return err
	}
	owner := effectiveOwner(cr.Spec.Owner)
	claimName := ownerNameClaimName(ownerKey(owner), name)
	_, err = s.client.CoreV1().ConfigMaps(s.namespace).Patch(ctx, claimName, types.MergePatchType, patch, metav1.PatchOptions{})
	return err
}

// releaseClaim frees the name claims that belong to instance id, owned by
// owner: its per-owner claim and, for an instance from before #226, the
// old global claim the migration keeps for rollback. A claim naming another
// ID is never touched -- with per-owner names, other owners can hold a
// claim for the same name, so the claim to release must be found by owner,
// not by name alone. Deletes are UID-preconditioned so a claim re-taken in
// between survives.
func (s *Store) releaseClaim(ctx context.Context, name, owner, id string) error {
	claims := s.client.CoreV1().ConfigMaps(s.namespace)
	for _, claimName := range []string{ownerNameClaimName(ownerKey(effectiveOwner(owner)), name), nameClaimName(name)} {
		claim, err := claims.Get(ctx, claimName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		} else if err != nil {
			return err
		}
		if claim.Data[nameClaimIDKey] != id {
			continue // the name belongs to another instance
		}
		uid := claim.UID
		err = claims.Delete(ctx, claimName, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}})
		if err != nil && !apierrors.IsNotFound(err) && !apierrors.IsConflict(err) {
			return err
		}
	}
	return nil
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

// MigrateNameClaims creates a per-owner name claim for every instance that
// doesn't have one, and backfills spec.owner to "none:" for instances with
// an empty owner. Leaves old-format claims in place (they carry an
// ownerReference to the CR, so Kubernetes garbage-collects them when the
// instance is deleted). Idempotent: AlreadyExists counts as done.
type CredentialReferenceMigrator interface {
	CredentialByNameForOwner(ctx context.Context, name, owner string) (CredentialMetadata, bool, error)
}

func (s *Store) MigrateCredentialReferences(ctx context.Context, reader CredentialReferenceMigrator) error {
	specs, err := s.List(ctx)
	if err != nil {
		return fmt.Errorf("listing instances for credential-reference migration: %w", err)
	}
	for _, spec := range specs {
		changed := false
		if spec.SSHCredentialID == "" && spec.SSHCredentialName != "" {
			meta, found, err := reader.CredentialByNameForOwner(ctx, spec.SSHCredentialName, "none:")
			if err != nil {
				log.Printf("store: migration: could not resolve SSH credential %q for instance %q: %v", spec.SSHCredentialName, spec.Name, err)
				continue
			}
			if found && meta.Kind == "ssh" {
				spec.SSHCredentialID, changed = meta.ID, true
			}
		}
		migrate := func(names, ids []string, kind string) ([]string, bool, error) {
			if len(ids) > 0 {
				return ids, false, nil
			}
			out := make([]string, len(names))
			any := false
			for i, name := range names {
				meta, found, err := reader.CredentialByNameForOwner(ctx, name, "none:")
				if err != nil {
					log.Printf("store: migration: could not resolve %s credential %q for instance %q: %v", kind, name, spec.Name, err)
					continue
				}
				if found && meta.Kind == kind {
					out[i], any = meta.ID, true
				}
			}
			if !any {
				return nil, false, nil
			}
			return out, true, nil
		}
		var did bool
		spec.EnvCredentialIDs, did, err = migrate(spec.EnvCredentialNames, spec.EnvCredentialIDs, "env")
		if err != nil {
			return err
		}
		changed = changed || did
		spec.DockerConfigCredentialIDs, did, err = migrate(spec.DockerConfigCredentialNames, spec.DockerConfigCredentialIDs, "registry")
		if err != nil {
			return err
		}
		changed = changed || did
		if changed {
			// BuildKit registry credential IDs now live in the capability
			// payload. Keep a resolved legacy name reference in that payload
			// before specToCR stops writing the deprecated top-level alias.
			if spec.BuildkitEnabled && len(spec.DockerConfigCredentialIDs) > 0 {
				if spec.Capabilities == nil {
					spec.Capabilities = map[string]json.RawMessage{}
				}
				var buildkit map[string]json.RawMessage
				if raw := spec.Capabilities["buildkit"]; len(raw) > 0 {
					_ = json.Unmarshal(raw, &buildkit)
				}
				if buildkit == nil {
					buildkit = map[string]json.RawMessage{}
				}
				ids, _ := json.Marshal(spec.DockerConfigCredentialIDs)
				buildkit["registryCredentialIds"] = ids
				raw, _ := json.Marshal(buildkit)
				spec.Capabilities["buildkit"] = raw
			}
			reqID, err := newRequestID()
			if err != nil {
				return err
			}
			if err := s.SaveSpec(ctx, spec, reqID); err != nil {
				log.Printf("store: migration: could not save credential references for %q: %v", spec.Name, err)
				continue
			}
		}
	}
	return nil
}

func (s *Store) MigrateNameClaims(ctx context.Context) error {
	specs, err := s.List(ctx)
	if err != nil {
		return fmt.Errorf("listing instances for name-claim migration: %w", err)
	}
	var backfilled, createdClaims int
	for _, spec := range specs {
		// Backfill owner to "none:" if empty.
		if spec.Owner == "" {
			spec.Owner = "none:"
			reqID, _ := newRequestID()
			if err := s.SaveSpec(ctx, spec, reqID); err != nil {
				log.Printf("store: migration: could not backfill owner for %q: %v", spec.Name, err)
			} else {
				backfilled++
			}
		}
		// Create per-owner claim if it doesn't exist.
		owner := effectiveOwner(spec.Owner)
		claimName := ownerNameClaimName(ownerKey(owner), spec.Name)
		labels := recordLabels(spec)
		labels[nameClaimLabel] = "true"
		claim := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: claimName, Namespace: s.namespace, Labels: labels},
			Data:       map[string]string{nameClaimIDKey: spec.ID},
		}
		_, err := s.client.CoreV1().ConfigMaps(s.namespace).Create(ctx, claim, metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			continue // already migrated
		}
		if err != nil {
			return fmt.Errorf("creating per-owner name claim for %q: %w", spec.Name, err)
		}
		createdClaims++
	}
	log.Printf("store: migration complete: %d instances scanned, %d owners backfilled, %d per-owner claims created", len(specs), backfilled, createdClaims)
	return nil
}

// GetCR returns the AgentInstance CR by ID.
// decodeStoredSpec reads a pre-CR record ConfigMap (see
// RemoveConfigMapRecords).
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
