package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func socketServer(t *testing.T, handler http.Handler) string {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "code-server.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	t.Cleanup(func() { _ = server.Close() })
	go func() { _ = server.Serve(listener) }()
	return socket
}

func TestPasswordGate(t *testing.T) {
	var gotAuthorization, gotHost, gotOrigin string
	socket := socketServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuthorization = r.Header.Get("Authorization")
		gotHost = r.Host
		gotOrigin = r.Header.Get("Origin")
		w.WriteHeader(http.StatusNoContent)
	}))
	handler, err := newPasswordHandler("secret", socket)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, user, password string
		want                 int
	}{{"right", "any", "secret", http.StatusNoContent}, {"wrong", "any", "bad", http.StatusUnauthorized}, {"missing", "", "", http.StatusUnauthorized}} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://public.example/path", nil)
			req.Host = "public.example"
			req.Header.Set("Origin", "https://public.example")
			if tc.user != "" || tc.password != "" {
				req.SetBasicAuth(tc.user, tc.password)
			}
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			if res.Code != tc.want || res.Header().Get(passwordCheckHeader) != "1" {
				t.Fatalf("status/header = %d/%q", res.Code, res.Header().Get(passwordCheckHeader))
			}
			if tc.want == http.StatusNoContent && (gotAuthorization != "" || gotHost != req.Host || gotOrigin != req.Header.Get("Origin")) {
				t.Fatalf("upstream headers authorization=%q host=%q origin=%q", gotAuthorization, gotHost, gotOrigin)
			}
		})
	}
}

func TestEmptyPasswordFailsClosed(t *testing.T) {
	if _, err := newPasswordHandler("", "/tmp/code-server.sock"); err == nil {
		t.Fatal("expected empty password to fail")
	}
}
