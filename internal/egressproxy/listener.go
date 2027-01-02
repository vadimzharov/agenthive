package egressproxy

import (
	"net"
	"net/netip"
	"strings"
	"sync"
)

// SourceLimitListener limits accepted TCP connections per source address.
type SourceLimitListener struct {
	net.Listener
	limit  int
	mu     sync.Mutex
	counts map[netip.Addr]int
}

func NewSourceLimitListener(listener net.Listener, limit int) *SourceLimitListener {
	return &SourceLimitListener{Listener: listener, limit: limit, counts: map[netip.Addr]int{}}
}

func (l *SourceLimitListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		host, _, splitErr := net.SplitHostPort(conn.RemoteAddr().String())
		ip, parseErr := netip.ParseAddr(strings.Trim(host, "[]"))
		if splitErr != nil || parseErr != nil {
			_ = conn.Close()
			continue
		}
		ip = ip.Unmap()
		l.mu.Lock()
		if l.limit > 0 && l.counts[ip] >= l.limit {
			l.mu.Unlock()
			_ = conn.Close()
			continue
		}
		l.counts[ip]++
		l.mu.Unlock()
		return &limitedConn{Conn: conn, release: func() {
			l.mu.Lock()
			l.counts[ip]--
			if l.counts[ip] == 0 {
				delete(l.counts, ip)
			}
			l.mu.Unlock()
		}}, nil
	}
}

type limitedConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *limitedConn) CloseWrite() error {
	if v, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return v.CloseWrite()
	}
	return c.Conn.Close()
}
func (c *limitedConn) CloseRead() error {
	if v, ok := c.Conn.(interface{ CloseRead() error }); ok {
		return v.CloseRead()
	}
	return c.Conn.Close()
}

func (c *limitedConn) Close() error { err := c.Conn.Close(); c.once.Do(c.release); return err }
