package instances

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// ErrRerunNotTask is returned when the caller tries to rerun a non-task instance.
var ErrRerunNotTask = fmt.Errorf("only task-mode instances can be re-run")

// ErrRerunTaskRunning is returned when the task is still running or a rerun is pending.
var ErrRerunTaskRunning = fmt.Errorf("task is still running or a re-run is pending")

// ErrConflict is returned when a concurrent request changed the instance.
var ErrConflict = fmt.Errorf("instance changed concurrently; retry the request")

// EffectiveTaskRun normalizes legacy records whose taskRun was absent.
func EffectiveTaskRun(taskRun int) int {
	if taskRun < 1 {
		return 1
	}
	return taskRun
}

// RerunRequest is the request body for POST /api/instances/{id}/rerun.
type RerunRequest struct {
	TaskInstructions *string             `json:"taskInstructions,omitempty"`
	TaskHandoff      *TaskHandoffRequest `json:"taskHandoff,omitempty"`
}

// Rerun starts a new run of a finished task-mode instance (issue #194).
// The API validates the instance, increments taskRun, optionally updates
// taskInstructions, and sets a new request annotation. The controller
// handles the rest: deleting the old Job, resetting status, and
// recreating the Job.
func (p *Provisioner) Rerun(ctx context.Context, id string, req RerunRequest) (*Instance, error) {
	p.workspaceLifecycleMu.Lock()
	defer p.workspaceLifecycleMu.Unlock()
	if p.k8s != nil {
		if cr, err := p.store.GetCR(ctx, id); err == nil {
			spec := crToSpec(cr)
			if pod, perr := p.findWorkspacePod(ctx, spec); perr != nil {
				return nil, perr
			} else if pod != nil {
				return nil, ErrWorkspaceConflict
			}
		} else if !apierrors.IsNotFound(err) {
			return nil, err
		}
	}
	spec, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, fmt.Errorf("loading instance: %w", err)
	}
	if spec.Mode != "task" {
		return nil, ErrRerunNotTask
	}
	if spec.onHold() {
		return nil, ErrRestoreHold
	}
	if spec.notDeployed() {
		return nil, ErrNotDeployed
	}
	if err := p.checkCredentialsHaveValues(ctx, *spec); err != nil {
		return nil, err
	}
	if req.TaskHandoff != nil {
		if err := ValidateTaskHandoffRequest(req.TaskHandoff.Request); err != nil {
			return nil, err
		}
	}
	if spec.Provisioning {
		return nil, ErrProvisioning
	}
	if spec.Deleting {
		return nil, ErrNotFound
	}
	if spec.TaskStatus != "Succeeded" && spec.TaskStatus != "Failed" || EffectiveTaskRun(spec.TaskRun) != EffectiveTaskRun(spec.ObservedTaskRun) {
		return nil, ErrRerunTaskRunning
	}

	// Build the new spec: increment the effective taskRun, optionally update instructions.
	newSpec := *spec
	newSpec.TaskRun = EffectiveTaskRun(spec.TaskRun) + 1
	if req.TaskHandoff != nil {
		newSpec.TaskHandoff = req.TaskHandoff
	}
	state := TaskHandoffPending
	if !taskHandoffEnabled(newSpec.TaskHandoff) {
		state = TaskHandoffDisabled
	}
	newSpec.TaskHandoffSummary = &TaskModeHandoffSummary{Run: newSpec.TaskRun, State: state, Outcome: TaskHandoffUnspecified}
	if req.TaskInstructions != nil {
		newSpec.TaskInstructions = *req.TaskInstructions
	}

	// Generate a new request ID.
	reqID, err := newRequestID()
	if err != nil {
		return nil, fmt.Errorf("generating request ID: %w", err)
	}

	// Atomically update the CR: spec (taskRun, taskInstructions) + request
	// annotation + updatedBy/updatedAt, with a resourceVersion test for
	// optimistic concurrency.
	if err := p.store.SaveRerun(ctx, spec.ID, newSpec, reqID); err != nil {
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrConflict) {
			return nil, err
		}
		return nil, fmt.Errorf("saving rerun: %w", err)
	}

	latest, err := p.store.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return p.toInstance(ctx, *latest), nil
}

// SaveRerun atomically updates the CR's spec (taskRun, taskInstructions) and
// metadata (request annotation, updatedBy/updatedAt) with a JSON patch. The
// resourceVersion test provides optimistic concurrency: two concurrent reruns
// will fail the second one.
func (s *Store) SaveRerun(ctx context.Context, id string, spec StoredSpec, requestID string) error {
	cr, err := s.GetCR(ctx, id)
	if err != nil {
		return err
	}
	if cr.DeletionTimestamp != nil {
		return ErrNotFound
	}

	// Build the new spec for the CR.
	wantSpec := specToCR(spec, s.namespace).Spec

	var ops []map[string]any
	// UID test (fake clients leave UID empty).
	if cr.UID != "" {
		ops = append(ops, map[string]any{"op": "test", "path": "/metadata/uid", "value": string(cr.UID)})
	}
	// ResourceVersion test for optimistic concurrency (skip for fake
	// clients that don't set it).
	if cr.ResourceVersion != "" {
		ops = append(ops, map[string]any{"op": "test", "path": "/metadata/resourceVersion", "value": cr.ResourceVersion})
	}
	// Replace the spec (taskRun and optionally taskInstructions changed).
	ops = append(ops, map[string]any{"op": "replace", "path": "/spec", "value": wantSpec})
	// Update the request annotation.
	if cr.Annotations == nil {
		ops = append(ops, map[string]any{"op": "add", "path": "/metadata/annotations", "value": map[string]string{}})
	}
	ops = append(ops, map[string]any{"op": "add", "path": "/metadata/annotations/" + jsonPointerEscape(requestAnnotation), "value": requestID})
	// Stamp updatedBy/updatedAt.
	if actor := ActorFrom(ctx); actor != "" {
		ops = append(ops, map[string]any{"op": "add", "path": "/metadata/annotations/" + jsonPointerEscape(updatedByAnnotation), "value": actor})
		ops = append(ops, map[string]any{"op": "add", "path": "/metadata/annotations/" + jsonPointerEscape(updatedAtAnnotation), "value": time.Now().UTC().Format(time.RFC3339)})
	}

	patch, err := json.Marshal(ops)
	if err != nil {
		return err
	}
	if _, err := s.crs().Patch(ctx, id, types.JSONPatchType, patch, metav1.PatchOptions{}); err != nil {
		if apierrors.IsNotFound(err) {
			return ErrNotFound
		}
		if isPatchTestFailure(err) || apierrors.IsConflict(err) {
			latest, getErr := s.GetCR(ctx, id)
			if errors.Is(getErr, ErrNotFound) || getErr == nil && cr.UID != "" && latest.UID != cr.UID {
				return ErrNotFound
			}
			if getErr != nil {
				return fmt.Errorf("checking concurrent rerun: %w", getErr)
			}
			return ErrConflict
		}
		return fmt.Errorf("writing rerun for %q: %w", id, err)
	}
	return nil
}
