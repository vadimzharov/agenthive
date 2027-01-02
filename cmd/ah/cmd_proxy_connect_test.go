package main

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"strings"
	"testing"
)

func TestNoProxyMatch(t *testing.T) {
	cases := []struct {
		host, list string
		want       bool
	}{
		{"service.local", "service.local", true},
		{"api.example.org", ".example.org", true},
		{"example.org", ".example.org", true},
		{"notexample.org", ".example.org", false},
		{"192.0.2.10", "192.0.2.10", true},
		{"192.0.2.11", "192.0.2.10", false},
		{"api.example.org", "example.org", false},
	}
	for _, tc := range cases {
		if got := noProxyMatch(tc.host, tc.list, ""); got != tc.want {
			t.Errorf("noProxyMatch(%q, %q) = %v, want %v", tc.host, tc.list, got, tc.want)
		}
	}
}

func TestProxyConnectRefusalPrintsSingleLine(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close()
		reader := bufio.NewReader(conn)
		_, _ = reader.ReadString('\n')
		for {
			line, _ := reader.ReadString('\n')
			if line == "\r\n" || line == "\n" {
				break
			}
		}
		_, _ = conn.Write([]byte("HTTP/1.1 403 Forbidden\r\nContent-Length: 10\r\n\r\nblocked!!!"))
	}()
	var stderr bytes.Buffer
	_, _, err = connectThroughProxy(t.Context(), "http://"+listener.Addr().String(), "example.org:443", &stderr)
	if _, ok := err.(errProxyRefused); !ok {
		t.Fatalf("expected refusal error, got %v", err)
	}
	if got := stderr.String(); got != "blocked!!!\n" {
		t.Fatalf("stderr = %q", got)
	}
}

func TestProxyConnectTunnelHalfClosesBothDirections(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close()
		reader := bufio.NewReader(conn)
		_, _ = reader.ReadString('\n')
		for {
			line, _ := reader.ReadString('\n')
			if line == "\r\n" || line == "\n" {
				break
			}
		}
		_, _ = conn.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
		payload, _ := io.ReadAll(reader)
		_, _ = conn.Write(append([]byte("ack:"), payload...))
	}()
	conn, reader, err := connectThroughProxy(t.Context(), "http://"+listener.Addr().String(), "example.org:443", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var output bytes.Buffer
	if code := tunnel(strings.NewReader("stream-data"), &output, conn, reader); code != 0 {
		t.Fatalf("tunnel exit = %d", code)
	}
	if got := output.String(); got != "ack:stream-data" {
		t.Fatalf("tunnel output = %q", got)
	}
}

func TestProxyConnectDirectWhenProxyMissingOrNoProxyMatches(t *testing.T) {
	for _, tc := range []struct {
		name    string
		proxy   string
		noProxy string
	}{
		{name: "proxy missing"},
		{name: "NO_PROXY", proxy: "not a proxy URL", noProxy: "127.0.0.1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			go func() {
				conn, acceptErr := listener.Accept()
				if acceptErr != nil {
					return
				}
				defer conn.Close()
				_, _ = io.Copy(io.Discard, conn)
				_, _ = conn.Write([]byte("direct-ok"))
			}()
			t.Setenv("HTTPS_PROXY", tc.proxy)
			t.Setenv("https_proxy", "")
			t.Setenv("NO_PROXY", tc.noProxy)
			t.Setenv("no_proxy", "")
			host, port, err := net.SplitHostPort(listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			if code := cmdProxyConnect([]string{host, port}, strings.NewReader(""), &stdout, &stderr); code != 0 {
				t.Fatalf("exit %d, stderr %q", code, stderr.String())
			}
			if got := stdout.String(); got != "direct-ok" {
				t.Fatalf("stdout = %q", got)
			}
		})
	}
}
