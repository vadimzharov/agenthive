package instances

import (
	"reflect"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestLastRestartFromPod(t *testing.T) {
	timeA := metav1.NewTime(time.Date(2026, 12, 31, 1, 0, 0, 0, time.UTC))
	timeB := metav1.NewTime(time.Date(2026, 12, 31, 2, 0, 0, 0, time.UTC))
	now := time.Date(2026, 12, 31, 3, 0, 0, 0, time.UTC)
	terminated := func(reason string, code int32, at metav1.Time) *corev1.ContainerStateTerminated {
		return &corev1.ContainerStateTerminated{Reason: reason, ExitCode: code, FinishedAt: at}
	}
	agentStatus := func(current, previous *corev1.ContainerStateTerminated) corev1.Pod {
		return corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "agent", State: corev1.ContainerState{Terminated: current}, LastTerminationState: corev1.ContainerState{Terminated: previous}}}}}
	}
	tests := []struct {
		name string
		pod  *corev1.Pod
		want *LastRestart
	}{
		{name: "nil"},
		{name: "running", pod: &corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodRunning}}},
		{name: "deleting", pod: func() *corev1.Pod {
			p := agentStatus(terminated("Error", 1, timeA), nil)
			p.DeletionTimestamp = &timeA
			return &p
		}()},
		{name: "non agent", pod: &corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "sidecar", State: corev1.ContainerState{Terminated: terminated("Error", 1, timeA)}}}}}},
		{name: "evicted with disruption time", pod: &corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodFailed, Reason: "Evicted", Conditions: []corev1.PodCondition{{Type: corev1.DisruptionTarget, LastTransitionTime: timeA}}}}, want: &LastRestart{Reason: RestartReasonEvicted, At: timeA.Time}},
		{name: "evicted fallback now", pod: &corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodFailed, Reason: "Evicted"}}, want: &LastRestart{Reason: RestartReasonEvicted, At: now}},
		{name: "exit code zero is reported", pod: func() *corev1.Pod { p := agentStatus(terminated("Completed", 0, timeA), nil); return &p }(), want: &LastRestart{Reason: RestartReasonExited, ExitCode: intPtr(0), At: timeA.Time}},
		{name: "oom killed", pod: func() *corev1.Pod { p := agentStatus(terminated("OOMKilled", 137, timeA), nil); return &p }(), want: &LastRestart{Reason: RestartReasonOOMKilled, ExitCode: intPtr(137), At: timeA.Time}},
		{name: "latest termination", pod: func() *corev1.Pod {
			p := agentStatus(terminated("Error", 2, timeB), terminated("Error", 1, timeA))
			return &p
		}(), want: &LastRestart{Reason: RestartReasonExited, ExitCode: intPtr(2), At: timeB.Time}},
		{name: "deleted eviction remains reportable", pod: &corev1.Pod{ObjectMeta: metav1.ObjectMeta{DeletionTimestamp: &timeB}, Status: corev1.PodStatus{Phase: corev1.PodFailed, Reason: "Evicted"}}, want: &LastRestart{Reason: RestartReasonEvicted, At: now}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := lastRestartFromPodAt(tt.pod, now)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("lastRestartFromPodAt() = %#v, want %#v", got, tt.want)
			}
		})
	}
}
