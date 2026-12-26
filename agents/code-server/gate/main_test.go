package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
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
	var gotAuthorization, gotHost, gotOrigin, gotForwardedHost, gotForwardedProto, gotCookie string
	socket := socketServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuthorization = r.Header.Get("Authorization")
		gotHost = r.Host
		gotOrigin = r.Header.Get("Origin")
		gotForwardedHost = r.Header.Get("X-Forwarded-Host")
		gotForwardedProto = r.Header.Get("X-Forwarded-Proto")
		gotCookie = r.Header.Get("Cookie")
		w.Header().Set(passwordCheckHeader, "0")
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
			req.Header.Set("X-Forwarded-Host", "proxy.example")
			req.Header.Set("X-Forwarded-Proto", "https")
			req.Header.Set("Cookie", "session=upstream")
			if tc.user != "" || tc.password != "" {
				req.SetBasicAuth(tc.user, tc.password)
			}
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			if res.Code != tc.want || res.Header().Get(passwordCheckHeader) != "1" {
				t.Fatalf("status/header = %d/%q", res.Code, res.Header().Get(passwordCheckHeader))
			}
			if values := res.Header().Values(passwordCheckHeader); len(values) != 1 {
				t.Fatalf("gate marker values = %#v", values)
			}
			if tc.want == http.StatusNoContent && (gotAuthorization != "" || gotHost != req.Host || gotOrigin != req.Header.Get("Origin") || gotForwardedHost != "proxy.example" || gotForwardedProto != "https" || gotCookie != "session=upstream") {
				t.Fatalf("upstream headers authorization=%q host=%q origin=%q forwarded=%q/%q cookie=%q", gotAuthorization, gotHost, gotOrigin, gotForwardedHost, gotForwardedProto, gotCookie)
			}
		})
	}
}

func TestEmptyPasswordFailsClosed(t *testing.T) {
	if _, err := newPasswordHandler("", "/tmp/code-server.sock"); err == nil {
		t.Fatal("expected empty password to fail")
	}
}

func TestChildArgumentsAndEnvironment(t *testing.T) {
	got := childArgs([]string{"--bind-addr", "0.0.0.0:8080", "--user-data-dir", "/home/coder"}, "/private/server.sock")
	want := []string{"--user-data-dir", "/home/coder", "--auth", "none", "--socket", "/private/server.sock", "--socket-mode", "600"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("child args = %#v, want %#v", got, want)
	}
	env := childEnvironment([]string{"PATH=/bin", "PASSWORD=secret", "HASHED_PASSWORD=hash", "AGENTHIVE_CODE_SERVER_SOCKET=/tmp/sock", "HOME=/home/coder"})
	if !reflect.DeepEqual(env, []string{"PATH=/bin", "HOME=/home/coder"}) {
		t.Fatalf("child environment = %#v", env)
	}
}

func TestProcessExitCode(t *testing.T) {
	if got := processCode(nil); got != 0 {
		t.Fatalf("success exit code = %d", got)
	}
	cmd := exec.Command("sh", "-c", "exit 7")
	err := cmd.Run()
	if got := processCode(err); got != 7 {
		t.Fatalf("child exit code = %d, want 7", got)
	}
}

func TestStreamingResponseFlushesImmediately(t *testing.T) {
	release := make(chan struct{})
	socket := socketServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "first\n")
		w.(http.Flusher).Flush()
		<-release
		_, _ = io.WriteString(w, "second\n")
	}))
	handler, err := newPasswordHandler("secret", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	defer close(release)
	req, _ := http.NewRequest(http.MethodGet, server.URL, nil)
	req.SetBasicAuth("any", "secret")
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.Header.Get(passwordCheckHeader) != "1" {
		t.Fatal("streaming response lacks gate header")
	}
	line, err := bufio.NewReader(response.Body).ReadString('\n')
	if err != nil || line != "first\n" {
		t.Fatalf("first streamed chunk = %q, %v", line, err)
	}
}

func TestWebSocketUpgradePassesThrough(t *testing.T) {
	seen := make(chan string, 1)
	socket := socketServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- fmt.Sprintf("%s|%s|%s|%s", r.Host, r.Header.Get("Origin"), r.Header.Get("Authorization"), r.Header.Get("Upgrade"))
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		_ = rw.Flush()
		_, _ = io.Copy(conn, conn)
	}))
	handler, err := newPasswordHandler("secret", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	conn, err := net.Dial("tcp", strings.TrimPrefix(server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = fmt.Fprintf(conn, "GET /socket HTTP/1.1\r\nHost: public.example\r\nOrigin: https://public.example\r\nAuthorization: Basic YW55OnNlY3JldA==\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	reader := bufio.NewReader(conn)
	status, err := reader.ReadString('\n')
	if err != nil || !strings.Contains(status, "101") {
		t.Fatalf("upgrade status = %q, %v", status, err)
	}
	markers := 0
	for {
		line, err := reader.ReadString('\n')
		if strings.EqualFold(strings.SplitN(line, ":", 2)[0], passwordCheckHeader) {
			markers++
			if strings.TrimSpace(strings.SplitN(line, ":", 2)[1]) != "1" {
				t.Fatalf("websocket marker = %q", line)
			}
		}
		if err != nil || line == "\r\n" {
			break
		}
	}
	if markers != 1 {
		t.Fatalf("websocket marker count = %d", markers)
	}
	_, _ = io.WriteString(conn, "ping")
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	got := make([]byte, 4)
	if _, err := io.ReadFull(reader, got); err != nil || string(got) != "ping" {
		t.Fatalf("websocket payload = %q, %v", got, err)
	}
	if request := <-seen; request != "public.example|https://public.example||websocket" {
		t.Fatalf("upstream upgrade headers = %q", request)
	}
}

func TestStartupSignalIsObserved(t *testing.T) {
	signals := make(chan os.Signal, 1)
	signals <- syscall.SIGTERM
	ready, childErr, sig := waitForSocket(filepath.Join(t.TempDir(), "not-ready.sock"), make(chan error), signals)
	if ready || childErr != nil || sig != syscall.SIGTERM {
		t.Fatalf("startup wait = %v, %v, %v", ready, childErr, sig)
	}
}

func TestTerminationSignalReachesChild(t *testing.T) {
	child := exec.Command("sh", "-c", `trap 'exit 0' TERM; while :; do sleep 0.1; done`)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	if err := forwardSignal(child.Process, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		var exitErr *exec.ExitError
		if err != nil && (!errors.As(err, &exitErr) || !exitErr.Sys().(syscall.WaitStatus).Signaled() || exitErr.Sys().(syscall.WaitStatus).Signal() != syscall.SIGTERM) {
			t.Fatalf("child exit after SIGTERM: %v", err)
		}
	case <-time.After(3 * time.Second):
		_ = child.Process.Kill()
		t.Fatal("child did not exit after SIGTERM")
	}
}
