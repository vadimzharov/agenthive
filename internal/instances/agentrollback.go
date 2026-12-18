package instances

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/backup"
	"github.com/vadimzharov/agenthive/internal/backup/archive"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

var ErrRollbackQuota = errors.New("agent namespace storage quota cannot hold replacement volumes")

// AgentRollbackPlan binds a restore plan to the existing agent generation.
type AgentRollbackPlan struct {
	RestorePlan     *AgentRestorePlan           `json:"restorePlan"`
	SettingsChanges []AgentRestoreSettingChange `json:"settingsChanges"`
	Generation      int64                       `json:"generation"`
	Checksum        string                      `json:"checksum"`
	// DeployFromFile is true for a Not deployed agent: the restore creates
	// the namespace and fills volumes, rather than replacing existing ones.
	DeployFromFile bool `json:"deployFromFile,omitempty"`
}

// PlanAgentRollback previews restoring a backup over an existing agent.
func (p *Provisioner) PlanAgentRollback(ctx context.Context, id string, backup *AgentBackup, opts AgentRollbackOptions) (*AgentRollbackPlan, error) {
	spec, err := p.store.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if spec.Mode == "task" {
		return nil, fmt.Errorf("%w: task agents can't be rolled back", ErrRestoreRefused)
	}
	if string(spec.AgentType) != string(backup.Spec.AgentType) {
		return nil, fmt.Errorf("%w: the backup is of a %s agent; this one is %s", ErrRestoreRefused, backup.Spec.AgentType, spec.AgentType)
	}
	restore, err := p.PlanAgentRestore(ctx, backup, AgentRestoreOptions{Credentials: opts.Credentials})
	if err != nil {
		return nil, err
	}
	restore.Name = spec.Name
	restore.NameAvailable = true
	restore.NameError, restore.nameErr = "", nil

	changes := rollbackSettingsDiff(*spec, backup.Spec)

	if spec.notDeployed() {
		// Not deployed: include generation in the checksum so a Start
		// (which changes the hold) is detected as a plan change.
		record, err := p.store.GetRecord(ctx, id)
		if err != nil {
			return nil, err
		}
		gen := record.GetGeneration()
		plan := &AgentRollbackPlan{RestorePlan: restore, SettingsChanges: changes, Generation: gen, DeployFromFile: true}
		plan.Checksum = rollbackChecksum(plan)
		return plan, nil
	}

	record, err := p.store.GetRecord(ctx, id)
	if err != nil {
		return nil, err
	}
	gen := record.GetGeneration()
	plan := &AgentRollbackPlan{RestorePlan: restore, SettingsChanges: changes, Generation: gen}
	plan.Checksum = rollbackChecksum(plan)
	return plan, nil
}

func rollbackChecksum(plan *AgentRollbackPlan) string {
	c := *plan
	c.Checksum = ""
	b, _ := json.Marshal(c)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// RollbackAgent restores the selected backup over an existing persistent agent.
func (p *Provisioner) RollbackAgent(ctx context.Context, id string, b *AgentBackup, plan *AgentRollbackPlan, checksum string, opts AgentRollbackOptions, src *archive.Reader, transfer RestoreTransfer) (*Instance, error) {
	if transfer != nil {
		defer transfer.Invalidate()
	}
	if plan == nil || plan.Checksum != checksum || rollbackChecksum(plan) != checksum {
		return nil, ErrRestorePlanChanged
	}
	spec, err := p.store.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if spec.Backup != nil {
		return nil, ErrBackupConflict
	}
	record, err := p.store.GetRecord(ctx, id)
	if err != nil {
		return nil, err
	}
	if record.GetGeneration() != plan.Generation {
		return nil, ErrRestorePlanChanged
	}
	if err := p.checkRollbackQuota(ctx, *spec, plan.RestorePlan); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	state := &BackupState{StartedAt: now, RenewedAt: now, WasRunning: !spec.Stopped, Holder: backupHolder, Operation: BackupOpRestore}
	if err := p.store.SetBackupState(ctx, id, state); err != nil {
		return nil, err
	}
	p.backups.mu.Lock()
	if p.backups.active == nil {
		p.backups.active = map[string]bool{}
	}
	p.backups.active[id] = true
	p.backups.mu.Unlock()
	defer func() {
		p.backups.mu.Lock()
		delete(p.backups.active, id)
		p.backups.mu.Unlock()
		_ = p.store.SetBackupState(context.WithoutCancel(ctx), id, nil)
	}()
	var stateMu sync.Mutex
	currentState := func() BackupState {
		stateMu.Lock()
		defer stateMu.Unlock()
		return *state
	}
	renewCtx, stopRenew := context.WithCancel(ctx)
	defer stopRenew()
	go p.renewBackupState(renewCtx, id, currentState)
	old := cloneStringMap(spec.VolumeClaimNames)
	if old == nil {
		old = map[string]string{}
	}
	for _, v := range plan.RestorePlan.Volumes {
		if v.Restored {
			old[v.Role] = volumeClaimName(*spec, v.Role)
		}
	}
	newNames := map[string]string{}
	for _, v := range plan.RestorePlan.Volumes {
		if v.Restored {
			current := volumeClaimName(*spec, v.Role)
			name, err := nextRollbackClaim(ctx, current, p.k8s, spec.Namespace)
			if err != nil {
				return nil, err
			}
			newNames[v.Role] = name
		}
	}
	working := *spec
	working.VolumeClaimNames = cloneStringMap(newNames)
	if err := p.ensureRollbackClaims(ctx, working, plan.RestorePlan); err != nil {
		p.deleteRollbackClaims(ctx, spec.Namespace, newNames)
		return nil, err
	}
	if err := p.fillVolumes(ctx, working, b, plan.RestorePlan, src, transfer); err != nil {
		p.deleteRollbackClaims(ctx, spec.Namespace, newNames)
		return nil, err
	}
	wasRunning := !spec.Stopped
	ops := p.backupOperations()
	if wasRunning {
		if err := ops.stop(ctx, id); err != nil {
			p.deleteRollbackClaims(ctx, spec.Namespace, newNames)
			return nil, err
		}
	}
	updatedSpec, err := p.store.GetByID(ctx, id)
	if err != nil {
		p.deleteRollbackClaims(ctx, spec.Namespace, newNames)
		return nil, err
	}
	updated := *updatedSpec
	updated.VolumeClaimNames = newNames
	rollbackClaimSizes(&updated, plan.RestorePlan)
	if opts.RestoreSettingsEnabled() {
		copyRollbackSettings(&updated, b.Spec, plan.RestorePlan, opts.Credentials)
	}
	reqID, err := newRequestID()
	if err != nil {
		p.deleteRollbackClaims(ctx, spec.Namespace, newNames)
		return nil, err
	}
	if err := p.store.SaveSpec(ctx, updated, reqID); err != nil {
		p.deleteRollbackClaims(ctx, spec.Namespace, newNames)
		if wasRunning {
			_ = ops.start(context.WithoutCancel(ctx), id)
		}
		return nil, err
	}
	if wasRunning {
		if err := ops.start(ctx, id); err != nil {
			undoCurrent, readErr := p.store.GetByID(context.WithoutCancel(ctx), id)
			if readErr == nil {
				undoSpec := *undoCurrent
				undoSpec.VolumeClaimNames = cloneStringMap(old)
				undoReqID, _ := newRequestID()
				_ = p.store.SaveSpec(context.WithoutCancel(ctx), undoSpec, undoReqID)
			}
			_ = ops.start(context.WithoutCancel(ctx), id)
			return nil, err
		}
	}
	if wasRunning {
		podName := updated.podName()
		if err := ops.waitPodRunning(ctx, spec.Namespace, podName); err != nil {
			undoCurrent, readErr := p.store.GetByID(context.WithoutCancel(ctx), id)
			if readErr == nil {
				undoSpec := *undoCurrent
				undoSpec.VolumeClaimNames = cloneStringMap(old)
				undoReqID, _ := newRequestID()
				_ = p.store.SaveSpec(context.WithoutCancel(ctx), undoSpec, undoReqID)
			}
			_ = ops.start(context.WithoutCancel(ctx), id)
			return nil, err
		}
	}
	p.deleteRollbackClaims(ctx, spec.Namespace, old)
	return p.Get(ctx, id)
}

// RestoreNotDeployed deploys a Not deployed agent with volumes filled from
// a backup file. It reuses the backupFill mechanism from PR A: registers a
// fill, sets the token, starts the agent the way Start does for a Not
// deployed agent, and fills when the controller's Restore from backup step
// allows it. With restoreSettings false, the record's settings stay as they
// are; with true, the backup's settings apply first (same field rules as
// rollback). Answer 200 with the agent when installed, like PR A.
func (p *Provisioner) RestoreNotDeployed(ctx context.Context, id string, b *AgentBackup, plan *AgentRollbackPlan, checksum string, opts AgentRollbackOptions, src *archive.Reader, transfer RestoreTransfer) (*Instance, error) {
	if transfer != nil {
		defer transfer.Invalidate()
	}
	if plan == nil || plan.Checksum != checksum || rollbackChecksum(plan) != checksum {
		return nil, ErrRestorePlanChanged
	}
	spec, err := p.store.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if spec.Backup != nil {
		return nil, ErrBackupConflict
	}
	if !spec.notDeployed() {
		return nil, fmt.Errorf("%w: the agent is not in the Not deployed phase", ErrRestoreRefused)
	}
	// Generation check: refuse if the agent left Not deployed since the
	// preview (e.g. someone pressed Start).
	record, err := p.store.GetRecord(ctx, id)
	if err != nil {
		return nil, err
	}
	if record.GetGeneration() != plan.Generation {
		return nil, ErrRestorePlanChanged
	}

	// Take the backup lock so a second restore, a backup, or a Start
	// can't run on the same agent at the same time.
	now := time.Now().UTC()
	state := &BackupState{StartedAt: now, RenewedAt: now, WasRunning: false, Holder: backupHolder, Operation: BackupOpRestore}
	if err := p.store.SetBackupState(ctx, id, state); err != nil {
		return nil, err
	}
	p.backups.mu.Lock()
	if p.backups.active == nil {
		p.backups.active = map[string]bool{}
	}
	p.backups.active[id] = true
	p.backups.mu.Unlock()
	defer func() {
		p.backups.mu.Lock()
		delete(p.backups.active, id)
		p.backups.mu.Unlock()
		_ = p.store.SetBackupState(context.WithoutCancel(ctx), id, nil)
	}()
	var stateMu sync.Mutex
	currentState := func() BackupState {
		stateMu.Lock()
		defer stateMu.Unlock()
		return *state
	}
	renewCtx, stopRenew := context.WithCancel(ctx)
	defer stopRenew()
	go p.renewBackupState(renewCtx, id, currentState)

	// Keep the original spec for rollback on failure.
	original := *spec

	// Apply backup settings if requested.
	working := *spec
	if opts.RestoreSettingsEnabled() {
		copyRollbackSettings(&working, b.Spec, plan.RestorePlan, opts.Credentials)
	}
	// Set volume sizes from the plan.
	for _, v := range plan.RestorePlan.Volumes {
		switch v.Role {
		case "config":
			working.StorageConfigSize = v.RestoreSize
		case "data":
			working.StorageDataSize = v.RestoreSize
		case "workspace":
			working.StorageWorkspaceSize = v.RestoreSize
		}
	}

	// Register a fill and set the token.
	token, fill := p.fills.add()
	defer p.fills.remove(token)
	working.BackupFill = token

	// Start the agent: set status, save spec with fill token, release hold.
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
	working.Stopped = false
	if err := p.store.SaveSpec(ctx, working, reqID); err != nil {
		return nil, err
	}
	if err := p.store.setBackupFill(ctx, spec.ID, token); err != nil {
		return nil, err
	}
	cr, err := p.store.GetCR(ctx, spec.ID)
	if err != nil {
		return nil, err
	}
	reqID2, err := newRequestID()
	if err != nil {
		return nil, err
	}
	if err := p.store.releaseHold(ctx, cr, reqID2); err != nil {
		return nil, err
	}

	// Wait for the controller to reach the restore step.
	if err := p.waitFillReady(ctx, id, fill); err != nil {
		fill.finish(err)
		p.undoNotDeployedRestore(ctx, id, original, true)
		return nil, err
	}

	// Fill volumes from the backup.
	currentSpec, err := p.store.GetByID(ctx, id)
	if err != nil {
		fill.finish(err)
		p.undoNotDeployedRestore(ctx, id, original, false)
		return nil, err
	}
	if err := p.fillVolumes(ctx, *currentSpec, b, plan.RestorePlan, src, transfer); err != nil {
		fill.finish(err)
		p.undoNotDeployedRestore(ctx, id, original, false)
		return nil, err
	}

	// Volumes filled; let the controller finish the install.
	fill.finish(nil)
	log.Printf("restore %s: volumes filled from the backup of %s (%s) for Not deployed agent", id, b.Manifest.Agent.Name, b.Manifest.Agent.ID)
	inst, err := p.finishRequest(ctx, *currentSpec, reqID2, true)
	if err == nil {
		if err := p.store.removeBackupFill(context.WithoutCancel(ctx), id); err != nil {
			log.Printf("restore %s: removing the %s annotation: %v", id, backupFillAnnotation, err)
		}
	}
	return inst, err
}

// undoNotDeployedRestore tears down a failed Not deployed restore. It does
// NOT delete the agent record. Instead it:
//   - tears down the Helm release, namespace and claims (if already deployed);
//   - restores the original spec (settings, sizes, Stopped, no BackupFill);
//   - re-sets the Not deployed hold so the agent can be tried again or
//     started empty.
func (p *Provisioner) undoNotDeployedRestore(ctx context.Context, id string, original StoredSpec, beforeDeploy bool) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()

	if beforeDeploy {
		// The hold was released but the fill wasn't ready yet; the
		// controller may not have created the namespace. Just reset
		// the status and spec.
		original.Stopped = true
		original.BackupFill = ""
		_ = p.store.removeBackupFill(cleanup, id)
		_ = p.store.SaveSpec(cleanup, original, "")
		_ = p.store.UpdateStatus(cleanup, id, func(s *v1alpha1.AgentInstanceStatus) {
			*s = v1alpha1.AgentInstanceStatus{Provisioning: false, CreatedAt: s.CreatedAt}
		})
		cr, err := p.store.GetCR(cleanup, id)
		if err == nil {
			_ = p.store.setHold(cleanup, cr, backup.HoldNotDeployed)
		}
		return
	}

	// Already deployed: tear down what the attempt created.
	if err := p.helm.Uninstall(cleanup, original.Namespace, original.releaseName()); err != nil && !apierrors.IsNotFound(err) {
		log.Printf("restore %s: uninstalling release after failed Not deployed restore: %v", id, err)
	}
	if err := p.k8s.CoreV1().Namespaces().Delete(cleanup, original.Namespace, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		log.Printf("restore %s: deleting namespace after failed Not deployed restore: %v", id, err)
	}

	// Restore the original spec and re-set the hold.
	original.Stopped = true
	original.BackupFill = ""
	_ = p.store.removeBackupFill(cleanup, id)
	_ = p.store.SaveSpec(cleanup, original, "")
	_ = p.store.UpdateStatus(cleanup, id, func(s *v1alpha1.AgentInstanceStatus) {
		*s = v1alpha1.AgentInstanceStatus{Provisioning: false, CreatedAt: s.CreatedAt}
	})
	cr, err := p.store.GetCR(cleanup, id)
	if err == nil {
		_ = p.store.setHold(cleanup, cr, backup.HoldNotDeployed)
	}
}

func nextRollbackClaim(ctx context.Context, current string, client kubernetes.Interface, namespace string) (string, error) {
	base := current
	if i := strings.LastIndex(base, "-r"); i > 0 {
		if _, err := strconv.Atoi(base[i+2:]); err == nil {
			base = base[:i]
		}
	}
	for n := 1; n <= 1000; n++ {
		name := base + "-r" + strconv.Itoa(n)
		if err := ctx.Err(); err != nil {
			return "", err
		}
		_, err := client.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return name, nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("too many rollback claims for %s", base)
}

func (p *Provisioner) checkRollbackQuota(ctx context.Context, spec StoredSpec, plan *AgentRestorePlan) error {
	quotas, err := p.k8s.CoreV1().ResourceQuotas(spec.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}
	var additional resource.Quantity
	for _, v := range plan.Volumes {
		if v.Restored {
			q, err := resource.ParseQuantity(v.RestoreSize)
			if err != nil {
				return err
			}
			additional.Add(q)
		}
	}
	for _, quota := range quotas.Items {
		hard, ok := quota.Status.Hard[corev1.ResourceRequestsStorage]
		if !ok {
			hard, ok = quota.Spec.Hard[corev1.ResourceRequestsStorage]
		}
		if !ok {
			continue
		}
		used := quota.Status.Used[corev1.ResourceRequestsStorage]
		total := used.DeepCopy()
		total.Add(additional)
		if total.Cmp(hard) > 0 {
			return fmt.Errorf("%w: hard %s, used %s, additional %s", ErrRollbackQuota, hard.String(), used.String(), additional.String())
		}
	}
	return nil
}

func (p *Provisioner) ensureRollbackClaims(ctx context.Context, spec StoredSpec, plan *AgentRestorePlan) error {
	for _, v := range plan.Volumes {
		if v.Restored {
			if err := p.ensureHelmAdoptablePVC(ctx, spec, v.Role, v.RestoreSize); err != nil {
				return err
			}
		}
	}
	return nil
}

func mergeClaimNames(old, new map[string]string) map[string]string {
	out := cloneStringMap(old)
	for k, v := range new {
		if _, ok := out[k]; !ok {
			out[k] = v
		}
	}
	return out
}

func (p *Provisioner) deleteRollbackClaims(ctx context.Context, namespace string, names map[string]string) {
	for _, name := range names {
		if name != "" {
			_ = p.k8s.CoreV1().PersistentVolumeClaims(namespace).Delete(ctx, name, metav1.DeleteOptions{})
		}
	}
}

func rollbackClaimSizes(dst *StoredSpec, plan *AgentRestorePlan) {
	for _, v := range plan.Volumes {
		if !v.Restored {
			continue
		}
		current := specVolumeSize(*dst, v.Role)
		if current == "" {
			continue
		}
		currentQ, err := resource.ParseQuantity(current)
		if err != nil {
			continue
		}
		restoreQ, err := resource.ParseQuantity(v.RestoreSize)
		if err != nil {
			continue
		}
		if restoreQ.Cmp(currentQ) > 0 {
			switch v.Role {
			case "config":
				dst.StorageConfigSize = v.RestoreSize
			case "data":
				dst.StorageDataSize = v.RestoreSize
			case "workspace":
				dst.StorageWorkspaceSize = v.RestoreSize
			}
		}
	}
}
