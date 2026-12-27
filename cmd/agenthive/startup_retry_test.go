package main

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"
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

		// Context deadline exceeded is temporary (single request timed out)
		{"context deadline exceeded", context.DeadlineExceeded, true},
		// context.Canceled is NOT temporary (parent context ended, SIGTERM)
		{"context canceled", context.Canceled, false},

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
		{"Invalid", apierrors.NewInvalid(schema.GroupKind{Group: "", Kind: "Pod"}, "test", field.ErrorList{field.Required(field.NewPath("name"), "name is required")}), false},

		// Certificate errors are NOT temporary
		{"x509 unknown authority", &x509.UnknownAuthorityError{Cert: nil}, false},
		{"x509 hostname error", &x509.HostnameError{Host: "api"}, false},

		// *url.Error wrapping temporary inner errors IS temporary
		{"url.Error wrapping connection refused", &url.Error{Op: "Get", URL: "https://api/", Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}}, true},
		{"url.Error wrapping EOF", &url.Error{Op: "Get", URL: "https://api/", Err: io.EOF}, true},
		{"url.Error wrapping deadline exceeded", &url.Error{Op: "Get", URL: "https://api/", Err: context.DeadlineExceeded}, true},

		// *url.Error wrapping non-temporary inner errors is NOT temporary
		{"url.Error wrapping x509 unknown authority", &url.Error{Op: "Get", URL: "https://api/", Err: &x509.UnknownAuthorityError{Cert: nil}}, false},
		{"url.Error wrapping x509 hostname error", &url.Error{Op: "Get", URL: "https://api/", Err: &x509.HostnameError{Host: "api"}}, false},
		{"url.Error wrapping unsupported protocol", &url.Error{Op: "Get", URL: "foo://bar", Err: errors.New("unsupported protocol scheme \"foo\"")}, false},
		{"url.Error wrapping context.Canceled", &url.Error{Op: "Get", URL: "https://api/", Err: context.Canceled}, false},

		// Wrapped errors
		{"wrapped net error", fmt.Errorf("list: %w", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}), true},
		{"wrapped Forbidden", fmt.Errorf("list: %w", apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "test", errors.New("forbidden"))), false},
		{"wrapped ServerTimeout", fmt.Errorf("list: %w", serverTimeoutErr), true},
		{"wrapped context deadline", fmt.Errorf("list: %w", context.DeadlineExceeded), true},
		{"wrapped context canceled", fmt.Errorf("list: %w", context.Canceled), false},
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
	fn := func(context.Context) error {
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
	fn := func(context.Context) error {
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
	fn := func(context.Context) error {
		return &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately

	err := retryWithBackoff(ctx, "test", 100*time.Millisecond, 1*time.Second, fn)
	if err == nil {
		t.Fatal("expected context error")
	}
}

func TestRetryWithBackoffExitsOnContextCanceled(t *testing.T) {
	// After a temporary error, if the parent context is cancelled,
	// the retry loop should exit with context.Canceled, not retry forever.
	callCount := 0
	fn := func(context.Context) error {
		callCount++
		return &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	}
	ctx, cancel := context.WithCancel(context.Background())

	errCh := make(chan error, 1)
	go func() {
		errCh <- retryWithBackoff(ctx, "test", 10*time.Millisecond, 50*time.Millisecond, fn)
	}()

	// Let the first attempt fail, then cancel.
	time.Sleep(20 * time.Millisecond)
	cancel()

	err := <-errCh
	if err == nil {
		t.Fatal("expected context error on cancel")
	}
	// Should not have retried more than expected.
	if callCount > 3 {
		t.Fatalf("too many retries after cancel: %d", callCount)
	}
}

func TestRetryWithBackoffEndsAHangingAttempt(t *testing.T) {
	old := startupAttemptTimeout
	startupAttemptTimeout = 20 * time.Millisecond
	defer func() { startupAttemptTimeout = old }()
	calls := 0
	err := retryWithBackoff(context.Background(), "test", time.Millisecond, time.Millisecond, func(ctx context.Context) error {
		if calls++; calls == 1 {
			<-ctx.Done()
			return errors.New("client rate limiter: would exceed context deadline")
		}
		return nil
	})
	if err != nil || calls != 2 {
		t.Fatalf("err=%v calls=%d, want a second attempt that succeeds", err, calls)
	}
}

// The API server's certificate isn't trusted: a real error from net/http.
func TestUntrustedCertificateIsNotTemporary(t *testing.T) {
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()
	_, err := http.Get(server.URL)
	if err == nil || isTemporaryError(err) {
		t.Fatalf("err=%v, want a permanent certificate error", err)
	}
}
