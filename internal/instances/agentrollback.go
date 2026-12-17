package instances

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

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

func rollbackSettingsDiff(current, backup StoredSpec) []AgentRestoreSettingChange {
	// These fields are safe display values; credential material and IDs are omitted.
	fields := [][3]string{{"agentType", string(current.AgentType), string(backup.AgentType)}, {"llmBaseUrl", current.LLMBaseURL, backup.LLMBaseURL}, {"storageConfigSize", current.StorageConfigSize, backup.StorageConfigSize}, {"storageDataSize", current.StorageDataSize, backup.StorageDataSize}, {"storageWorkspaceSize", current.StorageWorkspaceSize, backup.StorageWorkspaceSize}}
	var out []AgentRestoreSettingChange
	for _, f := range fields {
		if f[1] != f[2] {
			out = append(out, AgentRestoreSettingChange{Field: f[0], Current: f[1], Backup: f[2]})
		}
	}
	return out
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
	state := &BackupState{StartedAt: now, RenewedAt: now, WasRunning: !spec.Stopped, Holder: backupHolder}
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
	updated := *spec
	updated.VolumeClaimNames = newNames
	rollbackClaimSizes(&updated, plan.RestorePlan)
	if opts.RestoreSettingsEnabled() {
		copyRollbackSettings(&updated, b.Spec, plan.RestorePlan)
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
			undoSpec := *spec
			undoSpec.VolumeClaimNames = mergeClaimNames(spec.VolumeClaimNames, newNames)
			undoReqID, _ := newRequestID()
			_ = p.store.SaveSpec(context.WithoutCancel(ctx), undoSpec, undoReqID)
			_ = ops.start(context.WithoutCancel(ctx), id)
			return nil, err
		}
	}
	if wasRunning {
		podName := spec.releaseName() + "-0"
		if err := ops.waitPodRunning(ctx, spec.Namespace, podName); err != nil {
			undoSpec := *spec
			undoSpec.VolumeClaimNames = mergeClaimNames(spec.VolumeClaimNames, newNames)
			undoReqID, _ := newRequestID()
			_ = p.store.SaveSpec(context.WithoutCancel(ctx), undoSpec, undoReqID)
			_ = ops.start(context.WithoutCancel(ctx), id)
			return nil, err
		}
	}
	p.deleteRollbackClaims(ctx, spec.Namespace, old)
	return p.Get(ctx, id)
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

func copyRollbackSettings(dst *StoredSpec, src StoredSpec, plan *AgentRestorePlan) {
	dst.AgentType = src.AgentType
	dst.LLMBaseURL, dst.LLMModels = src.LLMBaseURL, append([]string(nil), src.LLMModels...)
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

