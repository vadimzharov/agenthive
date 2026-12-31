package instances

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	clienttesting "k8s.io/client-go/testing"
	toolscache "k8s.io/client-go/tools/cache"
)

func TestLastRestartRecorder(t *testing.T) {
	at := metav1.NewTime(time.Date(2026, 12, 31, 2, 0, 0, 0, time.UTC))
	older := metav1.NewTime(time.Date(2026, 12, 31, 1, 0, 0, 0, time.UTC))
	ctx := context.Background()
	foreignPod := restartPod("claude-01-0", "bcdfghjklmnp", at)
	foreignPod.Namespace = "hive-other"
	for _, tc := range []struct {
		name       string
		initial    *LastRestart
		events     []any
		failWrites int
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
		{
			name: "a newer buildkit event doesn't replace the agent's",
			events: []any{
				restartPod("claude-01-0", "bcdfghjklmnp", older),
				restartPod("buildkitd-0", "bcdfghjklmnp", at),
			}, wantWrites: 1, wantAt: &older.Time,
		},
		{
			name:   "same label and pod name in another namespace is ignored",
			events: []any{foreignPod},
		},
		{
			name:       "a failed status write is retried",
			failWrites: 2,
			events:     []any{restartPod("claude-01-0", "bcdfghjklmnp", at)},
			wantWrites: 3, wantAt: &at.Time,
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
			fails := tc.failWrites
			dyn.PrependReactor("update", "agentinstances", func(action clienttesting.Action) (bool, runtime.Object, error) {
				if action.GetSubresource() != "status" || fails == 0 {
					return false, nil, nil
				}
				fails--
				return true, nil, errors.New("API server unavailable")
			})
			dyn.ClearActions()
			recorder := NewLastRestartRecorder(p.store)
			defer recorder.queue.ShutDown()
			for _, event := range tc.events {
				recorder.HandlePodEvent(event)
			}
			for {
				// A retry comes back after a short back-off, still pending meanwhile.
				recorder.mu.Lock()
				waiting := len(recorder.pending)
				recorder.mu.Unlock()
				if waiting == 0 && recorder.queue.Len() == 0 {
					break
				}
				key, _ := recorder.queue.Get()
				recorder.processNext(ctx, key)
			}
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

// Seen on Kubernetes 1.37: the agent exits cleanly when the kubelet evicts the
// pod, and the pod ends as Succeeded without a reason or a condition. Only the
// kubelet's event says why.
func TestLastRestartRecorderEvictionEvent(t *testing.T) {
	at := metav1.NewTime(time.Date(2026, 12, 31, 2, 0, 0, 0, time.UTC))
	endedPod := func(phase corev1.PodPhase) *corev1.Pod {
		return &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "claude-01-0", Namespace: "hive-bcdfghjklmnp", UID: "pod-1", Labels: map[string]string{instanceIDLabel: "bcdfghjklmnp"}},
			Status: corev1.PodStatus{Phase: phase, ContainerStatuses: []corev1.ContainerStatus{{
				Name: "agent", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "Completed", FinishedAt: at}},
			}}},
		}
	}
	evicted := func(uid string) *corev1.Event {
		return &corev1.Event{
			ObjectMeta: metav1.ObjectMeta{Name: "evicted-" + uid, Namespace: "hive-bcdfghjklmnp"}, Reason: "Evicted",
			InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "claude-01-0", UID: types.UID(uid)},
			Message:        `Usage of EmptyDir volume "home" exceeds the limit "1Gi". `,
		}
	}
	const exitMessage, homeMessage = "the agent's process ended with exit code 0", "the home folder exceeded its 1Gi limit"
	for _, tc := range []struct {
		name         string
		phase        corev1.PodPhase
		event        *corev1.Event
		late         bool
		runningFirst bool
		wantReason   string
		wantMessage  string
	}{
		{name: "container end seen before the pod's", phase: corev1.PodSucceeded, event: evicted("pod-1"), runningFirst: true, wantReason: RestartReasonEvicted, wantMessage: homeMessage},
		{name: "event is there", phase: corev1.PodSucceeded, event: evicted("pod-1"), wantReason: RestartReasonEvicted, wantMessage: homeMessage},
		{name: "event arrives later", phase: corev1.PodSucceeded, event: evicted("pod-1"), late: true, wantReason: RestartReasonEvicted, wantMessage: homeMessage},
		{name: "event of an earlier pod", phase: corev1.PodSucceeded, event: evicted("pod-0"), wantReason: RestartReasonExited, wantMessage: exitMessage},
		{name: "no event", phase: corev1.PodSucceeded, wantReason: RestartReasonExited, wantMessage: exitMessage},
		{name: "container restarts in a live pod", phase: corev1.PodRunning, event: evicted("pod-1"), wantReason: RestartReasonExited, wantMessage: exitMessage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			p, _ := newReconcileTestProvisioner(t)
			spec := StoredSpec{Name: "claude", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, WorkloadName: "claude-01"}
			createTestCR(t, p, spec, 1, "")
			create := func() {
				if _, err := p.store.client.CoreV1().Events(spec.Namespace).Create(ctx, tc.event, metav1.CreateOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.event != nil && !tc.late {
				create()
			}
			recorder := NewLastRestartRecorder(p.store)
			defer recorder.queue.ShutDown()
			recorder.eventDelay = time.Millisecond
			// The informer sends the ended pod several times: as it ends, when
			// its deletion starts, and when it's gone.
			if tc.runningFirst {
				recorder.HandlePodEvent(endedPod(corev1.PodRunning))
				key, _ := recorder.queue.Get()
				recorder.processNext(ctx, key)
			}
			for range 3 {
				recorder.HandlePodEvent(endedPod(tc.phase))
			}
			for step := 0; ; step++ {
				recorder.mu.Lock()
				waiting := len(recorder.pending)
				recorder.mu.Unlock()
				if waiting == 0 && recorder.queue.Len() == 0 {
					break
				}
				key, _ := recorder.queue.Get()
				recorder.processNext(ctx, key)
				if step == 0 && tc.late {
					create()
				}
			}
			cr, err := p.store.GetCR(ctx, spec.ID)
			if err != nil {
				t.Fatal(err)
			}
			got := cr.Status.LastRestart
			if got == nil || string(got.Reason) != tc.wantReason || got.Message != tc.wantMessage || !got.At.Equal(&at) {
				t.Errorf("lastRestart = %+v, want %s %q at %s", got, tc.wantReason, tc.wantMessage, at)
			}
		})
	}
}
