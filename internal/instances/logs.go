package instances

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Sentinel errors returned by TaskLog so the caller can distinguish
// conditions and map them to the right HTTP status code.
var (
	ErrTaskPodNotFound = fmt.Errorf("task pod not found")
	ErrTaskPodGone     = fmt.Errorf("task pod gone")
)

// TaskLogOptions controls the log stream opened by Provisioner.TaskLog.
type TaskLogOptions struct {
	Follow     bool
	TailLines  int64
	SinceTime  *time.Time
	Timestamps bool
}

// TaskLog opens a log stream for a task-mode instance's pod. It handles
// pod lookup, container-readiness checks, and Kubernetes log options.
// The caller owns the io.ReadCloser and must close it.
//
// Errors:
//
//	ErrNotFound        — instance does not exist
//	ErrNotTaskInstance — instance is not task mode
//	ErrTaskPodNotFound — Job exists but pod not yet scheduled (→ 409)
//	ErrTaskPodGone     — pod gone and task finished (→ 410)
func (p *Provisioner) TaskLog(ctx context.Context, id string, opts TaskLogOptions) (io.ReadCloser, error) {
	spec, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("loading instance: %w", err)
	}
	if spec.Mode != "task" {
		return nil, fmt.Errorf("instance is not task mode")
	}

	// Find the task pod.
	pod, err := findTaskPod(ctx, p.k8s, *spec)
	if err != nil {
		// Check task status to decide 409 vs 410.
		switch spec.TaskStatus {
		case "Succeeded", "Failed":
			return nil, fmt.Errorf("%w: task has finished", ErrTaskPodGone)
		default:
			// Check if the task container status exists and is still waiting.
			job, jobErr := p.k8s.BatchV1().Jobs(spec.Namespace).Get(ctx, spec.taskJobName(), metav1.GetOptions{})
			if jobErr == nil && (job.Status.Succeeded >= 1 || job.Status.Failed >= 1) {
				return nil, fmt.Errorf("%w: task has finished", ErrTaskPodGone)
			}
			return nil, fmt.Errorf("%w: Job %q exists but pod not scheduled yet", ErrTaskPodNotFound, spec.taskJobName())
		}
	}

	// Check task container readiness.
	if !taskContainerReadyPod(pod) {
		// Pod exists but task container hasn't started yet.
		switch spec.TaskStatus {
		case "Succeeded", "Failed":
			return nil, fmt.Errorf("%w: task has finished", ErrTaskPodGone)
		default:
			return nil, fmt.Errorf("%w: task container not started yet", ErrTaskPodNotFound)
		}
	}

	// Build log options.
	logOpts := &corev1.PodLogOptions{
		Container:  "agent",
		Follow:     opts.Follow,
		Timestamps: opts.Timestamps,
	}
	if opts.SinceTime != nil {
		logOpts.SinceTime = &metav1.Time{Time: opts.SinceTime.Truncate(time.Second)}
	} else {
		if opts.TailLines > 0 {
			logOpts.TailLines = &opts.TailLines
		}
	}

	// Open the stream.
	readCloser, err := p.k8s.CoreV1().Pods(spec.Namespace).GetLogs(pod.Name, logOpts).Stream(ctx)
	if err != nil {
		return nil, fmt.Errorf("opening log stream: %w", err)
	}
	return readCloser, nil
}

func taskContainerReadyPod(pod *corev1.Pod) bool {
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Name == "agent" {
			return cs.State.Running != nil || cs.State.Terminated != nil
		}
	}
	return false
}

// LogLine is a single log line with its timestamp and content.
type LogLine struct {
	Timestamp time.Time
	Content   string
}

// ReadLogLines reads lines from a log stream, stripping timestamps if
// Timestamps was requested. Returns lines on the channel; closes the
// channel on EOF or error. The caller must close the io.ReadCloser.
func ReadLogLines(ctx context.Context, stream io.Reader) <-chan LogLine {
	ch := make(chan LogLine, 64)
	go func() {
		defer close(ch)
		reader := bufio.NewReader(stream)
		for {
			// Use a non-blocking check so we can exit on context
			// cancellation even while waiting for the next line.
			select {
			case <-ctx.Done():
				return
			default:
			}
			// Peek to check if data is available, but ReadString will
			// still block. We rely on the caller closing the stream
			// (via stream.Close()) to unblock the read when done.
			line, err := reader.ReadString('\n')
			if err != nil {
				// EOF or other read error.
				return
			}
			line = line[:len(line)-1] // strip \n
			ts, content, ok := parseTimestampLineLog(line)
			if !ok {
				select {
				case ch <- LogLine{Content: line}:
				case <-ctx.Done():
					return
				}
				continue
			}
			select {
			case ch <- LogLine{Timestamp: ts, Content: content}:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch
}

func parseTimestampLineLog(line string) (time.Time, string, bool) {
	spaceIdx := indexRune(line, ' ')
	if spaceIdx == -1 {
		return time.Time{}, line, false
	}
	tsStr := line[:spaceIdx]
	content := line[spaceIdx+1:]
	t, err := time.Parse("2006-01-02T15:04:05.999999999Z07:00", tsStr)
	if err != nil {
		return time.Time{}, line, false
	}
	return t, content, true
}

// indexRune returns the index of the first occurrence of c in s, or -1.
// Uses utf8-aware byte search for ASCII characters.
func indexRune(s string, c byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			return i
		}
	}
	return -1
}
