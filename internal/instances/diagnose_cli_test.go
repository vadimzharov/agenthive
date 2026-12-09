package instances

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
)

// TestInitContainerFailureShowsLastMessageLine: a failed agent-cli-install
// init container's one-line summary reaches the status message (#640).
func TestInitContainerFailureShowsLastMessageLine(t *testing.T) {
	summary := "agent-cli-install: npm could not download @openai/codex@0.175.0 (registry https://npm-mirror.invalid/): request to https://npm-mirror.invalid/@openai%2fcodex failed, reason: getaddrinfo ENOTFOUND npm-mirror.invalid"
	terminated := &corev1.ContainerStateTerminated{ExitCode: 1, Reason: "Error", Message: "npm error code ENOTFOUND\n    at stack\n" + summary + "\n"}
	for _, cs := range []corev1.ContainerStatus{
		{Name: "agent-cli-install", State: corev1.ContainerState{Terminated: terminated}},
		{Name: "agent-cli-install", RestartCount: 3, State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}, LastTerminationState: corev1.ContainerState{Terminated: terminated}},
	} {
		got := firstContainerReason([]corev1.ContainerStatus{cs}, true)
		if !strings.HasPrefix(got, "agent-cli-install (init): ") || !strings.HasSuffix(got, ": "+summary) {
			t.Errorf("status = %q", got)
		}
	}
}
