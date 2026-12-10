package instances

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

// Store operations added with the controller (issue #140): who writes what.
//
//   - The API writes spec and the request annotation (Reserve, SaveSpec,
//     RequestDelete), and passwords into a pending Secret.
//   - The controller writes status (UpdateStatus) and finalizes deletions
//     (FinalizeRecord).
//   - The controller also records finished tasks (SaveTaskResult).

const (
	// pendingCredentialsPrefix names the Secret that carries passwords an
	// API request set, from the API to the controller. Passwords never go
	// into the AgentInstance (AGENTS.md: never round-trip secrets).
	pendingCredentialsPrefix = "agenthive-pending-"
	pendingCredentialsLabel  = "agenthive.io/pending-credentials"
	// pendingCredentialsMaxAge is how old a pending Secret with no
	// AgentInstance must be before the startup sweep removes it.
	pendingCredentialsMaxAge = 10 * time.Minute

	pwKeyServer        = "serverPassword"
	pwKeyBrowser       = "browserPassword"
	pwKeySurfacePrefix = "surface." // surface.<capID>.<surfaceKey>.password

	// waitPollInterval is how often the API checks whether the
	// controller handled its request.
	waitPollInterval = 500 * time.Millisecond
)

func pendingCredentialsName(id string) string { return pendingCredentialsPrefix + id }

// newRequestID returns a random ID for one API change.
func newRequestID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generating request ID: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// jsonPointerEscape escapes a key for a JSON patch path (RFC 6901).
func jsonPointerEscape(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

// GetCR reads the AgentInstance with this ID straight from the API server
// (no cache). ErrNotFound if there's none.
func (s *Store) GetCR(ctx context.Context, id string) (*v1alpha1.AgentInstance, error) {
	u, err := s.crs().Get(ctx, id, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return fromUnstructured(u)
}

// SetTags changes only AgentInstance metadata, avoiding a generation bump and reconciliation.
func (s *Store) SetTags(ctx context.Context, id string, tags []string) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cr, err := s.GetCR(ctx, id)
		if err != nil {
			return err
		}
		labels := cloneStringMap(cr.Labels)
		for key := range labels {
			if strings.HasPrefix(key, "tag.agenthive.io/") {
				delete(labels, key)
			}
		}
		for _, tag := range tags {
			key, value, hasValue := strings.Cut(tag, ":")
			label := "tag.agenthive.io/" + key
			if hasValue {
				labels[label] = value
			} else {
				labels[label] = ""
			}
		}
		cr.Labels = labels
		u, err := toUnstructured(cr)
		if err != nil {
			return err
		}
		_, err = s.crs().Update(ctx, u, metav1.UpdateOptions{})
		return err
	})
}

// UpdateStatus applies mutate to the latest status of AgentInstance id and
// writes it, retrying on conflicts.
func (s *Store) UpdateStatus(ctx context.Context, id string, mutate func(*v1alpha1.AgentInstanceStatus)) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cr, err := s.GetCR(ctx, id)
		if err != nil {
			return err
		}
		before := cr.Status.DeepCopy()
		mutate(&cr.Status)
		if equality.Semantic.DeepEqual(before, &cr.Status) {
			return nil // nothing changed; skip the write
		}
		_, err = s.updateStatus(ctx, cr)
		if err == nil {
			s.notifyChange()
		}
		return err
	})
}

// EnsureFinalizer adds the teardown finalizer if it's missing.
func (s *Store) EnsureFinalizer(ctx context.Context, cr *v1alpha1.AgentInstance) error {
	if slices.Contains(cr.Finalizers, teardownFinalizer) {
		return nil
	}
	return s.patchMeta(ctx, cr, true, "")
}

// patchMeta adds the finalizer (if ensureFinalizer) and sets the request
// annotation (if requestID isn't empty) in one merge patch.
func (s *Store) patchMeta(ctx context.Context, cr *v1alpha1.AgentInstance, ensureFinalizer bool, requestID string) error {
	meta := map[string]any{"uid": string(cr.UID)}
	if ensureFinalizer && !slices.Contains(cr.Finalizers, teardownFinalizer) {
		meta["finalizers"] = append(slices.Clone(cr.Finalizers), teardownFinalizer)
	}
	if requestID != "" {
		meta["annotations"] = map[string]string{requestAnnotation: requestID}
	}
	if len(meta) == 1 {
		return nil
	}
	patch, err := json.Marshal(map[string]any{"metadata": meta})
	if err != nil {
		return err
	}
	_, err = s.crs().Patch(ctx, cr.Name, types.MergePatchType, patch, metav1.PatchOptions{})
	if apierrors.IsNotFound(err) {
		return ErrNotFound
	}
	return err
}

func (s *Store) removeFinalizer(ctx context.Context, cr *v1alpha1.AgentInstance) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		latest, err := s.GetCR(ctx, cr.Name)
		if err == ErrNotFound {
			return nil
		}
		if err != nil {
			return err
		}
		if !slices.Contains(latest.Finalizers, teardownFinalizer) {
			return nil
		}
		latest.Finalizers = slices.DeleteFunc(slices.Clone(latest.Finalizers), func(f string) bool { return f == teardownFinalizer })
		u, err := toUnstructured(latest)
		if err != nil {
			return err
		}
		_, err = s.crs().Update(ctx, u, metav1.UpdateOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	})
}

// SaveTaskResult records a finished task: its status in the CR and its
// output in the task-output ConfigMap. Nothing else in the record changes.
func (s *Store) SaveTaskResult(ctx context.Context, spec StoredSpec) error {
	cr, err := s.GetCR(ctx, spec.ID)
	if err != nil {
		return err
	}
	if cr.DeletionTimestamp != nil {
		return ErrNotFound
	}
	if err := s.UpdateStatus(ctx, spec.ID, func(st *v1alpha1.AgentInstanceStatus) {
		st.TaskStatus = spec.TaskStatus
		st.WorkloadMessage = spec.WorkloadMessage
		st.TaskStartedAt = nil
		if spec.TaskStartedAt != nil {
			st.TaskStartedAt = metaTime(*spec.TaskStartedAt)
		}
		st.TaskCompletedAt = nil
		if spec.TaskCompletedAt != nil {
			st.TaskCompletedAt = metaTime(*spec.TaskCompletedAt)
		}
		st.UpdatedAt = metaTime(spec.UpdatedAt)
	}); err != nil {
		return err
	}
	if spec.TaskOutput == "" {
		return nil
	}
	return s.writeTaskOutput(ctx, cr, spec.TaskOutput)
}

func taskModeHandoffName(id string, run int) string {
	return fmt.Sprintf("%s%s-%d", taskHandoffPrefix, id, run)
}

// SaveTaskModeHandoff creates an immutable per-run record and prunes older
// records after creating the new one. Repeated capture never overwrites a run.
func (s *Store) SaveTaskModeHandoff(ctx context.Context, id string, run int, handoff TaskHandoff) error {
	cr, err := s.GetCR(ctx, id)
	if err != nil {
		return err
	}
	if handoff.CapturedAt == nil {
		capturedAt := time.Now().UTC()
		handoff.CapturedAt = &capturedAt
	}
	handoff.TaskID = ""
	data, err := json.Marshal(handoff)
	if err != nil {
		return err
	}
	labels := map[string]string{taskHandoffLabel: "true", instanceIDLabel: id, taskHandoffRunLabel: fmt.Sprint(run)}
	controller, block := true, true
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name: taskModeHandoffName(id, run), Namespace: s.namespace, Labels: labels,
		OwnerReferences: []metav1.OwnerReference{{APIVersion: v1alpha1.GroupVersion.String(), Kind: "AgentInstance", Name: cr.Name, UID: cr.UID, Controller: &controller, BlockOwnerDeletion: &block}},
	}, Data: map[string]string{"handoff.json": string(data)}}
	_, err = s.client.CoreV1().ConfigMaps(s.namespace).Create(ctx, cm, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return err
	}
	list, err := s.client.CoreV1().ConfigMaps(s.namespace).List(ctx, metav1.ListOptions{LabelSelector: taskHandoffLabel + "=true," + instanceIDLabel + "=" + id})
	if err != nil {
		return err
	}
	type runCM struct {
		run  int
		name string
	}
	var runs []runCM
	for _, item := range list.Items {
		n, parseErr := strconv.Atoi(item.Labels[taskHandoffRunLabel])
		if parseErr == nil {
			runs = append(runs, runCM{n, item.Name})
		}
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].run > runs[j].run })
	if len(runs) > 20 {
		for _, old := range runs[20:] {
			if err := s.client.CoreV1().ConfigMaps(s.namespace).Delete(ctx, old.name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
				return err
			}
		}
	}
	return nil
}

func (s *Store) TaskModeHandoff(ctx context.Context, instanceID string, run int) (*TaskModeHandoff, error) {
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, taskModeHandoffName(instanceID, run), metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	var got TaskModeHandoff
	if err := json.Unmarshal([]byte(cm.Data["handoff.json"]), &got); err != nil {
		return nil, err
	}
	got.Run = run
	return &got, nil
}

func (s *Store) TaskModeHandoffs(ctx context.Context, instanceID string) ([]TaskModeHandoffSummary, error) {
	list, err := s.client.CoreV1().ConfigMaps(s.namespace).List(ctx, metav1.ListOptions{LabelSelector: taskHandoffLabel + "=true," + instanceIDLabel + "=" + instanceID})
	if err != nil {
		return nil, err
	}
	out := make([]TaskModeHandoffSummary, 0, len(list.Items))
	for _, cm := range list.Items {
		var got TaskModeHandoff
		run, parseErr := strconv.Atoi(cm.Labels[taskHandoffRunLabel])
		if parseErr != nil {
			continue
		}
		if json.Unmarshal([]byte(cm.Data["handoff.json"]), &got) != nil {
			continue
		}
		out = append(out, TaskModeHandoffSummary{Run: run, State: got.State, Outcome: got.Outcome, CapturedAt: got.CapturedAt})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Run > out[j].Run })
	return out, nil
}

// ---- Pending credentials ----

// pendingPasswords are the passwords one API request set. Empty means
// "keep the current one (or generate one, on create)".
type pendingPasswords struct {
	Server, Browser string
}

func (pw pendingPasswords) empty() bool {
	return pw.Server == "" && pw.Browser == ""
}

// WritePendingCredentials stores the passwords a request set, for the
// controller to apply. owner may be nil on create (the CR doesn't exist
// yet); OwnPendingCredentials links it afterwards.
func (s *Store) WritePendingCredentials(ctx context.Context, id string, pw pendingPasswords, owner *v1alpha1.AgentInstance) error {
	if pw.empty() {
		return nil
	}
	data := map[string][]byte{}
	for k, v := range map[string]string{pwKeyServer: pw.Server, pwKeyBrowser: pw.Browser} {
		if v != "" {
			data[k] = []byte(v)
		}
	}
	sec := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      pendingCredentialsName(id),
			Namespace: s.namespace,
			Labels:    map[string]string{managedByLabel: managedByValue, instanceIDLabel: id, pendingCredentialsLabel: "true"},
		},
		Type: corev1.SecretTypeOpaque,
		Data: data,
	}
	if owner != nil {
		sec.OwnerReferences = []metav1.OwnerReference{ownerRefTo(owner)}
	}
	secrets := s.client.CoreV1().Secrets(s.namespace)
	return upsert(ctx, func() error {
		_, err := secrets.Create(ctx, sec, metav1.CreateOptions{})
		return err
	}, func() error {
		// A second request before the first was applied: its passwords
		// add to the pending ones rather than replace them.
		existing, err := secrets.Get(ctx, sec.Name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if existing.Data == nil {
			existing.Data = map[string][]byte{}
		}
		for k, v := range data {
			existing.Data[k] = v
		}
		if owner != nil {
			existing.OwnerReferences = sec.OwnerReferences
		}
		_, err = secrets.Update(ctx, existing, metav1.UpdateOptions{})
		return err
	})
}

// OwnPendingCredentials links a pending Secret written before its CR
// existed to that CR, so GC removes it with the CR.
func (s *Store) OwnPendingCredentials(ctx context.Context, cr *v1alpha1.AgentInstance) error {
	patch, err := json.Marshal(map[string]any{
		"metadata": map[string]any{"ownerReferences": []metav1.OwnerReference{ownerRefTo(cr)}},
	})
	if err != nil {
		return err
	}
	_, err = s.client.CoreV1().Secrets(s.namespace).Patch(ctx, pendingCredentialsName(cr.Name), types.MergePatchType, patch, metav1.PatchOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

// ReadPendingCredentials returns the pending passwords for id (all empty
// if there are none).
func (s *Store) ReadPendingCredentials(ctx context.Context, id string) (pendingPasswords, error) {
	sec, err := s.client.CoreV1().Secrets(s.namespace).Get(ctx, pendingCredentialsName(id), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return pendingPasswords{}, nil
	}
	if err != nil {
		return pendingPasswords{}, fmt.Errorf("reading pending credentials: %w", err)
	}
	return pendingPasswords{
		Server:  string(sec.Data[pwKeyServer]),
		Browser: string(sec.Data[pwKeyBrowser]),
	}, nil
}

// WritePendingSurfacePasswords stores extension surface passwords in the
// pending Secret so the controller can write them to the extension Secret
// during reconcile. Key pattern: surface.<capID>.<surfaceKey>.password
func (s *Store) WritePendingSurfacePasswords(ctx context.Context, id string, passwords map[string]map[string]string) error {
	if len(passwords) == 0 {
		return nil
	}
	data := map[string][]byte{}
	for capID, surfaces := range passwords {
		for surfaceKey, pw := range surfaces {
			if pw == "" {
				continue
			}
			key := pwKeySurfacePrefix + capID + "." + surfaceKey + ".password"
			data[key] = []byte(pw)
		}
	}
	if len(data) == 0 {
		return nil
	}
	sec := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      pendingCredentialsName(id),
			Namespace: s.namespace,
			Labels:    map[string]string{managedByLabel: managedByValue, instanceIDLabel: id, pendingCredentialsLabel: "true"},
		},
		Type: corev1.SecretTypeOpaque,
		Data: data,
	}
	secrets := s.client.CoreV1().Secrets(s.namespace)
	return upsert(ctx, func() error {
		_, err := secrets.Create(ctx, sec, metav1.CreateOptions{})
		return err
	}, func() error {
		existing, err := secrets.Get(ctx, sec.Name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if existing.Data == nil {
			existing.Data = map[string][]byte{}
		}
		for k, v := range data {
			existing.Data[k] = v
		}
		_, err = secrets.Update(ctx, existing, metav1.UpdateOptions{})
		return err
	})
}

// ReadPendingSurfacePasswords returns the extension surface passwords from
// the pending Secret. Returns nil if there are none.
func (s *Store) ReadPendingSurfacePasswords(ctx context.Context, id string) (map[string]map[string]string, error) {
	sec, err := s.client.CoreV1().Secrets(s.namespace).Get(ctx, pendingCredentialsName(id), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading pending credentials: %w", err)
	}
	out := map[string]map[string]string{}
	for k, v := range sec.Data {
		if !strings.HasPrefix(k, pwKeySurfacePrefix) {
			continue
		}
		rem := strings.TrimPrefix(k, pwKeySurfacePrefix)
		dot := strings.Index(rem, ".")
		if dot < 0 {
			continue
		}
		capID := rem[:dot]
		rem2 := rem[dot+1:]
		dot2 := strings.Index(rem2, ".password")
		if dot2 < 0 {
			continue
		}
		surfaceKey := rem2[:dot2]
		if out[capID] == nil {
			out[capID] = map[string]string{}
		}
		out[capID][surfaceKey] = string(v)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// DeletePendingCredentials removes id's pending Secret once applied.
func (s *Store) DeletePendingCredentials(ctx context.Context, id string) error {
	err := s.client.CoreV1().Secrets(s.namespace).Delete(ctx, pendingCredentialsName(id), metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

// SweepPendingCredentials deletes pending Secrets whose AgentInstance
// doesn't exist and that are older than pendingCredentialsMaxAge: left
// over from a create that died between writing them and the CR.
func (s *Store) SweepPendingCredentials(ctx context.Context) error {
	list, err := s.client.CoreV1().Secrets(s.namespace).List(ctx, metav1.ListOptions{LabelSelector: pendingCredentialsLabel + "=true"})
	if err != nil {
		return fmt.Errorf("listing pending credentials: %w", err)
	}
	for _, sec := range list.Items {
		if time.Since(sec.CreationTimestamp.Time) < pendingCredentialsMaxAge {
			continue
		}
		id := sec.Labels[instanceIDLabel]
		if _, err := s.GetCR(ctx, id); err != ErrNotFound {
			continue
		}
		if err := s.DeletePendingCredentials(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// ---- Waiting for the controller ----

// errStillApplying is returned when the API stops waiting before the
// controller finished; the change is saved and still gets applied.
var errStillApplying = fmt.Errorf("timed out waiting for the change to be applied -- it's saved, and AgentHive keeps applying it in the background")

// WaitForRequest polls AgentInstance id until the controller has handled
// requestID, and returns the CR as it was then. A failed attempt is
// returned as an error (the controller keeps retrying).
func (s *Store) WaitForRequest(ctx context.Context, id, requestID string) (*v1alpha1.AgentInstance, error) {
	t := time.NewTicker(waitPollInterval)
	defer t.Stop()
	for {
		cr, err := s.GetCR(ctx, id)
		if err == ErrNotFound {
			return nil, fmt.Errorf("the instance was deleted while the change was being applied")
		}
		if err != nil {
			return nil, err
		}
		if cr.Status.ObservedRequest == requestID {
			if cr.Status.ReconcileError != "" {
				return cr, fmt.Errorf("%s", cr.Status.ReconcileError)
			}
			return cr, nil
		}
		select {
		case <-ctx.Done():
			return nil, errStillApplying
		case <-t.C:
		}
	}
}

// WaitForDeletion polls until AgentInstance id is gone. If the
// controller's teardown attempt for requestID failed, that's returned (it
// keeps retrying). A namespace that is still terminating is NOT a failure;
// the poll continues until the record is gone (or the context times out).
func (s *Store) WaitForDeletion(ctx context.Context, id, requestID string) error {
	t := time.NewTicker(waitPollInterval)
	defer t.Stop()
	for {
		cr, err := s.GetCR(ctx, id)
		if err == ErrNotFound {
			return nil
		}
		if err != nil {
			return err
		}
		if cr.Status.ObservedRequest == requestID && cr.Status.ReconcileError != "" &&
			!strings.Contains(cr.Status.ReconcileError, "waiting for namespace") {
			return fmt.Errorf("tearing the instance down failed (AgentInstance keeps retrying): %s", cr.Status.ReconcileError)
		}
		select {
		case <-ctx.Done():
			return errStillApplying
		case <-t.C:
		}
	}
}
