package instances

import (
	"context"
	"errors"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// TestRerunRejectsNonTask ensures the API returns ErrRerunNotTask for a
// persistent (non-task) instance.
func TestRerunRejectsNonTask(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
	spec := fullSpec()
	spec.Mode = ""
	spec.TaskInstructions = ""
	spec.TaskStatus = ""
	spec.TaskRun = 0
	mustReserve(t, p.store, spec)
	mustSaveSpec(t, p.store, spec)

	_, err := p.Rerun(context.Background(), spec.ID, RerunRequest{})
	if err != ErrRerunNotTask {
		t.Fatalf("expected ErrRerunNotTask, got: %v", err)
	}
}

// TestRerunRejectsRunning ensures the API returns ErrRerunTaskRunning when
// the task is still running.
func TestRerunRejectsRunning(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
	spec := fullSpec()
	spec.Provisioning = false
	spec.TaskStatus = "Running"
	spec.TaskRun = 0
	mustReserve(t, p.store, spec)
	mustSaveSpec(t, p.store, spec)

	_, err := p.Rerun(context.Background(), spec.ID, RerunRequest{})
	if err != ErrRerunTaskRunning {
		t.Fatalf("expected ErrRerunTaskRunning, got: %v", err)
	}
}

// TestRerunRejectsProvisioning ensures the API returns ErrProvisioning
// when the instance is still provisioning.
func TestRerunRejectsProvisioning(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
	spec := fullSpec()
	spec.Provisioning = true
	spec.TaskRun = 0
	mustReserve(t, p.store, spec)
	mustSaveSpec(t, p.store, spec)

	_, err := p.Rerun(context.Background(), spec.ID, RerunRequest{})
	if err != ErrProvisioning {
		t.Fatalf("expected ErrProvisioning, got: %v", err)
	}
}

// TestRerunRejectsDeleting ensures the API returns ErrNotFound when the
// instance is being deleted. Deleting is a transient field (not persisted
// in the CR) so this test uses the Provisioner-level check directly.
func TestRerunRejectsDeleting(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
	spec := fullSpec()
	spec.Provisioning = false
	spec.Deleting = true
	spec.TaskRun = 0
	mustReserve(t, p.store, spec)
	mustSaveSpec(t, p.store, spec)

	// The store doesn't persist Deleting, so GetByID returns a spec with
	// Deleting=false. The API-level Deleting check only works when the
	// instance is actually being deleted (DeletionTimestamp set on the
	// CR), which SaveRerun handles. Instead, verify that a CR with a
	// DeletionTimestamp causes SaveRerun to return ErrNotFound.
	cr, err := p.store.GetCR(context.Background(), spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	now := metav1.Now()
	cr.DeletionTimestamp = &now
	// Convert to unstructured for the fake dynamic client.
	u, err := runtime.DefaultUnstructuredConverter.ToUnstructured(cr)
	if err != nil {
		t.Fatal(err)
	}
	uns := &unstructured.Unstructured{Object: u}
	uns.SetGroupVersionKind(schema.GroupVersionKind{Group: agentInstanceGVR.Group, Version: agentInstanceGVR.Version, Kind: "AgentInstance"})
	if _, err := p.store.dyn.Resource(agentInstanceGVR).Namespace(p.store.namespace).Update(context.Background(), uns, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	// SaveRerun checks DeletionTimestamp before applying.
	if err := p.store.SaveRerun(context.Background(), spec.ID, spec, "test-req"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got: %v", err)
	}
}

// TestRerunRejectsNotFound ensures the API returns ErrNotFound when the
// instance doesn't exist.
func TestRerunRejectsNotFound(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)

	_, err := p.Rerun(context.Background(), "nonexistent", RerunRequest{})
	if err != ErrNotFound {
		t.Fatalf("expected ErrNotFound, got: %v", err)
	}
}

// TestRerunIncrementsTaskRun ensures the API increments the taskRun counter
// and optionally updates taskInstructions.
func TestRerunIncrementsTaskRun(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
	spec := fullSpec()
	spec.Provisioning = false
	spec.TaskStatus = "Succeeded"
	spec.TaskRun = 0
	mustReserve(t, p.store, spec)
	mustSaveSpec(t, p.store, spec)

	newInstructions := "new instructions"
	inst, err := p.Rerun(context.Background(), spec.ID, RerunRequest{
		TaskInstructions: &newInstructions,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if inst.Spec.TaskRun != 1 {
		t.Fatalf("expected taskRun 1, got %d", inst.Spec.TaskRun)
	}

	if inst.Spec.TaskInstructions != newInstructions {
		t.Fatalf("expected taskInstructions %q, got %q", newInstructions, inst.Spec.TaskInstructions)
	}
}

// TestRerunKeepsInstructions ensures that omitting taskInstructions keeps
// the previous instructions.
func TestRerunKeepsInstructions(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
	spec := fullSpec()
	spec.Provisioning = false
	spec.TaskStatus = "Succeeded"
	spec.TaskInstructions = "original instructions"
	spec.TaskRun = 0
	mustReserve(t, p.store, spec)
	mustSaveSpec(t, p.store, spec)

	inst, err := p.Rerun(context.Background(), spec.ID, RerunRequest{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if inst.Spec.TaskInstructions != "original instructions" {
		t.Fatalf("expected original instructions, got %q", inst.Spec.TaskInstructions)
	}

	if inst.Spec.TaskRun != 1 {
		t.Fatalf("expected taskRun 1, got %d", inst.Spec.TaskRun)
	}
}

func mustReserve(t *testing.T, store *Store, spec StoredSpec) {
	t.Helper()
	if err := store.Reserve(context.Background(), spec, "r1"); err != nil {
		t.Fatalf("Reserve: %v", err)
	}
}

func mustSaveSpec(t *testing.T, store *Store, spec StoredSpec) {
	t.Helper()
	if err := store.SaveSpec(context.Background(), spec, "r2"); err != nil {
		t.Fatalf("SaveSpec: %v", err)
	}
}

// TestJobRunFromAnnotation verifies the run-annotation helper used by
// captureTaskResult to detect stale Jobs (issue #194).
func TestJobRunFromAnnotation(t *testing.T) {
	cases := []struct {
		annotations map[string]string
		want        int
	}{
		{nil, 0},
		{map[string]string{}, 0},
		{map[string]string{"agenthive.io/task-run": ""}, 0},
		{map[string]string{"agenthive.io/task-run": "1"}, 1},
		{map[string]string{"agenthive.io/task-run": "42"}, 42},
		{map[string]string{"agenthive.io/task-run": "abc"}, 0},
	}
	for _, c := range cases {
		job := &batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{Annotations: c.annotations},
		}
		if got := jobRunFromAnnotation(job); got != c.want {
			t.Errorf("annotations %v: got %d, want %d", c.annotations, got, c.want)
		}
	}
}
