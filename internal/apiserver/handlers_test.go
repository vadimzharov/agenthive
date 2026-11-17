package apiserver

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDetachedContextSurvivesCancellation(t *testing.T) {
	// Build a request whose context is already cancelled.
	parentCtx, cancel := context.WithCancel(context.Background())
	cancel()

	r := httptest.NewRequest("POST", "/api/instances", nil)
	r = r.WithContext(parentCtx)

	timeout := 10 * time.Second
	ctx, cancelFn := detachedContext(r, timeout)
	defer cancelFn()

	// Parent is cancelled but detached context must still be alive.
	if ctx.Err() != nil {
		t.Fatalf("detachedContext should not be cancelled, but got: %v", ctx.Err())
	}

	// Deadline should be set roughly to now + timeout.
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("detachedContext should have a deadline")
	}

	elapsed := time.Until(deadline)
	if elapsed < timeout*9/10 || elapsed > timeout {
		t.Fatalf("deadline should be ~%v from now, got %v", timeout, elapsed)
	}
}
