package instances

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
)

var (
	ErrBuildCacheUnavailable = errors.New("build cache reset requires a running instance with bundled buildkitd")
	ErrBuildCacheResetting   = errors.New("build cache reset is already running")
)

const buildCacheResetWait = 3 * time.Minute
const buildCacheResetReadyWait = 10 * time.Minute
const buildCacheResetInterruptedAfter = buildCacheResetReadyWait + buildCacheResetWait*2 + time.Minute
const buildCacheResetCondition = "BuildCacheReset"

// ResetBuildCache starts an asynchronous reset. It uses the same detached
// context pattern as the backup and restore operations, so a disconnected
// request does not interrupt the reset.
func (p *Provisioner) ResetBuildCache(ctx context.Context, id string) (*Instance, error) {
	spec, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) || errors.Is(err, ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("loading instance: %w", err)
	}
	if spec.onHold() {
		return nil, ErrRestoreHold
	}
	if !spec.BuildkitEnabled || usesExternalBuildkit(*spec) || spec.Stopped || spec.Provisioning || spec.notDeployed() || spec.Backup != nil || spec.RequestID != spec.ObservedRequest {
		return nil, ErrBuildCacheUnavailable
	}
	if _, loaded := p.buildCacheResets.LoadOrStore(id, struct{}{}); loaded {
		return nil, ErrBuildCacheResetting
	}
	if err := p.setBuildCacheResetCondition(ctx, id, metav1.ConditionFalse, "Resetting", "Resetting the build cache"); err != nil {
		p.buildCacheResets.Delete(id)
		return nil, fmt.Errorf("recording build cache reset status: %w", err)
	}
	spec.WorkloadMessage = "Resetting the build cache"
	go p.resetBuildCache(context.WithoutCancel(ctx), *spec)
	return p.toInstance(ctx, *spec), nil
}

func usesExternalBuildkit(spec StoredSpec) bool {
	for _, variable := range spec.Env {
		if variable.Name == "BUILDKIT_HOST" && variable.Value != "" {
			return true
		}
	}
	return false
}

func (p *Provisioner) resetBuildCache(parent context.Context, spec StoredSpec) {
	defer p.buildCacheResets.Delete(spec.ID)
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	defer cancel()
	requestID, stopped, err := p.resetBuildCacheResources(ctx, spec)
	if err == nil {
		if !stopped {
			err = p.waitForBuildkitRecreated(ctx, spec, requestID)
		}
	}
	if err != nil {
		p.persistBuildCacheResetResult(parent, spec.ID, metav1.ConditionFalse, "Failed", "Build cache reset failed: "+err.Error())
		return
	}
	p.persistBuildCacheResetResult(parent, spec.ID, metav1.ConditionTrue, "Succeeded", "")
}

func (p *Provisioner) setBuildCacheResetCondition(ctx context.Context, id string, status metav1.ConditionStatus, reason, message string) error {
	return p.store.UpdateStatus(ctx, id, func(current *v1alpha1.AgentInstanceStatus) {
		apiMeta.SetStatusCondition(&current.Conditions, metav1.Condition{Type: buildCacheResetCondition, Status: status, Reason: reason, Message: message, ObservedGeneration: current.ObservedGeneration})
	})
}

func (p *Provisioner) persistBuildCacheResetResult(parent context.Context, id string, status metav1.ConditionStatus, reason, message string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 10*time.Second)
	defer cancel()
	_ = p.setBuildCacheResetCondition(ctx, id, status, reason, message)
}

func (p *Provisioner) saveCurrentBuildCacheResetSpec(ctx context.Context, id, requestID string) (StoredSpec, error) {
	current, err := p.store.GetByID(ctx, id)
	if err != nil {
		return StoredSpec{}, fmt.Errorf("reloading instance before build cache reset: %w", err)
	}
	if current.Deleting || current.notDeployed() || current.onHold() {
		return StoredSpec{}, errors.New("instance is being deleted, not deployed, or on restore hold; cannot finish build cache reset")
	}
	if err := p.store.SaveSpec(ctx, *current, requestID); err != nil {
		return StoredSpec{}, err
	}
	return *current, nil
}

func (p *Provisioner) resetBuildCacheResources(ctx context.Context, spec StoredSpec) (string, bool, error) {
	ns := spec.buildNamespace()
	name := spec.releaseName() + "-buildkitd"
	deployment, err := p.k8s.AppsV1().Deployments(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return "", false, fmt.Errorf("getting buildkitd Deployment: %w", err)
	}
	zero := int32(0)
	deployment.Spec.Replicas = &zero
	if _, err := p.k8s.AppsV1().Deployments(ns).Update(ctx, deployment, metav1.UpdateOptions{}); err != nil {
		return "", false, fmt.Errorf("scaling buildkitd down: %w", err)
	}
	restoreAfterFailure := func(cause error) (string, bool, error) {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		requestID, restoreErr := newRequestID()
		stopped := false
		if restoreErr == nil {
			var current StoredSpec
			current, restoreErr = p.saveCurrentBuildCacheResetSpec(cleanupCtx, spec.ID, requestID)
			stopped = current.Stopped
		}
		if restoreErr != nil {
			return "", false, errors.Join(cause, fmt.Errorf("requesting buildkitd recovery: %w", restoreErr))
		}
		return "", stopped, cause
	}
	selector := "app=" + name
	if err := waitForBuildkitPodsGone(ctx, p, ns, selector); err != nil {
		return restoreAfterFailure(err)
	}
	pvcName := spec.releaseName() + "-buildkitd-cache"
	if err := p.k8s.CoreV1().PersistentVolumeClaims(ns).Delete(ctx, pvcName, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return restoreAfterFailure(fmt.Errorf("deleting build cache PVC: %w", err))
	}
	if err := waitForBuildkitPVCGone(ctx, p, ns, pvcName); err != nil {
		return restoreAfterFailure(err)
	}
	requestID, err := newRequestID()
	if err != nil {
		return restoreAfterFailure(err)
	}
	current, err := p.saveCurrentBuildCacheResetSpec(ctx, spec.ID, requestID)
	if err != nil {
		return restoreAfterFailure(fmt.Errorf("requesting buildkitd recreation: %w", err))
	}
	return requestID, current.Stopped, nil
}

func (p *Provisioner) waitForBuildkitRecreated(ctx context.Context, spec StoredSpec, requestID string) error {
	ns := spec.buildNamespace()
	return wait.PollUntilContextTimeout(ctx, 2*time.Second, buildCacheResetReadyWait, true, func(ctx context.Context) (bool, error) {
		latest, err := p.store.GetByID(ctx, spec.ID)
		if err != nil {
			return false, err
		}
		if latest.ObservedRequest != requestID {
			return false, nil
		}
		pvc, err := p.k8s.CoreV1().PersistentVolumeClaims(ns).Get(ctx, spec.releaseName()+"-buildkitd-cache", metav1.GetOptions{})
		if err != nil {
			return false, errIfNotNotFound(err)
		}
		deployment, err := p.k8s.AppsV1().Deployments(ns).Get(ctx, spec.releaseName()+"-buildkitd", metav1.GetOptions{})
		if err != nil {
			return false, errIfNotNotFound(err)
		}
		return pvc != nil && deployment.Status.ReadyReplicas > 0, nil
	})
}

func waitForBuildkitPodsGone(ctx context.Context, p *Provisioner, namespace, selector string) error {
	err := wait.PollUntilContextTimeout(ctx, time.Second, buildCacheResetWait, true, func(ctx context.Context) (bool, error) {
		pods, err := p.k8s.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
		return err == nil && len(pods.Items) == 0, err
	})
	if err != nil {
		return fmt.Errorf("waiting for buildkitd pods to stop: %w", err)
	}
	return nil
}

func waitForBuildkitPVCGone(ctx context.Context, p *Provisioner, namespace, name string) error {
	err := wait.PollUntilContextTimeout(ctx, time.Second, buildCacheResetWait, true, func(ctx context.Context) (bool, error) {
		_, err := p.k8s.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, name, metav1.GetOptions{})
		return apierrors.IsNotFound(err), errIfNotNotFound(err)
	})
	if err != nil {
		return fmt.Errorf("waiting for build cache PVC deletion: %w", err)
	}
	return nil
}

func errIfNotNotFound(err error) error {
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}
