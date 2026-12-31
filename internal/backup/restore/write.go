package restore

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/internal/backup"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var (
	// ErrNotEmpty: the install has agents, credentials or other user data.
	ErrNotEmpty = errors.New("this install isn't empty")
	// ErrOtherRestore: an incomplete restore from another file blocks it.
	ErrOtherRestore = errors.New("an incomplete restore from another backup file is in progress")
	// ErrRestoreWritten: the objects are written; AgentHive has to restart
	// and connect the agents first.
	ErrRestoreWritten = errors.New("this restore is already written")
	// ErrStorageClass: a storage class the restore needs isn't in the
	// cluster and has no replacement.
	ErrStorageClass = errors.New("a storage class has no replacement")
	// ErrNotOnHold: an agent record exists that the restore didn't write.
	ErrNotOnHold = errors.New("an agent record exists that isn't on hold")
)

// WriteOptions are the admin's choices for a restore.
type WriteOptions struct {
	Options
	// Checksum identifies the backup file (the SHA-256 of the encrypted
	// file). An incomplete restore continues only with the same file.
	Checksum string
	Now      func() time.Time
	// SavedConfigsKept are the backup's saved configs that weren't copied
	// because a file with the same name exists. They go into the report.
	SavedConfigsKept []string
	ChatUnavailable  bool
	// ImportChat writes the backup's chat history. It runs after all objects
	// are written; if it fails, the report says so and the restore goes on.
	ImportChat func(context.Context) error
}

// Result is the outcome of Write.
type Result struct {
	State *State
	// RestartNeeded: AgentHive must exit so that the normal startup
	// migrates the restored data before agents are connected.
	RestartNeeded bool
}

// The order objects are written in: everything agents refer to first,
// agents last.
var kindOrder = []string{"AgentCapability", "AgentDefinition", "EgressPreset", "AgentTemplate", "AgentWebhook", "Team", "ConfigMap", "Secret", "AgentInstance"}

// Write writes the backup's objects into an empty install: agents last,
// parents before their children, and every agent on hold, without the
// teardown finalizer, so that nothing in the cluster changes until the
// controller connects it after a restart. Its progress and a report per
// object are kept in StateConfigMap. After a failure, Write with the same
// file continues where it stopped.
func (b *Backup) Write(ctx context.Context, c Cluster, opts WriteOptions) (*Result, error) {
	if c.Kubernetes == nil || c.Dynamic == nil || c.Namespace == "" {
		return nil, errors.New("kubernetes clients and install namespace are required")
	}
	if opts.Checksum == "" {
		return nil, errors.New("the backup file's checksum is required")
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	previous, err := ReadState(ctx, c.Kubernetes, c.Namespace)
	if err != nil {
		return nil, err
	}
	resume := false
	switch {
	case previous == nil || previous.Phase == PhaseDone:
	case previous.Phase == PhaseRestart || previous.Phase == PhaseConnecting:
		return nil, ErrRestoreWritten
	case previous.Checksum != opts.Checksum:
		return nil, ErrOtherRestore
	default:
		// Writing or incomplete, with the same file: an earlier attempt
		// stopped, or AgentHive was killed while writing.
		resume = true
	}

	plan, err := b.Plan(ctx, c, opts.Options)
	if err != nil {
		return nil, err
	}
	if !resume && !plan.Empty {
		return nil, fmt.Errorf("%w: %s", ErrNotEmpty, strings.Join(plan.Found, ", "))
	}
	if len(plan.UnresolvedStorageClasses) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrStorageClass, strings.Join(plan.UnresolvedStorageClasses, ", "))
	}

	state := &State{
		Phase: PhaseWriting, Checksum: opts.Checksum, StartedAt: now().UTC(),
		LeaveOutAPIKeys: opts.LeaveOutAPIKeys, StorageClasses: opts.StorageClassReplacements,
		Counts: map[string]map[string]int{}, Entries: []ReportEntry{},
	}
	if resume {
		state.StartedAt = previous.StartedAt
	}
	for _, name := range opts.SavedConfigsKept {
		state.record(ReportEntry{Kind: "SavedConfig", Name: name, Result: ResultSkipped, Reason: "a saved config with this name already exists"})
	}
	if b.Manifest.Includes != nil && b.Manifest.Includes.Chat && opts.ChatUnavailable {
		state.record(ReportEntry{Kind: "Chat", Name: chatEntryName, Result: ResultSkipped, Reason: "chat service is not enabled on this install"})
	}
	state.UpdatedAt = now().UTC()
	if err := writeState(ctx, c.Kubernetes, c.Namespace, state); err != nil {
		return nil, fmt.Errorf("saving the restore state: %w", err)
	}

	w := &writer{c: c, b: b, opts: opts, plan: plan, state: state}
	if err := w.writeAll(ctx); err != nil {
		state.Phase = PhaseIncomplete
		state.Error = err.Error()
		state.UpdatedAt = now().UTC()
		if serr := writeState(ctx, c.Kubernetes, c.Namespace, state); serr != nil {
			return nil, fmt.Errorf("%w (and saving the restore state: %v)", err, serr)
		}
		return &Result{State: state}, err
	}
	if len(b.ChatExport) > 0 && opts.ImportChat != nil {
		entry := ReportEntry{Kind: "Chat", Name: chatEntryName, Result: ResultCreated}
		if err := opts.ImportChat(ctx); err != nil {
			entry.Result, entry.Reason = ResultFailed, "the chat history wasn't restored: "+err.Error()
		}
		state.record(entry)
	}
	state.Phase = PhaseRestart
	state.Error = ""
	state.UpdatedAt = now().UTC()
	if err := writeState(ctx, c.Kubernetes, c.Namespace, state); err != nil {
		return nil, fmt.Errorf("saving the restore state: %w", err)
	}
	return &Result{State: state, RestartNeeded: true}, nil
}

const chatEntryName = "questions and answers"

type writer struct {
	c     Cluster
	b     *Backup
	opts  WriteOptions
	plan  *Plan
	state *State
}

func (w *writer) writeAll(ctx context.Context) error {
	byKind := map[string][]*unstructured.Unstructured{}
	for _, obj := range w.b.Objects {
		byKind[obj.GetKind()] = append(byKind[obj.GetKind()], obj)
	}
	webhookSecrets := map[string]*unstructured.Unstructured{}
	webhooks := map[string]bool{}
	for _, obj := range byKind["AgentWebhook"] {
		webhooks[obj.GetName()] = true
	}
	var secrets []*unstructured.Unstructured
	for _, obj := range byKind["Secret"] {
		if webhooks[obj.GetName()] {
			webhookSecrets[obj.GetName()] = obj
		} else {
			secrets = append(secrets, obj)
		}
	}
	byKind["Secret"] = secrets

	for _, kind := range kindOrder {
		objects := byKind[kind]
		if kind == "AgentInstance" {
			objects = parentsFirst(objects)
		} else {
			sort.Slice(objects, func(i, j int) bool { return objects[i].GetName() < objects[j].GetName() })
		}
		for _, obj := range objects {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := w.writeObject(ctx, obj, webhookSecrets); err != nil {
				w.state.record(ReportEntry{Kind: kind, Name: obj.GetName(), Result: ResultFailed, Reason: err.Error()})
				return fmt.Errorf("writing %s/%s: %w", kind, obj.GetName(), err)
			}
		}
		if kind == "AgentTemplate" {
			if err := w.writeTemplateClaims(ctx, objects); err != nil {
				return err
			}
		}
	}
	return nil
}

func (w *writer) writeObject(ctx context.Context, src *unstructured.Unstructured, webhookSecrets map[string]*unstructured.Unstructured) error {
	obj := src.DeepCopy()
	obj.SetNamespace(w.c.Namespace)
	kind, name := obj.GetKind(), obj.GetName()
	values := w.plan.SecretValues

	switch kind {
	case "Secret":
		if w.opts.LeaveOutAPIKeys && strings.HasPrefix(name, "agenthive-key-") {
			w.state.record(ReportEntry{Kind: kind, Name: name, Result: ResultSkipped, Reason: "API keys left out"})
			return nil
		}
		// The local accounts go into the Secret this install reads them
		// from, which may have another name than the backup's.
		if name == usersSecretName(w.b.Manifest.LocalUsersSecret) {
			if target := usersSecretName(w.c.LocalUsersSecret); target != name {
				obj.SetName(target)
				name = target
			}
		}
	case "ConfigMap":
		if name == fleetSettings {
			if class, _, _ := unstructured.NestedString(obj.Object, "data", fleetStorageClassKey); class != "" {
				if replacement := w.opts.StorageClassReplacements[class]; replacement != "" {
					_ = unstructured.SetNestedField(obj.Object, replacement, "data", fleetStorageClassKey)
				}
			}
		}
		if !values && strings.HasPrefix(name, "credential-") {
			setAnnotation(obj, backup.NeedsValueAnnotation, "true")
		}
	case "AgentWebhook":
		if !values {
			setAnnotation(obj, backup.NeedsSecretAnnotation, "true")
		}
	case "AgentInstance":
		return w.writeAgent(ctx, obj)
	}

	result, written, err := w.apply(ctx, obj)
	if err != nil {
		return err
	}
	w.state.record(ReportEntry{Kind: kind, Name: name, Result: result})
	if kind == "AgentWebhook" {
		if secret := webhookSecrets[name]; secret != nil {
			return w.writeWebhookSecret(ctx, secret, written)
		}
	}
	return nil
}

// writeWebhookSecret writes a webhook's signing Secret, owned by the
// webhook it was restored with.
func (w *writer) writeWebhookSecret(ctx context.Context, src, webhook *unstructured.Unstructured) error {
	obj := src.DeepCopy()
	obj.SetNamespace(w.c.Namespace)
	controller := true
	obj.SetOwnerReferences([]metav1.OwnerReference{{
		APIVersion: webhook.GetAPIVersion(), Kind: "AgentWebhook", Name: webhook.GetName(), UID: webhook.GetUID(), Controller: &controller,
	}})
	result, _, err := w.apply(ctx, obj)
	if err != nil {
		return fmt.Errorf("writing the webhook's Secret: %w", err)
	}
	w.state.record(ReportEntry{Kind: "Secret", Name: obj.GetName(), Result: result})
	return nil
}

// writeAgent writes an agent record on hold. An existing record is only
// written over when it's on hold too: one that the restore didn't write
// belongs to a live agent and is never touched.
func (w *writer) writeAgent(ctx context.Context, obj *unstructured.Unstructured) error {
	id := obj.GetName()
	setAnnotation(obj, backup.HoldAnnotation, backup.HoldPending)
	obj.SetFinalizers(nil)
	for _, a := range w.plan.Agents {
		if a.ID == id && (a.Outcome == OutcomeNotDeployed || a.Outcome == OutcomeConflict) {
			if class := specString(obj, "storageClassName"); class != "" {
				if replacement := w.opts.StorageClassReplacements[class]; replacement != "" {
					_ = unstructured.SetNestedField(obj.Object, replacement, "spec", "storageClassName")
				}
			}
		}
	}
	status, hasStatus, _ := unstructured.NestedMap(obj.Object, "status")
	resource := agentResource()
	client := w.c.Dynamic.Resource(resource).Namespace(w.c.Namespace)
	existing, err := client.Get(ctx, id, metav1.GetOptions{})
	result := ResultCreated
	var written *unstructured.Unstructured
	switch {
	case apierrors.IsNotFound(err):
		written, err = client.Create(ctx, obj, metav1.CreateOptions{})
		if err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		if existing.GetAnnotations()[backup.HoldAnnotation] == "" {
			return ErrNotOnHold
		}
		if sameContent(existing, obj) {
			result = ResultUnchanged
			written = existing
		} else {
			obj.SetResourceVersion(existing.GetResourceVersion())
			obj.SetUID(existing.GetUID())
			written, err = client.Update(ctx, obj, metav1.UpdateOptions{})
			if err != nil {
				return err
			}
			result = ResultReplaced
		}
	}
	if hasStatus && len(status) > 0 {
		// Status is a subresource: the create above doesn't set it.
		withStatus := written.DeepCopy()
		_ = unstructured.SetNestedMap(withStatus.Object, status, "status")
		if _, err := client.UpdateStatus(ctx, withStatus, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("writing the status: %w", err)
		}
	}
	w.state.record(ReportEntry{Kind: "AgentInstance", Name: id, Result: result})
	return nil
}

// writeTemplateClaims reserves each restored template's name for its owner,
// as creating it through the API does.
func (w *writer) writeTemplateClaims(ctx context.Context, templates []*unstructured.Unstructured) error {
	cms := w.c.Kubernetes.CoreV1().ConfigMaps(w.c.Namespace)
	for _, t := range templates {
		if isBuiltIn(*t) {
			continue
		}
		name := specString(t, "name")
		if name == "" {
			continue
		}
		claim := backup.TemplateNameClaim(specString(t, "owner"), name)
		existing, err := cms.Get(ctx, claim, metav1.GetOptions{})
		switch {
		case apierrors.IsNotFound(err):
			_, err = cms.Create(ctx, &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: claim, Namespace: w.c.Namespace},
				Data:       map[string]string{"template": t.GetName()},
			}, metav1.CreateOptions{})
			if err != nil {
				return fmt.Errorf("claiming the name of AgentTemplate/%s: %w", t.GetName(), err)
			}
		case err != nil:
			return fmt.Errorf("claiming the name of AgentTemplate/%s: %w", t.GetName(), err)
		case existing.Data["template"] != t.GetName():
			return fmt.Errorf("claiming the name of AgentTemplate/%s: the name is claimed by another template", t.GetName())
		}
	}
	return nil
}

// apply creates obj, or writes over the object of the same name, which in
// an empty install is a built-in, a marker or the install's own settings,
// or an object an earlier attempt wrote. It returns the written object.
func (w *writer) apply(ctx context.Context, obj *unstructured.Unstructured) (string, *unstructured.Unstructured, error) {
	switch obj.GetKind() {
	case "ConfigMap":
		var cm corev1.ConfigMap
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &cm); err != nil {
			return "", nil, err
		}
		cms := w.c.Kubernetes.CoreV1().ConfigMaps(w.c.Namespace)
		existing, err := cms.Get(ctx, cm.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			_, err = cms.Create(ctx, &cm, metav1.CreateOptions{})
			return ResultCreated, obj, err
		}
		if err != nil {
			return "", nil, err
		}
		if reflect.DeepEqual(existing.Data, cm.Data) && reflect.DeepEqual(existing.BinaryData, cm.BinaryData) && sameMap(existing.Labels, cm.Labels) && sameMap(existing.Annotations, cm.Annotations) {
			return ResultUnchanged, obj, nil
		}
		cm.ResourceVersion = existing.ResourceVersion
		_, err = cms.Update(ctx, &cm, metav1.UpdateOptions{})
		return ResultReplaced, obj, err
	case "Secret":
		var s corev1.Secret
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &s); err != nil {
			return "", nil, err
		}
		secrets := w.c.Kubernetes.CoreV1().Secrets(w.c.Namespace)
		existing, err := secrets.Get(ctx, s.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			_, err = secrets.Create(ctx, &s, metav1.CreateOptions{})
			return ResultCreated, obj, err
		}
		if err != nil {
			return "", nil, err
		}
		if reflect.DeepEqual(existing.Data, s.Data) && existing.Type == s.Type && sameMap(existing.Labels, s.Labels) && sameMap(existing.Annotations, s.Annotations) && reflect.DeepEqual(existing.OwnerReferences, s.OwnerReferences) {
			return ResultUnchanged, obj, nil
		}
		s.ResourceVersion = existing.ResourceVersion
		_, err = secrets.Update(ctx, &s, metav1.UpdateOptions{})
		return ResultReplaced, obj, err
	}
	entry, ok := backup.Match(obj.GetKind(), obj.GetName())
	if !ok {
		return "", nil, fmt.Errorf("%s isn't in the backup registry", obj.GetKind())
	}
	client := w.c.Dynamic.Resource(entry.Resource).Namespace(w.c.Namespace)
	existing, err := client.Get(ctx, obj.GetName(), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		written, err := client.Create(ctx, obj, metav1.CreateOptions{})
		return ResultCreated, written, err
	}
	if err != nil {
		return "", nil, err
	}
	if sameContent(existing, obj) {
		return ResultUnchanged, existing, nil
	}
	obj.SetResourceVersion(existing.GetResourceVersion())
	obj.SetUID(existing.GetUID())
	written, err := client.Update(ctx, obj, metav1.UpdateOptions{})
	return ResultReplaced, written, err
}

// sameContent compares what a restore writes: spec, labels and annotations.
func sameContent(existing, desired *unstructured.Unstructured) bool {
	a, _, _ := unstructured.NestedFieldNoCopy(existing.Object, "spec")
	b, _, _ := unstructured.NestedFieldNoCopy(desired.Object, "spec")
	return reflect.DeepEqual(a, b) && sameMap(existing.GetLabels(), desired.GetLabels()) && sameMap(existing.GetAnnotations(), desired.GetAnnotations())
}

func sameMap(a, b map[string]string) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return reflect.DeepEqual(a, b)
}

func setAnnotation(obj *unstructured.Unstructured, key, value string) {
	annotations := obj.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	annotations[key] = value
	obj.SetAnnotations(annotations)
}

func agentResource() schema.GroupVersionResource {
	entry, _ := backup.Match("AgentInstance", "*")
	return entry.Resource
}

// parentsFirst orders agents so that every parent comes before its
// children: a child is never written before the record it points to.
func parentsFirst(agents []*unstructured.Unstructured) []*unstructured.Unstructured {
	byID := map[string]*unstructured.Unstructured{}
	for _, a := range agents {
		byID[a.GetName()] = a
	}
	depth := map[string]int{}
	var depthOf func(id string, seen map[string]bool) int
	depthOf = func(id string, seen map[string]bool) int {
		if d, ok := depth[id]; ok {
			return d
		}
		parent := specString(byID[id], "parentId")
		d := 0
		if parent != "" && byID[parent] != nil && !seen[parent] {
			seen[id] = true
			d = depthOf(parent, seen) + 1
		}
		depth[id] = d
		return d
	}
	for _, a := range agents {
		depthOf(a.GetName(), map[string]bool{})
	}
	out := append([]*unstructured.Unstructured(nil), agents...)
	sort.SliceStable(out, func(i, j int) bool {
		di, dj := depth[out[i].GetName()], depth[out[j].GetName()]
		if di != dj {
			return di < dj
		}
		return out[i].GetName() < out[j].GetName()
	})
	return out
}

const defaultLocalUsersSecret = "agenthive-local-users"

func usersSecretName(name string) string {
	if name == "" {
		return defaultLocalUsersSecret
	}
	return name
}
