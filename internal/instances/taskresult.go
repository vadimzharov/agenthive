package instances

import (
	"context"
	"fmt"
	"log"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// TaskOutputCap bounds a task's captured output (the tail is kept).
const TaskOutputCap = 64 * 1024

// captureTaskResult records a task-mode instance's result once its Job has
// finished: its status, and its pod's log as output. Called by the
// controller whenever the task's Job changes (issue #141) -- it used to be
// a 30-second poll (TaskWatcher). Returns whether the task has finished.
//
// A failed log fetch still records the terminal status: "Succeeded, no
// output captured" beats an instance stuck at Running.
func (p *Provisioner) captureTaskResult(ctx context.Context, spec StoredSpec) (bool, error) {
	job, err := p.k8s.BatchV1().Jobs(spec.Namespace).Get(ctx, spec.taskJobName(), metav1.GetOptions{})
	if err != nil {
		return false, fmt.Errorf("getting task Job: %w", err)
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
	now := time.Now()
	spec.TaskStatus, spec.TaskOutput, spec.TaskCompletedAt, spec.UpdatedAt = status, output, &now, now
	if err := p.store.SaveTaskResult(ctx, spec); err != nil {
		return false, fmt.Errorf("saving task result: %w", err)
	}
	log.Printf("controller: task %q: %s", spec.Name, status)
	return true, nil
}

// taskPodLog finds the task Job's own pod (see findTaskPod, status.go)
// and returns its log, truncated to taskOutputCap.
func (p *Provisioner) taskPodLog(ctx context.Context, spec StoredSpec) (string, error) {
	pod, err := FindTaskPod(ctx, p.k8s, spec)
	if err != nil {
		return "", err
	}
	raw, err := p.k8s.CoreV1().Pods(spec.Namespace).GetLogs(pod.Name, &corev1.PodLogOptions{}).DoRaw(ctx)
	if err != nil {
		return "", fmt.Errorf("fetching pod %q log: %w", pod.Name, err)
	}
	if len(raw) > TaskOutputCap {
		raw = raw[len(raw)-TaskOutputCap:]
	}
	return StripANSI(string(raw)), nil
}
