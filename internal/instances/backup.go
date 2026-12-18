package instances

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"

	"github.com/vadimzharov/agenthive/internal/backup"
	"github.com/vadimzharov/agenthive/internal/backup/archive"
)

const (
	// backupAnnotation marks an AgentInstance while a backup runs. Its value
	// is a JSON BackupState. It survives an AgentHive restart, so the sweep
	// can start an agent that a lost stream left stopped.
	backupAnnotation = "agenthive.io/backup"
	// transferLabel marks the helper pods that copy an agent's volumes.
	transferLabel = "agenthive.io/transfer"
	// MaxConcurrentBackups bounds copies across the fleet.
	MaxConcurrentBackups = 2
	// backupRenewEvery is how often a running stream renews its annotation.
	backupRenewEvery = time.Minute
	// backupStaleAfter is how long an annotation may go unrenewed before
	// the sweep treats its stream as lost.
	backupStaleAfter = 5 * time.Minute
	// backupPodWait bounds waiting for the agent pod to go away and for
	// the helper pod to start.
	backupPodWait   = 10 * time.Minute
	backupContainer = "backup"
)

// BackupVolumeRoles lists the volumes a backup can contain, in file order.
var BackupVolumeRoles = []string{"config", "data", "workspace", "code-server-data"}

var (
	// ErrBackupTaskMode refuses backups of task agents.
	ErrBackupTaskMode = errors.New("task agents can't be backed up")
	// ErrBackupConflict refuses a backup the agent's state doesn't allow.
	ErrBackupConflict = errors.New("the agent can't be backed up now")
	// ErrBackupLimit refuses a backup while the fleet-wide limit is reached.
	ErrBackupLimit = errors.New("too many backups are running")
	// ErrBackupVolume refuses an unknown or absent volume.
	ErrBackupVolume = errors.New("unknown volume")
	// ErrBackupInProgress refuses a change to an agent that is being backed up.
	ErrBackupInProgress = errors.New("the agent is being backed up")
)

// backupHolder identifies this process in the annotations it writes.
var backupHolder = func() string {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}()

// BackupState is the value of the agenthive.io/backup annotation.
type BackupState struct {
	StartedAt  time.Time `json:"startedAt"`
	RenewedAt  time.Time `json:"renewedAt"`
	WasRunning bool      `json:"wasRunning"`
	Holder     string    `json:"holder"`
	// Transfer is how the volumes are copied (TransferDirect or
	// TransferExec), once that is decided; Reason says why the Kubernetes
	// API is used.
	Transfer string `json:"transfer,omitempty"`
	Reason   string `json:"reason,omitempty"`
	// Operation is BackupOpRestore while a backup file is restored over
	// the agent; empty for a backup.
	Operation string `json:"operation,omitempty"`
}

// BackupOpRestore marks a lock held by a restore from a backup file.
const BackupOpRestore = "restore"

// Message is the agent's status message while it's being backed up.
func (s *BackupState) Message() string {
	if s.Operation == BackupOpRestore {
		return "restoring from a backup file"
	}
	switch s.Transfer {
	case TransferDirect:
		return "backing up (direct connection)"
	case TransferExec:
		return "backing up through the Kubernetes API: " + s.Reason
	}
	return "backing up"
}

func parseBackupState(value string) *BackupState {
	if value == "" {
		return nil
	}
	var state BackupState
	if err := json.Unmarshal([]byte(value), &state); err != nil {
		// A malformed value still marks the agent as being backed up;
		// a zero RenewedAt makes it stale, so the sweep clears it.
		return &BackupState{}
	}
	return &state
}

func (s *BackupState) stale(now time.Time) bool {
	return now.Sub(s.RenewedAt) > backupStaleAfter
}

// BackupVolume is one volume of a planned backup.
type BackupVolume struct {
	Role      string `json:"-"`
	ClaimName string `json:"-"`
	Size      string `json:"size"`
	// UsedBytes is unknown before the copy: the helper pod measures it.
	UsedBytes *int64 `json:"usedBytes"`
}

// BackupPlan is what a download will copy, checked when the link is made.
type BackupPlan struct {
	InstanceID string
	Name       string
	Volumes    []BackupVolume
	LeftOut    []string
}

// backupOps are the cluster operations a backup needs. Tests replace them.
type backupOps interface {
	stop(ctx context.Context, id string) error
	start(ctx context.Context, id string) error
	waitPodRunning(ctx context.Context, namespace, pod string) error
	exec(ctx context.Context, namespace, pod string, command []string) (io.ReadCloser, error)
	// execStdin runs command with stdin, for unpacking a restore.
	execStdin(ctx context.Context, namespace, pod string, command []string, stdin io.Reader) error
}

type provisionerBackupOps struct{ p *Provisioner }

func (o provisionerBackupOps) stop(ctx context.Context, id string) error {
	_, err := o.p.Stop(ctx, id)
	if errors.Is(err, ErrAlreadyStopped) {
		return nil
	}
	return err
}

func (o provisionerBackupOps) start(ctx context.Context, id string) error {
	_, err := o.p.Start(ctx, id)
	if errors.Is(err, ErrAlreadyRunning) {
		return nil
	}
	return err
}

func (o provisionerBackupOps) waitPodRunning(ctx context.Context, namespace, pod string) error {
	return o.p.waitForPodRunning(ctx, namespace, pod, backupPodWait)
}

func (o provisionerBackupOps) exec(ctx context.Context, namespace, pod string, command []string) (io.ReadCloser, error) {
	return o.p.execPipedStdout(ctx, namespace, pod, backupContainer, command)
}

func (o provisionerBackupOps) execStdin(ctx context.Context, namespace, pod string, command []string, stdin io.Reader) error {
	return o.p.execWithStdin(ctx, namespace, pod, backupContainer, command, stdin)
}

// backupRuns tracks the streams of this process.
type backupRuns struct {
	mu     sync.Mutex
	active map[string]bool
}

func (p *Provisioner) backupOperations() backupOps {
	if p.backupOps != nil {
		return p.backupOps
	}
	return provisionerBackupOps{p: p}
}

// PlanBackup checks that an agent can be backed up and resolves the
// volumes to copy. roles nil means every volume the agent has.
func (p *Provisioner) PlanBackup(ctx context.Context, id string, roles []string) (*BackupPlan, error) {
	spec, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) || errors.Is(err, ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("loading instance: %w", err)
	}
	if err := p.checkBackupAllowed(ctx, *spec); err != nil {
		return nil, err
	}
	present, err := p.backupClaims(ctx, *spec)
	if err != nil {
		return nil, err
	}
	wanted := map[string]bool{}
	if roles == nil {
		for role := range present {
			wanted[role] = true
		}
	}
	for _, role := range roles {
		if _, ok := present[role]; !ok {
			return nil, fmt.Errorf("%w: %q (the agent has %s)", ErrBackupVolume, role, strings.Join(sortedKeys(present), ", "))
		}
		wanted[role] = true
	}
	if len(wanted) == 0 {
		return nil, fmt.Errorf("%w: choose at least one volume", ErrBackupVolume)
	}
	plan := &BackupPlan{InstanceID: spec.ID, Name: spec.Name}
	for _, role := range BackupVolumeRoles {
		volume, ok := present[role]
		if !ok {
			continue
		}
		if wanted[role] {
			plan.Volumes = append(plan.Volumes, volume)
		} else {
			plan.LeftOut = append(plan.LeftOut, role)
		}
	}
	return plan, nil
}

// checkBackupAllowed applies the refusals that don't depend on the volumes.
func (p *Provisioner) checkBackupAllowed(ctx context.Context, spec StoredSpec) error {
	switch {
	case spec.Mode == "task":
		return ErrBackupTaskMode
	case spec.onHold():
		return fmt.Errorf("%w: %v", ErrBackupConflict, ErrRestoreHold)
	case spec.notDeployed():
		return fmt.Errorf("%w: %v", ErrBackupConflict, ErrNotDeployed)
	case spec.Deleting:
		return fmt.Errorf("%w: it is being deleted", ErrBackupConflict)
	case spec.Provisioning:
		return fmt.Errorf("%w: it is still being created", ErrBackupConflict)
	case spec.Backup != nil:
		return fmt.Errorf("%w: another backup of it is running", ErrBackupConflict)
	case spec.RequestID != spec.ObservedRequest:
		return fmt.Errorf("%w: a change to it is still being applied", ErrBackupConflict)
	case activeTask(spec.TaskRecords) != nil:
		return fmt.Errorf("%w: a task is running on it", ErrBackupConflict)
	}
	running, err := p.runningBackups(ctx)
	if err != nil {
		return err
	}
	if running >= MaxConcurrentBackups {
		return fmt.Errorf("%w: %d of %d are running; try again when one has finished", ErrBackupLimit, running, MaxConcurrentBackups)
	}
	return nil
}

// runningBackups counts backups across the fleet: annotations that are
// still renewed, plus streams of this process not annotated yet.
func (p *Provisioner) runningBackups(ctx context.Context) (int, error) {
	specs, err := p.store.ListSpecs(ctx)
	if err != nil {
		return 0, fmt.Errorf("listing agents: %w", err)
	}
	now := time.Now()
	counted := map[string]bool{}
	for _, spec := range specs {
		if spec.Backup != nil && !spec.Backup.stale(now) {
			counted[spec.ID] = true
		}
	}
	p.backups.mu.Lock()
	for id := range p.backups.active {
		counted[id] = true
	}
	p.backups.mu.Unlock()
	return len(counted), nil
}

// backupClaims maps each volume role the agent has to its claim.
func (p *Provisioner) backupClaims(ctx context.Context, spec StoredSpec) (map[string]BackupVolume, error) {
	list, err := p.k8s.CoreV1().PersistentVolumeClaims(spec.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("listing the agent's volumes: %w", err)
	}
	byName := map[string]*corev1.PersistentVolumeClaim{}
	for i := range list.Items {
		byName[list.Items[i].Name] = &list.Items[i]
	}
	volumes := map[string]BackupVolume{}
	add := func(role string, pvc *corev1.PersistentVolumeClaim) {
		volume := BackupVolume{Role: role, ClaimName: pvc.Name}
		if q, ok := pvc.Spec.Resources.Requests[corev1.ResourceStorage]; ok {
			volume.Size = q.String()
		}
		volumes[role] = volume
	}
	for _, role := range []string{"config", "data", "workspace"} {
		if pvc := byName[volumeClaimName(spec, role)]; pvc != nil {
			add(role, pvc)
		}
	}
	for _, name := range sortedKeys(byName) {
		if pvcRole(name) == "code-server-data" {
			add("code-server-data", byName[name])
			break
		}
	}
	return volumes, nil
}

// StreamBackup writes the encrypted backup of plan to w. It stops the agent
// if it runs, copies the volumes through a helper pod and starts the agent
// again when the stream ends, fails or ctx is cancelled. version is the
// AgentHive version recorded in the manifest. With a transfer, the helper
// pod uploads the volumes over AgentHive's in-cluster HTTPS port; without
// one, or when the pod doesn't connect in time, they're copied through the
// Kubernetes API.
func (p *Provisioner) StreamBackup(ctx context.Context, plan *BackupPlan, passphrase, version string, w io.Writer, transfer BackupTransfer) (err error) {
	if transfer != nil {
		defer transfer.Invalidate()
	}
	spec, err := p.store.GetByID(ctx, plan.InstanceID)
	if err != nil {
		if apierrors.IsNotFound(err) || errors.Is(err, ErrNotFound) {
			return ErrNotFound
		}
		return fmt.Errorf("loading instance: %w", err)
	}
	p.backups.mu.Lock()
	if p.backups.active == nil {
		p.backups.active = map[string]bool{}
	}
	if p.backups.active[spec.ID] {
		p.backups.mu.Unlock()
		return fmt.Errorf("%w: another backup of it is running", ErrBackupConflict)
	}
	p.backups.mu.Unlock()
	// Checked again: the state may have changed since the link was made.
	if err := p.checkBackupAllowed(ctx, *spec); err != nil {
		return err
	}
	p.backups.mu.Lock()
	if p.backups.active[spec.ID] {
		p.backups.mu.Unlock()
		return fmt.Errorf("%w: another backup of it is running", ErrBackupConflict)
	}
	p.backups.active[spec.ID] = true
	p.backups.mu.Unlock()
	defer func() {
		p.backups.mu.Lock()
		delete(p.backups.active, spec.ID)
		p.backups.mu.Unlock()
	}()

	now := time.Now().UTC()
	state := &BackupState{StartedAt: now, RenewedAt: now, WasRunning: !spec.Stopped, Holder: backupHolder}
	if err := p.store.SetBackupState(ctx, spec.ID, state); err != nil {
		return fmt.Errorf("marking the agent as being backed up: %w", err)
	}
	var stateMu sync.Mutex
	currentState := func() BackupState {
		stateMu.Lock()
		defer stateMu.Unlock()
		return *state
	}
	p.invalidateInstanceList()
	ops := p.backupOperations()
	podName := ""
	defer func() {
		// The request's context may be gone: clean up on a fresh one.
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		p.finishBackup(cleanupCtx, *spec, state.WasRunning, podName, ops)
	}()

	renewCtx, stopRenew := context.WithCancel(ctx)
	defer stopRenew()
	go p.renewBackupState(renewCtx, spec.ID, currentState)
	setTransfer := func(how, reason string) {
		stateMu.Lock()
		state.Transfer, state.Reason = how, reason
		snapshot := *state
		stateMu.Unlock()
		if how == TransferDirect {
			log.Printf("backup %s: copying the volumes over a direct connection", spec.ID)
		} else {
			log.Printf("backup %s: copying the volumes through the Kubernetes API: %s", spec.ID, reason)
		}
		if err := p.store.SetBackupState(ctx, spec.ID, &snapshot); err != nil {
			log.Printf("backup %s: recording the transfer: %v", spec.ID, err)
		}
		p.invalidateInstanceList()
	}

	url, direct := "", false
	if transfer != nil {
		url, direct = p.transferURL(transfer.ID())
		if !direct {
			transfer.Invalidate()
			setTransfer(TransferExec, "in-cluster HTTPS is turned off")
		}
	} else {
		setTransfer(TransferExec, "no direct transfer was set up")
	}

	if state.WasRunning {
		if err := ops.stop(ctx, spec.ID); err != nil {
			return fmt.Errorf("stopping the agent: %w", err)
		}
	}
	claims := make([]string, 0, len(plan.Volumes))
	for _, volume := range plan.Volumes {
		claims = append(claims, volume.ClaimName)
	}
	if err := p.waitForClaimsFree(ctx, spec.Namespace, claims); err != nil {
		return err
	}
	if direct {
		if err := p.ensureTransferPolicy(ctx, spec.Namespace); err != nil {
			// An admin's own policies may still let the pod through;
			// otherwise the fallback takes over.
			log.Printf("backup %s: creating the transfer policy: %v", spec.ID, err)
		}
	}
	podName = spec.releaseName() + "-backup-" + randomSuffix()
	pod := backupHelperPod(*spec, podName, plan.Volumes)
	if direct {
		useDirectTransfer(pod, url, plan.Volumes)
	}
	created, err := p.k8s.CoreV1().Pods(spec.Namespace).Create(ctx, pod, metav1.CreateOptions{})
	if err != nil {
		podName = ""
		return fmt.Errorf("creating the backup helper pod: %w", err)
	}
	if direct {
		if err := p.createTransferSecret(ctx, created, transfer.Token()); err != nil {
			return fmt.Errorf("creating the transfer Secret: %w", err)
		}
	}
	if err := ops.waitPodRunning(ctx, spec.Namespace, podName); err != nil {
		return fmt.Errorf("waiting for the backup helper pod: %w", err)
	}
	connectBy := time.Now().Add(p.backupConnectTimeout())

	manifest := archive.Manifest{
		Kind:             archive.KindAgent,
		AgentHiveVersion: version,
		Agent:            &archive.AgentRef{ID: spec.ID, Name: spec.Name, AgentType: string(spec.AgentType)},
		Volumes:          map[string]archive.VolumeInfo{},
		LeftOut:          append([]string{}, plan.LeftOut...),
	}
	for _, volume := range plan.Volumes {
		used, err := measureVolume(ctx, ops, spec.Namespace, podName, volume.Role)
		if err != nil {
			return err
		}
		manifest.Volumes[volume.Role] = archive.VolumeInfo{UsedBytes: used, Size: volume.Size}
	}
	record, err := p.store.GetRecord(ctx, spec.ID)
	if err != nil {
		return fmt.Errorf("reading the agent's record: %w", err)
	}

	out, err := archive.NewWriter(w, passphrase, manifest)
	if err != nil {
		return err
	}
	if err := out.AddJSON("objects/AgentInstance/"+spec.ID+".json", cleanBackupRecord(record).Object); err != nil {
		return err
	}
	if direct {
		connected, err := waitForUpload(ctx, transfer, connectBy)
		if err != nil {
			return err
		}
		if !connected {
			// Refused from now on: a late upload gets 404.
			transfer.Invalidate()
			direct = false
			setTransfer(TransferExec, fmt.Sprintf("the helper pod didn't connect within %s", p.backupConnectTimeout()))
		}
	}
	if direct {
		setTransfer(TransferDirect, "")
		if err := receiveDirect(ctx, ops, out, transfer, spec.Namespace, podName, plan.Volumes); err != nil {
			return err
		}
	} else {
		for _, volume := range plan.Volumes {
			if err := copyVolume(ctx, ops, out, spec.Namespace, podName, volume.Role); err != nil {
				return err
			}
		}
	}
	return out.Close()
}

func (p *Provisioner) backupConnectTimeout() time.Duration {
	if p.backupConnectWait > 0 {
		return p.backupConnectWait
	}
	return backupConnectWait
}

// finishBackup deletes the helper pod, starts the agent if it was running
// and removes the annotation, in that order: the annotation stays until
// the agent is started, so a failed start is retried by the sweep.
func (p *Provisioner) finishBackup(ctx context.Context, spec StoredSpec, wasRunning bool, podName string, ops backupOps) {
	if err := p.deleteBackupPods(ctx, spec.Namespace, podName); err != nil {
		log.Printf("backup %s: deleting the helper pod: %v", spec.ID, err)
	}
	p.deleteTransferObjects(ctx, spec.Namespace)
	if wasRunning {
		if err := ops.start(ctx, spec.ID); err != nil {
			log.Printf("backup %s: starting the agent again: %v (the sweep retries)", spec.ID, err)
			return
		}
	}
	if err := p.store.SetBackupState(ctx, spec.ID, nil); err != nil && !errors.Is(err, ErrNotFound) {
		log.Printf("backup %s: removing the backup annotation: %v", spec.ID, err)
	}
	p.invalidateInstanceList()
}

// renewBackupState keeps the annotation fresh while the stream runs.
func (p *Provisioner) renewBackupState(ctx context.Context, id string, current func() BackupState) {
	ticker := time.NewTicker(backupRenewEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		renewed := current()
		renewed.RenewedAt = time.Now().UTC()
		if err := p.store.SetBackupState(ctx, id, &renewed); err != nil && ctx.Err() == nil {
			log.Printf("backup %s: renewing the backup annotation: %v", id, err)
		}
	}
}

// deleteBackupPods deletes one helper pod, or every helper pod in the
// namespace when name is empty.
func (p *Provisioner) deleteBackupPods(ctx context.Context, namespace, name string) error {
	pods := p.k8s.CoreV1().Pods(namespace)
	if name != "" {
		err := pods.Delete(ctx, name, metav1.DeleteOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	return pods.DeleteCollection(ctx, metav1.DeleteOptions{}, metav1.ListOptions{LabelSelector: transferLabel + "=true"})
}

// waitForClaimsFree waits until no pod other than a finished one mounts
// any of claims: the volumes are ReadWriteOnce.
func (p *Provisioner) waitForClaimsFree(ctx context.Context, namespace string, claims []string) error {
	want := map[string]bool{}
	for _, claim := range claims {
		want[claim] = true
	}
	var holder string
	err := wait.PollUntilContextTimeout(ctx, 2*time.Second, backupPodWait, true, func(ctx context.Context) (bool, error) {
		pods, err := p.k8s.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return false, err
		}
		for _, pod := range pods.Items {
			if pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
				continue
			}
			for _, volume := range pod.Spec.Volumes {
				if volume.PersistentVolumeClaim != nil && want[volume.PersistentVolumeClaim.ClaimName] {
					holder = pod.Name
					return false, nil
				}
			}
		}
		return true, nil
	})
	if err != nil {
		if holder != "" {
			return fmt.Errorf("waiting for pod %q to release the agent's volumes: %w", holder, err)
		}
		return fmt.Errorf("waiting for the agent's volumes: %w", err)
	}
	return nil
}

// backupHelperPod mounts the chosen volumes read-only under /backup/<role>.
// It reuses the saved-config restore pod's restricted security settings.
func backupHelperPod(spec StoredSpec, name string, volumes []BackupVolume) *corev1.Pod {
	pod := restoreHelperPod(spec, spec.Namespace, "")
	pod.Name = name
	pod.Labels[transferLabel] = "true"
	pod.Labels[instanceIDLabel] = spec.ID
	// sleep ignores SIGTERM: without this, a finished helper pod holds the
	// agent's volumes for the default 30 seconds.
	grace := int64(1)
	pod.Spec.TerminationGracePeriodSeconds = &grace
	onRootMismatch := corev1.FSGroupChangeOnRootMismatch
	pod.Spec.SecurityContext.FSGroupChangePolicy = &onRootMismatch
	container := &pod.Spec.Containers[0]
	container.Name = backupContainer
	// Deleted when the stream ends; the sweep removes a pod left behind.
	container.Command = []string{"sleep", "86400"}
	container.VolumeMounts = nil
	pod.Spec.Volumes = nil
	for _, volume := range volumes {
		container.VolumeMounts = append(container.VolumeMounts, corev1.VolumeMount{Name: volume.Role, MountPath: "/backup/" + volume.Role, ReadOnly: true})
		pod.Spec.Volumes = append(pod.Spec.Volumes, corev1.Volume{
			Name: volume.Role,
			VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{
				ClaimName: volume.ClaimName,
				ReadOnly:  true,
			}},
		})
	}
	return pod
}

// measureVolume returns the volume's used bytes, as du counts them
// (kibibyte blocks: busybox du has no byte count).
func measureVolume(ctx context.Context, ops backupOps, namespace, pod, role string) (int64, error) {
	out, err := ops.exec(ctx, namespace, pod, []string{"du", "-sk", "/backup/" + role})
	if err != nil {
		return 0, fmt.Errorf("measuring the %s volume: %w", role, err)
	}
	defer out.Close()
	line, err := bufio.NewReader(io.LimitReader(out, 4096)).ReadString('\n')
	if err != nil && err != io.EOF {
		return 0, fmt.Errorf("measuring the %s volume: %w", role, err)
	}
	if _, err := io.Copy(io.Discard, out); err != nil {
		return 0, fmt.Errorf("measuring the %s volume: %w", role, err)
	}
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return 0, fmt.Errorf("measuring the %s volume: no output from du", role)
	}
	kib, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("measuring the %s volume: unexpected du output %q", role, fields[0])
	}
	return kib * 1024, nil
}

// copyVolume streams one volume through tar in the helper pod.
func copyVolume(ctx context.Context, ops backupOps, out *archive.Writer, namespace, pod, role string) error {
	stream, err := ops.exec(ctx, namespace, pod, []string{"tar", "-c", "-f", "-", "-C", "/backup/" + role, "."})
	if err != nil {
		return fmt.Errorf("copying the %s volume: %w", role, err)
	}
	defer stream.Close()
	if err := copyBackupVolume(out, role, stream); err != nil {
		return err
	}
	// tar's end blocks are read; what's left is the exec's exit status,
	// reported as an error on the final read.
	if _, err := io.Copy(io.Discard, stream); err != nil {
		return fmt.Errorf("copying the %s volume: %w", role, err)
	}
	return nil
}

// cleanBackupRecord keeps the agent's settings and drops what belongs to
// this cluster: server metadata, the namespace, the status (task history
// included) and the agent's URL.
func cleanBackupRecord(record *unstructured.Unstructured) *unstructured.Unstructured {
	clean := backup.CleanObject(record, []string{deletionProtectionAnnotation, updatedByAnnotation, updatedAtAnnotation}, nil)
	unstructured.RemoveNestedField(clean.Object, "metadata", "namespace")
	unstructured.RemoveNestedField(clean.Object, "spec", "ingressHost")
	return clean
}

// SweepBackups finishes backups whose stream is gone: annotations not
// renewed for backupStaleAfter, or written by an earlier process.
func (p *Provisioner) SweepBackups(ctx context.Context, startup bool) {
	specs, err := p.store.ListSpecs(ctx)
	if err != nil {
		log.Printf("backup sweep: listing agents: %v", err)
		return
	}
	now := time.Now()
	for _, spec := range specs {
		if spec.Backup == nil {
			continue
		}
		p.backups.mu.Lock()
		ours := p.backups.active[spec.ID]
		p.backups.mu.Unlock()
		if ours {
			continue
		}
		if !spec.Backup.stale(now) && !(startup && spec.Backup.Holder != backupHolder) {
			continue
		}
		log.Printf("backup sweep: finishing the lost backup of agent %s", spec.ID)
		p.finishBackup(ctx, spec, spec.Backup.WasRunning, "", p.backupOperations())
	}
}

// RunBackupSweeper sweeps lost backups and restores at startup, and lost
// backups every minute.
func (p *Provisioner) RunBackupSweeper(ctx context.Context) {
	p.SweepBackups(ctx, true)
	p.SweepBackupFills(ctx)
	ticker := time.NewTicker(backupRenewEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.SweepBackups(ctx, false)
		}
	}
}

// SetBackupState writes or, with nil, removes the backup annotation.
func (s *Store) SetBackupState(ctx context.Context, id string, state *BackupState) error {
	var value interface{}
	if state != nil {
		encoded, err := json.Marshal(state)
		if err != nil {
			return err
		}
		value = string(encoded)
	}
	patch, err := json.Marshal(map[string]interface{}{"metadata": map[string]interface{}{"annotations": map[string]interface{}{backupAnnotation: value}}})
	if err != nil {
		return err
	}
	_, err = s.crs().Patch(ctx, id, types.MergePatchType, patch, metav1.PatchOptions{})
	if apierrors.IsNotFound(err) {
		return ErrNotFound
	}
	if err == nil {
		s.notifyChange(id)
	}
	return err
}

// GetRecord returns the agent's AgentInstance as stored.
func (s *Store) GetRecord(ctx context.Context, id string) (*unstructured.Unstructured, error) {
	record, err := s.crs().Get(ctx, id, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	}
	return record, err
}

func randomSuffix() string {
	var raw [3]byte
	_, _ = rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
