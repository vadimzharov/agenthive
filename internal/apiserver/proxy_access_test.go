package apiserver

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestMonitorProxyAccessClosesWhenAccessIsLost(t *testing.T) {
	client, peer := net.Pipe()
	defer peer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	upgraded := make(chan net.Conn, 1)
	upgraded <- client
	done := make(chan struct{})
	go func() {
		defer close(done)
		monitorProxyAccessWithCheck(ctx, upgraded, time.Millisecond, time.Second, 0, func(context.Context) (bool, error) {
			return false, nil
		})
	}()
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := peer.Read(make([]byte, 1)); err == nil {
		t.Fatal("connection remained open after access was lost")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("monitor did not stop after closing connection")
	}
}

func TestMonitorProxyAccessToleratesTemporaryErrors(t *testing.T) {
	client, peer := net.Pipe()
	defer client.Close()
	defer peer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	upgraded := make(chan net.Conn, 1)
	upgraded <- client
	var calls atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		monitorProxyAccessWithCheck(ctx, upgraded, time.Millisecond, time.Second, 0, func(context.Context) (bool, error) {
			if calls.Add(1) <= 2 {
				return false, errors.New("temporary lookup failure")
			}
			return true, nil
		})
	}()
	deadline := time.After(time.Second)
	for calls.Load() < 3 {
		select {
		case <-deadline:
			t.Fatal("access checks did not recover from temporary errors")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("monitor leaked after connection context ended")
	}
}

func TestMonitorProxyAccessClosesAfterRepeatedTemporaryErrors(t *testing.T) {
	client, peer := net.Pipe()
	defer peer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	upgraded := make(chan net.Conn, 1)
	upgraded <- client
	done := make(chan struct{})
	go func() {
		defer close(done)
		monitorProxyAccessWithCheck(ctx, upgraded, time.Millisecond, time.Second, 0, func(context.Context) (bool, error) {
			return false, errors.New("temporary lookup failure")
		})
	}()
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := peer.Read(make([]byte, 1)); err == nil {
		t.Fatal("connection remained open after repeated temporary failures")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("monitor did not stop after closing connection")
	}
}

func TestSurfaceProxyRechecksRealUpgradedConnections(t *testing.T) {
	for _, protocol := range []string{"websocket", "chat"} {
		t.Run(protocol, func(t *testing.T) {
			fixture := newOwnershipTestServer(t)
			inst := fixture.addInstance(t, "proxy-live", "bcdfghjklmnp", "local:alice")
			hash := []byte("not-used-by-this-authenticator")
			la := &LocalAuthenticator{sessionKey: hash}
			la.store.Store(&userStore{users: map[string][]byte{"alice": hash}})
			key := []byte("test-key-must-be-32-bytes-long!!")
			claims := ProxyTokenClaims{InstanceID: inst.ID, Subject: "local:alice", Part: "terminal"}
			token := mintProxyToken(key, inst.ID, claims.Subject, "", ProxyTokenLifetime, claims.Part)
			upstreamClosed := make(chan struct{}, 1)
			upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if protocol == "websocket" {
					conn, err := upgrader.Upgrade(w, r, nil)
					if err != nil {
						return
					}
					defer func() { _ = conn.Close(); upstreamClosed <- struct{}{} }()
					for {
						kind, data, err := conn.ReadMessage()
						if err != nil {
							return
						}
						if conn.WriteMessage(kind, data) != nil {
							return
						}
					}
				}
				w.Header().Set("Connection", "Upgrade")
				w.Header().Set("Upgrade", protocol)
				hijacker := w.(http.Hijacker)
				conn, rw, err := hijacker.Hijack()
				if err != nil {
					return
				}
				defer func() { _ = conn.Close(); upstreamClosed <- struct{}{} }()
				_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: " + protocol + "\r\n\r\n")
				_ = rw.Flush()
				_, _ = io.Copy(conn, rw)
			}))
			defer upstream.Close()
			upstreamURL, _ := url.Parse(upstream.URL)
			proxy := httputil.NewSingleHostReverseProxy(upstreamURL)

			s := newAuthTestServer()
			s.provisioner = fixture.Server.provisioner
			s.authMode, s.localAuth = AuthModeLocal, la
			s.proxyAccessCheckInterval, s.proxyAccessCheckTimeout = 10*time.Millisecond, time.Second
			handlerDone := make(chan struct{})
			s.routeSensitive("GET /api/instances/{id}/terminal/", owner, func(w http.ResponseWriter, r *http.Request) {
				defer close(handlerDone)
				s.serveSurfaceProxy(w, r, claims, proxy)
			})
			server := httptest.NewServer(s.Handler())
			defer server.Close()

			var readEcho func() error
			var readAfterLoss func() error
			if protocol == "websocket" {
				wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/api/instances/" + inst.ID + "/terminal/t/" + token + "/"
				conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				if err := conn.WriteMessage(websocket.TextMessage, []byte("ping")); err != nil {
					t.Fatal(err)
				}
				readEcho = func() error {
					_, data, err := conn.ReadMessage()
					if err == nil && string(data) != "ping" {
						return fmt.Errorf("echo = %q", data)
					}
					return err
				}
				readAfterLoss = func() error {
					_ = conn.SetReadDeadline(time.Now().Add(time.Second))
					_, _, err := conn.ReadMessage()
					return err
				}
			} else {
				conn, err := net.Dial("tcp", strings.TrimPrefix(server.URL, "http://"))
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				rw := bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
				_, _ = fmt.Fprintf(rw, "GET /api/instances/%s/terminal/t/%s/ HTTP/1.1\r\nHost: test\r\nConnection: Upgrade\r\nUpgrade: chat\r\n\r\n", inst.ID, token)
				if err := rw.Flush(); err != nil {
					t.Fatal(err)
				}
				response, err := http.ReadResponse(rw.Reader, nil)
				if err != nil || response.StatusCode != http.StatusSwitchingProtocols {
					t.Fatalf("upgrade response = %v, %v", response, err)
				}
				_, _ = conn.Write([]byte("ping"))
				readEcho = func() error {
					got := make([]byte, 4)
					_, err := io.ReadFull(conn, got)
					if err == nil && string(got) != "ping" {
						return fmt.Errorf("echo = %q", got)
					}
					return err
				}
				readAfterLoss = func() error {
					_ = conn.SetReadDeadline(time.Now().Add(time.Second))
					var b [1]byte
					_, err := conn.Read(b[:])
					return err
				}
			}
			if err := readEcho(); err != nil {
				t.Fatalf("bidirectional echo failed: %v", err)
			}

			la.store.Store(&userStore{})
			if err := readAfterLoss(); err == nil {
				t.Fatal("client connection remained open after access loss")
			}
			select {
			case <-handlerDone:
			case <-time.After(time.Second):
				t.Fatal("client connection did not close after access loss")
			}
			select {
			case <-upstreamClosed:
			case <-time.After(time.Second):
				t.Fatal("upstream connection did not close after access loss")
			}
			monitorsDone := make(chan struct{})
			go func() { s.proxyAccessMonitorWG.Wait(); close(monitorsDone) }()
			select {
			case <-monitorsDone:
			case <-time.After(time.Second):
				t.Fatal("proxy access monitor goroutine did not end")
			}
		})
	}
}

func TestMonitorLongSurfaceResponseChecksRevocationAndNormalEnd(t *testing.T) {
	upgraded := make(chan struct{})
	done := make(chan struct{})
	checks := 0
	cancel := make(chan bool, 1)
	go func() {
		cancel <- monitorLongSurfaceResponse(context.Background(), done, upgraded, time.Millisecond, time.Second, time.Second, func(context.Context) (bool, error) {
			checks++
			return false, nil
		})
	}()
	select {
	case shouldCancel := <-cancel:
		if !shouldCancel || checks != 1 {
			t.Fatalf("cancel = %v, checks = %d", shouldCancel, checks)
		}
	case <-time.After(time.Second):
		t.Fatal("revocation was not checked")
	}

	done = make(chan struct{})
	close(done)
	if monitorLongSurfaceResponse(context.Background(), done, upgraded, time.Millisecond, time.Second, time.Second, func(context.Context) (bool, error) {
		t.Fatal("completed response was checked")
		return false, nil
	}) {
		t.Fatal("completed response requested cancellation")
	}
}

func TestMonitorLongSurfaceResponseEnforcesLifetime(t *testing.T) {
	if !monitorLongSurfaceResponse(context.Background(), make(chan struct{}), make(chan struct{}), time.Hour, time.Second, time.Millisecond, func(context.Context) (bool, error) {
		return true, nil
	}) {
		t.Fatal("lifetime expiry did not cancel response")
	}
}

func TestServeSurfaceProxyChecksStreamingResponses(t *testing.T) {
	for _, tc := range []struct {
		name          string
		lifetime      time.Duration
		allowed       bool
		waitForCancel bool
	}{
		{name: "revoked", allowed: false, waitForCancel: true},
		{name: "deleted", allowed: false, waitForCancel: true},
		{name: "twelve hour limit", lifetime: 20 * time.Millisecond, allowed: true, waitForCancel: true},
		{name: "normal end", allowed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: open\n\n")
				w.(http.Flusher).Flush()
				if tc.waitForCancel {
					<-r.Context().Done()
				}
			}))
			defer upstream.Close()
			base, _ := url.Parse(upstream.URL)
			proxy := httputil.NewSingleHostReverseProxy(base)
			server := &Server{proxyAccessCheckInterval: 5 * time.Millisecond, proxyAccessCheckTimeout: time.Second}
			recorder := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "http://surface.example/events", nil)
			checks := atomic.Int32{}
			server.serveSurfaceProxyWithLifetime(recorder, req, proxy, tc.lifetime, func(context.Context) (bool, error) {
				checks.Add(1)
				return tc.allowed, nil
			}, nil)
			server.proxyAccessMonitorWG.Wait()
			if !strings.Contains(recorder.Body.String(), "data: open") {
				t.Fatalf("stream response = %q", recorder.Body.String())
			}
			if tc.name == "normal end" && checks.Load() != 0 {
				t.Fatalf("completed response was checked %d times", checks.Load())
			}
			if tc.waitForCancel && checks.Load() == 0 {
				t.Fatal("long-lived response was not checked")
			}
		})
	}
}
