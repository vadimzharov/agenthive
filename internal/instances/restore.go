package instances

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/apikeys"
	"github.com/vadimzharov/agenthive/internal/backup"
	"github.com/vadimzharov/agenthive/internal/backup/restore"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// Records restored from a backup (#994) carry the hold annotation until the
// controller connects them to the agent that kept running in their
// namespace, or finds that namespace gone and marks them Not deployed.

var (
	// ErrRestoreHold: the agent was restored from a backup and isn't
	// connected yet.
	ErrRestoreHold = errors.New("the agent was restored from a backup and isn't connected yet")
	// ErrNotDeployed: the action needs the agent's workload, and the agent
	// was restored from a backup without one. Start it first.
	ErrNotDeployed = errors.New("the agent was restored from a backup and isn't deployed: start it first")
)

// CredentialNeedsValueError: the agent uses credentials restored from a
// backup without their values. An edit, update or start copies
// credentials into the agent again, which would replace working copies with
// nothing, so it's refused until an admin gives them values.
type CredentialNeedsValueError struct{ Names []string }

func (e *CredentialNeedsValueError) Error() string {
	return "these credentials need a value after a restore from a backup: " + strings.Join(e.Names, ", ")
}

const (
	notDeployedMessage = "Restored from a backup. Its volumes were not restored."
	// settingsOutdatedCondition: the agent's Helm release was deployed
	// after its record was last updated, so it was edited after the backup.
	settingsOutdatedCondition = "SettingsMayBeOutOfDate"
	restoredCondition         = "Restored"
	restoreHoldRequeue        = time.Minute
	restoreWaitRequeue        = 15 * time.Second
	reasonNamespaceConflict   = "NamespaceConflict"
	// releaseClockSkew tolerates the Helm release being written moments
	// before the record's updatedAt in a normal apply.
	releaseClockSkew = 2 * time.Minute
)

func (s StoredSpec) onHold() bool      { return s.Restored == backup.HoldPending }
func (s StoredSpec) notDeployed() bool { return s.Restored == backup.HoldNotDeployed }

// restoreHeld: the record has no workload AgentHive may touch.
func (s StoredSpec) restoreHeld() bool { return s.Restored != "" }

// reconcileRestored handles a record on hold or Not deployed. It returns
// handled=false for every other record.
func (r *instanceReconciler) reconcileRestored(ctx context.Context, cr *v1alpha1.AgentInstance) (bool, reconcile.Result, error) {
	switch cr.Annotations[backup.HoldAnnotation] {
	case "":
		return false, reconcile.Result{}, nil
	case backup.HoldNotDeployed:
		// Nothing in the cluster until someone starts it.
		return true, reconcile.Result{}, nil
	}
	p := r.p
	// Only after the restart: while the restore is still writing, a
	// record's status may not be written yet.
	if allowed, err := restore.AllowsConnecting(ctx, p.k8s, p.store.namespace); err != nil || !allowed {
		return true, reconcile.Result{RequeueAfter: restoreWaitRequeue}, err
	}
	res, err := p.placeRestored(ctx, cr)
	if err == nil {
		p.finishRestoreIfConnected(ctx)
	}
	return true, res, err
}

func (p *Provisioner) placeRestored(ctx context.Context, cr *v1alpha1.AgentInstance) (reconcile.Result, error) {
	ns, err := p.k8s.CoreV1().Namespaces().Get(ctx, cr.Spec.Namespace, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		log.Printf("controller: instance %q (%s): restored without a namespace: not deployed", cr.Spec.Name, cr.Name)
		return reconcile.Result{}, p.store.setHold(ctx, cr, backup.HoldNotDeployed)
	case err != nil:
		return reconcile.Result{}, err
	case ns.DeletionTimestamp != nil:
		return reconcile.Result{RequeueAfter: namespaceGoneRequeue}, p.setRestoreReason(ctx, cr, "NamespaceTerminating", "waiting for namespace "+ns.Name+" to be deleted")
	case ns.Labels[instanceIDLabel] != cr.Name:
		return reconcile.Result{RequeueAfter: restoreHoldRequeue}, p.setRestoreReason(ctx, cr, reasonNamespaceConflict, "namespace "+ns.Name+" belongs to another agent or to none; the agent stays on hold")
	}
	return reconcile.Result{}, p.connectRestored(ctx, cr)
}

// FinishRestoreIfConnected ends a restore in PhaseConnecting once every
// record on hold has been connected, marked Not deployed, or left on hold
// because its namespace belongs to something else. AgentHive calls it at
// startup too, for a restore with no agents to connect.
func (p *Provisioner) FinishRestoreIfConnected(ctx context.Context) { p.finishRestoreIfConnected(ctx) }

func (p *Provisioner) finishRestoreIfConnected(ctx context.Context) {
	specs, err := p.store.ListSpecs(ctx)
	if err != nil {
		log.Printf("restore: listing agents: %v", err)
		return
	}
	waiting := 0
	var left []string
	for _, s := range specs {
		if !s.onHold() {
			continue
		}
		if c := apiMeta.FindStatusCondition(s.Conditions, restoredCondition); c != nil && c.Reason == reasonNamespaceConflict {
			left = append(left, s.ID)
			continue
		}
		waiting++
	}
	done, err := restore.FinishConnecting(ctx, p.k8s, p.store.namespace, waiting, left, time.Now())
	if err != nil {
		log.Printf("restore: finishing: %v", err)
	} else if done {
		log.Printf("restore: all agents placed (%d left on hold); the install is unblocked", len(left))
	}
}

func (p *Provisioner) setRestoreReason(ctx context.Context, cr *v1alpha1.AgentInstance, reason, message string) error {
	return p.store.UpdateStatus(ctx, cr.Name, func(s *v1alpha1.AgentInstanceStatus) {
		apiMeta.SetStatusCondition(&s.Conditions, metav1.Condition{Type: restoredCondition, Status: metav1.ConditionFalse, Reason: reason, Message: message, ObservedGeneration: cr.Generation})
	})
}

// connectRestored connects a record on hold to the agent in its namespace:
// the restored status stays, the current spec counts as applied, the
// agent's key is registered, the finalizer is added and the hold removed,
// in that order. Nothing is rendered, so no pod restarts.
func (p *Provisioner) connectRestored(ctx context.Context, cr *v1alpha1.AgentInstance) error {
	spec := crToSpec(cr)
	outdated, err := p.releaseNewerThanRecord(ctx, cr)
	if err != nil {
		return err
	}
	request := cr.Annotations[requestAnnotation]
	if err := p.store.UpdateStatus(ctx, cr.Name, func(s *v1alpha1.AgentInstanceStatus) {
		s.Provisioning = false
		s.ReconcileError = ""
		s.ObservedRequest = request
		s.ObservedGeneration = cr.Generation
		if s.CreatedAt == nil {
			created := cr.CreationTimestamp
			s.CreatedAt = &created
		}
		apiMeta.SetStatusCondition(&s.Conditions, metav1.Condition{Type: restoredCondition, Status: metav1.ConditionTrue, Reason: "Connected", Message: "Restored from a backup and connected to the agent that kept running", ObservedGeneration: cr.Generation})
		if outdated {
			apiMeta.SetStatusCondition(&s.Conditions, metav1.Condition{Type: settingsOutdatedCondition, Status: metav1.ConditionTrue, Reason: "EditedAfterBackup", Message: "The agent was changed after the backup was made. The next edit applies the restored settings: check them first.", ObservedGeneration: cr.Generation})
		}
	}); err != nil {
		return err
	}
	if p.instanceKeys != nil && (agenthiveAccessCapability{}).Enabled(spec) {
		id, err := p.instanceKeys.RegisterInstanceKey(ctx, spec.ID, spec.Namespace, "agenthive-access: orchestrator")
		switch {
		case errors.Is(err, apikeys.ErrNoInstanceKey):
			// The agent never got a key; the next edit issues one.
			log.Printf("controller: instance %q (%s): no access key to register", spec.Name, spec.ID)
		case err != nil:
			return fmt.Errorf("registering the agent's access key: %w", err)
		case p.instanceKeyAudit != nil:
			p.instanceKeyAudit(ctx, "register", spec, id, "system:restore", nil)
		}
	}
	if err := p.store.EnsureFinalizer(ctx, cr); err != nil {
		return err
	}
	if err := p.store.setHold(ctx, cr, ""); err != nil {
		return err
	}
	log.Printf("controller: instance %q (%s): connected after a restore", spec.Name, spec.ID)
	// As at startup: the fleet's policies and CA, now from the restored
	// settings. Neither restarts a pod.
	spec.Restored = ""
	if err := p.ensureNetworkPoliciesForSpec(ctx, spec); err != nil {
		log.Printf("controller: instance %q: network policies after connecting: %v", spec.Name, err)
	}
	if err := p.applyEgress(ctx, spec); err != nil {
		log.Printf("controller: instance %q: egress policies after connecting: %v", spec.Name, err)
	}
	if p.internalTLS != nil {
		if err := p.internalTLS.PublishNamespace(ctx, spec.Namespace); err != nil {
			log.Printf("controller: instance %q: publishing the CA after connecting: %v", spec.Name, err)
		}
	}
	return nil
}

// releaseNewerThanRecord reports whether the agent's Helm release was
// deployed after the record was last updated: then the agent was edited
// after the backup was made.
func (p *Provisioner) releaseNewerThanRecord(ctx context.Context, cr *v1alpha1.AgentInstance) (bool, error) {
	recorded := cr.Status.UpdatedAt
	if recorded == nil {
		recorded = cr.Status.CreatedAt
	}
	if recorded == nil {
		return false, nil
	}
	secrets, err := p.k8s.CoreV1().Secrets(cr.Spec.Namespace).List(ctx, metav1.ListOptions{LabelSelector: "owner=helm,status=deployed"})
	if err != nil {
		return false, fmt.Errorf("reading the agent's release: %w", err)
	}
	for _, s := range secrets.Items {
		if s.Type == "helm.sh/release.v1" && s.CreationTimestamp.After(recorded.Add(releaseClockSkew)) {
			return true, nil
		}
	}
	return false, nil
}

// setHold sets the hold annotation, or removes it when value is empty.
func (s *Store) setHold(ctx context.Context, cr *v1alpha1.AgentInstance, value string) error {
	var annotation any
	if value != "" {
		annotation = value
	}
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{"uid": string(cr.UID), "annotations": map[string]any{backup.HoldAnnotation: annotation}}})
	if err != nil {
		return err
	}
	if _, err := s.crs().Patch(ctx, cr.Name, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
		if apierrors.IsNotFound(err) {
			return ErrNotFound
		}
		return err
	}
	s.notifyChange(cr.Name)
	return nil
}

// checkRestoredChange refuses a change to an agent on hold, and one that
// would copy a credential that needs a value into it.
func (p *Provisioner) checkRestoredChange(ctx context.Context, spec StoredSpec) error {
	if spec.onHold() {
		return ErrRestoreHold
	}
	return p.checkCredentialsHaveValues(ctx, spec)
}

func (p *Provisioner) checkCredentialsHaveValues(ctx context.Context, spec StoredSpec) error {
	metadata := p.credentialMetadata(ctx)
	if len(metadata) == 0 {
		return nil
	}
	refs := []string{}
	if spec.SSHCredentialID != "" {
		refs = append(refs, spec.SSHCredentialID)
	} else if spec.SSHCredentialName != "" {
		refs = append(refs, spec.SSHCredentialName)
	}
	refs = append(refs, credentialRefs(spec.EnvCredentialIDs, spec.EnvCredentialNames)...)
	refs = append(refs, credentialRefs(spec.DockerConfigCredentialIDs, spec.DockerConfigCredentialNames)...)
	refs = append(refs, credentialRefs(spec.FileCredentialIDs, spec.FileCredentialNames)...)
	var names []string
	for _, ref := range refs {
		if cred, ok := metadata[ref]; ok && cred.NeedsValue && !slices.Contains(names, cred.Name) {
			names = append(names, cred.Name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)
	return &CredentialNeedsValueError{Names: names}
}

// startNotDeployed runs the normal create for an agent restored without a
// namespace: a new namespace, empty volumes, the repositories cloned again,
// new passwords and a new agent key. A task agent runs its task again.
func (p *Provisioner) startNotDeployed(ctx context.Context, spec StoredSpec) (*Instance, error) {
	if err := p.checkCredentialsHaveValues(ctx, spec); err != nil {
		return nil, err
	}
	cr, err := p.store.GetCR(ctx, spec.ID)
	if err != nil {
		return nil, err
	}
	if cr.Annotations[backup.HoldAnnotation] != backup.HoldNotDeployed {
		return nil, ErrAlreadyRunning
	}
	if _, err := p.k8s.CoreV1().Namespaces().Get(ctx, spec.Namespace, metav1.GetOptions{}); err == nil {
		return nil, fmt.Errorf("%w: namespace %s exists", ErrNamespaceTaken, spec.Namespace)
	} else if !apierrors.IsNotFound(err) {
		return nil, err
	}
	// The status first, while the controller still leaves the record alone:
	// it must see a create, not an update of a workload that isn't there.
	if err := p.store.UpdateStatus(ctx, spec.ID, func(s *v1alpha1.AgentInstanceStatus) {
		created := s.CreatedAt
		*s = v1alpha1.AgentInstanceStatus{Provisioning: true, CreatedAt: created}
		if created == nil {
			now := metav1.Now()
			s.CreatedAt = &now
		}
		if spec.Mode == "task" {
			s.TaskStatus = "Running"
		}
	}); err != nil {
		return nil, err
	}
	reqID, err := newRequestID()
	if err != nil {
		return nil, err
	}
	spec.Stopped = false
	// The spec while the hold still keeps the controller away, then the
	// hold's removal together with a new request: the controller only
	// wakes up for a new request, and then sees the whole create.
	if err := p.store.SaveSpec(ctx, spec, reqID); err != nil {
		return nil, err
	}
	latest, err := p.store.GetCR(ctx, spec.ID)
	if err != nil {
		return nil, err
	}
	if reqID, err = newRequestID(); err != nil {
		return nil, err
	}
	if err := p.store.releaseHold(ctx, latest, reqID); err != nil {
		return nil, err
	}
	spec.Restored = ""
	return p.finishRequest(ctx, spec, reqID, false)
}

// releaseHold removes the hold and sets a new request in one patch.
func (s *Store) releaseHold(ctx context.Context, cr *v1alpha1.AgentInstance, requestID string) error {
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{"uid": string(cr.UID), "annotations": map[string]any{backup.HoldAnnotation: nil, requestAnnotation: requestID}}})
	if err != nil {
		return err
	}
	if _, err := s.crs().Patch(ctx, cr.Name, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
		if apierrors.IsNotFound(err) {
			return ErrNotFound
		}
		return err
	}
	s.notifyChange(cr.Name)
	return nil
}

// deleteRestored removes the record of an agent on hold or not deployed,
// and nothing else: without the finalizer there's no teardown, and the
// agent's namespace, key and volumes, if any, stay as they are.
func (p *Provisioner) deleteRestored(ctx context.Context, spec StoredSpec, wait bool) error {
	cr, err := p.store.GetCR(ctx, spec.ID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if cr.Annotations[deletionProtectionAnnotation] == "true" && cr.DeletionTimestamp == nil {
		return ErrDeletionProtected
	}
	if p.instanceKeys != nil {
		// Only AgentHive's side: the key in the agent's namespace isn't ours
		// to delete while the agent isn't connected.
		if err := p.instanceKeys.RevokeInstanceKey(ctx, spec.ID, ""); err != nil {
			return fmt.Errorf("revoking instance access key: %w", err)
		}
	}
	reqID, err := newRequestID()
	if err != nil {
		return err
	}
	if err := p.store.RequestDelete(ctx, cr, reqID); err != nil {
		return fmt.Errorf("deleting instance record: %w", err)
	}
	if wait {
		return p.store.WaitForDeletion(ctx, spec.ID, reqID)
	}
	return nil
}

// skipRestored filters out records that have no workload AgentHive may
// touch, for loops that change every agent's namespace.
func skipRestored(specs []StoredSpec) []StoredSpec {
	out := specs[:0:0]
	for _, s := range specs {
		if !s.restoreHeld() {
			out = append(out, s)
		}
	}
	return out
}
