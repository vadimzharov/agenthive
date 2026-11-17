package instances

import (
	"context"
	"fmt"
	"log"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// taskOutputCap bounds how much of a task's pod log gets persisted into
// the Store -- generous enough for a real agent run's transcript, small
// enough that a runaway task can't balloon AgentHive's own ConfigMap-
// backed Store (see store.go) past what a single object comfortably holds.
const taskOutputCap = 64 * 1024

// taskWatcherInterval is how often TaskWatcher polls for finished task
// Jobs. No informer/watch machinery -- see types.go's package doc comment
// for why a simple poll loop is the right amount of machinery here, not a
// reason to reach for controller-runtime.
const taskWatcherInterval = 30 * time.Second

// TaskWatcher is AgentHive's first (and, as of this writing, only)
// background loop: everything else in this package is purely request-
// driven (an HTTP handler calls a Provisioner method, which runs
// synchronously and returns before the handler does). A task Job's
// completion has no HTTP request still around to notice it, so this
// polls instead.
type TaskWatcher struct {
	k8s   kubernetes.Interface
	store *Store
}

func NewTaskWatcher(k8s kubernetes.Interface, store *Store) *TaskWatcher {
	return &TaskWatcher{k8s: k8s, store: store}
}

// Run blocks until ctx is done, calling reconcileOnce every
// taskWatcherInterval. Errors from one tick are logged, not fatal -- the
// next tick just tries again.
func (w *TaskWatcher) Run(ctx context.Context) {
	ticker := time.NewTicker(taskWatcherInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := w.reconcileOnce(ctx); err != nil {
				log.Printf("taskwatcher: reconcile pass failed: %v", err)
			}
		}
	}
}

// reconcileOnce checks every instance currently recorded as a still-
// running task, and for any whose Job has reached a terminal state,
// captures its pod's log and persists the result. One instance failing
// (a transient API error, a pod already garbage-collected) is logged and
// skipped -- it's picked up again next tick -- rather than aborting the
// whole pass.
func (w *TaskWatcher) reconcileOnce(ctx context.Context) error {
	specs, err := w.store.List(ctx)
	if err != nil {
		return fmt.Errorf("listing instances: %w", err)
	}

	for _, spec := range specs {
		if spec.Mode != "task" || spec.TaskStatus != "Running" {
			continue
		}
		if err := w.reconcileOne(ctx, spec); err != nil {
			log.Printf("taskwatcher: instance %q: %v", spec.Name, err)
		}
	}
	return nil
}

func (w *TaskWatcher) reconcileOne(ctx context.Context, spec StoredSpec) error {
	job, err := w.k8s.BatchV1().Jobs(spec.Namespace).Get(ctx, spec.taskJobName(), metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("getting task Job: %w", err)
	}

	var status string
	switch {
	case job.Status.Succeeded >= 1:
		status = "Succeeded"
	case job.Status.Failed >= 1:
		status = "Failed"
	default:
		return nil // still running -- nothing to do this tick
	}

	output, err := w.taskPodLog(ctx, spec)
	if err != nil {
		// Still record the terminal status even if the log couldn't be
		// fetched -- an admin seeing "Succeeded, no output captured" is
		// far more useful than this instance being stuck "Running"
		// forever just because one log fetch failed.
		log.Printf("taskwatcher: instance %q: fetching task pod log: %v", spec.Name, err)
	}

	spec.TaskStatus = status
	spec.TaskOutput = output
	now := time.Now()
	spec.TaskCompletedAt = &now
	spec.UpdatedAt = now
	if err := w.store.SaveTaskResult(ctx, spec); err != nil {
		return fmt.Errorf("saving task result: %w", err)
	}
	log.Printf("taskwatcher: instance %q: task %s", spec.Name, status)
	return nil
}

// taskPodLog finds the task Job's own pod (see findTaskPod, status.go)
// and returns its log, truncated to taskOutputCap.
func (w *TaskWatcher) taskPodLog(ctx context.Context, spec StoredSpec) (string, error) {
	pod, err := findTaskPod(ctx, w.k8s, spec)
	if err != nil {
		return "", err
	}

	raw, err := w.k8s.CoreV1().Pods(spec.Namespace).GetLogs(pod.Name, &corev1.PodLogOptions{}).DoRaw(ctx)
	if err != nil {
		return "", fmt.Errorf("fetching pod %q log: %w", pod.Name, err)
	}
	if len(raw) > taskOutputCap {
		raw = raw[len(raw)-taskOutputCap:]
	}
	return string(raw), nil
}
