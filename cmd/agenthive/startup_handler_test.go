package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestStartupHandlerHealthz(t *testing.T) {
	h := &startupHandler{}
	req := httptest.NewRequest("GET", "/healthz", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz: got %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestStartupHandlerNotReady(t *testing.T) {
	h := &startupHandler{}
	for _, path := range []string{"/readyz", "/", "/api/version"} {
		req := httptest.NewRequest("GET", path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("path %s before swap: got %d, want %d", path, rec.Code, http.StatusServiceUnavailable)
		}
	}
}

func TestStartupHandlerSwap(t *testing.T) {
	h := &startupHandler{}

	// Before swap: 503
	req := httptest.NewRequest("GET", "/api/version", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("before swap: got %d, want 503", rec.Code)
	}

	// After swap: delegate to real handler
	h.SetHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	}))

	req = httptest.NewRequest("GET", "/api/version", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("after swap: got %d, want 200", rec.Code)
	}
	if rec.Body.String() != "ok" {
		t.Fatalf("after swap: body = %q, want %q", rec.Body.String(), "ok")
	}

	// Healthz still works after swap
	req = httptest.NewRequest("GET", "/healthz", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz after swap: got %d, want 200", rec.Code)
	}
}

// TestStartupServerStaysAlive proves the pattern used by run():
// the server starts serving on a listener, the handler is swapped,
// and the server keeps running (does not send nil to errCh and exit).
// It only exits on Shutdown or a real listener error.
func TestStartupServerStaysAlive(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	handler := &startupHandler{}
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 1 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	// Give the server time to start accepting connections.
	time.Sleep(50 * time.Millisecond)

	// Verify healthz works before swap.
	resp, err := http.Get("http://" + listener.Addr().String() + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz before swap: %d", resp.StatusCode)
	}
	resp.Body.Close()

	// Verify other paths return 503 before swap.
	resp, err = http.Get("http://" + listener.Addr().String() + "/api/version")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("before swap: %d", resp.StatusCode)
	}
	resp.Body.Close()

	// Swap the handler.
	handler.SetHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("real"))
	}))

	// Verify the real handler is now serving.
	resp, err = http.Get("http://" + listener.Addr().String() + "/api/version")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("after swap: %d", resp.StatusCode)
	}
	resp.Body.Close()

	// The server is still alive (no error sent to errCh yet).
	select {
	case err := <-errCh:
		t.Fatalf("server exited unexpectedly: %v", err)
	case <-time.After(100 * time.Millisecond):
		// Good — the server is still running.
	}

	// Now shut it down cleanly.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}

	// After shutdown, the Serve goroutine finishes without sending to errCh
	// (http.ErrServerClosed is filtered out).
	select {
	case err := <-errCh:
		t.Fatalf("server sent error after clean shutdown: %v", err)
	case <-time.After(100 * time.Millisecond):
		// Good — no error sent.
	}
}

// TestStartupServerReportsListenerError proves that a real listener error
// (not http.ErrServerClosed) is reported to errCh.
func TestStartupServerReportsListenerError(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	handler := &startupHandler{}
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 1 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	time.Sleep(50 * time.Millisecond)

	// Close the listener to force Serve to return with an error.
	listener.Close()

	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("expected error from closed listener")
		}
		// Got the error — the server reported it to errCh.
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for server error")
	}
}
