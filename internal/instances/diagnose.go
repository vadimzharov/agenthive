package instances

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

// Why an instance isn't ready, in one line (issue #42): the UI shows it
// under the phase pill in the Agents table and on the Hive map, and
// `kubectl get agi` shows it as the message. Read from the pod's own
// status: container states, the scheduler's condition.

// credentialsInURL matches the userinfo part of an http(s) URL, which can
// carry a token (https://x-access-token:<token>@github.com/...). ssh URLs
// keep their user ("git@"), which is never a secret.
var credentialsInURL = regexp.MustCompile(`(?i)\b(https?://)[^/\s@]+@`)

// redactURLCredentials removes any credentials embedded in http(s) URLs
// in s, so git's or a container's own output can be shown without
// round-tripping a secret (AGENTS.md, "Never round-trip secrets").
func redactURLCredentials(s string) string {
	return credentialsInURL.ReplaceAllString(s, "${1}***@")
}

// benignWaiting are the waiting reasons of a container that's simply
// still starting: they're not worth naming as the reason.
var benignWaiting = map[string]bool{"ContainerCreating": true, "PodInitializing": true}

// podReason says, in one line, why pod isn't ready: the first container
// (init containers first) that's stuck, crashing or failed, or the
// scheduler's reason if the pod isn't placed yet. Empty when there's
// nothing more specific to say than "not ready".
func podReason(pod *corev1.Pod) string {
	if pod == nil {
		return ""
	}
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse && c.Reason != "" {
			return strings.TrimSpace(fmt.Sprintf("pod %s: %s", c.Reason, oneLine(c.Message)))
		}
	}
	if r := firstContainerReason(pod.Status.InitContainerStatuses, true); r != "" {
		return r
	}
	return firstContainerReason(pod.Status.ContainerStatuses, false)
}

func firstContainerReason(statuses []corev1.ContainerStatus, init bool) string {
	for _, cs := range statuses {
		name := cs.Name
		if init {
			name += " (init)"
		}
		if hasDataFullMessage(cs.State.Waiting, cs.State.Terminated) || hasDataFullMessage(cs.LastTerminationState.Waiting, cs.LastTerminationState.Terminated) {
			return name + ": no space left on device (a volume is full): free space or resize the volume"
		}
		switch {
		case cs.State.Waiting != nil && cs.State.Waiting.Reason != "" && !benignWaiting[cs.State.Waiting.Reason]:
			msg := name + ": " + cs.State.Waiting.Reason + containerSuffix(cs)
			// A crash-looping init container's last words (agent-cli-install's
			// npm summary, #640) say why; the main container's are in its logs.
			if t := cs.LastTerminationState.Terminated; init && t != nil && t.ExitCode != 0 {
				msg += lastMessageLine(t.Message)
			}
			return msg
		case cs.State.Terminated != nil && cs.State.Terminated.ExitCode != 0:
			t := cs.State.Terminated
			reason := t.Reason
			if reason == "" {
				reason = "Error"
			}
			return fmt.Sprintf("%s: %s (exit %d)%s", name, reason, t.ExitCode, lastMessageLine(t.Message))
		case !init && cs.State.Running != nil && !cs.Ready:
			return name + ": running, not ready yet" + containerSuffix(cs)
		}
	}
	return ""
}

// lastMessageLine is ": <the last non-empty line>" of a container's
// termination message (e.g. agent-cli-install's one-line npm summary, #640),
// capped at 300 characters, or "".
func lastMessageLine(message string) string {
	lines := strings.Split(strings.TrimSpace(message), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	if last == "" {
		return ""
	}
	if len(last) > 300 {
		last = last[:300] + "…"
	}
	return ": " + last
}

func hasDataFullMessage(waiting *corev1.ContainerStateWaiting, terminated *corev1.ContainerStateTerminated) bool {
	return waiting != nil && strings.Contains(strings.ToLower(waiting.Message), "no space left on device") ||
		terminated != nil && strings.Contains(strings.ToLower(terminated.Message), "no space left on device")
}

// containerSuffix adds restarts and the last run's end, e.g.
// " (6 restarts, last exit 1)", or the image for an image pull problem.
func containerSuffix(cs corev1.ContainerStatus) string {
	if w := cs.State.Waiting; w != nil && (w.Reason == "ImagePullBackOff" || w.Reason == "ErrImagePull" || w.Reason == "InvalidImageName") {
		return " (image " + cs.Image + ")"
	}
	var parts []string
	if cs.RestartCount == 1 {
		parts = append(parts, "1 restart")
	} else if cs.RestartCount > 1 {
		parts = append(parts, fmt.Sprintf("%d restarts", cs.RestartCount))
	}
	if t := cs.LastTerminationState.Terminated; t != nil {
		if t.Reason != "" && t.Reason != "Error" && t.Reason != "Completed" {
			parts = append(parts, "last "+t.Reason)
		} else {
			parts = append(parts, fmt.Sprintf("last exit %d", t.ExitCode))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, ", ") + ")"
}

// podStartGrace is how long a new pod may take to come up (a volume
// binding, an image pulling, a readiness probe not passing yet) before
// it's reported as Degraded rather than still Provisioning.
const podStartGrace = 5 * time.Minute

// podStarting says pod is still coming up rather than failing: it's
// young, nothing in it has restarted, and nothing is in a state that
// won't fix itself (an image pull error, a crash, a failed init
// container). A starting pod reports Provisioning, not Degraded (#42).
func podStarting(pod *corev1.Pod, now time.Time) bool {
	if pod == nil || pod.DeletionTimestamp != nil || now.Sub(pod.CreationTimestamp.Time) > podStartGrace {
		return false
	}
	statuses := append(append([]corev1.ContainerStatus(nil), pod.Status.InitContainerStatuses...), pod.Status.ContainerStatuses...)
	for _, cs := range statuses {
		if cs.RestartCount > 0 {
			return false
		}
		if w := cs.State.Waiting; w != nil && w.Reason != "" && !benignWaiting[w.Reason] {
			return false
		}
		if t := cs.State.Terminated; t != nil && t.ExitCode != 0 {
			return false
		}
	}
	return true
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// workloadPod is the agent's pod: the StatefulSet's one replica, or the
// task Job's pod. Nil when there's none (yet).
func workloadPod(ctx context.Context, client kubernetes.Interface, spec StoredSpec) *corev1.Pod {
	if spec.Mode == "task" {
		pod, err := findTaskPod(ctx, client, spec)
		if err != nil {
			return nil
		}
		return pod
	}
	pod, err := client.CoreV1().Pods(spec.Namespace).Get(ctx, spec.podName(), metav1.GetOptions{})
	if err != nil {
		return nil
	}
	return pod
}

// cloneJobName is templates/clone-job.yaml's Job.
func (s StoredSpec) cloneJobName() string { return s.releaseName() + "-clone-repo" }

// cloneContainer is the clone Job's container that writes the report.
const cloneContainer = "clone"

// cloneItems reads back the clone Job's per-repo report (see
// clone-job.yaml) after the Helm step failed, as one item per repository.
// Nil when there's no clone, or no report to read (the Job never got to
// run its script).
func (p *Provisioner) cloneItems(ctx context.Context, spec StoredSpec) []v1alpha1.StepItem {
	targets := planClone(spec.cloneRepos(), spec.CloneIntoSubdir)
	if len(targets) == 0 {
		return nil
	}
	pods, err := p.k8s.CoreV1().Pods(spec.Namespace).List(ctx, metav1.ListOptions{LabelSelector: "job-name=" + spec.cloneJobName()})
	if err != nil || len(pods.Items) == 0 {
		return nil
	}
	for _, cs := range pods.Items[0].Status.ContainerStatuses {
		if cs.Name == cloneContainer && cs.State.Terminated != nil && cs.State.Terminated.Message != "" {
			return parseCloneReport(cs.State.Terminated.Message, targets)
		}
	}
	return nil
}

// clonedItems are the items of a clone that succeeded: every repository
// done.
func clonedItems(spec StoredSpec) []v1alpha1.StepItem {
	var items []v1alpha1.StepItem
	for _, t := range planClone(spec.cloneRepos(), spec.CloneIntoSubdir) {
		items = append(items, v1alpha1.StepItem{Name: redactURLCredentials(t.URL), State: v1alpha1.StepDone})
	}
	return items
}

// parseCloneReport turns the clone script's report ("<index>
// ok|skipped|failed <error>" per line, the error's newlines as \037) into
// one item per target, in order. Targets the script didn't reach stay
// Pending.
func parseCloneReport(report string, targets []CloneTarget) []v1alpha1.StepItem {
	items := make([]v1alpha1.StepItem, len(targets))
	for i, t := range targets {
		items[i] = v1alpha1.StepItem{Name: redactURLCredentials(t.URL), State: v1alpha1.StepPending}
	}
	for _, line := range strings.Split(report, "\n") {
		fields := strings.SplitN(strings.TrimSpace(line), " ", 3)
		if len(fields) < 2 {
			continue
		}
		i, err := strconv.Atoi(fields[0])
		if err != nil || i < 0 || i >= len(items) {
			continue
		}
		switch fields[1] {
		case "ok":
			items[i].State = v1alpha1.StepDone
		case "skipped":
			items[i].State = v1alpha1.StepSkipped
		case "failed":
			items[i].State = v1alpha1.StepFailed
			msg := ""
			if len(fields) == 3 {
				msg = cleanGitError(strings.ReplaceAll(fields[2], "\037", "\n"))
			}
			if msg == "" {
				msg = "git clone failed"
			}
			items[i].Error = truncate(redactURLCredentials(msg), 1024)
		}
	}
	return items
}

// cloneFailureError gives a failed clone priority over the enclosing Helm
// hook error. The report is user visible through applyError, so keep it short
// and use the already-redacted repository names from the step items.
func cloneFailureError(items []v1alpha1.StepItem) string {
	var first *v1alpha1.StepItem
	count := 0
	for i := range items {
		if items[i].State != v1alpha1.StepFailed {
			continue
		}
		count++
		if first == nil {
			first = &items[i]
		}
	}
	if first == nil {
		return ""
	}
	message := strings.TrimSpace(first.Error)
	if message == "" {
		message = "git clone failed"
	}
	if len(message) > 300 {
		message = message[:300] + "…"
	}
	result := fmt.Sprintf("cloning %s: %s", redactURLCredentials(first.Name), message)
	if count > 1 {
		result += fmt.Sprintf(" (and %d more)", count-1)
	}
	return result
}

// cloneInstallError keeps Helm's error as the fallback when the failed
// clone report is missing or contains no failed repository.
func cloneInstallError(helmErr error, items []v1alpha1.StepItem, hookStatus string) error {
	if cloneErr := cloneFailureError(items); cloneErr != "" {
		return fmt.Errorf("%s", cloneErr)
	}
	if hookStatus != "" {
		return fmt.Errorf("installing agenthive-instance release: %w (%s)", helmErr, hookStatus)
	}
	return fmt.Errorf("installing agenthive-instance release: %w", helmErr)
}

// cleanGitError drops the noise from git's output: carriage returns, and
// the "templates not found" warning the toolbox's git prints on every
// clone.
func cleanGitError(s string) string {
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "warning: templates not found") {
			continue
		}
		if l == "" {
			continue
		}
		lines = append(lines, l)
	}
	var useful []string
	for _, l := range lines {
		lower := strings.ToLower(l)
		if strings.HasPrefix(lower, "fatal:") || strings.Contains(lower, "host key") || strings.Contains(lower, "permission denied") {
			useful = append(useful, l)
		}
	}
	if len(useful) > 0 {
		lines = useful
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
