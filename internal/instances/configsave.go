package instances

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/internal/actor"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
)

// SaveConfig execs into instance instanceID's running pod, tars up its config
// directory (see AgentProfile.ConfigHomePath), and streams that straight
// onto AgentHive's own saved-configs PVC under savedConfigName (defaulting
// to the instance's name if blank) -- see issue #3. Only ever a persistent-mode
// instance with a running pod: a task-mode instance's `config` is a plain
// emptyDir (see task-job.yaml), not something worth saving, and there's no
// live container to exec into once it's exited anyway.
func (p *Provisioner) SaveConfig(ctx context.Context, instanceID, savedConfigName, callerSubject string) (*SavedConfig, error) {
	spec, err := p.store.GetByID(ctx, instanceID)
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, fmt.Errorf("loading instance: %w", err)
	}

	profile := agentProfiles[spec.AgentType]
	if profile.ConfigHomePath == "" {
		return nil, fmt.Errorf("saving a config is not supported for %q instances", spec.AgentType)
	}
	if spec.Mode == "task" {
		return nil, fmt.Errorf("saving a config is only supported for persistent-mode instances -- a task-mode instance's config directory isn't a persisted volume")
	}
	if savedConfigName == "" {
		savedConfigName = spec.Name
	}
	if err := validateSavedConfigName(savedConfigName); err != nil {
		return nil, err
	}

	target, err := p.ResolveShellTarget(ctx, instanceID)
	if err != nil {
		return nil, err
	}

	// Build the --exclude list from two sources:
	// 1. profile.ConfigSaveExcludes: static vendor caches (node_modules,
	//    lost+found) that are never user config.
	// 2. Mount-based excludes: the pod's volumeMounts that sit under
	//    ConfigHomePath (skills ConfigMaps and subPath overlays such as
	//    opencode.json). Those are fleet-managed, regenerated on every
	//    install from Settings-panel state, not this instance's own config.
	//    Deriving them from the live pod avoids
	//    hardcoded paths that drift when the chart changes.
	pod, err := p.k8s.CoreV1().Pods(target.Namespace).Get(ctx, target.PodName, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("getting pod for exclude list: %w", err)
	}
	excludes := buildTarExcludes(pod, target.ContainerName, profile.ConfigHomePath, profile.ConfigSaveExcludes)

	// BusyBox tar (alpine/node:22-alpine's built-in, confirmed live --
	// agent-tools installs no GNU tar of its own) has no --one-file-system
	// flag, so --exclude is the only way to skip mounted subdirectories.
	// Confirmed against a real pod to still recurse into and archive every
	// unexcluded subdirectory correctly.
	args := buildConfigSaveCommand(profile, excludes)

	stdout, err := p.execPipedStdout(ctx, target.Namespace, target.PodName, target.ContainerName, args)
	if err != nil {
		return nil, fmt.Errorf("starting config export: %w", err)
	}
	defer stdout.Close()

	cfg, err := p.savedConfigs.Save(ctx, savedConfigName, spec.AgentType, spec.Name, callerSubject, stdout)
	if err != nil {
		return nil, fmt.Errorf("saving config: %w", configSaveError(err))
	}
	return cfg, nil
}

func configSaveError(err error) error {
	if strings.Contains(err.Error(), "Permission denied") {
		return fmt.Errorf("%w (files left by an older AgentHive may be unreadable to the agent user; Update and Restart the agent so fsGroup re-applies group permissions, then retry)", err)
	}
	return err
}

// buildConfigSaveCommand returns the tar command SaveConfig runs in the
// agent container, which already runs as uid 1000, the owner of its config
// files and PVC. Running su-exec is unnecessary and fails because the
// non-root container has no permission to change groups.
func buildConfigSaveCommand(profile AgentProfile, excludes []string) []string {
	args := []string{"tar", "czf", "-"}
	for _, e := range excludes {
		args = append(args, "--exclude="+e)
	}
	return append(args, "-C", profile.ConfigHomePath, ".")
}

func (p *Provisioner) ListSavedConfigs(ctx context.Context) ([]SavedConfig, error) {
	if p.savedConfigs == nil {
		return []SavedConfig{}, nil
	}
	return p.savedConfigs.List(ctx)
}

// resolveSavedConfigForCreate resolves the saved config reference for
// CreateRequest. By ID: the config must be the caller's own; admins may
// resolve any saved config (including ones owned by other users). By name
// (deprecated): resolve among the same set, ambiguity -> 400 naming the
// IDs. Unknown or foreign -> error. Returns (id, name, owner, error); owner
// is "" when no config was resolved (no saved config store configured).
func (p *Provisioner) resolveSavedConfigForCreate(ctx context.Context, name, id string) (string, string, string, error) {
	if p.savedConfigs == nil {
		// No saved config store configured — pass through as-is for legacy compat.
		if id != "" {
			return id, "", "", nil
		}
		if name != "" {
			return "", name, "", nil
		}
		return "", "", "", nil
	}
	caller := effectiveOwner(ActorFrom(ctx))
	isAdmin := actor.RoleFrom(ctx) == "admin"

	list, err := p.savedConfigs.List(ctx)
	if err != nil {
		return "", "", "", err
	}

	// Admins may resolve any owner's config by ID. Legacy name resolution
	// remains scoped to the caller and unowned configs to avoid ambiguous
	// common names across owners.
	var accessible []SavedConfig
	for _, cfg := range list {
		owner := effectiveOwner(cfg.Owner)
		if owner == caller || id != "" && isAdmin || id == "" && owner == "none:" {
			accessible = append(accessible, cfg)
		}
	}

	// Try ID first.
	if id != "" {
		for _, cfg := range accessible {
			if cfg.ID == id {
				return cfg.ID, cfg.Name, cfg.Owner, nil
			}
		}
		return "", "", "", fmt.Errorf("saved config %q does not exist", id)
	}

	// Try name resolution among accessible configs.
	if name != "" {
		var matches []SavedConfig
		for _, cfg := range accessible {
			if cfg.Name == name {
				matches = append(matches, cfg)
			}
		}
		if len(matches) == 0 {
			return "", "", "", fmt.Errorf("saved config %q does not exist", name)
		}
		if len(matches) > 1 {
			ids := make([]string, 0, len(matches))
			for _, m := range matches {
				ids = append(ids, m.ID)
			}
			return "", "", "", fmt.Errorf("saved config name %q is ambiguous; matching IDs: %v", name, ids)
		}
		return matches[0].ID, matches[0].Name, matches[0].Owner, nil
	}

	return "", "", "", nil
}

// buildTarExcludes returns the --exclude arguments for the tar command in
// SaveConfig. It combines:
//
//  1. static excludes from AgentProfile.ConfigSaveExcludes (vendor caches)
//  2. mount-based excludes: every volumeMount on the target container whose
//     mountPath is a proper subdirectory of configHomePath, converted to a
//     relative path with "./" prefix.
//
// Mount-based excludes cover skills ConfigMaps and the opencode.json subPath
// overlay (only when fleet-managed). By deriving them from the live pod, we
// avoid hardcoded paths that drift when the chart changes, and we naturally
// skip excludes that don't apply (e.g. opencode.json when the overlay isn't
// active).
func buildTarExcludes(pod *corev1.Pod, containerName, configHomePath string, staticExcludes []string) []string {
	var container *corev1.Container
	for i := range pod.Spec.Containers {
		if pod.Spec.Containers[i].Name == containerName {
			container = &pod.Spec.Containers[i]
			break
		}
	}
	if container == nil {
		return staticExcludes
	}

	excludes := make([]string, 0, len(staticExcludes)+len(container.VolumeMounts))
	excludes = append(excludes, staticExcludes...)

	for _, vm := range container.VolumeMounts {
		// Only exclude mounts that are proper subdirectories of configHomePath.
		// The mount must start with configHomePath + "/" to be a proper child.
		if strings.HasPrefix(vm.MountPath, configHomePath+"/") {
			rel := strings.TrimPrefix(vm.MountPath, configHomePath+"/")
			excludes = append(excludes, "./"+rel)
		}
	}

	return excludes
}

// DeleteSavedConfig refuses while an "Access files" session is open on
// id (configeditor.go) -- saving that session back would otherwise
// resurrect a half-deleted record, or fail confusingly.
func (p *Provisioner) DeleteSavedConfig(ctx context.Context, id string) error {
	open, err := p.hasEditSession(ctx, id)
	if err != nil {
		return err
	}
	if open {
		return ErrEditSessionOpen
	}
	return p.savedConfigs.DeleteByID(ctx, id)
}

// restoreConfig is Create's own helper (see provisioner.go): creates a
// standalone `<release>-config` PVC directly (never through the chart --
// see values.yaml's restoreConfig comment for why), restores
// savedConfigID's tarball into it via a short-lived helper pod, then
// returns -- the chart install that follows references this same PVC by
// name (restoreConfig.enabled: true) instead of its usual
// volumeClaimTemplate.
func (p *Provisioner) restoreConfig(ctx context.Context, spec StoredSpec, savedConfigID string) error {
	ns, agentType := spec.Namespace, spec.AgentType
	cfg, err := p.savedConfigs.GetByID(ctx, savedConfigID)
	if err != nil {
		return fmt.Errorf("resolving saved config %q: %w", savedConfigID, err)
	}
	if cfg.AgentType != agentType {
		return fmt.Errorf("saved config %q was saved from a %q instance, can't restore it into a %q instance", cfg.Name, cfg.AgentType, agentType)
	}

	// Must match statefulset.yaml's `{{ .Release.Name }}-config`.
	pvcName := volumeClaimName(spec, "config")
	pvc := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name:        pvcName,
			Namespace:   ns,
			Labels:      map[string]string{"app.kubernetes.io/managed-by": "Helm", instanceIDLabel: spec.ID},
			Annotations: map[string]string{"meta.helm.sh/release-name": spec.releaseName(), "meta.helm.sh/release-namespace": ns, "helm.sh/resource-policy": "keep"},
		},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: quantity(spec.StorageConfigSize)},
			},
		},
	}
	if spec.StorageClassName != "" {
		storageClassName := spec.StorageClassName
		pvc.Spec.StorageClassName = &storageClassName
	}
	existingPVC, err := p.k8s.CoreV1().PersistentVolumeClaims(ns).Get(ctx, pvcName, metav1.GetOptions{})
	if err == nil {
		if existingPVC.Labels["app.kubernetes.io/managed-by"] != "Helm" && existingPVC.Labels[managedByLabel] != managedByValue {
			return fmt.Errorf("config PVC %q already exists without %s=%s; leaving it alone", pvcName, managedByLabel, managedByValue)
		}
	} else if !apierrors.IsNotFound(err) {
		return fmt.Errorf("checking config PVC %q: %w", pvcName, err)
	} else if _, err := p.k8s.CoreV1().PersistentVolumeClaims(ns).Create(ctx, pvc, metav1.CreateOptions{}); err != nil {
		if !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("creating config PVC: %w", err)
		}
		existingPVC, getErr := p.k8s.CoreV1().PersistentVolumeClaims(ns).Get(ctx, pvcName, metav1.GetOptions{})
		if getErr != nil {
			return fmt.Errorf("checking config PVC %q after create race: %w", pvcName, getErr)
		}
		if existingPVC.Labels["app.kubernetes.io/managed-by"] != "Helm" && existingPVC.Labels[managedByLabel] != managedByValue {
			return fmt.Errorf("config PVC %q already exists without %s=%s; leaving it alone", pvcName, managedByLabel, managedByValue)
		}
	}

	const podName = "config-restore"
	// Delete any leftover helper pod from a previous (timed-out) attempt.
	if err := p.deleteLegacyHelperPod(ctx, ns, podName); err != nil {
		return fmt.Errorf("cleaning up previous config-restore pod: %w", err)
	}

	pod := restoreHelperPod(spec, ns, pvcName)
	pod.Name = podName
	if _, err := p.k8s.CoreV1().Pods(ns).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		return fmt.Errorf("creating config-restore helper pod: %w", err)
	}
	defer func() {
		if delErr := p.k8s.CoreV1().Pods(ns).Delete(context.Background(), podName, metav1.DeleteOptions{}); delErr != nil && !apierrors.IsNotFound(delErr) {
			log.Printf("restoreConfig %q: failed to clean up helper pod %q: %v", spec.Name, podName, delErr)
		}
	}()

	if err := p.waitForRestorePod(ctx, ns, pvcName, podName); err != nil {
		return fmt.Errorf("waiting for config-restore: %w", err)
	}

	tarball, err := p.savedConfigs.Open(ctx, savedConfigID)
	if err != nil {
		return fmt.Errorf("opening saved config %q: %w", savedConfigID, err)
	}
	defer tarball.Close()

	if err := p.execWithStdin(ctx, ns, podName, "restore", []string{"tar", "xzf", "-", "-C", "/config"}, tarball); err != nil {
		return fmt.Errorf("restoring saved config %q: %w", savedConfigID, err)
	}
	return nil
}

// deleteLegacyHelperPod deletes a leftover config-restore pod from a
// previous (timed-out) attempt and waits for it to be gone.
func (p *Provisioner) deleteLegacyHelperPod(ctx context.Context, namespace, name string) error {
	gracePeriod := int64(0)
	err := p.k8s.CoreV1().Pods(namespace).Delete(ctx, name, metav1.DeleteOptions{GracePeriodSeconds: &gracePeriod})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	// Wait for it to actually disappear so the Create below doesn't fail.
	return wait.PollUntilContextTimeout(ctx, 250*time.Millisecond, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		_, getErr := p.k8s.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(getErr) {
			return true, nil
		}
		if getErr != nil {
			return false, getErr
		}
		return false, nil
	})
}

// waitForRestorePodTimeout is the maximum time to wait for the config PVC
// to bind (phase 1) and for the helper pod to start (phase 2).
var (
	waitForRestorePVCTimeout      = 5 * time.Minute
	waitForRestorePodRunningTo    = 2 * time.Minute
	waitForRestorePodPullCap      = 10 * time.Minute
	waitForRestorePodEventPoll    = 10 * time.Second
	waitForRestorePodPollInterval = 2 * time.Second
)

// waitForRestorePod is a two-phase wait used by restoreConfig:
//
// Phase 1 (binding, ≤5 m): poll the config PVC until it reaches Bound.
// The helper pod is created *before* this call so a WaitForFirstConsumer
// StorageClass can schedule it. The phase ends when the PVC is Bound.
//
// Phase 2 (starting, ≤2 m from the moment the PVC bound): wait for the
// helper pod to reach Running. Fails fast if the pod reaches Failed or
// Succeeded.
//
// Timeouts are named package-level vars so tests can shorten them.
func (p *Provisioner) waitForRestorePod(ctx context.Context, namespace, pvcName, podName string) error {
	// Phase 1: wait for PVC to bind.
	boundAt, err := p.waitForPVCBound(ctx, namespace, pvcName, podName)
	if err != nil {
		return err
	}

	// Phase 2: wait for pod to be Running, with the phase-2 timeout
	// measured from the moment the PVC bound.
	baseDeadline, capDeadline := boundAt.Add(waitForRestorePodRunningTo), boundAt.Add(waitForRestorePodPullCap)
	deadline := baseDeadline
	var lastGetErr error
	var lastEventCheck time.Time
	pullInProgress := false
	for {
		pod, getErr := p.k8s.CoreV1().Pods(namespace).Get(ctx, podName, metav1.GetOptions{})
		if getErr == nil {
			lastGetErr = nil
			switch pod.Status.Phase {
			case corev1.PodRunning:
				if time.Now().After(baseDeadline) {
					log.Printf("restoreConfig %q: helper pod reached Running after the %s startup deadline", podName, waitForRestorePodRunningTo.Round(time.Second))
				}
				return nil
			case corev1.PodFailed, corev1.PodSucceeded:
				return fmt.Errorf("config-restore pod reached %s: %s", pod.Status.Phase, podPhaseMessage(pod))
			default:
				if reason := restorePodFatalWaitingReason(pod); reason != "" {
					return fmt.Errorf("config-restore pod container waiting: %s", reason)
				}
				if time.Now().After(baseDeadline) && time.Since(lastEventCheck) >= waitForRestorePodEventPoll {
					lastEventCheck = time.Now()
					events, _ := p.k8s.CoreV1().Events(namespace).List(ctx, metav1.ListOptions{FieldSelector: fmt.Sprintf("involvedObject.kind=Pod,involvedObject.name=%s", podName)})
					_, pullInProgress = activeImagePull(pod, events)
				}
				if time.Now().After(baseDeadline) && pullInProgress && restoreContainersCreating(pod) {
					deadline = capDeadline
				} else if !pullInProgress {
					deadline = baseDeadline
				}
			}
		} else {
			lastGetErr = getErr
		}

		now := time.Now()
		if !now.Before(deadline) {
			// A final read closes the race where the pod became Running just
			// after the last poll tick and before the deadline fired.
			pod, getErr = p.k8s.CoreV1().Pods(namespace).Get(ctx, podName, metav1.GetOptions{})
			if getErr == nil && pod.Status.Phase == corev1.PodRunning {
				if now.After(baseDeadline) {
					log.Printf("restoreConfig %q: helper pod reached Running on the post-deadline read", podName)
				}
				return nil
			}
			if getErr == nil && (pod.Status.Phase == corev1.PodFailed || pod.Status.Phase == corev1.PodSucceeded) {
				return fmt.Errorf("config-restore pod reached %s: %s", pod.Status.Phase, podPhaseMessage(pod))
			}
			if lastGetErr != nil && getErr != nil {
				return fmt.Errorf("config-restore pod not Running %s after its PVC bound: reading the pod failed: %w", waitForRestorePodRunningTo.Round(time.Second), lastGetErr)
			}
			if getErr != nil {
				return fmt.Errorf("config-restore pod not Running %s after its PVC bound: reading the pod failed: %w", waitForRestorePodRunningTo.Round(time.Second), getErr)
			}
			if pullInProgress && now.After(capDeadline) {
				return fmt.Errorf("config-restore pod not Running %s after its PVC bound: image pull still in progress after %s", waitForRestorePodRunningTo.Round(time.Second), waitForRestorePodPullCap.Round(time.Second))
			}
			return fmt.Errorf("config-restore pod not Running %s after its PVC bound: %s", waitForRestorePodRunningTo.Round(time.Second), podStatusEvidence(pod))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(waitForRestorePodPollInterval):
		}
	}
}

func restorePodFatalWaitingReason(pod *corev1.Pod) string {
	fatal := map[string]bool{"ErrImagePull": true, "ImagePullBackOff": true, "InvalidImageName": true, "CreateContainerConfigError": true}
	for _, statuses := range [][]corev1.ContainerStatus{pod.Status.InitContainerStatuses, pod.Status.ContainerStatuses} {
		for _, cs := range statuses {
			if cs.State.Waiting != nil && fatal[cs.State.Waiting.Reason] {
				return fmt.Sprintf("%s: %s", cs.State.Waiting.Reason, cs.State.Waiting.Message)
			}
		}
	}
	return ""
}

func restoreContainersCreating(pod *corev1.Pod) bool {
	seen := false
	for _, statuses := range [][]corev1.ContainerStatus{pod.Status.InitContainerStatuses, pod.Status.ContainerStatuses} {
		for _, cs := range statuses {
			seen = true
			if cs.State.Waiting == nil || (cs.State.Waiting.Reason != "ContainerCreating" && cs.State.Waiting.Reason != "PodInitializing") {
				return false
			}
		}
	}
	return seen
}

func activeImagePull(pod *corev1.Pod, events *corev1.EventList) (string, bool) {
	if events == nil {
		return "", false
	}
	type pullEvent struct {
		at     time.Time
		active bool
	}
	images := map[string]pullEvent{}
	for _, e := range events.Items {
		msg := e.Message
		image := ""
		for _, prefix := range []string{"Pulling image ", "Successfully pulled image ", "Failed to pull image ", "Back-off pulling image "} {
			if strings.Contains(msg, prefix) {
				image = strings.SplitN(msg[strings.Index(msg, prefix)+len(prefix):], " ", 2)[0]
				image = strings.Trim(image, "'\"`")
				break
			}
		}
		if image == "" {
			continue
		}
		at := e.EventTime.Time
		if at.IsZero() {
			at = e.LastTimestamp.Time
		}
		active := e.Reason == "Pulling"
		if !active && e.Reason != "Pulled" && e.Reason != "Failed" && !strings.Contains(e.Reason, "BackOff") {
			continue
		}
		if previous, ok := images[image]; !ok || !at.Before(previous.at) {
			images[image] = pullEvent{at: at, active: active}
		}
	}
	for image, state := range images {
		if state.active {
			return image, true
		}
	}
	return "", false
}

// waitForPVCBound polls the PVC until it reaches Bound. Returns the time
// it bound and an error if the timeout is exceeded.
func (p *Provisioner) waitForPVCBound(ctx context.Context, namespace, name, podName string) (time.Time, error) {
	var boundAt time.Time
	// As in waitForRestorePod's phase 2: a failed Get (including client-go's
	// rate limiter refusing a call near the deadline) keeps polling instead
	// of aborting the wait.
	var lastGetErr error
	sawPVC := false
	err := wait.PollUntilContextTimeout(ctx, 2*time.Second, waitForRestorePVCTimeout, true, func(pollCtx context.Context) (bool, error) {
		pvc, err := p.k8s.CoreV1().PersistentVolumeClaims(namespace).Get(pollCtx, name, metav1.GetOptions{})
		if err != nil {
			lastGetErr = err
			return false, nil
		}
		lastGetErr, sawPVC = nil, true
		if pvc.Status.Phase == corev1.ClaimBound {
			boundAt = time.Now()
			return true, nil
		}
		return false, nil
	})
	if err != nil && ctx.Err() == nil && wait.Interrupted(err) && !sawPVC && lastGetErr != nil {
		// Never managed to read the PVC at all: report the API error, not
		// "still Pending".
		return time.Time{}, fmt.Errorf("config PVC %q: no successful read in %s: %w", name, waitForRestorePVCTimeout.Round(time.Second), lastGetErr)
	}
	if err != nil {
		// Only rewrite the message on the poll's own timeout; return other
		// errors (the caller's context ending) as is.
		if ctx.Err() == nil && wait.Interrupted(err) {
			pvc, getErr := p.k8s.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, name, metav1.GetOptions{})
			sc := "<default>"
			if pvc != nil && pvc.Spec.StorageClassName != nil {
				sc = *pvc.Spec.StorageClassName
			}
			detail := ""
			if getErr == nil && pvc != nil {
				// Fetch events for the PVC (failure to list events must not hide the main error).
				events, _ := p.k8s.CoreV1().Events(namespace).List(ctx, metav1.ListOptions{
					FieldSelector: fmt.Sprintf("involvedObject.kind=PersistentVolumeClaim,involvedObject.name=%s", name),
				})
				// Fetch the helper pod for PodScheduled condition.
				pod, _ := p.k8s.CoreV1().Pods(namespace).Get(ctx, podName, metav1.GetOptions{})
				detail = pvcPendingDetail(pvc, events, pod)
			}
			return time.Time{}, fmt.Errorf("config PVC %q still Pending after %s (StorageClass %q): %s", name, waitForRestorePVCTimeout.Round(time.Second), sc, detail)
		}
		return time.Time{}, err
	}
	return boundAt, nil
}

// pvcPendingDetail returns a human-readable detail string for a Pending PVC.
// It uses, in order: the most recent Event for the PVC, the helper pod's
// PodScheduled=False condition message, then the PVC phase.
func pvcPendingDetail(pvc *corev1.PersistentVolumeClaim, events *corev1.EventList, pod *corev1.Pod) string {
	// 1. Most recent event for the PVC.
	if events != nil && len(events.Items) > 0 {
		latest := events.Items[0]
		for i := range events.Items {
			e := &events.Items[i]
			if e.LastTimestamp.After(latest.LastTimestamp.Time) {
				latest = *e
			} else if e.LastTimestamp.Equal(&latest.LastTimestamp) && e.EventTime.After(latest.EventTime.Time) {
				latest = *e
			}
		}
		if latest.Message != "" {
			return fmt.Sprintf("%s: %s", latest.Reason, latest.Message)
		}
	}
	// 2. Helper pod's PodScheduled=False condition.
	if pod != nil {
		for _, cond := range pod.Status.Conditions {
			if cond.Type == corev1.PodScheduled && cond.Status == corev1.ConditionFalse {
				if cond.Message != "" {
					return cond.Message
				}
			}
		}
	}
	// 3. PVC conditions.
	for _, cond := range pvc.Status.Conditions {
		if cond.Message != "" {
			return fmt.Sprintf("condition %s=%s: %s", cond.Type, cond.Status, cond.Message)
		}
	}
	if len(pvc.Status.Conditions) > 0 {
		last := pvc.Status.Conditions[len(pvc.Status.Conditions)-1]
		return fmt.Sprintf("condition %s=%s", last.Type, last.Status)
	}
	return fmt.Sprintf("phase %s", pvc.Status.Phase)
}

// podPhaseMessage returns a detail string for a terminal pod phase.
func podPhaseMessage(pod *corev1.Pod) string {
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.State.Waiting != nil {
			return fmt.Sprintf("container %s waiting: %s: %s", cs.Name, cs.State.Waiting.Reason, cs.State.Waiting.Message)
		}
		if cs.State.Terminated != nil {
			return fmt.Sprintf("container %s terminated: %s: %s", cs.Name, cs.State.Terminated.Reason, cs.State.Terminated.Message)
		}
	}
	for _, cs := range pod.Status.InitContainerStatuses {
		if cs.State.Waiting != nil {
			return fmt.Sprintf("init container %s waiting: %s: %s", cs.Name, cs.State.Waiting.Reason, cs.State.Waiting.Message)
		}
	}
	return ""
}

// podStatusEvidence returns a comma-separated summary of the pod's
// current status for timeout error messages.
func podStatusEvidence(pod *corev1.Pod) string {
	parts := []string{fmt.Sprintf("phase %s", pod.Status.Phase)}
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.State.Waiting != nil {
			parts = append(parts, fmt.Sprintf("container %s waiting: %s", cs.Name, cs.State.Waiting.Reason))
		}
		if cs.State.Terminated != nil {
			parts = append(parts, fmt.Sprintf("container %s terminated: %s", cs.Name, cs.State.Terminated.Reason))
		}
	}
	for _, cs := range pod.Status.InitContainerStatuses {
		if cs.State.Waiting != nil {
			parts = append(parts, fmt.Sprintf("init container %s waiting: %s", cs.Name, cs.State.Waiting.Reason))
		}
	}
	return strings.Join(parts, "; ")
}

func restoreHelperPod(spec StoredSpec, namespace, pvcName string) *corev1.Pod {
	uid := int64(1000)
	nonRoot := true
	no := false
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: corev1.PodSpec{
			RestartPolicy:                corev1.RestartPolicyNever,
			AutomountServiceAccountToken: &no,
			SecurityContext: &corev1.PodSecurityContext{
				RunAsUser:      &uid,
				RunAsGroup:     &uid,
				RunAsNonRoot:   &nonRoot,
				FSGroup:        &uid,
				SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
			},
			Containers: []corev1.Container{{
				Name:    "restore",
				Image:   spec.ToolsImageRepository + ":" + spec.ToolsImageTag,
				Command: []string{"sleep", "600"},
				VolumeMounts: []corev1.VolumeMount{{
					Name:      "config",
					MountPath: "/config",
				}},
				SecurityContext: &corev1.SecurityContext{
					AllowPrivilegeEscalation: &no,
					Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
				},
			}},
			Volumes: []corev1.Volume{{
				Name:         "config",
				VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: pvcName}},
			}},
		},
	}
}

// waitForPodRunning polls for podName to reach Running -- there's no
// Watch-based wait here the way Helm's own hook-wait logic uses for the
// clone Job (see clusterrole.yaml's "watch" comment on jobs); a short
// poll loop is simpler and this is a one-off helper pod on a fast local
// path (no image pull in the common case, toolsImage is already resident
// from every other instance's own agent-tools-copy init container).
func (p *Provisioner) waitForPodRunning(ctx context.Context, namespace, podName string, timeout time.Duration) error {
	return wait.PollUntilContextTimeout(ctx, 2*time.Second, timeout, true, func(ctx context.Context) (bool, error) {
		pod, err := p.k8s.CoreV1().Pods(namespace).Get(ctx, podName, metav1.GetOptions{})
		if err != nil {
			return false, err
		}
		return pod.Status.Phase == corev1.PodRunning, nil
	})
}

// execPipedStdout runs command non-interactively (no TTY, no stdin) in
// namespace/podName/containerName and returns its stdout as a stream the
// caller reads incrementally -- unlike Exec (shell.go), which bridges a
// live terminal, this is for a command whose output can be arbitrarily
// large (`tar czf -` of a full session history) and has to flow straight
// through to disk (SavedConfigStore.Save), never buffered whole in
// memory. The exec itself runs in a goroutine racing the caller's own
// reads via io.Pipe; a nonzero exit surfaces as an error on the final
// Read (with a stderr tail attached), not a silently truncated stream.
func (p *Provisioner) execPipedStdout(ctx context.Context, namespace, podName, containerName string, command []string) (io.ReadCloser, error) {
	req := p.k8s.CoreV1().RESTClient().Post().
		Resource("pods").
		Namespace(namespace).
		Name(podName).
		SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: containerName,
			Command:   command,
			Stdout:    true,
			Stderr:    true,
		}, scheme.ParameterCodec)

	executor, err := remotecommand.NewSPDYExecutor(p.restConfig, "POST", req.URL())
	if err != nil {
		return nil, fmt.Errorf("creating exec stream: %w", err)
	}

	pr, pw := io.Pipe()
	go func() {
		var stderr bytes.Buffer
		err := executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdout: pw, Stderr: &stderr})
		if err != nil {
			_ = pw.CloseWithError(fmt.Errorf("%w (stderr: %s)", err, strings.TrimSpace(stderr.String())))
			return
		}
		_ = pw.Close()
	}()
	return pr, nil
}

// execWithStdin runs command non-interactively, feeding it stdin -- used
// for `tar xzf -`. Output is small by construction (tar's own progress
// chatter, if any) so buffering it whole for the error message is fine,
// unlike execPipedStdout's stdout above.
func (p *Provisioner) execWithStdin(ctx context.Context, namespace, podName, containerName string, command []string, stdin io.Reader) error {
	req := p.k8s.CoreV1().RESTClient().Post().
		Resource("pods").
		Namespace(namespace).
		Name(podName).
		SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: containerName,
			Command:   command,
			Stdin:     true,
			Stdout:    true,
			Stderr:    true,
		}, scheme.ParameterCodec)

	executor, err := remotecommand.NewSPDYExecutor(p.restConfig, "POST", req.URL())
	if err != nil {
		return fmt.Errorf("creating exec stream: %w", err)
	}

	var stdout, stderr bytes.Buffer
	if err := executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: stdin, Stdout: &stdout, Stderr: &stderr}); err != nil {
		return fmt.Errorf("%w (stdout: %s, stderr: %s)", err, strings.TrimSpace(stdout.String()), strings.TrimSpace(stderr.String()))
	}
	return nil
}

func (p *Provisioner) execNonInteractive(ctx context.Context, target ShellTarget, command []string, stdin io.Reader, stdout io.Writer) error {
	req := p.k8s.CoreV1().RESTClient().Post().Resource("pods").Namespace(target.Namespace).Name(target.PodName).SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{Container: target.ContainerName, Command: command, Stdin: stdin != nil, Stdout: true, Stderr: true}, scheme.ParameterCodec)
	executor, err := remotecommand.NewSPDYExecutor(p.restConfig, "POST", req.URL())
	if err != nil {
		return fmt.Errorf("creating exec stream: %w", err)
	}
	var stderr bytes.Buffer
	if err := executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: stdin, Stdout: stdout, Stderr: &stderr}); err != nil {
		return fmt.Errorf("%w (stderr: %s)", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
