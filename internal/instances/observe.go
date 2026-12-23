package instances

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

// Conditions on an AgentInstance (issue #141).
const (
	// ConditionApplied: the current spec is applied to the cluster.
	ConditionApplied = "Applied"
	// ConditionReady: the agent's workload is up (task mode: running or
	// finished successfully).
	ConditionReady = "Ready"
)

// observe records what the instance's workload looks like now --
// status.workloadPhase, the combined phase (what `kubectl get agi`
// shows), the Applied/Ready conditions and the apply's last step -- and
// captures a finished task's result. Runs after every reconcile, which
// the controller also triggers on every change to the instance's
// StatefulSet or task Job (issue #141).
func (p *Provisioner) observe(ctx context.Context, id string) error {
	_, err := p.observeWorkload(ctx, id)
	return err
}

// unhealthyRecheck is how often the controller re-reads an instance whose
// workload isn't healthy. Its message names the pod's reason
// (CrashLoopBackOff, an image pull, ...), which changes without the
// StatefulSet or Job -- the objects it watches -- changing (issue #42).
const unhealthyRecheck = 15 * time.Second

// observeResult observes the instance and asks to be re-run while its
// workload is starting or unhealthy, so the reason stays current.
func (p *Provisioner) observeResult(ctx context.Context, id string) (reconcile.Result, error) {
	workload, err := p.observeWorkload(ctx, id)
	if err != nil {
		return reconcile.Result{}, err
	}
	if workload == PhaseDegraded || workload == PhaseProvisioning || workload == PhaseUnknown {
		return reconcile.Result{RequeueAfter: unhealthyRecheck}, nil
	}
	// Running instances: requeue periodically to detect host conflicts
	// (issue #106). A foreign route created after the instance is Running
	// would never be detected otherwise.
	// Use the CR from the store to check current conflict state, since
	// observeWorkload may have just updated it.
	cr, err := p.store.GetCR(ctx, id)
	if err == nil {
		if cr.Spec.Mode == "task" && cr.Status.TaskStatus == "Running" && cr.Status.TaskStartedAt == nil {
			return reconcile.Result{RequeueAfter: unhealthyRecheck}, nil
		}
		if rc := hostConflictRequeueAfter(PhaseRunning, hasHostConflict(cr.Status.Conditions)); rc > 0 {
			return reconcile.Result{RequeueAfter: rc}, nil
		}
	}
	return reconcile.Result{}, nil
}

// observeWorkload is observe, returning the workload's phase as well.
func (p *Provisioner) observeWorkload(ctx context.Context, id string) (Phase, error) {
	cr, err := p.store.GetCR(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if cr.DeletionTimestamp != nil {
		return "", nil // being torn down; the finalizer reports on that
	}
	spec := crToSpec(cr)
	var podProgress *TaskPodStatus
	var podProgressItems []v1alpha1.StepItem
	var taskPod *corev1.Pod
	if spec.Mode == "task" && spec.TaskStatus == "Running" {
		if pod, podErr := findTaskPod(ctx, p.k8s, spec); podErr == nil {
			taskPod = pod
			podProgress, podProgressItems = taskPodProgress(pod)
		}
	}
	if !equalTaskPodStatus(cr.Status.TaskPod, podProgress) {
		if err := p.store.UpdateStatus(ctx, id, func(s *v1alpha1.AgentInstanceStatus) {
			if podProgress == nil {
				s.TaskPod = nil
				return
			}
			s.TaskPod = &v1alpha1.TaskPodStatus{CreatedAt: metav1.NewTime(podProgress.CreatedAt), InitContainersDone: podProgress.InitContainersDone, InitContainersTotal: podProgress.InitContainersTotal, CurrentInitContainer: podProgress.CurrentInitContainer, CurrentInitReason: podProgress.CurrentInitReason}
			if podProgress.CurrentInitStartedAt != nil {
				t := metav1.NewTime(*podProgress.CurrentInitStartedAt)
				s.TaskPod.CurrentInitStartedAt = &t
			}
		}); err != nil {
			return "", err
		}
	}
	if !spec.Provisioning {
		p.labelWorkload(ctx, spec)
		if spec.Mode == "task" && spec.TaskStatus == "Running" {
			done, err := p.captureTaskResult(ctx, spec)
			if err != nil {
				log.Printf("controller: task %q: %v", spec.Name, err)
			} else if done {
				if cr, err = p.store.GetCR(ctx, id); err != nil {
					return "", err
				}
				spec = crToSpec(cr)
			}
		}
		if spec.Mode == "task" && spec.TaskStartedAt == nil {
			if startedAt := p.taskContainerStartedAt(ctx, spec); startedAt != nil {
				if err := p.store.UpdateStatus(ctx, id, func(s *v1alpha1.AgentInstanceStatus) {
					s.TaskStartedAt = metaTime(*startedAt)
				}); err != nil {
					log.Printf("controller: task %q: recording taskStartedAt: %v", spec.Name, err)
				}
			}
		}
	}

	var workload Phase
	var workloadMsg string
	if !spec.Provisioning {
		if spec.Mode == "task" {
			workload, workloadMsg = computeTaskStatus(ctx, p.k8s, spec)
		} else {
			workload, workloadMsg = computePersistentWorkloadsReadyController(ctx, p, spec)
		}
	}
	phase, msg := phaseFor(spec, workload, workloadMsg)
	request := cr.Annotations[requestAnnotation]
	gen := cr.Generation

	// Evaluate host conflicts (issue #106).
	p.updateHostConflictCondition(ctx, id, &spec)
	// Re-compute phase with the host conflict condition.
	phase, msg = phaseFor(spec, workload, workloadMsg)

	return workload, p.store.UpdateStatus(ctx, id, func(s *v1alpha1.AgentInstanceStatus) {
		s.WorkloadPhase, s.WorkloadMessage = string(workload), workloadMsg
		s.Phase, s.Message = string(phase), msg

		applied := metav1.Condition{Type: ConditionApplied, ObservedGeneration: gen}
		switch {
		case s.ReconcileError != "":
			applied.Status, applied.Reason, applied.Message = metav1.ConditionFalse, "ApplyFailed", s.ReconcileError
		case s.Provisioning || request != s.ObservedRequest:
			applied.Status, applied.Reason, applied.Message = metav1.ConditionFalse, "Applying", "a change is being applied"
		default:
			applied.Status, applied.Reason, applied.Message = metav1.ConditionTrue, "Applied", "the spec is applied"
		}
		meta.SetStatusCondition(&s.Conditions, applied)

		ready := metav1.Condition{Type: ConditionReady, ObservedGeneration: gen, Status: metav1.ConditionFalse, Reason: "NotObserved", Message: workloadMsg}
		if workload != "" {
			ready.Reason = string(workload)
		}
		if workload == PhaseRunning || workload == PhaseSucceeded {
			ready.Status = metav1.ConditionTrue
		}
		if ready.Message == "" {
			ready.Message = string(workload)
		}
		meta.SetStatusCondition(&s.Conditions, ready)

		for i := range s.Steps {
			st := &s.Steps[i]
			if spec.Mode == "task" && (st.Name == stepPodStarting || st.Name == stepTaskRunning) {
				updateTaskStartupStepStates(s.Steps, podProgressItems, taskPod, spec.TaskStartedAt != nil || (taskPod != nil && agentContainerStarted(taskPod)), workload, workloadMsg)
				break
			}
			if (st.Name != stepPodReady && st.Name != stepTaskRunning) || st.State != v1alpha1.StepRunning {
				continue
			}
			switch {
			case workload == PhaseRunning || workload == PhaseSucceeded:
				now := metav1.Now()
				st.State, st.FinishedAt = v1alpha1.StepDone, &now
			case workload == PhaseFailed:
				now := metav1.Now()
				st.State, st.FinishedAt, st.Error = v1alpha1.StepFailed, &now, workloadMsg
			}
		}
	})
}

func updateTaskStartupStepStates(steps []v1alpha1.Step, items []v1alpha1.StepItem, pod *corev1.Pod, agentStarted bool, workload Phase, workloadMsg string) {
	var podStep, taskStep *v1alpha1.Step
	for i := range steps {
		switch steps[i].Name {
		case stepPodStarting:
			podStep = &steps[i]
		case stepTaskRunning:
			taskStep = &steps[i]
		}
	}
	if podStep == nil || taskStep == nil {
		return
	}
	if pod != nil && podStep.State == v1alpha1.StepRunning {
		podStep.Items = append([]v1alpha1.StepItem(nil), items...)
	}
	if agentStarted {
		now := metav1.Now()
		if podStep.State != v1alpha1.StepDone {
			podStep.State, podStep.FinishedAt = v1alpha1.StepDone, &now
		}
		if taskStep.State != v1alpha1.StepDone {
			taskStep.State, taskStep.FinishedAt = v1alpha1.StepDone, &now
		}
		return
	}
	if workload != PhaseFailed && (pod == nil || pod.Status.Phase != corev1.PodFailed) {
		return
	}
	reason := workloadMsg
	if pod != nil && pod.Status.Phase == corev1.PodFailed {
		if pod.Status.Message != "" {
			reason = pod.Status.Message
		} else if pod.Status.Reason != "" {
			reason = pod.Status.Reason
		}
	}
	for _, item := range items {
		if item.State == v1alpha1.StepFailed && item.Error != "" {
			reason = item.Error
			break
		}
	}
	now := metav1.Now()
	podStep.State, podStep.FinishedAt, podStep.Error = v1alpha1.StepFailed, &now, reason
	taskStep.State, taskStep.FinishedAt = v1alpha1.StepSkipped, &now
}

// labelWorkload adds the instance-ID label to an instance's StatefulSet,
// buildkitd Deployment, or task Job if it lacks it, so the controller's
// watches see them. Only object metadata, never pod templates or selectors.
// Best effort.
func (p *Provisioner) labelWorkload(ctx context.Context, spec StoredSpec) {
	patch, _ := json.Marshal(map[string]any{"metadata": map[string]any{"labels": map[string]string{instanceIDLabel: spec.ID}}})
	var lastErr error
	if spec.Mode == "task" {
		job, gerr := p.k8s.BatchV1().Jobs(spec.Namespace).Get(ctx, spec.taskJobName(), metav1.GetOptions{})
		if err := gerr; err == nil {
			if job.Labels == nil || job.Labels[instanceIDLabel] != spec.ID {
				_, lastErr = p.k8s.BatchV1().Jobs(spec.Namespace).Patch(ctx, job.Name, types.MergePatchType, patch, metav1.PatchOptions{})
			}
		}
	} else {
		sts, gerr := p.k8s.AppsV1().StatefulSets(spec.Namespace).Get(ctx, spec.workloadName(), metav1.GetOptions{})
		if err := gerr; err == nil {
			if sts.Labels == nil || sts.Labels[instanceIDLabel] != spec.ID {
				_, lastErr = p.k8s.AppsV1().StatefulSets(spec.Namespace).Patch(ctx, sts.Name, types.MergePatchType, patch, metav1.PatchOptions{})
			}
		}
		if spec.BuildkitEnabled {
			buildkitName := spec.releaseName() + "-buildkitd"
			dep, gerr := p.k8s.AppsV1().Deployments(spec.buildNamespace()).Get(ctx, buildkitName, metav1.GetOptions{})
			if err := gerr; err == nil {
				if dep.Labels == nil || dep.Labels[instanceIDLabel] != spec.ID {
					_, lastErr = p.k8s.AppsV1().Deployments(spec.buildNamespace()).Patch(ctx, dep.Name, types.MergePatchType, patch, metav1.PatchOptions{})
				}
			}
		}
	}
	if lastErr != nil && !apierrors.IsNotFound(lastErr) {
		log.Printf("controller: instance %q: labelling its workload: %v", spec.Name, lastErr)
	}
}

// workloadToInstance maps a watched StatefulSet or Job to its
// AgentInstance, by the instance-ID label.
func (p *Provisioner) workloadToInstance() handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(_ context.Context, obj client.Object) []reconcile.Request {
		return p.instanceFor(obj)
	})
}

func (p *Provisioner) instanceFor(obj client.Object) []reconcile.Request {
	id := obj.GetLabels()[instanceIDLabel]
	if id == "" {
		return nil
	}
	return []reconcile.Request{{NamespacedName: types.NamespacedName{Namespace: p.store.namespace, Name: id}}}
}
