package egressproxy

import (
	"encoding/json"
	"io"
	"net"
	"sync/atomic"
	"time"
)

type logEntry struct {
	Time          string  `json:"time"`
	Event         string  `json:"event"`
	Conn          uint64  `json:"conn"`
	Agent         string  `json:"agent"`
	Part          string  `json:"part"`
	Method        string  `json:"method"`
	Host          string  `json:"host"`
	Port          uint16  `json:"port"`
	Address       string  `json:"address"`
	Result        string  `json:"result"`
	Reason        string  `json:"reason"`
	SentBytes     int64   `json:"sentBytes"`
	ReceivedBytes int64   `json:"receivedBytes"`
	Seconds       float64 `json:"seconds"`
}

type eventLogger struct{ out io.Writer }

func (l *eventLogger) write(e logEntry) {
	if l == nil || l.out == nil {
		return
	}
	e.Time = time.Now().UTC().Format(time.RFC3339Nano)
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	logWriteMu.Lock()
	_, _ = l.out.Write(append(b, '\n'))
	logWriteMu.Unlock()
}

type byteConn struct {
	net.Conn
	sent, received atomic.Int64
}

func (c *byteConn) CloseWrite() error {
	if v, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return v.CloseWrite()
	}
	return c.Conn.Close()
}
func (c *byteConn) CloseRead() error {
	if v, ok := c.Conn.(interface{ CloseRead() error }); ok {
		return v.CloseRead()
	}
	return c.Conn.Close()
}

func (c *byteConn) Write(b []byte) (int, error) {
	n, e := c.Conn.Write(b)
	c.sent.Add(int64(n))
	return n, e
}
func (c *byteConn) Read(b []byte) (int, error) {
	n, e := c.Conn.Read(b)
	c.received.Add(int64(n))
	return n, e
}

type countReader struct {
	io.Reader
	n *int64
}

func (c countReader) Read(b []byte) (int, error) {
	n, e := c.Reader.Read(b)
	*c.n += int64(n)
	return n, e
}

type countWriter struct {
	io.Writer
	n *int64
}

func (c countWriter) Write(b []byte) (int, error) {
	n, e := c.Writer.Write(b)
	*c.n += int64(n)
	return n, e
}
