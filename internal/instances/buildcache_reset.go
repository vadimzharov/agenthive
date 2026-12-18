package instances

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
)

var (
	ErrBuildCacheUnavailable = errors.New("build cache reset requires a running instance with bundled buildkitd")
	ErrBuildCacheResetting   = errors.New("build cache reset is already running")
)

const buildCacheResetWait = 3 * time.Minute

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
	if !spec.BuildkitEnabled || usesExternalBuildkit(*spec) || spec.Stopped || spec.notDeployed() || spec.Backup != nil {
		return nil, ErrBuildCacheUnavailable
	}
	if _, loaded := p.buildCacheResets.LoadOrStore(id, struct{}{}); loaded {
		return nil, ErrBuildCacheResetting
	}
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
	setMessage := func(message string) {
		_ = p.store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) {
			status.WorkloadMessage = message
		})
	}
	setMessage("Resetting the build cache")
	if err := p.resetBuildCacheResources(ctx, spec); err != nil {
		setMessage("Build cache reset failed: " + err.Error())
		return
	}
	setMessage("")
}

func (p *Provisioner) resetBuildCacheResources(ctx context.Context, spec StoredSpec) error {
	ns := spec.buildNamespace()
	name := spec.releaseName() + "-buildkitd"
	deployment, err := p.k8s.AppsV1().Deployments(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("getting buildkitd Deployment: %w", err)
	}
	zero := int32(0)
	deployment.Spec.Replicas = &zero
	if _, err := p.k8s.AppsV1().Deployments(ns).Update(ctx, deployment, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("scaling buildkitd down: %w", err)
	}
	selector := "app=" + name
	if err := waitForBuildkitPodsGone(ctx, p, ns, selector); err != nil {
		return err
	}
	pvcName := spec.releaseName() + "-buildkitd-cache"
	if err := p.k8s.CoreV1().PersistentVolumeClaims(ns).Delete(ctx, pvcName, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("deleting build cache PVC: %w", err)
	}
	if err := waitForBuildkitPVCGone(ctx, p, ns, pvcName); err != nil {
		return err
	}
	requestID, err := newRequestID()
	if err != nil {
		return err
	}
	if err := p.store.SaveSpec(ctx, spec, requestID); err != nil {
		return fmt.Errorf("requesting buildkitd recreation: %w", err)
	}
	return nil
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
