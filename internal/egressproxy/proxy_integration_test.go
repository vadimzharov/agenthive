package egressproxy

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func testProxyTo(t *testing.T, addr string) *httptest.Server {
	t.Helper()
	p := &Proxy{LogWriter: io.Discard, Registry: testRegistry(), Dialer: Dialer{dialIP: func(ctx context.Context, _ netip.Addr, _ uint16) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	}}}
	s := httptest.NewUnstartedServer(p.Handler())
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.Listener = NewSourceLimitListener(listener, 1100)
	s.Start()
	t.Cleanup(s.Close)
	return s
}

func TestProxySocketsStreamingWebSocketAndLargeTransfer(t *testing.T) {
	upgrader := websocket.Upgrader{}
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws" {
			c, err := upgrader.Upgrade(w, r, nil)
			if err == nil {
				defer c.Close()
				for {
					mt, b, e := c.ReadMessage()
					if e != nil {
						return
					}
					if c.WriteMessage(mt, b) != nil {
						return
					}
				}
			}
			return
		}
		if r.URL.Path == "/stream" {
			w.Header().Set("Content-Type", "application/octet-stream")
			for i := 0; i < 10; i++ {
				_, _ = w.Write([]byte(strings.Repeat("s", 1024)))
				w.(http.Flusher).Flush()
				time.Sleep(time.Millisecond)
			}
			return
		}
		if r.URL.Path == "/large" {
			_, _ = io.CopyN(w, repeatedByte('x'), 100<<20)
			return
		}
		w.WriteHeader(200)
	}))
	defer origin.Close()
	proxy := testProxyTo(t, strings.TrimPrefix(origin.URL, "http://"))
	client := &http.Client{Transport: &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return url.Parse(proxy.URL) }, DisableCompression: true}}
	resp, err := client.Get("http://example.com/stream")
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || len(data) != 10*1024 {
		t.Fatalf("stream size=%d err=%v", len(data), err)
	}
	resp, err = client.Get("http://example.com/large")
	if err != nil {
		t.Fatal(err)
	}
	n, err := io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if err != nil || n != 100<<20 {
		t.Fatalf("large transfer=%d err=%v", n, err)
	}

	proxyAddr := strings.TrimPrefix(proxy.URL, "http://")
	conn, err := net.Dial("tcp", proxyAddr)
	if err != nil {
		t.Fatal(err)
	}
	_, err = fmt.Fprint(conn, "CONNECT example.com:80 HTTP/1.1\r\nHost: example.com:80\r\n\r\n")
	if err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	status, err := br.ReadString('\n')
	if err != nil || !strings.Contains(status, "200") {
		t.Fatalf("CONNECT: %q %v", status, err)
	}
	for {
		line, e := br.ReadString('\n')
		if e != nil {
			t.Fatal(e)
		}
		if line == "\r\n" {
			break
		}
	}
	wsURL, _ := url.Parse("ws://example.com/ws")
	ws, _, err := websocket.NewClient(conn, wsURL, nil, 1024, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.WriteMessage(websocket.TextMessage, []byte("socket-test")); err != nil {
		t.Fatal(err)
	}
	_, message, err := ws.ReadMessage()
	if err != nil || string(message) != "socket-test" {
		t.Fatalf("websocket echo=%q err=%v", message, err)
	}
	_ = ws.Close()
	_ = br
}

type repeatedByte byte

func (b repeatedByte) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(b)
	}
	return len(p), nil
}

func TestProxyAcceptsTwoHundredParallelTunnels(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			c, e := listener.Accept()
			if e != nil {
				return
			}
			go func() { _, _ = io.Copy(io.Discard, c); _ = c.Close() }()
		}
	}()
	proxy := testProxyTo(t, listener.Addr().String())
	proxyAddr := strings.TrimPrefix(proxy.URL, "http://")
	const count = 200
	clients := make([]net.Conn, count)
	for i := range clients {
		c, e := net.DialTimeout("tcp", proxyAddr, 3*time.Second)
		if e != nil {
			t.Fatalf("dial %d: %v", i, e)
		}
		clients[i] = c
		_, _ = fmt.Fprint(c, "CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\n\r\n")
		line, e := bufio.NewReader(c).ReadString('\n')
		if e != nil || !strings.Contains(line, "200") {
			t.Fatalf("tunnel %d: %q %v", i, line, e)
		}
	}
	for _, c := range clients {
		_ = c.Close()
	}
}

func TestHTTPSThroughConnect(t *testing.T) {
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "secure reply") }))
	defer origin.Close()
	proxy := testProxyTo(t, strings.TrimPrefix(origin.URL, "https://"))
	conn, err := net.Dial("tcp", strings.TrimPrefix(proxy.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = fmt.Fprint(conn, "CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\n\r\n")
	br := bufio.NewReader(conn)
	line, err := br.ReadString('\n')
	if err != nil || !strings.Contains(line, "200") {
		t.Fatalf("CONNECT: %q %v", line, err)
	}
	for {
		h, e := br.ReadString('\n')
		if e != nil {
			t.Fatal(e)
		}
		if h == "\r\n" {
			break
		}
	}
	tlsConn := tls.Client(conn, &tls.Config{InsecureSkipVerify: true, ServerName: "example.com"})
	if err := tlsConn.Handshake(); err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(tlsConn, "GET / HTTP/1.1\r\nHost: example.com\r\nConnection: close\r\n\r\n")
	resp, err := http.ReadResponse(bufio.NewReader(tlsConn), nil)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || string(body) != "secure reply" {
		t.Fatalf("HTTPS body=%q err=%v", body, err)
	}
}

func TestWaitTunnelsClosesHijackedTunnelAtDeadline(t *testing.T) {
	origin, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer origin.Close()
	go func() {
		for {
			c, e := origin.Accept()
			if e != nil {
				return
			}
			go func() { _, _ = io.Copy(io.Discard, c); _ = c.Close() }()
		}
	}()
	p := &Proxy{LogWriter: io.Discard, Registry: testRegistry(), Dialer: Dialer{dialIP: func(ctx context.Context, _ netip.Addr, _ uint16) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", origin.Addr().String())
	}}}
	srv := httptest.NewUnstartedServer(p.Handler())
	limitedListener, listenErr := net.Listen("tcp", "127.0.0.1:0")
	if listenErr != nil {
		t.Fatal(listenErr)
	}
	srv.Listener = NewSourceLimitListener(limitedListener, 1100)
	srv.Start()
	defer srv.Close()
	client, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	_, _ = fmt.Fprint(client, "CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\n\r\n")
	reader := bufio.NewReader(client)
	line, err := reader.ReadString('\n')
	if err != nil || !strings.Contains(line, "200") {
		t.Fatalf("CONNECT %q %v", line, err)
	}
	for {
		line, err = reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "\r\n" {
			break
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	p.WaitTunnels(ctx)
	_ = client.SetDeadline(time.Now().Add(time.Second))
	if _, err := client.Read(make([]byte, 1)); err == nil {
		t.Fatal("hijacked tunnel remained open after drain deadline")
	}
}
