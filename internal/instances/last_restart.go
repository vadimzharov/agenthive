package instances

import (
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
)

// lastRestartFromPod describes an unplanned end of the agent container or pod.
// Other containers, init containers, and pods already being deliberately
// removed are ignored.
func lastRestartFromPod(pod *corev1.Pod) *LastRestart {
	// Whole seconds, like the stored value: otherwise every further event of
	// the same pod would look newer and be written again.
	return lastRestartFromPodAt(pod, time.Now().Truncate(time.Second))
}

func lastRestartFromPodAt(pod *corev1.Pod, now time.Time) *LastRestart {
	if pod == nil {
		return nil
	}
	if pod.Status.Phase == corev1.PodFailed && pod.Status.Reason == "Evicted" {
		at := time.Time{}
		for _, condition := range pod.Status.Conditions {
			if condition.Type == corev1.DisruptionTarget && !condition.LastTransitionTime.IsZero() {
				at = condition.LastTransitionTime.Time
				break
			}
		}
		if at.IsZero() {
			at = agentContainerFinishedAt(pod)
		}
		if at.IsZero() {
			at = now
		}
		return &LastRestart{Reason: RestartReasonEvicted, Message: evictionRestartMessage(pod.Status.Message), At: at}
	}
	if pod.DeletionTimestamp != nil {
		return nil
	}
	var ended *corev1.ContainerStateTerminated
	for i := range pod.Status.ContainerStatuses {
		status := &pod.Status.ContainerStatuses[i]
		if status.Name != "agent" {
			continue
		}
		for _, candidate := range []*corev1.ContainerStateTerminated{status.LastTerminationState.Terminated, status.State.Terminated} {
			if candidate != nil && (ended == nil || candidate.FinishedAt.After(ended.FinishedAt.Time)) {
				ended = candidate
			}
		}
	}
	if ended == nil {
		return nil
	}
	reason := RestartReasonExited
	if ended.Reason == "OOMKilled" {
		reason = RestartReasonOOMKilled
	}
	code := int(ended.ExitCode)
	return &LastRestart{Reason: reason, Message: terminatedRestartMessage(pod, ended, code), ExitCode: &code, At: ended.FinishedAt.Time}
}

func agentContainerFinishedAt(pod *corev1.Pod) time.Time {
	var at time.Time
	for i := range pod.Status.ContainerStatuses {
		status := &pod.Status.ContainerStatuses[i]
		if status.Name != "agent" {
			continue
		}
		for _, terminated := range []*corev1.ContainerStateTerminated{status.LastTerminationState.Terminated, status.State.Terminated} {
			if terminated != nil && terminated.FinishedAt.After(at) {
				at = terminated.FinishedAt.Time
			}
		}
	}
	return at
}

func evictionRestartMessage(message string) string {
	message = strings.TrimSpace(message)
	if strings.Contains(message, "Usage of EmptyDir volume ") {
		volume := strings.SplitN(strings.TrimPrefix(message, "Usage of EmptyDir volume \""), "\"", 2)[0]
		if volume != message && volume != "" {
			limit := ""
			if _, after, ok := strings.Cut(message, "exceeds the limit \""); ok {
				limit = strings.SplitN(after, "\"", 2)[0]
			}
			if limit != "" {
				return fmt.Sprintf("the %s folder exceeded its %s limit", volume, limit)
			}
			return fmt.Sprintf("the %s folder exceeded its limit", volume)
		}
	}
	return fallbackEvictionMessage(message)
}

func terminatedRestartMessage(pod *corev1.Pod, terminated *corev1.ContainerStateTerminated, code int) string {
	if terminated.Reason == "OOMKilled" {
		for _, container := range pod.Spec.Containers {
			if container.Name != "agent" {
				continue
			}
			if limit, ok := container.Resources.Limits[corev1.ResourceMemory]; ok && !limit.IsZero() {
				return fmt.Sprintf("the agent ran out of memory (limit %s)", limit.String())
			}
		}
		return "the agent ran out of memory"
	}
	return fmt.Sprintf("the agent's process ended with exit code %d", code)
}

func fallbackEvictionMessage(message string) string {
	message = strings.TrimSpace(message)
	if len(message) > 512 {
		message = strings.ToValidUTF8(message[:512], "")
	}
	if message == "" {
		return "the pod was evicted"
	}
	return fmt.Sprintf("the pod was evicted: %s", message)
}
