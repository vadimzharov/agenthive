package main

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/url"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// isTemporaryError returns true when err looks like a transient failure
// that might succeed on retry: network problems, API server timeouts,
// and 429/500-level status codes.
//
// Real errors (permission denied, not found, invalid, certificate errors,
// unknown URL schemes, context.Canceled) are not retried.
//
// context.DeadlineExceeded is temporary (a single request timed out).
// context.Canceled is NOT temporary — it means the parent context ended
// (SIGTERM), and the caller should stop retrying.
func isTemporaryError(err error) bool {
	if err == nil {
		return false
	}

	// Walk the error chain.
	for e := err; e != nil; e = errors.Unwrap(e) {
		// context.Canceled means the parent context was cancelled (SIGTERM).
		// Do NOT retry — the process is shutting down.
		if errors.Is(e, context.Canceled) {
			return false
		}
		// context.DeadlineExceeded — a single request timed out, retry.
		if errors.Is(e, context.DeadlineExceeded) {
			return true
		}

		// *url.Error implements net.Error, but wraps an inner error that
		// tells the real story. Check the inner error first before
		// matching on the net.Error interface itself.
		var urlErr *url.Error
		if errors.As(e, &urlErr) {
			// The inner error is the actual cause; recurse into it.
			if isTemporaryError(urlErr.Err) {
				return true
			}
			// *url.Error matched but its inner error is not temporary:
			// this is a real error (cert, unknown scheme, etc.) wrapped
			// by the HTTP transport. Don't retry.
			return false
		}

		// *net.OpError and *net.DNSError are low-level dial/connect
		// failures — these are temporary (API server not reachable yet).
		var opErr *net.OpError
		if errors.As(e, &opErr) {
			return true
		}
		var dnsErr *net.DNSError
		if errors.As(e, &dnsErr) {
			return true
		}

		// Certificate errors — real configuration problems, not temporary.
		var certErr *x509.UnknownAuthorityError
		if errors.As(e, &certErr) {
			return false
		}
		var hostCertErr *x509.HostnameError
		if errors.As(e, &hostCertErr) {
			return false
		}
		// x509.InsecureCertificateError (Go 1.22+), and generic x509
		// errors caught by string match on the error text.
		if strings.Contains(e.Error(), "x509:") {
			return false
		}

		// Generic net.Error (timeout, temporary). Only match this after
		// the url.Error check above, so that *url.Error's inner error
		// has already been inspected.
		var netErr net.Error
		if errors.As(e, &netErr) {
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

// startupAttemptTimeout limits one attempt of a startup step. A step can make
// many requests (one per agent or definition), so this is well above the time
// a slow API needs for all of them.
var startupAttemptTimeout = 2 * time.Minute

// retryWithBackoff calls fn until it succeeds, ctx is cancelled, or the
// maximum delay is reached. Delays grow from startDelay (1 s) to maxDelay
// (15 s), doubling each time. Each failure is logged with msg.
//
// Each attempt gets its own deadline, so a request that hangs ends in a
// retry instead of blocking startup. The limit is on the attempt and not on
// rest.Config, whose Timeout would also cut watches and followed logs. If
// the parent ctx is cancelled (SIGTERM), the loop ends with its error.
func retryWithBackoff(ctx context.Context, msg string, startDelay, maxDelay time.Duration, fn func(context.Context) error) error {
	delay := startDelay
	for {
		attempt, cancel := context.WithTimeout(ctx, startupAttemptTimeout)
		err := fn(attempt)
		// Some clients report the deadline as plain text, so ask the context.
		timedOut := attempt.Err() != nil
		cancel()
		if err == nil {
			return nil
		}
		// If the parent context was cancelled (SIGTERM), stop retrying.
		if ctx.Err() != nil {
			return fmt.Errorf("%s: %w", msg, ctx.Err())
		}
		if !timedOut && !isTemporaryError(err) {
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
func startupRetry(ctx context.Context, msg string, fn func(context.Context) error) error {
	return retryWithBackoff(ctx, msg, time.Second, 15*time.Second, fn)
}

// startupRetryWarn retries fn on temporary errors (same as startupRetry),
// but logs a warning instead of returning an error when the final failure
// is non-temporary. This is for startup steps that are best-effort:
// credential migrations, owner migrations, settings alias migrations,
// image migrations, catalog seeding, and similar. They need the Kubernetes
// API to succeed, but a real error (permission denied, not found) is a
// data/configuration problem that should not block startup.
//
// The step is retried on temporary errors so that a slow API doesn't leave
// work undone until the next restart.
func startupRetryWarn(ctx context.Context, msg string, fn func(context.Context) error) {
	err := retryWithBackoff(ctx, msg, time.Second, 15*time.Second, fn)
	if err != nil {
		log.Printf("warning: %s: %v", msg, err)
	}
}
