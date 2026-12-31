package instances

import (
	"context"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	toolscache "k8s.io/client-go/tools/cache"
)

func TestLastRestartRecorder(t *testing.T) {
	at := metav1.NewTime(time.Date(2026, 12, 31, 2, 0, 0, 0, time.UTC))
	older := metav1.NewTime(time.Date(2026, 12, 31, 1, 0, 0, 0, time.UTC))
	ctx := context.Background()
	for _, tc := range []struct {
		name       string
		initial    *LastRestart
		events     []any
		wantWrites int
		wantAt     *time.Time
	}{
		{
			name: "evicted pod update and delete write once",
			events: []any{
				restartPod("claude-01-0", "bcdfghjklmnp", at),
				toolscache.DeletedFinalStateUnknown{Key: "hive-bcdfghjklmnp/claude-01-0", Obj: restartPod("claude-01-0", "bcdfghjklmnp", at)},
			}, wantWrites: 1, wantAt: &at.Time,
		},
		{
			name:    "old event does not replace newer status",
			initial: &LastRestart{Reason: RestartReasonExited, Message: "new", At: at.Time},
			events:  []any{restartPod("claude-01-0", "bcdfghjklmnp", older)},
		},
		{
			name:    "unchanged timestamp does not write",
			initial: &LastRestart{Reason: RestartReasonEvicted, Message: "already recorded", At: at.Time},
			events:  []any{restartPod("claude-01-0", "bcdfghjklmnp", at)},
		},
		{
			name:   "buildkit pod is ignored",
			events: []any{restartPod("buildkitd-0", "bcdfghjklmnp", at)},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := newReconcileTestProvisioner(t)
			spec := StoredSpec{Name: "claude", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, WorkloadName: "claude-01"}
			createTestCR(t, p, spec, 1, "")
			if tc.initial != nil {
				if err := p.store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) { status.LastRestart = lastRestartToCR(tc.initial) }); err != nil {
					t.Fatal(err)
				}
			}
			dyn := p.store.dyn.(*dynamicfake.FakeDynamicClient)
			dyn.ClearActions()
			recorder := NewLastRestartRecorder(p.store)
			for _, event := range tc.events {
				recorder.HandlePodEvent(event)
			}
			id, shutdown := recorder.queue.Get()
			if shutdown {
				t.Fatal("restart queue unexpectedly shut down")
			}
			recorder.process(ctx, id)
			recorder.queue.Done(id)
			writes := 0
			for _, action := range dyn.Actions() {
				if action.GetVerb() == "update" && action.GetResource() == (schema.GroupVersionResource{Group: "agenthive.io", Version: "v1alpha1", Resource: "agentinstances"}) && action.GetSubresource() == "status" {
					writes++
				}
			}
			if writes != tc.wantWrites {
				t.Fatalf("status writes = %d, want %d; actions=%#v", writes, tc.wantWrites, dyn.Actions())
			}
			cr, err := p.store.GetCR(ctx, spec.ID)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantAt != nil && (cr.Status.LastRestart == nil || !cr.Status.LastRestart.At.Time.Equal(*tc.wantAt)) {
				t.Errorf("lastRestart = %+v, want at %s", cr.Status.LastRestart, tc.wantAt)
			}
		})
	}
}

func restartPod(name, id string, at metav1.Time) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "hive-bcdfghjklmnp", Labels: map[string]string{instanceIDLabel: id}},
		Status:     corev1.PodStatus{Phase: corev1.PodFailed, Reason: "Evicted", Conditions: []corev1.PodCondition{{Type: corev1.DisruptionTarget, LastTransitionTime: at}}},
	}
}
