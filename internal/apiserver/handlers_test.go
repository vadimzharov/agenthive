package apiserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/instances"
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

func TestWriteErrorLegacyInstanceIsConflict(t *testing.T) {
	w := httptest.NewRecorder()
	writeError(w, http.StatusInternalServerError, fmt.Errorf("loading: %w", instances.ErrLegacyInstance))
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", w.Code)
	}
	w = httptest.NewRecorder()
	writeError(w, http.StatusInternalServerError, errors.New("boom"))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
}
