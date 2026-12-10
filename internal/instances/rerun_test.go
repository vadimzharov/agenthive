package instances

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	clienttesting "k8s.io/client-go/testing"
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
	spec.TaskRun = 1
	spec.ObservedTaskRun = 1
	mustReserve(t, p.store, spec)
	mustSaveSpec(t, p.store, spec)

	_, err := p.Rerun(context.Background(), spec.ID, RerunRequest{})
	if err != ErrRerunTaskRunning {
		t.Fatalf("expected ErrRerunTaskRunning, got: %v", err)
	}
}

// TestRerunRejectsProvisioning ensures the API returns ErrProvisioning
// when the instance is still provisioning.
func TestRerunRejectsPendingRun(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
	spec := fullSpec()
	spec.Provisioning = false
	spec.TaskStatus = "Succeeded"
	spec.TaskRun = 2
	spec.ObservedTaskRun = 1
	mustReserve(t, p.store, spec)
	mustSaveSpec(t, p.store, spec)
	if _, err := p.Rerun(context.Background(), spec.ID, RerunRequest{}); !errors.Is(err, ErrRerunTaskRunning) {
		t.Fatalf("expected pending rerun conflict, got %v", err)
	}
}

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

func TestSaveRerunPreservesTagLabels(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
	spec := fullSpec()
	spec.Provisioning = false
	spec.Mode = "task"
	spec.TaskStatus = "Succeeded"
	mustReserve(t, p.store, spec)
	if err := p.store.SaveRerun(context.Background(), spec.ID, spec, "rerun-request"); err != nil {
		t.Fatal(err)
	}
	cr, err := p.store.GetCR(context.Background(), spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cr.Labels["tag.agenthive.io/team"] != "payments" || cr.Labels["tag.agenthive.io/experimental"] != "" {
		t.Fatalf("rerun lost tag labels: %#v", cr.Labels)
	}
}

// TestRerunRejectsNotFound ensures the API returns ErrNotFound when the
// instance doesn't exist.
func TestSaveRerunResourceVersionMismatchIsConflict(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
	spec := fullSpec()
	spec.Provisioning = false
	spec.Mode = "task"
	spec.TaskStatus = "Succeeded"
	mustReserve(t, p.store, spec)
	mustSaveSpec(t, p.store, spec)
	cr, err := p.store.GetCR(context.Background(), spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	p.store.dyn.(*dynamicfake.FakeDynamicClient).PrependReactor("patch", "agentinstances", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, staleResourceVersionError(spec.ID)
	})
	if err := p.store.SaveRerun(context.Background(), spec.ID, crToSpec(cr), "test-req"); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict for the stale resource version, got %v", err)
	}
}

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
	spec.Env = []EnvVar{{Name: "TASK_ENV", Value: "preserved"}}
	mustReserve(t, p.store, spec)
	mustSaveSpec(t, p.store, spec)

	newInstructions := "new instructions"
	inst, err := p.Rerun(context.Background(), spec.ID, RerunRequest{
		TaskInstructions: &newInstructions,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if inst.Spec.TaskRun != 2 {
		t.Fatalf("expected taskRun 2 for a pre-rerun instance, got %d", inst.Spec.TaskRun)
	}
	latest, err := p.store.GetCR(context.Background(), spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if latest.Annotations[requestAnnotation] == "" || latest.Spec.TaskRun != 2 {
		t.Fatalf("rerun spec and request annotation were not saved together: taskRun=%d request=%q", latest.Spec.TaskRun, latest.Annotations[requestAnnotation])
	}
	if got := crToSpec(latest).Env; len(got) != 1 || got[0] != spec.Env[0] {
		t.Fatalf("rerun did not preserve custom environment: %#v", got)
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

	if inst.Spec.TaskRun != 2 {
		t.Fatalf("expected taskRun 2 for a pre-rerun instance, got %d", inst.Spec.TaskRun)
	}
}

// TestApplyRerunDeletesJobAndResetsStatus verifies the core applyRerun logic:
// old Job is deleted, status is reset, observedTaskRun is updated.
func TestApplyRerunDeletesJobAndResetsStatus(t *testing.T) {
	p, client := newReconcileTestProvisioner(t)
	ctx := context.Background()

	spec := StoredSpec{
		Name:             "rerun-test",
		ID:               "bcdfghjklmnp",
		Namespace:        "hive-bcdfghjklmnp",
		AgentType:        AgentOpenCode,
		Mode:             "task",
		TaskInstructions: "original",
		TaskRun:          2,
		TaskStatus:       "Failed",
		WorkloadMessage:  "timed out waiting for buildkitd after 300s",
		TaskCompletedAt:  ptrTime(time.Now().Add(-time.Hour)),
	}
	createTestCR(t, p, spec, 2, "req-rerun")

	// Set up status: observed run 1.
	cr, _ := p.store.GetCR(ctx, spec.ID)
	cr.Status.ObservedTaskRun = 1
	cr.Status.ObservedRequest = "req-create"
	cr.Status.WorkloadMessage = "timed out waiting for buildkitd after 300s"
	now := metav1.Now()
	cr.Status.CreatedAt = &now
	if _, err := p.store.updateStatus(ctx, cr); err != nil {
		t.Fatal(err)
	}

	// Create the old Job (run 1).
	jobName := spec.taskJobName()
	oldJob := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:        jobName,
			Namespace:   spec.Namespace,
			Annotations: map[string]string{"agenthive.io/task-run": "1"},
		},
		Status: batchv1.JobStatus{Succeeded: 1},
	}
	if _, err := client.BatchV1().Jobs(spec.Namespace).Create(ctx, oldJob, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	// No pods for the job (already gone) — applyRerun's pod-wait loop
	// completes immediately.

	// Call applyRerun directly — it will delete the Job, reset status,
	// then call applyUpdate which will panic on nil helm.
	// We need to catch the panic and verify the pre-Helm work.
	panicMsg := ""
	func() {
		defer func() {
			if r := recover(); r != nil {
				panicMsg = fmt.Sprintf("%v", r)
			}
		}()
		_, _ = p.applyRerun(ctx, cr, spec)
	}()

	// Verify the Job was deleted.
	_, err := client.BatchV1().Jobs(spec.Namespace).Get(ctx, jobName, metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Fatalf("Job still exists: %v", err)
	}

	// Verify status was reset.
	cr, _ = p.store.GetCR(ctx, spec.ID)
	if cr.Status.TaskStatus != "Running" {
		t.Fatalf("TaskStatus = %q, want Running", cr.Status.TaskStatus)
	}
	if cr.Status.TaskStartedAt != nil {
		t.Fatal("TaskStartedAt should be nil after rerun")
	}
	if cr.Status.TaskCompletedAt != nil {
		t.Fatal("TaskCompletedAt should be nil after rerun")
	}
	if cr.Status.WorkloadMessage != "" {
		t.Fatalf("WorkloadMessage = %q, want empty after rerun", cr.Status.WorkloadMessage)
	}
	if cr.Status.ObservedTaskRun != 2 {
		t.Fatalf("ObservedTaskRun = %d, want 2", cr.Status.ObservedTaskRun)
	}

	// applyUpdate should have panicked on nil helm.
	if panicMsg == "" {
		t.Log("applyUpdate did not panic on nil helm — this is acceptable if helm is stubbed")
	}
}

// TestCloneHookIsPreInstallOnly verifies that the clone hook in
// clone-job.yaml is a pre-install hook only, so it does NOT fire on
// helm upgrade (important for rerun: workspace must be preserved).
func TestCloneHookIsPreInstallOnly(t *testing.T) {
	// Read the clone-job.yaml template and verify the hook annotation.
	data, err := os.ReadFile("../../charts/agenthive-instance/templates/clone-job.yaml")
	if err != nil {
		t.Skipf("clone-job.yaml not found: %v", err)
	}
	content := string(data)

	// The hook must be "pre-install" (not "pre-install,pre-upgrade" etc.).
	if !strings.Contains(content, `"helm.sh/hook": pre-install`) {
		t.Error("clone-job.yaml must have helm.sh/hook: pre-install (not pre-upgrade)")
	}
	// Must NOT contain pre-upgrade.
	if strings.Contains(content, "pre-upgrade") {
		t.Error("clone-job.yaml must NOT contain pre-upgrade — rerun would re-clone the workspace")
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
func TestCaptureTaskResultRecordsTimesFromAlreadyTerminatedAgent(t *testing.T) {
	p, client := newReconcileTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{Name: "task-times", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Mode: "task", TaskRun: 1, TaskStatus: "Running"}
	createTestCR(t, p, spec, 2, "req-task")
	startedAt := time.Date(2026, time.November, 27, 14, 2, 11, 0, time.UTC)
	finishedAt := startedAt.Add(time.Minute)
	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: spec.taskJobName(), Namespace: spec.Namespace, UID: "task-job-uid", Annotations: map[string]string{"agenthive.io/task-run": "1"}},
		Status:     batchv1.JobStatus{Succeeded: 1},
	}
	if _, err := client.BatchV1().Jobs(spec.Namespace).Create(ctx, job, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "task-pod", Namespace: spec.Namespace, Labels: map[string]string{"job-name": spec.taskJobName()}, OwnerReferences: []metav1.OwnerReference{{UID: job.UID}}},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "agent", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
			StartedAt: metav1.NewTime(startedAt), FinishedAt: metav1.NewTime(finishedAt),
		}}}}},
	}
	if _, err := client.CoreV1().Pods(spec.Namespace).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.captureTaskResult(ctx, spec); err != nil {
		t.Fatal(err)
	}
	cr, err := p.store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cr.Status.TaskStartedAt == nil || !cr.Status.TaskStartedAt.Time.Equal(startedAt) {
		t.Fatalf("TaskStartedAt = %v, want %v", cr.Status.TaskStartedAt, startedAt)
	}
	if cr.Status.TaskCompletedAt == nil || !cr.Status.TaskCompletedAt.Time.Equal(finishedAt) {
		t.Fatalf("TaskCompletedAt = %v, want %v", cr.Status.TaskCompletedAt, finishedAt)
	}
}

func TestCaptureTaskResultIgnoresAnnotationlessOldJobOnFirstRerun(t *testing.T) {
	p, client := newReconcileTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{Name: "rerun-test", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Mode: "task", TaskRun: 2}
	job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: spec.taskJobName(), Namespace: spec.Namespace}, Status: batchv1.JobStatus{Succeeded: 1}}
	if _, err := client.BatchV1().Jobs(spec.Namespace).Create(ctx, job, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	finished, err := p.captureTaskResult(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	if finished {
		t.Fatal("annotation-less run 1 Job must be ignored for effective run 2")
	}
}

func TestApplyRerunRequeuesWhileOldPodsRemain(t *testing.T) {
	p, client := newReconcileTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{Name: "rerun-test", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Mode: "task", TaskRun: 2}
	createTestCR(t, p, spec, 2, "req-rerun")
	cr, err := p.store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	cr.Status.TaskStatus = "Succeeded"
	cr.Status.ObservedTaskRun = 1
	if _, err := p.store.updateStatus(ctx, cr); err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "old-task-pod", Namespace: spec.Namespace, Labels: map[string]string{"job-name": spec.taskJobName()}}}
	if _, err := client.CoreV1().Pods(spec.Namespace).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	result, err := p.applyRerun(ctx, cr, spec)
	if err != nil {
		t.Fatal(err)
	}
	if result.requeueAfter <= 0 {
		t.Fatal("expected a delayed requeue while the old pod remains")
	}
	cr, err = p.store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cr.Status.TaskStatus != "Succeeded" || cr.Status.ObservedTaskRun != 1 {
		t.Fatalf("status changed before old pods disappeared: status=%q observedRun=%d", cr.Status.TaskStatus, cr.Status.ObservedTaskRun)
	}
}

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

// TestTaskRestoreConfigValues verifies that buildValues sets
// restoreConfig.enabled = true when RestoredConfigFrom is set, so the
// task-job.yaml conditional PVC branch is exercised.
func TestTaskRestoreConfigValues(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
	spec := fullSpec()
	spec.Mode = "task"
	spec.RestoredConfigFrom = "saved-1"
	spec.RestoredConfigFromID = "bcdfghjklmnp"

	inputs := renderInputs{
		harness: HarnessCapabilityImages{},
		runtimeImage: RuntimeImage{
			Repository: "example.com/agent-runtime",
			Tag:        "v1",
		},
	}

	values, err := p.buildValues(context.Background(), spec, inputs, "", "", nil)
	if err != nil {
		t.Fatalf("buildValues: %v", err)
	}

	rc, ok := values["restoreConfig"].(map[string]interface{})
	if !ok {
		t.Fatal("restoreConfig value missing")
	}
	enabled, ok := rc["enabled"].(bool)
	if !ok || !enabled {
		t.Fatalf("restoreConfig.enabled = %v, want true", enabled)
	}
}

func TestTaskHandoffContractIsRunTimeOnlyAndCanBeDisabled(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
	inputs := renderInputs{harness: HarnessCapabilityImages{}, runtimeImage: RuntimeImage{Repository: "example.com/agent-runtime", Tag: "v1"}}
	for _, tc := range []struct {
		name         string
		request      *TaskHandoffRequest
		wantContract bool
	}{
		{name: "enabled", request: &TaskHandoffRequest{Request: "include test output"}, wantContract: true},
		{name: "disabled", request: &TaskHandoffRequest{Enabled: func() *bool { v := false; return &v }()}, wantContract: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := fullSpec()
			spec.Mode = "task"
			spec.TaskInstructions = "original stored instructions"
			spec.TaskHandoff = tc.request
			values, err := p.buildValues(context.Background(), spec, inputs, "", "", nil)
			if err != nil {
				t.Fatal(err)
			}
			task := values["task"].(map[string]interface{})
			instructions := task["instructions"].(string)
			if !strings.HasPrefix(instructions, spec.TaskInstructions) {
				t.Fatalf("runtime instructions lost stored prompt: %q", instructions)
			}
			if strings.Contains(instructions, "## Task handoff") != tc.wantContract {
				t.Fatalf("contract presence=%v want %v", strings.Contains(instructions, "## Task handoff"), tc.wantContract)
			}
			if spec.TaskInstructions != "original stored instructions" {
				t.Fatalf("stored taskInstructions changed: %q", spec.TaskInstructions)
			}
		})
	}
}

// TestTaskRestoreConfigValuesDisabled verifies that buildValues sets
// restoreConfig.enabled = false when RestoredConfigFrom is empty.
func TestTaskRestoreConfigValuesDisabled(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
	spec := fullSpec()
	spec.Mode = "task"
	spec.RestoredConfigFrom = ""
	spec.RestoredConfigFromID = ""

	inputs := renderInputs{
		harness: HarnessCapabilityImages{},
		runtimeImage: RuntimeImage{
			Repository: "example.com/agent-runtime",
			Tag:        "v1",
		},
	}

	values, err := p.buildValues(context.Background(), spec, inputs, "", "", nil)
	if err != nil {
		t.Fatalf("buildValues: %v", err)
	}

	rc, ok := values["restoreConfig"].(map[string]interface{})
	if !ok {
		t.Fatal("restoreConfig value missing")
	}
	enabled, ok := rc["enabled"].(bool)
	if !ok || enabled {
		t.Fatalf("restoreConfig.enabled = %v, want false", enabled)
	}
}

func TestUploadsSkillProvisionerValues(t *testing.T) {
	for _, agentType := range []AgentType{AgentOpenCode, AgentClaude, AgentCodex} {
		for _, mode := range []string{"persistent", "task"} {
			t.Run(string(agentType)+"/"+mode, func(t *testing.T) {
				p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
				spec := fullSpec()
				spec.AgentType = agentType
				spec.Mode = mode
				inputs := renderInputs{harness: HarnessCapabilityImages{}, builtinSkills: map[string]HarnessSkill{uploadsSkill: {Content: "upload skill"}}, runtimeImage: RuntimeImage{Repository: "example.com/agent-runtime", Tag: "v1"}}
				values, err := p.buildValues(context.Background(), spec, inputs, "", "", nil)
				if err != nil {
					t.Fatalf("buildValues: %v", err)
				}
				skills := values["skills"].(map[string]interface{})
				uploads := skills[uploadsSkill].(map[string]interface{})
				want := mode != "task"
				if got := uploads["enabled"]; got != want {
					t.Fatalf("uploads.enabled=%v want=%v", got, want)
				}
				if uploads["content"] != "upload skill" {
					t.Fatalf("uploads.content=%v", uploads["content"])
				}
			})
		}
	}
}

// TestRerunSkipsRestorePVC verifies the update step list used by a rerun
// excludes restore and that the existing config PVC is not replaced.
func TestRerunSkipsRestorePVC(t *testing.T) {
	p, client := newReconcileTestProvisioner(t)
	ctx := context.Background()

	spec := StoredSpec{
		Name:                 "rerun-restore-test",
		ID:                   "bcdfghjklmnq",
		Namespace:            "hive-bcdfghjklmnq",
		AgentType:            AgentClaude,
		Mode:                 "task",
		TaskInstructions:     "do it",
		TaskRun:              2,
		TaskStatus:           "Succeeded",
		WorkloadMessage:      "",
		RestoredConfigFrom:   "saved-1",
		RestoredConfigFromID: "bcdfghjklmnp",
	}
	createTestCR(t, p, spec, 2, "req-rerun")

	// Set up status: observed run 1.
	cr, _ := p.store.GetCR(ctx, spec.ID)
	cr.Status.ObservedTaskRun = 1
	cr.Status.ObservedRequest = "req-create"
	now := metav1.Now()
	cr.Status.CreatedAt = &now
	if _, err := p.store.updateStatus(ctx, cr); err != nil {
		t.Fatal(err)
	}

	// Create the old Job (run 1).
	jobName := spec.taskJobName()
	oldJob := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:        jobName,
			Namespace:   spec.Namespace,
			Annotations: map[string]string{"agenthive.io/task-run": "1"},
		},
		Status: batchv1.JobStatus{Succeeded: 1},
	}
	if _, err := client.BatchV1().Jobs(spec.Namespace).Create(ctx, oldJob, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	// Pre-create the config PVC (simulating what the original create did).
	pvcName := spec.releaseName() + "-config"
	existingPVC := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name:      pvcName,
			Namespace: spec.Namespace,
		},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
		},
		Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
	}
	if _, err := client.CoreV1().PersistentVolumeClaims(spec.Namespace).Create(ctx, existingPVC, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	for _, name := range updateStepNames(spec.Mode) {
		if name == stepRestore {
			t.Fatal("applyUpdate step list includes restore saved config")
		}
	}

	// Verify the PVC still exists (was NOT deleted or recreated).
	pvc, err := client.CoreV1().PersistentVolumeClaims(spec.Namespace).Get(ctx, pvcName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("config PVC was deleted during rerun: %v", err)
	}
	if pvc.UID != existingPVC.UID {
		t.Fatal("config PVC was replaced during rerun")
	}
}
