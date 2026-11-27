package instances

import (
	"context"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// computeStatus derives a live Phase (and a human-readable message) for one
// instance by reading its namespace and (depending on spec.Mode) either its
// StatefulSet or its task Job -- never cached, recomputed on every API call
// that needs it. Cheap enough at the scale this tool targets (an admin's
// dozens of instances, not a public self-service fleet); revisit if List
// ever needs to page.
//
// What the controller reports (issue #140) comes first: a deletion in
// progress, an unfinished create, and a change that failed to apply.
//
// The workload part comes from status.workloadPhase, which the controller
// keeps current by watching the StatefulSet / task Job (issue #141), and
// from the cluster directly only until it has observed the instance once.
func computeStatus(ctx context.Context, client kubernetes.Interface, spec StoredSpec) (Phase, string) {
	if spec.WorkloadPhase != "" || spec.Provisioning || spec.Deleting {
		return phaseFor(spec, Phase(spec.WorkloadPhase), spec.WorkloadMessage)
	}
	live, msg := computeLiveStatus(ctx, client, spec)
	return phaseFor(spec, live, msg)
}

// phaseFor combines the record's own state (being created, updated or
// deleted, a failed change) with the workload's phase. Shared by the API
// and the controller's status.phase, so both always agree.
func phaseFor(spec StoredSpec, workload Phase, workloadMsg string) (Phase, string) {
	switch {
	case spec.Deleting:
		if spec.ReconcileError != "" {
			if strings.HasPrefix(spec.ReconcileError, "waiting for namespace ") {
				return PhaseDeleting, spec.ReconcileError
			}
			return PhaseDeleting, "being deleted -- the last teardown attempt failed (retrying): " + spec.ReconcileError
		}
		return PhaseDeleting, "being deleted"
	case spec.Provisioning && spec.ReconcileError != "":
		return PhaseFailed, "creating failed (retrying; edit the instance to fix it, or delete it): " + spec.ReconcileError
	case spec.Provisioning:
		return PhaseProvisioning, "being created"
	case spec.RequestID != spec.ObservedRequest:
		return PhaseUpdating, "applying the latest change"
	}
	if spec.ReconcileError != "" && (workload == PhaseRunning || workload == PhaseProvisioning || workload == PhaseDegraded) {
		return PhaseDegraded, "the last change failed to apply (retrying; edit again to fix it): " + spec.ReconcileError
	}
	if workload == "" {
		return PhaseUnknown, "not observed yet"
	}
	// Host conflict: workload is Running but routes may collide (issue #106).
	// Apply Degraded from the stored condition, not from the workload phase,
	// so a conflict alone doesn't put the instance on the 15s unhealthyRecheck.
	if workload == PhaseRunning && hasHostConflict(spec.Conditions) {
		return PhaseDegraded, conflictMessage(spec)
	}
	return workload, workloadMsg
}

// conflictMessage returns a short message for the host conflict Degraded phase.
func conflictMessage(spec StoredSpec) string {
	if len(spec.HostConflicts) == 0 {
		// Condition is True but no detail yet (race during observe).
		return "hostname conflict with another Ingress or HTTPRoute"
	}
	return formatHostConflicts(spec.HostConflicts)
}

// computeLiveStatus is computeStatus's view of the cluster itself.
func computeLiveStatus(ctx context.Context, client kubernetes.Interface, spec StoredSpec) (Phase, string) {
	ns, err := client.CoreV1().Namespaces().Get(ctx, spec.Namespace, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return PhaseUnknown, "namespace not found"
	}
	if err != nil {
		return PhaseUnknown, fmt.Sprintf("checking namespace: %v", err)
	}
	if ns.Status.Phase == "Terminating" {
		return PhaseDeleting, "namespace is terminating"
	}

	if spec.Mode == "task" {
		return computeTaskStatus(ctx, client, spec)
	}

	sts, err := client.AppsV1().StatefulSets(spec.Namespace).Get(ctx, spec.workloadName(), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return PhaseProvisioning, "StatefulSet not created yet"
	}
	if err != nil {
		return PhaseUnknown, fmt.Sprintf("checking StatefulSet: %v", err)
	}

	switch {
	case sts.Status.ReadyReplicas >= 1:
		return PhaseRunning, ""
	case sts.Status.Replicas == 0:
		return PhaseProvisioning, "pod not scheduled yet"
	default:
		// Say why, from the pod itself (issue #42): "agent:
		// CrashLoopBackOff (6 restarts, last exit 1)" rather than just
		// "0/1 replicas ready".
		pod := workloadPod(ctx, client, spec)
		reason := podReason(pod)
		if podStarting(pod, time.Now()) {
			if reason == "" {
				reason = "pod starting"
			}
			return PhaseProvisioning, "starting: " + reason
		}
		if reason != "" {
			return PhaseDegraded, reason
		}
		return PhaseDegraded, fmt.Sprintf("%d/%d replicas ready", sts.Status.ReadyReplicas, sts.Status.Replicas)
	}
}

// findTaskPod locates a task Job's own pod via the "job-name" label --
// set automatically on every pod a Job creates, regardless of the Job's
// own name. With backoffLimit: 0 (see task-job.yaml) there's at most one
// pod per Job, so no ambiguity about which one to return. Shared by
// Provisioner.taskPodLog (taskresult.go), ResolveShellTarget
// (shell.go), and Provisioner.TaskLog (logs.go).
func findTaskPod(ctx context.Context, client kubernetes.Interface, spec StoredSpec) (*corev1.Pod, error) {
	job, jobErr := client.BatchV1().Jobs(spec.Namespace).Get(ctx, spec.taskJobName(), metav1.GetOptions{})
	pods, err := client.CoreV1().Pods(spec.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "job-name=" + spec.taskJobName(),
	})
	if err != nil {
		return nil, fmt.Errorf("listing task pod: %w", err)
	}
	if apierrors.IsNotFound(jobErr) {
		return nil, fmt.Errorf("no pod found for task Job %q", spec.taskJobName())
	}
	if jobErr != nil {
		return nil, fmt.Errorf("getting task Job: %w", jobErr)
	}
	jobRun := jobRunFromAnnotation(job)
	if jobRun == 0 {
		jobRun = 1
	}
	if jobRun != EffectiveTaskRun(spec.TaskRun) {
		return nil, fmt.Errorf("task Job %q belongs to run %d, not current run %d", spec.taskJobName(), jobRun, EffectiveTaskRun(spec.TaskRun))
	}
	for i := range pods.Items {
		if job.UID == "" {
			return &pods.Items[i], nil
		}
		for _, owner := range pods.Items[i].OwnerReferences {
			if owner.UID == job.UID {
				return &pods.Items[i], nil
			}
		}
	}
	return nil, fmt.Errorf("no pod found for task Job %q", spec.taskJobName())
}

// computeTaskStatus is computeStatus's task-mode branch. Once the controller
// has written a terminal spec.TaskStatus ("Succeeded"/"Failed"), that's
// returned directly with no live query -- it's the Store's own persisted
// result and won't change. While still "Running" per the Store (either the
// watcher hasn't ticked yet, or the Job genuinely isn't done), the Job
// itself is checked live, the same way the StatefulSet branch above checks
// ReadyReplicas -- this keeps Phase "live" for the only case where live
// state can still change, matching this package's "Phase can't go stale"
// convention for everything short of the one unavoidable exception
// (captured task output -- see StoredSpec.TaskOutput's doc comment).
func computeTaskStatus(ctx context.Context, client kubernetes.Interface, spec StoredSpec) (Phase, string) {
	switch spec.TaskStatus {
	case "Succeeded":
		return PhaseSucceeded, ""
	case "Failed":
		return PhaseFailed, ""
	}

	job, err := client.BatchV1().Jobs(spec.Namespace).Get(ctx, spec.taskJobName(), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return PhaseProvisioning, "task Job not created yet"
	}
	if err != nil {
		return PhaseUnknown, fmt.Sprintf("checking task Job: %v", err)
	}

	switch {
	case job.Status.Succeeded >= 1:
		// The controller hasn't recorded this yet -- report it
		// live anyway rather than show "Running" for up to a full poll
		// interval after the Job already finished.
		return PhaseSucceeded, "task finished -- waiting for output to be captured"
	case job.Status.Failed >= 1:
		return PhaseFailed, "task finished -- waiting for output to be captured"
	case job.Status.Active >= 1:
		// Still Running as far as the task goes, but say so when its pod
		// is stuck (an image that can't be pulled, say -- issue #42).
		return PhaseRunning, podReason(workloadPod(ctx, client, spec))
	default:
		return PhaseProvisioning, "pod not scheduled yet"
	}
}
