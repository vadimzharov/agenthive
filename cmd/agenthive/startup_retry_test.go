package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var _ = metav1.StatusReason("") // used for readability

func TestIsTemporaryError(t *testing.T) {
	// Build a ServerTimeout Status error the way the API does.
	serverTimeoutErr := apierrors.NewServerTimeout(schema.GroupResource{Resource: "pods"}, "list", 30)

	tests := []struct {
		name string
		err  error
		want bool
	}{
		// nil is not temporary
		{"nil", nil, false},

		// Network errors are temporary
		{"net.OpError refused", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}, true},
		{"net.OpError operation not permitted", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("operation not permitted")}, true},
		{"DNS error", &net.DNSError{Err: "lookup timeout", Name: "api"}, true},
		{"io.EOF", io.EOF, true},
		{"io.ErrUnexpectedEOF", io.ErrUnexpectedEOF, true},

		// Context errors are temporary
		{"context deadline exceeded", context.DeadlineExceeded, true},
		{"context canceled", context.Canceled, true},

		// API server timeout errors are temporary
		{"ServerTimeout", serverTimeoutErr, true},
		{"Timeout", apierrors.NewTimeoutError("timed out", 30), true},
		{"TooManyRequests", apierrors.NewTooManyRequests("rate limited", 1), true},
		{"ServiceUnavailable", apierrors.NewServiceUnavailable("503"), true},
		{"InternalError", apierrors.NewInternalError(errors.New("etcd timeout")), true},

		// Real errors are NOT temporary
		{"Forbidden", apierrors.NewForbidden(schema.GroupResource{Group: "", Resource: "pods"}, "test", errors.New("forbidden")), false},
		{"Unauthorized", apierrors.NewUnauthorized("unauthorized"), false},
		{"NotFound", apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, "test"), false},

		// Wrapped errors
		{"wrapped net error", fmt.Errorf("list: %w", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}), true},
		{"wrapped Forbidden", fmt.Errorf("list: %w", apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "test", errors.New("forbidden"))), false},
		{"wrapped ServerTimeout", fmt.Errorf("list: %w", serverTimeoutErr), true},
		{"wrapped context deadline", fmt.Errorf("list: %w", context.DeadlineExceeded), true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isTemporaryError(tt.err); got != tt.want {
				t.Errorf("isTemporaryError(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

func TestRetryWithBackoffSucceedsAfterRetries(t *testing.T) {
	callCount := 0
	fn := func() error {
		callCount++
		if callCount < 3 {
			return &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := retryWithBackoff(ctx, "test", 10*time.Millisecond, 50*time.Millisecond, fn)
	if err != nil {
		t.Fatalf("expected success after retries: %v", err)
	}
	if callCount != 3 {
		t.Fatalf("expected 3 calls, got %d", callCount)
	}
}

func TestRetryWithBackoffFailsOnRealError(t *testing.T) {
	fn := func() error {
		return apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "test", errors.New("forbidden"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := retryWithBackoff(ctx, "test", 10*time.Millisecond, 50*time.Millisecond, fn)
	if err == nil {
		t.Fatal("expected error for non-temporary failure")
	}
}

func TestRetryWithBackoffCancelsOnContextDone(t *testing.T) {
	fn := func() error {
		return &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately

	err := retryWithBackoff(ctx, "test", 100*time.Millisecond, 1*time.Second, fn)
	if err == nil {
		t.Fatal("expected context error")
	}
}
