package instances

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// ErrStopTaskMode: task-mode instances can't be stopped.
var ErrStopTaskMode = fmt.Errorf("task-mode instances can't be stopped")

// ErrStopProvisioning: can't stop an instance that's still being created.
var ErrStopProvisioning = fmt.Errorf("can't stop an instance that's being created")

// ErrAlreadyStopped: the instance is already stopped.
var ErrAlreadyStopped = fmt.Errorf("instance is already stopped")

// ErrAlreadyRunning: the instance is already running.
var ErrAlreadyRunning = fmt.Errorf("instance is already running")

// Stop shuts down an agent instance: persists stopped=true, cancels active
// tasks, scales sandbox workloads to zero, then triggers a Helm re-render
// which scales the agent StatefulSet, buildkitd and capability workloads
// to zero via the chart's `stopped` value and the post-renderer.
func (p *Provisioner) Stop(ctx context.Context, id string) (*Instance, error) {
	defer p.invalidateInstanceList()
	spec, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, fmt.Errorf("loading instance: %w", err)
	}
	if spec.onHold() {
		return nil, ErrRestoreHold
	}
	if spec.notDeployed() {
		return nil, ErrNotDeployed
	}
	if spec.Mode == "task" {
		return nil, ErrStopTaskMode
	}
	if spec.Provisioning {
		return nil, ErrStopProvisioning
	}
	if spec.Stopped {
		return nil, ErrAlreadyStopped
	}
	release, err := p.lockAgentTaskState(ctx, id)
	if err != nil {
		return nil, err
	}
	defer func() {
		if release != nil {
			release()
		}
	}()

	// Persist stopped=true.
	spec.Stopped = true
	reqID, err := newRequestID()
	if err != nil {
		return nil, err
	}
	_ = p.cancelActiveTaskUnlocked(ctx, id, "the agent was stopped")
	_ = p.cancelQueuedTasksUnlocked(ctx, id, "the agent was stopped")
	if err := p.store.SaveSpec(ctx, *spec, reqID); err != nil {
		return nil, err
	}
	release()
	release = nil

	// Scale sandbox workloads to zero.
	if err := p.ScaleSandboxToZero(ctx, *spec); err != nil {
		return nil, fmt.Errorf("scaling sandbox: %w", err)
	}

	return p.finishRequest(ctx, *spec, reqID, false)
}

// Start starts a stopped agent instance: persists stopped=false, restores
// sandbox workloads, then triggers a Helm re-render which scales the agent
// StatefulSet, buildkitd and capability workloads back to 1.
func (p *Provisioner) Start(ctx context.Context, id string) (*Instance, error) {
	defer p.invalidateInstanceList()
	spec, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, fmt.Errorf("loading instance: %w", err)
	}
	if spec.onHold() {
		return nil, ErrRestoreHold
	}
	if spec.notDeployed() {
		// The normal create, for persistent and task agents alike (#994).
		return p.startNotDeployed(ctx, *spec)
	}
	if spec.Mode == "task" {
		return nil, ErrStopTaskMode
	}
	if spec.Provisioning {
		return nil, ErrStopProvisioning
	}
	if !spec.Stopped {
		return nil, ErrAlreadyRunning
	}
	if err := p.checkRestoredChange(ctx, *spec); err != nil {
		return nil, err
	}
	proxyOn, err := p.effectiveEgressProxy(ctx, *spec)
	if err != nil {
		return nil, fmt.Errorf("resolving egress proxy setting: %w", err)
	}
	spec.EgressProxyApplied = proxyOn

	// Persist stopped=false.
	spec.Stopped = false
	reqID, err := newRequestID()
	if err != nil {
		return nil, err
	}
	if err := p.store.SaveSpec(ctx, *spec, reqID); err != nil {
		return nil, err
	}

	// Restore sandbox workloads.
	if err := p.ScaleSandboxRestore(ctx, *spec); err != nil {
		return nil, fmt.Errorf("restoring sandbox: %w", err)
	}

	return p.finishRequest(ctx, *spec, reqID, false)
}
