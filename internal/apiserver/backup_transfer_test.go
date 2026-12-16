package apiserver

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBackupTransferIsOneUseAndTokenProtected(t *testing.T) {
	store := newBackupTransferStore()
	token, reader, err := store.issue("transfer-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.accept("transfer-1", "wrong", strings.NewReader("ignored")); err != errBackupTransferUnauthorized {
		t.Fatalf("wrong token error = %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- store.accept("transfer-1", token, strings.NewReader("archive")) }()
	data, err := io.ReadAll(reader)
	if err != nil || string(data) != "archive" {
		t.Fatalf("read = %q, %v", data, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := store.accept("transfer-1", token, strings.NewReader("replay")); err != errBackupTransferNotFound {
		t.Fatalf("reused token error = %v", err)
	}
}

func TestInternalTransferRouteOnlyOnTLSHandler(t *testing.T) {
	s := &Server{backupTransfers: newBackupTransferStore(), mux: http.NewServeMux()}
	for name, handler := range map[string]http.Handler{"public": s.Handler(), "internal TLS": s.InternalTLSHandler()} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPut, "/internal/transfers/unknown", strings.NewReader("x"))
		handler.ServeHTTP(recorder, request)
		want := http.StatusNotFound
		if name == "internal TLS" {
			want = http.StatusUnauthorized
		}
		if recorder.Code != want {
			t.Errorf("%s status = %d, want %d", name, recorder.Code, want)
		}
	}
}
