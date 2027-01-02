package egressproxy

import (
	"io"
	"net"
	"testing"
	"time"
)

func TestSourceLimitListenerClosesExcessConnection(t *testing.T) {
	base, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	limited := NewSourceLimitListener(base, 1)
	accepted := make(chan net.Conn, 1)
	go func() {
		c, e := limited.Accept()
		if e == nil {
			accepted <- c
		}
	}()
	first, err := net.Dial("tcp", base.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	server := <-accepted
	defer server.Close()
	second, err := net.Dial("tcp", base.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	_ = second.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := io.Copy(io.Discard, second); err == nil {
		t.Fatal("excess connection remained open")
	}
}
