package instances

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/vadimzharov/agenthive/internal/backup/archive"
)

const (
	// backupFillAnnotation marks a new agent whose volumes are filled from
	// a backup file before it's installed. Its value is the fill's token in
	// this process; it's removed once the agent is installed.
	backupFillAnnotation = "agenthive.io/backup-fill"
	stepRestoreBackup    = "Restore from backup"
	// restoreFillWait bounds waiting for the controller to reach the
	// restore step, and restoreVolumeWait the helper pod's request for
	// the next volume.
	restoreFillWait   = 15 * time.Minute
	restoreVolumeWait = 2 * time.Minute
	restoreStateWait  = time.Minute
	restoreMountRoot  = "/restore"
)

// errBackupFillLost: the upload that was filling the agent's volumes is
// gone, because AgentHive restarted.
var errBackupFillLost = errors.New("the upload of the backup file ended before the volumes were filled (AgentHive restarted): delete the agent and restore it again")

// errBackupFillAgain: the create started over after the volumes were
// filled, which removed them.
var errBackupFillAgain = errors.New("creating the agent started over after its volumes were filled from the backup, which removed them: delete the agent and restore it again")

// RestoreTransfer is a direct transfer to the helper pod: it fetches one
// volume at a time over AgentHive's in-cluster HTTPS port, with a one-time
// token (#1076, #1077).
type RestoreTransfer interface {
	ID() string
	Token() string
	// Volume waits up to wait for the helper pod's request for role, and
	// returns where to write the volume's tar. finish ends the response;
	// a non-nil error aborts it. ok is false when the pod didn't ask in
	// time.
	Volume(ctx context.Context, role string, wait time.Duration) (w io.Writer, finish func(error), ok bool, err error)
	// Invalidate refuses every request from now on.
	Invalidate()
}

// backupFill coordinates a restore's upload, which fills the volumes, with
// the controller, which creates the namespace first and installs the agent
// after.
type backupFill struct {
	claimed   atomic.Bool
	ready     chan struct{}
	readyOnce sync.Once
	done      chan struct{}
	doneOnce  sync.Once
	err       error
}

func (f *backupFill) markReady() { f.readyOnce.Do(func() { close(f.ready) }) }

func (f *backupFill) finish(err error) {
	f.doneOnce.Do(func() {
		f.err = err
		close(f.done)
	})
}

type backupFills struct {
	mu    sync.Mutex
	fills map[string]*backupFill
}

func (b *backupFills) add() (string, *backupFill) {
	var raw [16]byte
	_, _ = rand.Read(raw[:])
	token := hex.EncodeToString(raw[:])
	f := &backupFill{ready: make(chan struct{}), done: make(chan struct{})}
	b.mu.Lock()
	if b.fills == nil {
		b.fills = map[string]*backupFill{}
	}
	b.fills[token] = f
	b.mu.Unlock()
	return token, f
}

func (b *backupFills) get(token string) *backupFill {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.fills[token]
}

func (b *backupFills) remove(token string) {
	b.mu.Lock()
	delete(b.fills, token)
	b.mu.Unlock()
}

// RestoreNewAgent creates a new agent from a backup file: the normal
// create, with the plan's settings, stops before the agent is installed;
// the volumes are filled from src; then the agent is installed. src is
// positioned after the record. Any failure deletes the agent. The plan
// must have been checked against the caller's checksum.
func (p *Provisioner) RestoreNewAgent(ctx context.Context, b *AgentBackup, plan *AgentRestorePlan, checksum string, req CreateRequest, src *archive.Reader, transfer RestoreTransfer) (*Instance, error) {
	if transfer != nil {
		defer transfer.Invalidate()
	}
	if err := checkRestorePlan(plan, checksum); err != nil {
		return nil, err
	}
	req, err := restoreCreateRequest(req, plan)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRestoreRefused, err)
	}
	if b.Spec.FollowedToolboxImageID != "" || b.Spec.FollowedToolboxImageName != "" {
		images, _, err := p.agentSettings.GetHarnessToolImages(ctx)
		if err != nil {
			return nil, fmt.Errorf("%w: resolving followed toolbox image: %v", ErrRestoreRefused, err)
		}
		if image := matchFollowedToolboxImage(b.Spec, images); image != nil {
			req.FollowedToolboxImageID = image.ID
			req.FollowedToolboxImageName = image.Name
			candidate := StoredSpec{
				AgentType:            AgentType(req.AgentType),
				ToolboxDisabled:      !CapabilityMapEnables(req.Capabilities, "toolbox"),
				ToolsImageRepository: image.Repository,
				ToolsImageTag:        image.Tag,
				Capabilities:         req.Capabilities,
			}
			if err := p.validateToolRequirements(ctx, &candidate, p.loadExtensionEntries(ctx)); err == nil {
				req.ToolsImageRepository, req.ToolsImageTag = image.Repository, image.Tag
			}
		}
	}
	token, fill := p.fills.add()
	defer p.fills.remove(token)
	req.backupFill = token
	created, err := p.Create(ctx, req, false)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRestoreRefused, err)
	}
	id := created.Spec.ID
	fail := func(cause error) (*Instance, error) {
		fill.finish(cause)
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		if spec, err := p.store.GetByID(cleanup, id); err == nil {
			if _, err := p.Delete(cleanup, *spec, false); err != nil {
				log.Printf("restore %s: deleting the agent after a failed restore: %v", id, err)
			}
		}
		log.Printf("restore %s: failed: %v", id, cause)
		return nil, cause
	}
	if err := p.waitFillReady(ctx, id, fill); err != nil {
		return fail(err)
	}
	spec, err := p.store.GetByID(ctx, id)
	if err != nil {
		return fail(fmt.Errorf("loading the new agent: %w", err))
	}
	if err := p.fillVolumes(ctx, *spec, b, plan, src, transfer); err != nil {
		return fail(err)
	}
	fill.finish(nil)
	log.Printf("restore %s: volumes filled from the backup of %s (%s)", id, b.Manifest.Agent.Name, b.Manifest.Agent.ID)
	inst, err := p.finishRequest(ctx, *spec, created.RequestID, true)
	if err == nil {
		if err := p.store.removeBackupFill(context.WithoutCancel(ctx), id); err != nil {
			log.Printf("restore %s: removing the %s annotation: %v", id, backupFillAnnotation, err)
		}
	}
	return inst, err
}

// waitFillReady waits until the controller has reached the restore step:
// the namespace, its quota and its policies exist.
func (p *Provisioner) waitFillReady(ctx context.Context, id string, fill *backupFill) error {
	deadline := time.NewTimer(restoreFillWait)
	defer deadline.Stop()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-fill.ready:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return fmt.Errorf("the agent's namespace wasn't ready within %s", restoreFillWait)
		case <-tick.C:
			spec, err := p.store.GetByID(ctx, id)
			if err != nil {
				return fmt.Errorf("loading the new agent: %w", err)
			}
			if spec.ReconcileError != "" {
				return fmt.Errorf("creating the agent: %s", spec.ReconcileError)
			}
			if !spec.Provisioning {
				// The create finished without the restore step, so the
				// volumes were never filled; waiting longer can't help.
				return errors.New("the agent was created without waiting for its volumes to be filled")
			}
		}
	}
}

// backupFillStep is the controller's side of a fill, in a create: it lets
// the upload fill the volumes, which exist from now on, and waits until it
// has. It fails when the fill failed, when its upload is gone, and when a
// create that started over reaches it a second time.
func (p *Provisioner) backupFillStep(ctx context.Context, spec StoredSpec) error {
	fill := p.fills.get(spec.BackupFill)
	if fill == nil {
		return errBackupFillLost
	}
	if !fill.claimed.CompareAndSwap(false, true) {
		return errBackupFillAgain
	}
	fill.markReady()
	select {
	case <-fill.done:
		return fill.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// setBackupFill marks an existing record (a Not deployed agent) so that its
// next create waits for the volumes to be filled. SaveSpec writes the spec
// only; a new agent gets the annotation from createCR.
func (s *Store) setBackupFill(ctx context.Context, id, token string) error {
	patch, _ := json.Marshal(map[string]any{"metadata": map[string]any{"annotations": map[string]any{backupFillAnnotation: token}}})
	_, err := s.crs().Patch(ctx, id, types.MergePatchType, patch, metav1.PatchOptions{})
	if apierrors.IsNotFound(err) {
		return ErrNotFound
	}
	return err
}

// removeBackupFill removes the fill annotation of an installed agent.
func (s *Store) removeBackupFill(ctx context.Context, id string) error {
	patch, _ := json.Marshal(map[string]any{"metadata": map[string]any{"annotations": map[string]any{backupFillAnnotation: nil}}})
	_, err := s.crs().Patch(ctx, id, types.MergePatchType, patch, metav1.PatchOptions{})
	if apierrors.IsNotFound(err) {
		return ErrNotFound
	}
	return err
}

// SweepBackupFills deletes, at startup, the agents whose volumes an upload
// of the previous process was filling: they were never installed.
func (p *Provisioner) SweepBackupFills(ctx context.Context) {
	specs, err := p.store.ListSpecs(ctx)
	if err != nil {
		log.Printf("restore sweep: listing agents: %v", err)
		return
	}
	for _, spec := range specs {
		if spec.BackupFill == "" || p.fills.get(spec.BackupFill) != nil || spec.Deleting {
			continue
		}
		log.Printf("restore sweep: deleting agent %s (%s): %v", spec.Name, spec.ID, errBackupFillLost)
		if _, err := p.Delete(ctx, spec, false); err != nil {
			log.Printf("restore sweep: deleting agent %s: %v", spec.ID, err)
		}
	}
}

// fillVolumes creates the agent's PVCs and unpacks the file's volumes into
// them through a helper pod, then reads the file to its end, which checks
// that it's complete and unchanged.
func (p *Provisioner) fillVolumes(ctx context.Context, spec StoredSpec, b *AgentBackup, plan *AgentRestorePlan, src *archive.Reader, transfer RestoreTransfer) (err error) {
	var volumes []BackupVolume
	for _, v := range plan.Volumes {
		if !v.Restored {
			continue
		}
		if err := p.ensureHelmAdoptablePVC(ctx, spec, v.Role, v.RestoreSize); err != nil {
			return err
		}
		volumes = append(volumes, BackupVolume{Role: v.Role, ClaimName: volumeClaimName(spec, v.Role)})
	}
	roles := make([]string, 0, len(b.Manifest.Volumes))
	for _, role := range BackupVolumeRoles {
		if _, ok := b.Manifest.Volumes[role]; ok {
			roles = append(roles, role)
		}
	}
	entries := newRestoreEntries(src, roles)
	if len(volumes) == 0 {
		return drainRestore(ctx, entries)
	}
	ops := p.backupOperations()
	podName := spec.releaseName() + "-restore-" + randomSuffix()
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		if err := p.deleteBackupPods(cleanup, spec.Namespace, podName); err != nil {
			log.Printf("restore %s: deleting the helper pod: %v", spec.ID, err)
		}
		p.deleteTransferObjects(cleanup, spec.Namespace)
	}()
	url, direct := "", false
	if transfer != nil {
		url, direct = p.transferURL(transfer.ID())
	}
	if direct {
		if err := p.ensureTransferPolicy(ctx, spec.Namespace); err != nil {
			log.Printf("restore %s: creating the transfer policy: %v", spec.ID, err)
		}
	}
	pod := restoreFillPod(spec, podName, volumes)
	if direct {
		useRestoreTransfer(pod, url, volumes)
	}
	created, err := p.k8s.CoreV1().Pods(spec.Namespace).Create(ctx, pod, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("creating the restore helper pod: %w", err)
	}
	if direct {
		if err := p.createTransferSecret(ctx, created, transfer.Token()); err != nil {
			return fmt.Errorf("creating the transfer Secret: %w", err)
		}
	}
	if err := ops.waitPodRunning(ctx, spec.Namespace, podName); err != nil {
		return fmt.Errorf("waiting for the restore helper pod: %w", err)
	}
	how := TransferExec
	reason := "in-cluster HTTPS is turned off"
	if transfer == nil {
		reason = "no direct transfer was set up"
	}
	wait := p.backupConnectTimeout()
	restoring := map[string]bool{}
	for _, v := range volumes {
		restoring[v.Role] = true
	}
	for {
		role, err := entries.nextVolume()
		if err != nil {
			return err
		}
		if role == "" {
			break
		}
		if !restoring[role] {
			if err := entries.skipVolume(ctx, role); err != nil {
				return err
			}
			continue
		}
		var modes []dirMode
		if direct {
			w, finish, ok, err := transfer.Volume(ctx, role, wait)
			if err != nil {
				return err
			}
			if !ok && how == TransferDirect {
				return fmt.Errorf("the helper pod didn't ask for the %s volume within %s", role, wait)
			}
			if !ok {
				// Before any data: fall back for all the volumes.
				transfer.Invalidate()
				direct = false
				reason = fmt.Sprintf("the helper pod didn't connect within %s", wait)
			} else {
				if how != TransferDirect {
					how = TransferDirect
					log.Printf("restore %s: copying the volumes over a direct connection", spec.ID)
				}
				wait = restoreVolumeWait
				modes, err = entries.writeVolume(ctx, role, w)
				finish(err)
				if err != nil {
					return err
				}
				if err := waitRestoreStatus(ctx, ops, spec.Namespace, podName, role); err != nil {
					return err
				}
			}
		}
		if !direct {
			if how != TransferExec || reason != "" {
				log.Printf("restore %s: copying the volumes through the Kubernetes API: %s", spec.ID, reason)
				how, reason = TransferExec, ""
			}
			if modes, err = execRestoreVolume(ctx, ops, entries, spec.Namespace, podName, role); err != nil {
				return err
			}
		}
		if err := setDirModes(ctx, ops, spec.Namespace, podName, role, modes); err != nil {
			return err
		}
	}
	return nil
}

// drainRestore reads the rest of the file, which verifies it.
func drainRestore(ctx context.Context, entries *restoreEntries) error {
	for {
		role, err := entries.nextVolume()
		if err != nil || role == "" {
			return err
		}
		if err := entries.skipVolume(ctx, role); err != nil {
			return err
		}
	}
}

// execRestoreVolume unpacks one volume through the Kubernetes API.
func execRestoreVolume(ctx context.Context, ops backupOps, entries *restoreEntries, namespace, pod, role string) ([]dirMode, error) {
	r, w := io.Pipe()
	var modes []dirMode
	written := make(chan error, 1)
	go func() {
		var err error
		modes, err = entries.writeVolume(ctx, role, w)
		_ = w.CloseWithError(err)
		written <- err
	}()
	execErr := ops.execStdin(ctx, namespace, pod, []string{"tar", "-x", "-f", "-", "-C", restoreMountRoot + "/" + role}, r)
	_ = r.CloseWithError(io.ErrClosedPipe)
	writeErr := <-written
	if writeErr != nil && !errors.Is(writeErr, io.ErrClosedPipe) {
		return nil, writeErr
	}
	if execErr != nil {
		return nil, fmt.Errorf("unpacking the %s volume: %w", role, execErr)
	}
	if writeErr != nil {
		return nil, fmt.Errorf("unpacking the %s volume: %w", role, writeErr)
	}
	return modes, nil
}

// waitRestoreStatus waits for the helper pod's curl and tar for role to
// end, and checks that both succeeded.
func waitRestoreStatus(ctx context.Context, ops backupOps, namespace, pod, role string) error {
	deadline := time.Now().Add(restoreStateWait)
	for {
		out, err := ops.exec(ctx, namespace, pod, []string{"cat", transferStateDir + "/" + role + "-curl", transferStateDir + "/" + role + "-tar"})
		var raw []byte
		if err == nil {
			raw, err = io.ReadAll(io.LimitReader(out, 256))
			if closeErr := out.Close(); err == nil {
				err = closeErr
			}
		}
		if err == nil {
			codes := strings.Fields(string(raw))
			if len(codes) == 2 {
				if codes[0] != "0" || codes[1] != "0" {
					return fmt.Errorf("unpacking the %s volume in the helper pod failed (curl %s, tar %s)", role, codes[0], codes[1])
				}
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the helper pod didn't finish unpacking the %s volume within %s", role, restoreStateWait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// setDirModes gives the directories that were unpacked writable their
// modes from the file.
func setDirModes(ctx context.Context, ops backupOps, namespace, pod, role string, modes []dirMode) error {
	if len(modes) == 0 {
		return nil
	}
	var input bytes.Buffer
	// Deepest first, so that a read-only parent doesn't stop the rest.
	for i := len(modes) - 1; i >= 0; i-- {
		input.WriteString(strconv.FormatInt(modes[i].Mode, 8))
		input.WriteByte(0)
		input.WriteString(modes[i].Name)
		input.WriteByte(0)
	}
	cmd := []string{"sh", "-c", `cd "$1" && xargs -0 -n 2 chmod`, "sh", restoreMountRoot + "/" + role}
	if err := ops.execStdin(ctx, namespace, pod, cmd, &input); err != nil {
		return fmt.Errorf("setting the %s volume's directory modes: %w", role, err)
	}
	return nil
}

// restoreFillPod mounts the new volumes writable under /restore/<role>.
func restoreFillPod(spec StoredSpec, name string, volumes []BackupVolume) *corev1.Pod {
	pod := backupHelperPod(spec, name, volumes)
	container := &pod.Spec.Containers[0]
	for i := range container.VolumeMounts {
		container.VolumeMounts[i].MountPath = restoreMountRoot + "/" + container.VolumeMounts[i].Name
		container.VolumeMounts[i].ReadOnly = false
	}
	for i := range pod.Spec.Volumes {
		pod.Spec.Volumes[i].PersistentVolumeClaim.ReadOnly = false
	}
	return pod
}

// restoreScript fetches each volume and unpacks it into its directory,
// then waits so that AgentHive can check the results and fall back to the
// Kubernetes API. Its arguments are the URL and the roles. curl's and
// tar's exit statuses are kept per volume.
const restoreScript = `url="$1"; shift
state=` + transferStateDir + `
apkroot=/opt/agent-tools-root
curl=$(command -v curl) libs=
if [ -z "$curl" ] && [ -x "$apkroot/usr/bin/curl" ]; then
  curl="$apkroot/usr/bin/curl" libs="$apkroot/usr/lib:$apkroot/lib"
fi
if [ -n "$curl" ]; then
  for role in "$@"; do
    (LD_LIBRARY_PATH="$libs" "$curl" -sS --fail --connect-timeout 20 --cacert ` + transferCADir + `/ca.crt -H @` + transferTokenDir + `/header "$url/volumes/$role"
     echo $? > "$state/$role-curl") | tar -x -f - -C "` + restoreMountRoot + `/$role"
    echo $? > "$state/$role-tar"
    [ "$(cat "$state/$role-curl")" = 0 ] || break
  done
fi
exec sleep 86400`

// useRestoreTransfer turns a restore helper pod into the fetching kind.
func useRestoreTransfer(pod *corev1.Pod, url string, volumes []BackupVolume) {
	useDirectTransfer(pod, url, volumes)
	container := &pod.Spec.Containers[0]
	args := []string{"sh", "-c", restoreScript, "sh", url}
	for _, volume := range volumes {
		args = append(args, volume.Role)
	}
	container.Command = args
}
