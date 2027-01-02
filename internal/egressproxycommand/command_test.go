package egressproxycommand

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/egressproxy"
)

func tunnelFixture(t *testing.T) (*http.Server, net.Listener, net.Conn) {
	t.Helper()
	origin, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { origin.Close() })
	go func() {
		for {
			c, e := origin.Accept()
			if e != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
	px := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up, e := net.Dial("tcp", origin.Addr().String())
		if e != nil {
			http.Error(w, "dial", 502)
			return
		}
		client, rw, e := w.(http.Hijacker).Hijack()
		if e != nil {
			up.Close()
			return
		}
		_, _ = rw.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
		_ = rw.Flush()
		go func() {
			_, _ = io.Copy(up, rw.Reader)
			if c, ok := up.(interface{ CloseWrite() error }); ok {
				_ = c.CloseWrite()
			}
		}()
		_, _ = io.Copy(client, up)
		_ = client.Close()
		_ = up.Close()
	})
	srv := &http.Server{Handler: px}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fmt.Fprint(client, "CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\n\r\n")
	br := bufio.NewReader(client)
	line, err := br.ReadString('\n')
	if err != nil || !strings.Contains(line, "200") {
		t.Fatalf("CONNECT response %q %v", line, err)
	}
	for {
		line, err = br.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "\r\n" {
			break
		}
	}
	return srv, ln, client
}

func TestDrainKeepsTunnelOpenUntilClientFinishes(t *testing.T) {
	srv, _, client := tunnelFixture(t)
	defer client.Close()
	registry := egressproxy.NewRegistry()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = drainServers(ctx, srv, nil, registry, 20*time.Millisecond, time.Second, func(context.Context) {})
		close(done)
	}()
	cancel()
	time.Sleep(50 * time.Millisecond)
	_ = client.SetDeadline(time.Now().Add(time.Second))
	_, _ = client.Write([]byte("still-open"))
	b := make([]byte, 10)
	if _, err := io.ReadFull(client, b); err != nil || string(b) != "still-open" {
		t.Fatalf("tunnel during drain: %q %v", b, err)
	}
	_ = client.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("drain did not finish")
	}
}

func TestDrainCutsTunnelAtConfiguredLimit(t *testing.T) {
	srv, _, client := tunnelFixture(t)
	defer client.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = drainServers(ctx, srv, nil, egressproxy.NewRegistry(), 20*time.Millisecond, 50*time.Millisecond, func(wait context.Context) { <-wait.Done(); _ = client.Close() })
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("drain exceeded its limit")
	}
	_ = client.SetDeadline(time.Now().Add(time.Second))
	_, err := client.Write([]byte("closed"))
	if err == nil {
		b := make([]byte, 8)
		_, err = io.ReadFull(client, b)
	}
	if err == nil {
		t.Fatal("tunnel survived configured drain limit")
	}
}
