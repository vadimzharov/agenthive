package instances

import (
	"reflect"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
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
		{name: "evicted with disruption time", pod: &corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodFailed, Reason: "Evicted", Conditions: []corev1.PodCondition{{Type: corev1.DisruptionTarget, LastTransitionTime: timeA}}}}, want: &LastRestart{Reason: RestartReasonEvicted, Message: "the pod was evicted", At: timeA.Time}},
		{name: "evicted fallback now", pod: &corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodFailed, Reason: "Evicted"}}, want: &LastRestart{Reason: RestartReasonEvicted, Message: "the pod was evicted", At: now}},
		{name: "eviction falls back to agent finish time", pod: func() *corev1.Pod {
			p := agentStatus(terminated("Error", 137, timeA), nil)
			p.Status.Phase, p.Status.Reason = corev1.PodFailed, "Evicted"
			return &p
		}(), want: &LastRestart{Reason: RestartReasonEvicted, Message: "the pod was evicted", At: timeA.Time}},
		{name: "exit code zero is reported", pod: func() *corev1.Pod { p := agentStatus(terminated("Completed", 0, timeA), nil); return &p }(), want: &LastRestart{Reason: RestartReasonExited, Message: "the agent's process ended with exit code 0", ExitCode: intPtr(0), At: timeA.Time}},
		{name: "oom killed", pod: func() *corev1.Pod { p := agentStatus(terminated("OOMKilled", 137, timeA), nil); return &p }(), want: &LastRestart{Reason: RestartReasonOOMKilled, Message: "the agent ran out of memory", ExitCode: intPtr(137), At: timeA.Time}},
		{name: "latest termination", pod: func() *corev1.Pod {
			p := agentStatus(terminated("Error", 2, timeB), terminated("Error", 1, timeA))
			return &p
		}(), want: &LastRestart{Reason: RestartReasonExited, Message: "the agent's process ended with exit code 2", ExitCode: intPtr(2), At: timeB.Time}},
		{name: "deleted eviction remains reportable", pod: &corev1.Pod{ObjectMeta: metav1.ObjectMeta{DeletionTimestamp: &timeB}, Status: corev1.PodStatus{Phase: corev1.PodFailed, Reason: "Evicted"}}, want: &LastRestart{Reason: RestartReasonEvicted, Message: "the pod was evicted", At: now}},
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

func TestLastRestartMessages(t *testing.T) {
	at := metav1.NewTime(time.Date(2026, 12, 31, 1, 0, 0, 0, time.UTC))
	tests := []struct {
		name string
		pod  *corev1.Pod
		want string
	}{
		{
			name: "home emptyDir includes actual limit",
			pod:  &corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodFailed, Reason: "Evicted", Message: `Usage of EmptyDir volume "home" exceeds the limit "10Gi".`}},
			want: "the home folder exceeded its 10Gi limit",
		},
		{
			name: "other emptyDir names the volume",
			pod:  &corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodFailed, Reason: "Evicted", Message: `Usage of EmptyDir volume "cache" exceeds the limit "3Gi".`}},
			want: "the cache folder exceeded its 3Gi limit",
		},
		{
			name: "oom memory limit",
			pod:  &corev1.Pod{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "agent", Resources: corev1.ResourceRequirements{Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("4Gi")}}}}}, Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "agent", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "OOMKilled", FinishedAt: at}}}}}},
			want: "the agent ran out of memory (limit 4Gi)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := lastRestartFromPodAt(tt.pod, at.Time).Message; got != tt.want {
				t.Errorf("message = %q, want %q", got, tt.want)
			}
		})
	}
}
