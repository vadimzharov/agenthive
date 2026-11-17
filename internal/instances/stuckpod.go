package instances

import (
	"context"
	"fmt"
	"log"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
)

// Replacing a stuck agent pod on save (issue #37). The agent StatefulSet
// uses updateStrategy OnDelete (issue #56), so a Helm upgrade only
// updates its template -- the pod keeps running on the old revision
// until someone deletes it. That's deliberate for a healthy pod (it may
// hold a live tmux session), but a pod that never came up on the old
// template -- a bad image tag, a broken securityContext, resources the
// node can't fit -- has nothing to lose, and the edit is very likely the
// fix. Leaving it would mean the admin saves the fix and still has to
// find the restart button (or kubectl) before anything changes.
//
// So after Update's Helm upgrade, a pod is deleted (gracefully, PVCs
// untouched) when ALL of these hold:
//
//   - the StatefulSet has processed the new spec (observedGeneration >=
//     generation) and the pod's controller-revision-hash != its
//     updateRevision -- i.e. the save actually changed the template and
//     the pod doesn't run it yet;
//   - the pod isn't terminating and isn't Ready;
//   - it's stuck in a failure state (stuckPodReason).
//
// A Ready pod is never touched -- that's the normal "Restart pending"
// path from #56. Neither is a pod that's merely still starting (an init
// container cloning a repo, a readiness probe not passed yet).

// stuckPendingAfter: a Pending pod with no container running for this
// long counts as stuck even without a recognised waiting reason (e.g. a
// volume that never attaches).
const stuckPendingAfter = 5 * time.Minute

// stuckWaitingReasons are container waiting reasons that never resolve
// on their own without a template change (or, for CrashLoopBackOff, keep
// failing the same way).
var stuckWaitingReasons = map[string]bool{
	"CreateContainerError":       true,
	"CreateContainerConfigError": true,
	"ImagePullBackOff":           true,
	"ErrImagePull":               true,
	"ErrImageNeverPull":          true,
	"InvalidImageName":           true,
	"CrashLoopBackOff":           true,
	"RunContainerError":          true,
}

// StuckPodReplacement is one pod Update deleted so its StatefulSet
// recreates it from the new template.
type StuckPodReplacement struct {
	Pod    string `json:"pod"`
	Reason string `json:"reason"`
}

// stuckPodReason says why pod counts as stuck, or "" if it doesn't. It
// doesn't look at readiness or revision -- callers check those.
func stuckPodReason(pod *corev1.Pod, now time.Time) string {
	statuses := append(append([]corev1.ContainerStatus{}, pod.Status.InitContainerStatuses...), pod.Status.ContainerStatuses...)
	anyRunning := false
	for _, cs := range statuses {
		if cs.State.Running != nil {
			anyRunning = true
		}
		if w := cs.State.Waiting; w != nil && stuckWaitingReasons[w.Reason] {
			return fmt.Sprintf("container %s: %s", cs.Name, w.Reason)
		}
	}
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse && c.Reason == corev1.PodReasonUnschedulable {
			return "Unschedulable"
		}
	}
	if pod.Status.Phase == corev1.PodPending && !anyRunning &&
		!pod.CreationTimestamp.IsZero() && now.Sub(pod.CreationTimestamp.Time) >= stuckPendingAfter {
		return fmt.Sprintf("Pending for over %s", stuckPendingAfter)
	}
	return ""
}

// stuckOldRevisionPods lists the pods of sts that replaceStuckAgentPods
// should delete, with the reason for each.
func stuckOldRevisionPods(sts *appsv1.StatefulSet, pods []corev1.Pod, now time.Time) []StuckPodReplacement {
	if sts.Spec.UpdateStrategy.Type != appsv1.OnDeleteStatefulSetStrategyType {
		// RollingUpdate replaces a never-Ready pod by itself only in
		// some cases, but every agent StatefulSet is OnDelete since #56
		// (its first save migrates it) -- nothing else to handle here.
		return nil
	}
	updateRev := sts.Status.UpdateRevision
	if updateRev == "" || sts.Status.ObservedGeneration < sts.Generation {
		return nil
	}
	sel, err := metav1.LabelSelectorAsSelector(sts.Spec.Selector)
	if err != nil || sel.Empty() {
		return nil
	}
	var out []StuckPodReplacement
	for i := range pods {
		pod := &pods[i]
		if ownedByJob(pod) || !sel.Matches(labels.Set(pod.Labels)) {
			continue
		}
		if pod.DeletionTimestamp != nil || podReady(pod) || pod.Labels[controllerRevisionHashLabel] == updateRev {
			continue
		}
		if reason := stuckPodReason(pod, now); reason != "" {
			out = append(out, StuckPodReplacement{Pod: pod.Name, Reason: reason})
		}
	}
	return out
}

// replaceStuckAgentPods deletes the agent StatefulSet's stuck, never-Ready
// old-revision pods (see this file's header). Best-effort: a failure is
// logged and leaves the instance exactly as a save without this step
// would (restart pending), so it never fails the save itself.
func (p *Provisioner) replaceStuckAgentPods(ctx context.Context, spec StoredSpec) []StuckPodReplacement {
	if spec.Mode == "task" {
		return nil
	}
	sts, err := p.k8s.AppsV1().StatefulSets(spec.Namespace).Get(ctx, spec.workloadName(), metav1.GetOptions{})
	if err != nil {
		if !apierrors.IsNotFound(err) {
			log.Printf("Update %q: checking for a stuck agent pod: %v", spec.Name, err)
		}
		return nil
	}
	sel, err := metav1.LabelSelectorAsSelector(sts.Spec.Selector)
	if err != nil || sel.Empty() {
		return nil
	}
	pods, err := p.k8s.CoreV1().Pods(spec.Namespace).List(ctx, metav1.ListOptions{LabelSelector: sel.String()})
	if err != nil {
		log.Printf("Update %q: checking for a stuck agent pod: %v", spec.Name, err)
		return nil
	}
	var replaced []StuckPodReplacement
	for _, r := range stuckOldRevisionPods(sts, pods.Items, time.Now()) {
		// Graceful delete, same as Restart: the kubelet confirms the
		// containers stopped before the controller recreates the pod,
		// keeping the RWO PVCs exclusive.
		if err := p.k8s.CoreV1().Pods(spec.Namespace).Delete(ctx, r.Pod, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			log.Printf("Update %q: deleting stuck pod %s (%s): %v", spec.Name, r.Pod, r.Reason, err)
			continue
		}
		log.Printf("Update %q: restarted stuck pod %s/%s (%s) to apply the update", spec.Name, spec.Namespace, r.Pod, r.Reason)
		replaced = append(replaced, r)
	}
	return replaced
}
