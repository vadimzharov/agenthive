package instances

import (
	"reflect"
	"time"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
)

func equalTaskPodStatus(a *v1alpha1.TaskPodStatus, b *TaskPodStatus) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	var started *time.Time
	if a.CurrentInitStartedAt != nil {
		t := a.CurrentInitStartedAt.Time
		started = &t
	}
	return a.CreatedAt.Time.Equal(b.CreatedAt) && a.InitContainersDone == b.InitContainersDone && a.InitContainersTotal == b.InitContainersTotal && a.CurrentInitContainer == b.CurrentInitContainer && a.CurrentInitReason == b.CurrentInitReason && reflect.DeepEqual(started, b.CurrentInitStartedAt)
}

// TaskPodStatus describes init progress while a task's agent container has
// not started. It is persisted by the observer in a later status update.
type TaskPodStatus struct {
	CreatedAt            time.Time  `json:"createdAt"`
	InitContainersDone   int        `json:"initContainersDone"`
	InitContainersTotal  int        `json:"initContainersTotal"`
	CurrentInitContainer string     `json:"currentInitContainer,omitempty"`
	CurrentInitStartedAt *time.Time `json:"currentInitStartedAt,omitempty"`
	CurrentInitReason    string     `json:"currentInitReason,omitempty"`
}

// taskPodProgress derives task pod init status and step items. It returns nil
// status once the agent container has started, so callers can clear stale data.
func taskPodProgress(pod *corev1.Pod) (*TaskPodStatus, []v1alpha1.StepItem) {
	if pod == nil || agentContainerStarted(pod) {
		return nil, nil
	}
	status := &TaskPodStatus{CreatedAt: pod.CreationTimestamp.Time, InitContainersTotal: len(pod.Spec.InitContainers)}
	byName := make(map[string]corev1.ContainerStatus, len(pod.Status.InitContainerStatuses))
	for _, s := range pod.Status.InitContainerStatuses {
		byName[s.Name] = s
	}
	items := make([]v1alpha1.StepItem, 0, len(pod.Spec.InitContainers))
	for _, container := range pod.Spec.InitContainers {
		item := v1alpha1.StepItem{Name: container.Name, State: v1alpha1.StepPending}
		s, ok := byName[container.Name]
		isSidecar := container.RestartPolicy != nil && *container.RestartPolicy == corev1.ContainerRestartPolicyAlways
		if ok {
			switch {
			case s.State.Terminated != nil:
				if s.State.Terminated.ExitCode == 0 {
					item.State = v1alpha1.StepDone
					status.InitContainersDone++
				} else {
					item.State, item.Error = v1alpha1.StepFailed, s.State.Terminated.Reason
				}
			case isSidecar && (s.Started != nil && *s.Started || s.State.Running != nil && s.Ready):
				item.State = v1alpha1.StepDone
				status.InitContainersDone++
			case s.State.Running != nil:
				item.State = v1alpha1.StepRunning
			case s.State.Waiting != nil:
				item.Error = s.State.Waiting.Reason
				if s.LastTerminationState.Terminated != nil && s.LastTerminationState.Terminated.Reason != "" {
					item.Error = s.LastTerminationState.Terminated.Reason
				}
			}
		}
		if status.CurrentInitContainer == "" && item.State != v1alpha1.StepDone && item.State != v1alpha1.StepFailed {
			status.CurrentInitContainer = container.Name
			if ok && s.State.Running != nil {
				t := s.State.Running.StartedAt.Time
				status.CurrentInitStartedAt = &t
			} else if ok && s.State.Waiting != nil {
				status.CurrentInitReason = s.State.Waiting.Reason
			}
		}
		items = append(items, item)
	}
	if pod.Status.Phase == corev1.PodFailed {
		for i := range items {
			if items[i].State == v1alpha1.StepRunning || items[i].State == v1alpha1.StepPending {
				items[i].State = v1alpha1.StepFailed
				if items[i].Error == "" {
					items[i].Error = pod.Status.Reason
				}
				break
			}
		}
	}
	return status, items
}

func agentContainerStarted(pod *corev1.Pod) bool {
	for _, s := range pod.Status.ContainerStatuses {
		if s.Name == "agent" && (s.State.Running != nil || s.State.Terminated != nil) {
			return true
		}
	}
	return false
}
