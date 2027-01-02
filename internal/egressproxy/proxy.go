package egressproxy

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Proxy handles HTTP forward requests and CONNECT tunnels.
type Proxy struct {
	Dialer        Dialer
	ClusterDomain string
	Registry      *Registry
}

type sourceIPKey struct{}

func (p *Proxy) Handler() http.Handler {
	transport := &http.Transport{
		Proxy:              nil,
		DisableCompression: true,
		ForceAttemptHTTP2:  false,
		DisableKeepAlives:  true,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			target, err := ParseTarget(address, p.ClusterDomain)
			if err != nil {
				return nil, err
			}
			conn, _, err := p.Dialer.Connect(ctx, target)
			if err == nil && p.Registry != nil {
				ip, _ := ctx.Value(sourceIPKey{}).(netip.Addr)
				_, release, trackErr := p.Registry.Track(ip, conn)
				if trackErr != nil {
					_ = conn.Close()
					return nil, trackErr
				}
				conn = &releaseConn{Conn: conn, release: release}
			}
			return conn, err
		},
	}
	reverse := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme = "http"
			r.Out.Host = r.In.URL.Host
			for name := range r.Out.Header {
				if strings.EqualFold(name, "Via") || strings.HasPrefix(strings.ToLower(name), "proxy-") || strings.HasPrefix(strings.ToLower(name), "x-forwarded-") {
					r.Out.Header.Del(name)
				}
			}
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) { writeProxyError(w, err) },
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 1 {
			writeLine(w, http.StatusBadRequest, "use HTTP/1.1")
			return
		}
		if p.Registry != nil {
			host, _, err := net.SplitHostPort(r.RemoteAddr)
			ip, parseErr := netip.ParseAddr(strings.Trim(host, "[]"))
			if err != nil || parseErr != nil {
				writeLine(w, http.StatusForbidden, "source address is not a known agent pod; retry after the pod registers")
				return
			}
			if _, err := p.Registry.Identify(r.Context(), ip); err != nil {
				writeProxyError(w, err)
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), sourceIPKey{}, ip))
		}
		if r.Method == http.MethodConnect {
			p.connect(w, r)
			return
		}
		if r.URL == nil || !r.URL.IsAbs() || r.URL.Host == "" {
			writeLine(w, http.StatusBadRequest, "send an absolute http:// URL or use CONNECT")
			return
		}
		if r.URL.Scheme == "https" {
			writeLine(w, http.StatusBadRequest, "use CONNECT for HTTPS")
			return
		}
		if r.URL.Scheme != "http" {
			writeLine(w, http.StatusBadRequest, "only http:// URLs and CONNECT are supported")
			return
		}
		if _, err := parseURLTarget(r.URL, p.ClusterDomain); err != nil {
			writeProxyError(w, err)
			return
		}
		reverse.ServeHTTP(w, r)
	})
}

func parseURLTarget(u *url.URL, domain string) (Target, error) {
	host := u.Host
	if !strings.Contains(host, ":") {
		host = net.JoinHostPort(host, "80")
	}
	return ParseTarget(host, domain)
}

func (p *Proxy) connect(w http.ResponseWriter, r *http.Request) {
	target, err := ParseTarget(r.Host, p.ClusterDomain)
	if err != nil {
		writeProxyError(w, err)
		return
	}
	remote, _, err := p.Dialer.Connect(r.Context(), target)
	if err != nil {
		writeProxyError(w, err)
		return
	}
	if p.Registry != nil {
		ip, _ := r.Context().Value(sourceIPKey{}).(netip.Addr)
		_, release, trackErr := p.Registry.Track(ip, remote)
		if trackErr != nil {
			remote.Close()
			writeProxyError(w, trackErr)
			return
		}
		defer release()
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		remote.Close()
		writeLine(w, http.StatusInternalServerError, "CONNECT is unavailable")
		return
	}
	client, rw, err := hijacker.Hijack()
	if err != nil {
		remote.Close()
		return
	}
	_, _ = rw.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
	if err = rw.Flush(); err != nil {
		client.Close()
		remote.Close()
		return
	}
	defer client.Close()
	defer remote.Close()
	client = &idleConn{Conn: client}
	remote = &idleConn{Conn: remote}
	copyTunnel(remote, rw.Reader, client, true)
}

type idleConn struct {
	net.Conn
	mu sync.Mutex
}

type releaseConn struct {
	net.Conn
	release func()
}

func (c *releaseConn) Close() error { err := c.Conn.Close(); c.release(); return err }

func (c *idleConn) touch() { c.mu.Lock(); _ = c.SetDeadline(time.Now().Add(time.Hour)); c.mu.Unlock() }
func (c *idleConn) Read(b []byte) (int, error) {
	n, e := c.Conn.Read(b)
	if n > 0 {
		c.touch()
	}
	return n, e
}
func (c *idleConn) Write(b []byte) (int, error) {
	n, e := c.Conn.Write(b)
	if n > 0 {
		c.touch()
	}
	return n, e
}

func copyTunnel(remote net.Conn, buffered *bufio.Reader, client net.Conn, clientIsBuffered bool) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if clientIsBuffered {
			_, _ = io.Copy(remote, buffered)
		} else {
			_, _ = io.Copy(remote, client)
		}
		if c, ok := remote.(interface{ CloseWrite() error }); ok {
			_ = c.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(client, remote)
		if c, ok := client.(interface{ CloseWrite() error }); ok {
			_ = c.CloseWrite()
		}
	}()
	wg.Wait()
}

func writeProxyError(w http.ResponseWriter, err error) {
	status, message := http.StatusBadGateway, "destination connection failed; check the host and try again"
	var ae *AddressError
	switch {
	case errors.As(err, &ae):
		status, message = http.StatusForbidden, ae.Error()
	case errors.Is(err, context.DeadlineExceeded):
		status, message = http.StatusGatewayTimeout, "destination timed out; try again"
	case errors.Is(err, ErrTooManyConnections):
		status, message = http.StatusServiceUnavailable, "proxy connection limit reached; try again later"
	}
	writeLine(w, status, message)
}

var ErrTooManyConnections = errors.New("proxy connection limit reached")

func writeLine(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Connection", "close")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, "%s\n", message)
}

func targetPort(port string) int { n, _ := strconv.Atoi(port); return n }
