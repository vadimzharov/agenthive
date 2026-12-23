package instances

import (
	"testing"
	"time"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestTaskPodProgress(t *testing.T) {
	started := metav1.NewTime(time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC))
	cases := []struct {
		name    string
		pod     *corev1.Pod
		done    int
		current string
		reason  string
		states  []v1alpha1.StepState
		wantNil bool
	}{
		{name: "ordered running init", pod: &corev1.Pod{ObjectMeta: metav1.ObjectMeta{CreationTimestamp: started}, Spec: corev1.PodSpec{InitContainers: []corev1.Container{{Name: "copy"}, {Name: "setup"}}}, Status: corev1.PodStatus{InitContainerStatuses: []corev1.ContainerStatus{{Name: "copy", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 0}}}, {Name: "setup", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: started}}}}}}, done: 1, current: "setup", states: []v1alpha1.StepState{v1alpha1.StepDone, v1alpha1.StepRunning}},
		{name: "waiting and missing statuses", pod: &corev1.Pod{Spec: corev1.PodSpec{InitContainers: []corev1.Container{{Name: "pull"}, {Name: "later"}}}, Status: corev1.PodStatus{InitContainerStatuses: []corev1.ContainerStatus{{Name: "pull", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"}}}}}}, reason: "ImagePullBackOff", states: []v1alpha1.StepState{v1alpha1.StepPending, v1alpha1.StepPending}},
		{name: "failed init", pod: &corev1.Pod{Spec: corev1.PodSpec{InitContainers: []corev1.Container{{Name: "bad"}}}, Status: corev1.PodStatus{Phase: corev1.PodFailed, InitContainerStatuses: []corev1.ContainerStatus{{Name: "bad", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1, Reason: "Error"}}}}}}, reason: "Error", states: []v1alpha1.StepState{v1alpha1.StepFailed}},
		{name: "all complete", pod: &corev1.Pod{Spec: corev1.PodSpec{InitContainers: []corev1.Container{{Name: "done"}}}, Status: corev1.PodStatus{InitContainerStatuses: []corev1.ContainerStatus{{Name: "done", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 0}}}}}}, done: 1, states: []v1alpha1.StepState{v1alpha1.StepDone}},
		{name: "agent started clears", pod: &corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "agent", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: started}}}}}}, wantNil: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			progress, items := taskPodProgress(tc.pod)
			if tc.wantNil {
				if progress != nil {
					t.Fatal("progress should clear after agent starts")
				}
				return
			}
			if progress == nil {
				t.Fatal("expected task pod progress")
			}
			if progress.InitContainersDone != tc.done || progress.CurrentInitContainer != tc.current {
				t.Fatalf("progress = %+v", progress)
			}
			if len(items) != len(tc.states) {
				t.Fatalf("got %d items, want %d", len(items), len(tc.states))
			}
			for i, want := range tc.states {
				if items[i].State != want {
					t.Errorf("item %d state = %s, want %s", i, items[i].State, want)
				}
			}
			if tc.reason != "" {
				got := items[0].Error
				if tc.current != "" {
					got = items[1].Error
				}
				if got != tc.reason {
					t.Errorf("reason = %q, want %q", got, tc.reason)
				}
			}
		})
	}
}
