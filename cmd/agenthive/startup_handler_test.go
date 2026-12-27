package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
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
