package instances

import (
	"errors"
	"testing"
	"time"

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
