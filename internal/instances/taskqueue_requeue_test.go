package instances

import (
	"errors"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// A task that just finished, was cancelled or failed to launch leaves the
// step "handled" with no requeue; the next queued task must still start.
func TestRequeueAfterTaskTransition(t *testing.T) {
	if got := requeueAfterTaskTransition(true, reconcile.Result{}, nil); got.RequeueAfter != taskTransitionRequeue {
		t.Fatalf("transition: got %+v, want RequeueAfter %v", got, taskTransitionRequeue)
	}
	poll := reconcile.Result{RequeueAfter: 5 * time.Second}
	if got := requeueAfterTaskTransition(true, poll, nil); got != poll {
		t.Fatalf("running task poll changed: %+v", got)
	}
	if got := requeueAfterTaskTransition(false, reconcile.Result{}, nil); !got.IsZero() {
		t.Fatalf("nothing to do must not requeue: %+v", got)
	}
	if got := requeueAfterTaskTransition(true, reconcile.Result{}, errors.New("x")); !got.IsZero() {
		t.Fatalf("errors use the rate limiter, not a requeue: %+v", got)
	}
}

func TestUnstartedCancelRequests(t *testing.T) {
	cm := func(id, state, podUID string) *corev1.ConfigMap {
		c := &corev1.ConfigMap{}
		c.Labels = map[string]string{taskIDLabel: id, taskStateLabel: state}
		c.Annotations = map[string]string{}
		if podUID != "" {
			c.Annotations[taskPodUIDAnnotation] = podUID
		}
		return c
	}
	reqs := []*corev1.ConfigMap{
		cm("run", "cancel-requested", "uid-1"), // the running task: the active branch handles it
		cm("q1", "cancel-requested", ""),       // queued, cancelled: settle now
		cm("q2", "queued", ""),                 // queued, not cancelled
	}
	got := unstartedCancelRequests(reqs, "run")
	if len(got) != 1 || got[0].Labels[taskIDLabel] != "q1" {
		t.Fatalf("got %d requests, want only q1", len(got))
	}
	if got := unstartedCancelRequests([]*corev1.ConfigMap{cm("x", "cancel-requested", "")}, "x"); len(got) != 0 {
		t.Fatalf("the active task's own request must be left to the active branch")
	}
}
