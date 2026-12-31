package instances

import (
	"context"
	"io"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

// startedTaskExec runs a task whose agent writes a handoff of the given text.
type startedTaskExec struct {
	monitoredTaskExec
	handoff string
}

func (e *startedTaskExec) Run(ctx context.Context, target ShellTarget, command []string, stdin io.Reader) (string, error) {
	if len(command) > 2 && strings.Contains(command[2], "SESSION") && strings.Contains(command[2], "tail -c") {
		if !strings.Contains(command[2], "HANDOFF:") { // handoffs are off: the file isn't read
			return "session\n\x1eSESSION\nlog", nil
		}
		capture := &handoffCaptureTaskExec{response: "session\n\x1eSESSION\nlog\n\x1eHANDOFF:%NONCE%:%SIZE%\n" + e.handoff}
		return capture.Run(ctx, target, command, stdin)
	}
	return e.monitoredTaskExec.Run(ctx, target, command, stdin)
}

// TestStartedTaskKeepsItsHandoffSettings runs a queued task through the
// reconciler, from its start to its end (#1395). finishTask alone isn't enough:
// the record it gets is the one stored when the task started.
func TestStartedTaskKeepsItsHandoffSettings(t *testing.T) {
	off := false
	handoff := "# Result\n" + strings.Repeat("x", 12*1024)
	for _, tc := range []struct {
		name        string
		limit       int
		request     *TaskHandoffRequest
		oldRecord   bool // stored by a version that didn't write the entry
		start, want TaskHandoffState
	}{
		{name: "16 KiB limit", limit: 16384, start: TaskHandoffPending, want: TaskHandoffSubmitted},
		{name: "8 KiB limit", limit: 8192, start: TaskHandoffPending, want: TaskHandoffInvalid},
		{name: "handoffs off", limit: 16384, request: &TaskHandoffRequest{Enabled: &off}, start: TaskHandoffDisabled, want: TaskHandoffDisabled},
		{name: "16 KiB limit, record without the entry", limit: 16384, oldRecord: true, start: TaskHandoffPending, want: TaskHandoffSubmitted},
		{name: "handoffs off, record without the entry", limit: 16384, request: &TaskHandoffRequest{Enabled: &off}, oldRecord: true, start: TaskHandoffDisabled, want: TaskHandoffDisabled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, ctx, id := runningTaskStore(t)
			cr, err := store.GetCR(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.EnsureFinalizer(ctx, cr); err != nil {
				t.Fatal(err)
			}
			if err := store.UpdateStatus(ctx, id, func(status *v1alpha1.AgentInstanceStatus) {
				created := metav1.Now()
				status.CreatedAt = &created
				status.ObservedRequest = cr.Annotations[requestAnnotation]
				status.ObservedGeneration = cr.Generation
			}); err != nil {
				t.Fatal(err)
			}
			spec, err := store.GetByID(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			pod := &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: spec.podName(), Namespace: spec.Namespace, UID: "pod-uid"},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "agent"}}},
				Status:     corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}},
			}
			if _, err := store.client.CoreV1().Pods(spec.Namespace).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			queued, err := store.CreateTaskRequest(ctx, id, TaskRequest{Instructions: "work", Handoff: tc.request}, "local:alice")
			if err != nil {
				t.Fatal(err)
			}
			exec := &startedTaskExec{handoff: handoff, monitoredTaskExec: monitoredTaskExec{continuationTaskExec: continuationTaskExec{files: map[string]string{}}}}
			p := &Provisioner{store: store, k8s: store.client, taskExecutor: exec}
			reconcileOnce := func() {
				t.Helper()
				if _, err := (&agentRunReconciler{p: p}).Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: store.namespace, Name: id}}); err != nil {
					t.Fatal(err)
				}
			}

			reconcileOnce()
			record, err := p.TaskRecord(ctx, id, queued.ID)
			if err != nil || record.Status != "Running" {
				t.Fatalf("after the start: %+v, err=%v", record, err)
			}
			if record.Handoff == nil || record.Handoff.State != tc.start {
				t.Fatalf("handoff after the start = %+v, want %s", record.Handoff, tc.start)
			}
			if err := store.SetTaskHandoffLimit(ctx, id, queued.ID, tc.limit); err != nil {
				t.Fatal(err)
			}
			if tc.oldRecord {
				if err := store.UpdateStatus(ctx, id, func(status *v1alpha1.AgentInstanceStatus) { status.Tasks[0].Handoff = nil }); err != nil {
					t.Fatal(err)
				}
			}

			exec.state = "EXIT 0\n"
			reconcileOnce()
			record, err = p.TaskRecord(ctx, id, queued.ID)
			if err != nil || record.Status != "Succeeded" {
				t.Fatalf("after the end: %+v, err=%v", record, err)
			}
			if record.Handoff == nil || record.Handoff.State != tc.want {
				t.Fatalf("handoff after the end = %+v, want %s", record.Handoff, tc.want)
			}
			if tc.want == TaskHandoffDisabled {
				return
			}
			got, err := p.TaskHandoff(ctx, id, queued.ID)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == TaskHandoffSubmitted && got.Body != handoff {
				t.Errorf("body has %d bytes, want %d", len(got.Body), len(handoff))
			}
			if tc.want == TaskHandoffInvalid && got.Reason != "handoff exceeds the 8192 byte limit" {
				t.Errorf("reason = %q", got.Reason)
			}
		})
	}
}
