package instances

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// ErrRerunNotTask is returned when the caller tries to rerun a non-task instance.
var ErrRerunNotTask = fmt.Errorf("only task-mode instances can be re-run")

// ErrRerunTaskRunning is returned when the caller tries to rerun a task that
// is still running.
var ErrRerunTaskRunning = fmt.Errorf("task is still running")

// RerunRequest is the request body for POST /api/instances/{id}/rerun.
type RerunRequest struct {
	TaskInstructions *string `json:"taskInstructions,omitempty"`
}

// Rerun starts a new run of a finished task-mode instance (issue #194).
// The API validates the instance, increments taskRun, optionally updates
// taskInstructions, and sets a new request annotation. The controller
// handles the rest: deleting the old Job, resetting status, and
// recreating the Job.
func (p *Provisioner) Rerun(ctx context.Context, id string, req RerunRequest) (*Instance, error) {
	spec, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, fmt.Errorf("loading instance: %w", err)
	}
	if spec.Mode != "task" {
		return nil, ErrRerunNotTask
	}
	if spec.Provisioning {
		return nil, ErrProvisioning
	}
	if spec.Deleting {
		return nil, ErrNotFound
	}
	if spec.TaskStatus == "Running" {
		return nil, ErrRerunTaskRunning
	}

	// Build the new spec: increment taskRun, optionally update instructions.
	newSpec := *spec
	newSpec.TaskRun = spec.TaskRun + 1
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
		if errors.Is(err, ErrNotFound) {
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
		if apierrors.IsNotFound(err) || apierrors.IsInvalid(err) && strings.Contains(err.Error(), "test") {
			return ErrNotFound
		}
		if apierrors.IsConflict(err) {
			return fmt.Errorf("concurrent update, please try again")
		}
		return fmt.Errorf("writing rerun for %q: %w", id, err)
	}
	return nil
}
