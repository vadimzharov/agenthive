package instances

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// taskOutputCap bounds a task's captured output (the tail is kept).
const taskOutputCap = 64 * 1024
const taskLogCaptureCap = taskOutputCap + 24*1024

// keepLastN reads all of r and returns only the last n bytes. It uses a
// fixed-size ring buffer so it never holds more than n+maxRead bytes in
// memory, making it suitable for streaming large pod logs.
func keepLastN(r io.Reader, n int) ([]byte, error) {
	if n <= 0 {
		return nil, nil
	}
	buf := make([]byte, n)
	written := 0
	pos := 0
	readBuf := make([]byte, 32*1024)
	for {
		nr, err := r.Read(readBuf)
		if nr > 0 {
			for i := 0; i < nr; i++ {
				buf[pos] = readBuf[i]
				pos = (pos + 1) % n
			}
			written += nr
		}
		if err != nil {
			if err == io.EOF {
				break
			}
			return nil, err
		}
	}
	if written <= n {
		return buf[:written], nil
	}
	// Ring is full: data starts at pos.
	out := make([]byte, n)
	for i := 0; i < n; i++ {
		out[i] = buf[(pos+i)%n]
	}
	return out, nil
}

// stripTaskEndedByMarker removes the "AGENTHIVE-ENDED-BY <reason> <nonce>"
// line agent_task prints when the handoff watcher ended the run (#1166) and
// returns the reason. It counts only when the next line opens the handoff
// frame with the same nonce: the agent's own output can't fake that, because
// it is written after the CLI's process group is gone.
func stripTaskEndedByMarker(output string) (string, string) {
	lines := strings.Split(output, "\n")
	for i := len(lines) - 2; i >= 0; i-- {
		fields := strings.Fields(lines[i])
		if len(fields) != 3 || fields[0] != "AGENTHIVE-ENDED-BY" {
			continue
		}
		next := strings.Fields(lines[i+1])
		if len(next) < 2 || next[0] != "AGENTHIVE-HANDOFF-BEGIN" || next[1] != fields[2] {
			continue
		}
		return strings.Join(append(append([]string(nil), lines[:i]...), lines[i+1:]...), "\n"), fields[1]
	}
	return output, ""
}

func stripTaskHandoffFrame(output string, limit int) (string, TaskHandoff) {
	missing := TaskHandoff{State: TaskHandoffMissing, Outcome: TaskHandoffUnspecified, Artifacts: []string{}}
	lines := strings.Split(output, "\n")
	last := len(lines) - 1
	for last >= 0 && strings.TrimSpace(lines[last]) == "" {
		last--
	}
	if last < 0 || !strings.HasPrefix(lines[last], "AGENTHIVE-HANDOFF-END ") {
		if last >= 0 && strings.HasPrefix(lines[last], "AGENTHIVE-HANDOFF-OVER-LIMIT ") {
			marker := strings.Split(lines[last], " ")
			if len(marker) == 3 && last > 0 && lines[last-1] == "AGENTHIVE-HANDOFF-BEGIN "+marker[1] {
				size, err := strconv.Atoi(marker[2])
				if err == nil && size >= 0 {
					clean := strings.Join(lines[:last-1], "\n")
					return clean, TaskHandoff{State: TaskHandoffInvalid, Outcome: TaskHandoffUnspecified, SizeBytes: size, Reason: fmt.Sprintf("handoff exceeds the %d byte limit", limit), Artifacts: []string{}}
				}
			}
		}
		return output, missing
	}
	end := strings.Split(lines[last], " ")
	if len(end) != 3 || end[1] == "" {
		return output, missing
	}
	beginLine := -1
	for i := last - 1; i >= 0; i-- {
		if lines[i] == "AGENTHIVE-HANDOFF-BEGIN "+end[1] {
			beginLine = i
			break
		}
	}
	if beginLine < 0 || last != beginLine+2 {
		return output, missing
	}
	raw, err := base64.StdEncoding.DecodeString(lines[beginLine+1])
	if err != nil {
		return output, missing
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != end[2] {
		return output, missing
	}
	clean := strings.Join(lines[:beginLine], "\n")
	if len(raw) > limit {
		return clean, TaskHandoff{State: TaskHandoffInvalid, Outcome: TaskHandoffUnspecified, SizeBytes: len(raw), Reason: fmt.Sprintf("handoff exceeds the %d byte limit", limit), Artifacts: []string{}}
	}
	parsed, _ := ParseTaskHandoff(raw, limit)
	return clean, parsed
}

// captureTaskResult records a task-mode instance's result once its Job has
// finished: its status, and its pod's log as output. Called by the
// controller whenever the task's Job changes (issue #141) -- it used to be
// a 30-second poll (TaskWatcher). Returns whether the task has finished.
//
// A failed log fetch still records the terminal status: "Succeeded, no
// output captured" beats an instance stuck at Running.
//
// Run identity (issue #194): the Job must carry the current taskRun
// annotation. A Job from a previous run is ignored so a stale result
// can't overwrite a fresh rerun.
// jobRunFromAnnotation extracts the task run number from the Job's
// agenthive.io/task-run annotation (issue #194).
func jobRunFromAnnotation(job *batchv1.Job) int {
	return parseTaskRun(job.Annotations["agenthive.io/task-run"])
}

func taskModeHandoffLimitFromJob(job *batchv1.Job) int {
	if value, err := strconv.Atoi(job.Annotations["agenthive.io/task-handoff-max-bytes"]); err == nil && (value == 8192 || value == 16384) {
		return value
	}
	return DefaultTaskHandoffMaxBytes
}

func taskModeHandoffResult(enabled bool, handoff TaskHandoff) TaskHandoff {
	if enabled {
		return handoff
	}
	handoff.State = TaskHandoffDisabled
	handoff.Outcome = TaskHandoffUnspecified
	handoff.Artifacts = []string{}
	handoff.Body = ""
	handoff.SizeBytes = 0
	handoff.Reason = ""
	return handoff
}

func parseTaskRun(s string) int {
	var n int
	_, _ = fmt.Sscanf(s, "%d", &n)
	return n
}

func (p *Provisioner) taskContainerStartedAt(ctx context.Context, spec StoredSpec) *time.Time {
	pod, err := findTaskPod(ctx, p.k8s, spec)
	if err != nil {
		return nil
	}
	for _, status := range pod.Status.ContainerStatuses {
		if status.Name != "agent" {
			continue
		}
		var startedAt time.Time
		if status.State.Running != nil {
			startedAt = status.State.Running.StartedAt.Time
		} else if status.State.Terminated != nil {
			startedAt = status.State.Terminated.StartedAt.Time
		}
		if !startedAt.IsZero() {
			return &startedAt
		}
	}
	return nil
}

func taskContainerFinishedAt(ctx context.Context, client kubernetes.Interface, spec StoredSpec) *time.Time {
	pod, err := findTaskPod(ctx, client, spec)
	if err != nil {
		return nil
	}
	for _, status := range pod.Status.ContainerStatuses {
		if status.Name == "agent" && status.State.Terminated != nil && !status.State.Terminated.FinishedAt.IsZero() {
			finishedAt := status.State.Terminated.FinishedAt.Time
			return &finishedAt
		}
	}
	return nil
}

func (p *Provisioner) captureTaskResult(ctx context.Context, spec StoredSpec) (bool, error) {
	job, err := p.k8s.BatchV1().Jobs(spec.Namespace).Get(ctx, spec.taskJobName(), metav1.GetOptions{})
	if err != nil {
		return false, fmt.Errorf("getting task Job: %w", err)
	}
	// Check run identity: the Job must match the current taskRun. A Job
	// without the annotation (pre-#194) counts as run 1.
	jobRun := jobRunFromAnnotation(job)
	if jobRun == 0 {
		jobRun = 1
	}
	if jobRun != EffectiveTaskRun(spec.TaskRun) {
		return false, nil // stale Job from a previous run
	}
	var status string
	switch {
	case job.Status.Succeeded >= 1:
		status = "Succeeded"
	case job.Status.Failed >= 1:
		status = "Failed"
	default:
		return false, nil // still running
	}

	output, err := p.taskPodLog(ctx, spec)
	if err != nil {
		log.Printf("controller: task %q: fetching its pod log: %v", spec.Name, err)
	}
	limit := taskModeHandoffLimitFromJob(job)
	output, endedBy := stripTaskEndedByMarker(output)
	output, handoff := stripTaskHandoffFrame(output, limit)
	if len(output) > taskOutputCap {
		output = output[len(output)-taskOutputCap:]
	}

	// Determine taskStartedAt from the agent container in case the observe loop
	// first sees the pod after it has already terminated.
	startedAt := spec.TaskStartedAt
	if startedAt == nil {
		startedAt = p.taskContainerStartedAt(ctx, spec)
	}

	// Read the agent container's exit code to set a workload-named failure
	// reason for known readiness-timeout exit codes (42 = buildkitd, 43 = registry).
	// spec comes from the CR (crToSpec), so WorkloadMessage still holds
	// whatever observe last wrote, e.g. the interim "waiting for output to
	// be captured". Reset it: a terminal task keeps a message only when it
	// failed on a readiness timeout.
	spec.WorkloadMessage = ""
	if status == "Failed" {
		spec.WorkloadMessage = taskWorkloadMessage(ctx, p.k8s, spec)
	}

	// Determine taskCompletedAt from the agent container's finishedAt,
	// falling back to the Job's completionTime, then to now.
	completedAt := taskContainerFinishedAt(ctx, p.k8s, spec)
	if completedAt == nil && job.Status.CompletionTime != nil {
		t := job.Status.CompletionTime.Time
		completedAt = &t
	}
	if completedAt == nil {
		now := time.Now()
		completedAt = &now
	}

	spec.TaskStatus = status
	spec.TaskOutput = output
	spec.TaskEndedBy = endedBy
	if spec.Mode == "task" {
		handoff = taskModeHandoffResult(taskHandoffEnabled(spec.TaskHandoff), handoff)
		if err := p.store.SaveTaskModeHandoff(ctx, spec.ID, jobRun, handoff); err != nil {
			return false, fmt.Errorf("saving task-mode handoff: %w", err)
		}
		if err := p.store.UpdateStatus(ctx, spec.ID, func(st *v1alpha1.AgentInstanceStatus) {
			st.TaskHandoff = &v1alpha1.TaskHandoffSummary{Run: jobRun, State: string(handoff.State), Outcome: string(handoff.Outcome)}
		}); err != nil {
			return false, err
		}
	}
	spec.TaskStartedAt = startedAt
	spec.TaskCompletedAt = completedAt
	spec.UpdatedAt = time.Now()
	if err := p.store.SaveTaskResult(ctx, spec); err != nil {
		return false, fmt.Errorf("saving task result: %w", err)
	}
	log.Printf("controller: task %q: %s", spec.Name, status)
	return true, nil
}

// taskPodLog finds the task Job's own pod (see findTaskPod, status.go)
// and returns its log, truncated to the last taskLogCaptureCap bytes.
// It streams the log (without LimitBytes) and keeps only the tail so
// that the handoff frame at the end of long logs is captured.
func (p *Provisioner) taskPodLog(ctx context.Context, spec StoredSpec) (string, error) {
	pod, err := findTaskPod(ctx, p.k8s, spec)
	if err != nil {
		return "", err
	}
	readCloser, err := p.k8s.CoreV1().Pods(spec.Namespace).GetLogs(pod.Name, &corev1.PodLogOptions{Container: "agent"}).Stream(ctx)
	if err != nil {
		return "", fmt.Errorf("fetching pod %q log: %w", pod.Name, err)
	}
	defer readCloser.Close()
	raw, err := keepLastN(readCloser, taskLogCaptureCap)
	if err != nil {
		return "", fmt.Errorf("fetching pod %q log: %w", pod.Name, err)
	}
	return StripANSI(string(raw)), nil
}

// taskWorkloadMessage shares persistent-agent restart classification for pod
// failures, while retaining task-specific workspace and readiness messages.
func taskWorkloadMessage(ctx context.Context, client kubernetes.Interface, spec StoredSpec) string {
	pod, err := findTaskPod(ctx, client, spec)
	if err != nil {
		return ""
	}
	restart := lastRestartFromPod(pod)
	if restart == nil {
		return ""
	}
	if restart.Reason == RestartReasonEvicted {
		if strings.Contains(pod.Status.Message, `"home"`) {
			return restart.Message
		}
		if spec.WorkspaceVolume == "ephemeral" && strings.Contains(pod.Status.Message, "ephemeral local storage") {
			if limit := ephemeralStorageEvictionLimit(pod.Status.Message); limit != "" {
				return "the task used more disk space than its limit of " + limit
			}
		}
		if spec.WorkspaceVolume == "ephemeral" && strings.Contains(pod.Status.Message, `"workspace"`) {
			return fmt.Sprintf("temporary workspace exceeded its %s limit: the task pod was evicted", spec.StorageWorkspaceSize)
		}
		return restart.Message
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Name != "agent" {
			continue
		}
		term := cs.State.Terminated
		if term == nil || (cs.LastTerminationState.Terminated != nil && cs.LastTerminationState.Terminated.FinishedAt.After(term.FinishedAt.Time)) {
			term = cs.LastTerminationState.Terminated
		}
		if term == nil {
			continue
		}
		switch term.ExitCode {
		case 42:
			return "timed out waiting for buildkitd after " + taskReadinessTimeout(pod) + "s"
		case 43:
			return "timed out waiting for registry after " + taskReadinessTimeout(pod) + "s"
		}
	}
	return restart.Message
}

func ephemeralStorageEvictionLimit(message string) string {
	_, after, ok := strings.Cut(message, "total limit of containers ")
	if !ok {
		return ""
	}
	limit := strings.Fields(after)
	if len(limit) == 0 {
		return ""
	}
	return strings.TrimRight(limit[0], ".,;:)")
}

func taskReadinessTimeout(pod *corev1.Pod) string {
	for _, c := range pod.Spec.Containers {
		if c.Name != "agent" {
			continue
		}
		for _, e := range c.Env {
			if e.Name == "AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS" {
				return e.Value
			}
		}
	}
	return "300"
}
