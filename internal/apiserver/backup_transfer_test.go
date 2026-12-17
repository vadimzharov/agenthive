package apiserver

import (
	"bytes"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBackupTransferIsOneUseAndTokenProtected(t *testing.T) {
	store := newBackupTransferStore()
	transfer, err := store.issue()
	if err != nil {
		t.Fatal(err)
	}
	if len(transfer.Token()) != 64 || len(transfer.ID()) != 32 {
		t.Fatalf("token %d hex digits, id %d", len(transfer.Token()), len(transfer.ID()))
	}
	if err := store.accept(transfer.ID(), "wrong", strings.NewReader("ignored")); err != errBackupTransferUnauthorized {
		t.Fatalf("wrong token error = %v", err)
	}
	if err := store.accept(transfer.ID(), strings.Repeat("0", 64), strings.NewReader("ignored")); err != errBackupTransferUnauthorized {
		t.Fatalf("other token error = %v", err)
	}
	select {
	case <-transfer.Connected():
		t.Fatal("a refused upload marked the transfer connected")
	default:
	}
	done := make(chan error, 1)
	go func() { done <- store.accept(transfer.ID(), transfer.Token(), strings.NewReader("archive")) }()
	<-transfer.Connected()
	data, err := io.ReadAll(transfer.Reader())
	if err != nil || string(data) != "archive" {
		t.Fatalf("read = %q, %v", data, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := store.accept(transfer.ID(), transfer.Token(), strings.NewReader("replay")); err != errBackupTransferNotFound {
		t.Fatalf("reused token error = %v", err)
	}
}

func TestBackupTransferRefusedAfterInvalidate(t *testing.T) {
	store := newBackupTransferStore()
	transfer, err := store.issue()
	if err != nil {
		t.Fatal(err)
	}
	transfer.Invalidate()
	if err := store.accept(transfer.ID(), transfer.Token(), strings.NewReader("late")); err != errBackupTransferNotFound {
		t.Fatalf("late upload error = %v", err)
	}
	if _, err := transfer.Reader().Read(make([]byte, 1)); err == nil {
		t.Fatal("reader still open after Invalidate")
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

// TestBackupTransferUploadOverTLS stands in for the helper pod's curl: an
// upload over HTTPS with the token reaches the backup's reader, and a
// second or forged one is refused.
func TestBackupTransferUploadOverTLS(t *testing.T) {
	s := &Server{backupTransfers: newBackupTransferStore(), mux: http.NewServeMux()}
	server := httptest.NewTLSServer(s.InternalTLSHandler())
	defer server.Close()
	client := server.Client()
	client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // test server

	transfer, err := s.backupTransfers.issue()
	if err != nil {
		t.Fatal(err)
	}
	put := func(token string, body io.Reader) int {
		req, _ := http.NewRequest(http.MethodPut, server.URL+"/internal/transfers/"+transfer.ID(), body)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := put(strings.Repeat("ab", 32), strings.NewReader("forged")); code != http.StatusUnauthorized {
		t.Fatalf("forged upload status = %d", code)
	}
	payload := bytes.Repeat([]byte("volume data "), 100000)
	got := make(chan []byte, 1)
	go func() {
		data, _ := io.ReadAll(transfer.Reader())
		got <- data
	}()
	if code := put(transfer.Token(), bytes.NewReader(payload)); code != http.StatusCreated {
		t.Fatalf("upload status = %d", code)
	}
	select {
	case data := <-got:
		if !bytes.Equal(data, payload) {
			t.Fatalf("received %d bytes, want %d", len(data), len(payload))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("upload never reached the reader")
	}
	if code := put(transfer.Token(), strings.NewReader("again")); code != http.StatusNotFound {
		t.Fatalf("second upload status = %d", code)
	}
}

func TestLoggedPathHidesTransferID(t *testing.T) {
	if got := loggedPath("/internal/transfers/0123456789abcdef"); got != "/internal/transfers/<id>" {
		t.Fatalf("loggedPath = %q", got)
	}
}
