package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// isTemporaryError returns true when err looks like a transient failure
// that might succeed on retry: network problems, API server timeouts,
// and 429/500-level status codes.
//
// Real errors (permission denied, not found, invalid, certificate errors)
// are not retried — they indicate a configuration or data problem that
// won't fix itself.
func isTemporaryError(err error) bool {
	if err == nil {
		return false
	}

	// Unwrap wrapped errors (context.DeadlineExceeded, etc.)
	for e := err; e != nil; e = errors.Unwrap(e) {
		// Network errors
		var netErr net.Error
		if errors.As(e, &netErr) {
			return true
		}
		var opErr *net.OpError
		if errors.As(e, &opErr) {
			return true
		}
		var dnsErr *net.DNSError
		if errors.As(e, &dnsErr) {
			return true
		}
		if errors.Is(e, io.EOF) || errors.Is(e, io.ErrUnexpectedEOF) {
			return true
		}
		// "operation not permitted" from a dial (seen when the API
		// server's port isn't available yet on the node).
		if strings.Contains(e.Error(), "operation not permitted") {
			return true
		}
		// Context deadline exceeded — a single request timed out.
		if errors.Is(e, context.DeadlineExceeded) || errors.Is(e, context.Canceled) {
			return true
		}
	}

	// Kubernetes API status errors — check the top-level error first,
	// then walk the chain for wrapped Status errors.
	for e := err; e != nil; e = errors.Unwrap(e) {
		var statusErr *apierrors.StatusError
		if errors.As(e, &statusErr) {
			status := statusErr.ErrStatus
			switch status.Reason {
			case metav1.StatusReasonServerTimeout,
				metav1.StatusReasonTimeout,
				metav1.StatusReasonTooManyRequests,
				metav1.StatusReasonServiceUnavailable,
				metav1.StatusReasonInternalError:
				return true
			}
			// Real errors: Forbidden, Unauthorized, NotFound, Invalid
			// are never retried.
			if apierrors.IsForbidden(err) ||
				apierrors.IsUnauthorized(err) ||
				apierrors.IsNotFound(err) ||
				apierrors.IsInvalid(err) {
				return false
			}
			// 5xx status codes that aren't one of the named reasons above.
			if status.Code >= 500 && status.Code < 600 {
				return true
			}
		}
	}

	// Also check convenience functions against the chain
	for e := err; e != nil; e = errors.Unwrap(e) {
		if apierrors.IsServerTimeout(e) ||
			apierrors.IsTimeout(e) ||
			apierrors.IsTooManyRequests(e) ||
			apierrors.IsServiceUnavailable(e) ||
			apierrors.IsInternalError(e) {
			return true
		}
	}

	return false
}

// retryWithBackoff calls fn until it succeeds, ctx is cancelled, or the
// maximum delay is reached. Delays grow from startDelay (1 s) to maxDelay
// (15 s), doubling each time. Each failure is logged with msg.
func retryWithBackoff(ctx context.Context, msg string, startDelay, maxDelay time.Duration, fn func() error) error {
	delay := startDelay
	for {
		err := fn()
		if err == nil {
			return nil
		}
		if !isTemporaryError(err) {
			return fmt.Errorf("%s: %w", msg, err)
		}
		log.Printf("%s: %v (retrying in %s)", msg, err, delay)
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s: %w", msg, ctx.Err())
		case <-time.After(delay):
		}
		delay *= 2
		if delay > maxDelay {
			delay = maxDelay
		}
	}
}

// startupRetry is a convenience wrapper for retryWithBackoff with the
// standard startup timings (1 s initial delay, 15 s maximum).
func startupRetry(ctx context.Context, msg string, fn func() error) error {
	return retryWithBackoff(ctx, msg, time.Second, 15*time.Second, fn)
}
