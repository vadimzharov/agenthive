package egressproxy

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/vadimzharov/agenthive/internal/egressproxyapi"
)

// Proxy handles HTTP forward requests and CONNECT tunnels.
type Proxy struct {
	Dialer        Dialer
	ClusterDomain string
	Registry      *Registry
	LogWriter     io.Writer
	tunnelMu      sync.Mutex
	tunnels       map[net.Conn]net.Conn
	tunnelChanged chan struct{}
}

func NewProxy(dialer Dialer, clusterDomain string, registry *Registry, logger io.Writer) (*Proxy, error) {
	if registry == nil {
		return nil, errors.New("egress proxy requires an agent registry")
	}
	return &Proxy{Dialer: dialer, ClusterDomain: clusterDomain, Registry: registry, LogWriter: logger}, nil
}

type sourceIPKey struct{}
type agentContextKey struct{}
type reservationReleaseKey struct{}
type proxyEventKey struct{}

type proxyEvent struct {
	mu      sync.Mutex
	ID      uint64
	Started time.Time
	Target  Target
	Agent   string
	Part    string
	Logger  *eventLogger
	Address netip.Addr
	Bytes   *byteConn
	Opened  bool
	done    bool
}

var nextConnection atomic.Uint64
var logWriteMu sync.Mutex
var unknownLogMu sync.Mutex
var unknownLoggedAt = map[netip.Addr]time.Time{}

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
			conn, resolved, err := p.Dialer.Connect(ctx, target)
			event, _ := ctx.Value(proxyEventKey{}).(*proxyEvent)
			if err != nil {
				if event != nil {
					result, reason := logFailure(err)
					event.Logger.write(logEntry{Event: "refused", Conn: event.ID, Agent: event.Agent, Part: event.Part, Method: "HTTP", Host: target.Host, Port: target.Port, Result: result, Reason: reason})
				}
				return nil, err
			}
			if err == nil && p.Registry != nil {
				ip, _ := ctx.Value(sourceIPKey{}).(netip.Addr)
				agent, _ := ctx.Value(agentContextKey{}).(egressproxyapi.Agent)
				release, trackErr := p.Registry.TrackAgent(agent, ip, conn)
				if trackErr != nil {
					_ = conn.Close()
					if event != nil {
						event.Logger.write(logEntry{Event: "refused", Conn: event.ID, Agent: event.Agent, Part: event.Part, Method: "HTTP", Host: target.Host, Port: target.Port, Result: "refused", Reason: "source address is no longer registered"})
					}
					return nil, trackErr
				}
				conn = &releaseConn{Conn: conn, release: release}
			}
			if event != nil {
				bc := &byteConn{Conn: newActivityConn(conn)}
				event.mu.Lock()
				if event.done {
					event.mu.Unlock()
					_ = bc.Close()
					return nil, context.Canceled
				}
				event.Address, event.Bytes, event.Opened = resolved, bc, true
				event.Logger.write(logEntry{Event: "open", Conn: event.ID, Agent: event.Agent, Part: event.Part, Method: "HTTP", Host: target.Host, Port: target.Port, Address: resolved.String(), Result: "allowed"})
				event.mu.Unlock()
				conn = bc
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
		ModifyResponse: func(r *http.Response) error {
			for name := range r.Header {
				if strings.HasPrefix(strings.ToLower(name), "proxy-") {
					r.Header.Del(name)
				}
			}
			return nil
		},
		ErrorLog:     log.New(io.Discard, "", 0),
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) { writeProxyError(w, err) },
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p.Registry == nil {
			writeLine(w, http.StatusInternalServerError, "proxy agent registry is unavailable")
			return
		}
		if r.ProtoMajor != 1 {
			writeLine(w, http.StatusBadRequest, "use HTTP/1.0 or HTTP/1.1")
			return
		}
		if p.Registry != nil {
			host, _, err := net.SplitHostPort(r.RemoteAddr)
			ip, parseErr := netip.ParseAddr(strings.Trim(host, "[]"))
			if err != nil || parseErr != nil {
				writeLine(w, http.StatusForbidden, "source address is not a known agent pod; retry after the pod registers")
				return
			}
			agent, release, err := p.Registry.Reserve(r.Context(), ip)
			if err != nil {
				if errors.Is(err, ErrUnknownAgent) {
					p.logUnknown(ip)
				} else {
					p.logger().write(logEntry{Event: "refused", Conn: nextConnection.Add(1), Agent: agent.AgentID, Part: string(agent.Part), Address: ip.String(), Result: "refused", Reason: "proxy connection limit reached"})
				}
				writeProxyError(w, err)
				return
			}
			ctx := context.WithValue(r.Context(), sourceIPKey{}, ip)
			ctx = context.WithValue(ctx, agentContextKey{}, agent)
			ctx = context.WithValue(ctx, reservationReleaseKey{}, release)
			r = r.WithContext(ctx)
			defer release()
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
		target, targetErr := parseURLTarget(r.URL, p.ClusterDomain)
		if targetErr != nil {
			id := nextConnection.Add(1)
			agent, part := p.agent(r)
			_, port := splitForLog(net.JoinHostPort(r.URL.Hostname(), cmp.Or(r.URL.Port(), "80")))
			p.logger().write(logEntry{Event: "refused", Conn: id, Agent: agent, Part: part, Method: "HTTP", Host: truncateHost(r.URL.Hostname()), Port: port, Result: "refused", Reason: "destination refused by policy"})
			writeProxyError(w, targetErr)
			return
		}
		id := nextConnection.Add(1)
		agent, part := p.agent(r)
		logger := p.logger()
		event := &proxyEvent{ID: id, Started: time.Now(), Target: target, Agent: agent, Part: part, Logger: logger}
		r = r.WithContext(context.WithValue(r.Context(), proxyEventKey{}, event))
		reverse.ServeHTTP(w, r)
		event.mu.Lock()
		event.done = true
		if event.Opened {
			logger.write(logEntry{Event: "close", Conn: id, Agent: agent, Part: part, Method: "HTTP", Host: target.Host, Port: target.Port, Address: event.Address.String(), Result: "closed", SentBytes: event.Bytes.sent.Load(), ReceivedBytes: event.Bytes.received.Load(), Seconds: time.Since(event.Started).Seconds()})
		}
		event.mu.Unlock()
	})
}

func parseURLTarget(u *url.URL, domain string) (Target, error) {
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		port = "80"
	}
	return ParseTarget(net.JoinHostPort(host, port), domain)
}

func (p *Proxy) connect(w http.ResponseWriter, r *http.Request) {
	target, err := ParseTarget(r.Host, p.ClusterDomain)
	if err != nil {
		id := nextConnection.Add(1)
		agent, part := p.agent(r)
		host, port := splitForLog(r.Host)
		p.logger().write(logEntry{Event: "refused", Conn: id, Agent: agent, Part: part, Method: "CONNECT", Host: host, Port: port, Result: "refused", Reason: "destination refused by policy"})
		writeProxyError(w, err)
		return
	}
	id := nextConnection.Add(1)
	start := time.Now()
	agent, part := p.agent(r)
	logger := p.logger()
	remote, address, err := p.Dialer.Connect(r.Context(), target)
	if err != nil {
		result, reason := logFailure(err)
		logger.write(logEntry{Event: "refused", Conn: id, Agent: agent, Part: part, Method: "CONNECT", Host: target.Host, Port: target.Port, Result: result, Reason: reason})
		writeProxyError(w, err)
		return
	}
	upstream := &tunnelConn{Conn: remote}
	if p.Registry != nil {
		ip, _ := r.Context().Value(sourceIPKey{}).(netip.Addr)
		agent, _ := r.Context().Value(agentContextKey{}).(egressproxyapi.Agent)
		release, trackErr := p.Registry.TrackAgent(agent, ip, upstream)
		if trackErr != nil {
			logger.write(logEntry{Event: "refused", Conn: id, Agent: agent.AgentID, Part: string(agent.Part), Method: "CONNECT", Host: target.Host, Port: target.Port, Result: "refused", Reason: "source address is no longer registered"})
			remote.Close()
			writeProxyError(w, trackErr)
			return
		}
		defer release()
	}
	releaseTunnel := p.registerTunnel(upstream)
	defer releaseTunnel()
	tracked := &byteConn{Conn: upstream}
	remote = tracked
	logger.write(logEntry{Event: "open", Conn: id, Agent: agent, Part: part, Method: "CONNECT", Host: target.Host, Port: target.Port, Address: address.String(), Result: "allowed"})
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
	upstream.setPeer(client)
	p.setTunnelClient(upstream, client)
	_, _ = rw.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
	if err = rw.Flush(); err != nil {
		client.Close()
		remote.Close()
		return
	}
	defer client.Close()
	defer remote.Close()
	activity := &tunnelActivity{conns: []net.Conn{client, remote}}
	client = &idleConn{Conn: client, activity: activity}
	remote = &idleConn{Conn: remote, activity: activity}
	activity.touch()
	copyTunnel(remote, rw.Reader, client)
	logger.write(logEntry{Event: "close", Conn: id, Agent: agent, Part: part, Method: "CONNECT", Host: target.Host, Port: target.Port, Address: address.String(), Result: "closed", SentBytes: tracked.sent.Load(), ReceivedBytes: tracked.received.Load(), Seconds: time.Since(start).Seconds()})
}

func (p *Proxy) registerTunnel(conn net.Conn) func() {
	p.tunnelMu.Lock()
	if p.tunnels == nil {
		p.tunnels = make(map[net.Conn]net.Conn)
		p.tunnelChanged = make(chan struct{})
	}
	p.tunnels[conn] = nil
	close(p.tunnelChanged)
	p.tunnelChanged = make(chan struct{})
	p.tunnelMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			p.tunnelMu.Lock()
			delete(p.tunnels, conn)
			close(p.tunnelChanged)
			p.tunnelChanged = make(chan struct{})
			p.tunnelMu.Unlock()
		})
	}
}

type tunnelConn struct {
	net.Conn
	mu     sync.Mutex
	peer   net.Conn
	closed bool
}

func (c *tunnelConn) setPeer(peer net.Conn) {
	c.mu.Lock()
	c.peer = peer
	closed := c.closed
	c.mu.Unlock()
	if closed {
		_ = peer.Close()
	}
}
func (c *tunnelConn) Close() error {
	err := c.Conn.Close()
	c.mu.Lock()
	c.closed = true
	peer := c.peer
	c.mu.Unlock()
	if peer != nil {
		_ = peer.Close()
	}
	return err
}
func (c *tunnelConn) CloseWrite() error {
	if v, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return v.CloseWrite()
	}
	return c.Conn.Close()
}
func (c *tunnelConn) CloseRead() error {
	if v, ok := c.Conn.(interface{ CloseRead() error }); ok {
		return v.CloseRead()
	}
	return c.Conn.Close()
}

func (p *Proxy) setTunnelClient(remote, client net.Conn) {
	p.tunnelMu.Lock()
	if _, ok := p.tunnels[remote]; ok {
		p.tunnels[remote] = client
	}
	p.tunnelMu.Unlock()
}

// WaitTunnels keeps hijacked CONNECT sessions alive after HTTP shutdown, then
// closes them all when the drain deadline expires.
func (p *Proxy) WaitTunnels(ctx context.Context) {
	for {
		p.tunnelMu.Lock()
		if len(p.tunnels) == 0 {
			p.tunnelMu.Unlock()
			return
		}
		changed := p.tunnelChanged
		p.tunnelMu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			p.tunnelMu.Lock()
			conns := make([]net.Conn, 0, len(p.tunnels)*2)
			for remote, client := range p.tunnels {
				conns = append(conns, remote)
				if client != nil {
					conns = append(conns, client)
				}
			}
			p.tunnelMu.Unlock()
			for _, c := range conns {
				_ = c.Close()
			}
			for {
				p.tunnelMu.Lock()
				if len(p.tunnels) == 0 {
					p.tunnelMu.Unlock()
					return
				}
				changed = p.tunnelChanged
				p.tunnelMu.Unlock()
				<-changed
			}
		}
	}
}

func (p *Proxy) logger() *eventLogger {
	out := p.LogWriter
	if out == nil {
		out = os.Stdout
	}
	return &eventLogger{out: out}
}

func (p *Proxy) logUnknown(ip netip.Addr) {
	unknownLogMu.Lock()
	for source, timestamp := range unknownLoggedAt {
		if time.Since(timestamp) >= time.Minute {
			delete(unknownLoggedAt, source)
		}
	}
	if time.Since(unknownLoggedAt[ip]) < time.Minute {
		unknownLogMu.Unlock()
		return
	}
	unknownLoggedAt[ip] = time.Now()
	unknownLogMu.Unlock()
	p.logger().write(logEntry{Event: "refused", Conn: nextConnection.Add(1), Address: ip.String(), Result: "refused", Reason: "unknown source address"})
}

// splitForLog separates a refused target for the log. What can't be separated
// is logged as the host; an invalid port is logged as 0.
func splitForLog(target string) (string, uint16) {
	host, portText, err := net.SplitHostPort(target)
	if err != nil {
		return truncateHost(target), 0
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		port = 0
	}
	return truncateHost(host), uint16(port)
}

func truncateHost(host string) string {
	if len(host) > 253 {
		return host[:253]
	}
	return host
}
func logFailure(err error) (string, string) {
	if IsAddressError(err) {
		return "refused", "destination refused by policy"
	}
	if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
		return "failed", "destination timed out"
	}
	if errors.Is(err, ErrTooManyConnections) || errors.Is(err, ErrWaiterLimit) {
		return "refused", "proxy connection limit reached"
	}
	return "failed", "destination lookup or connection failed"
}
func (p *Proxy) agent(r *http.Request) (string, string) {
	a, _ := r.Context().Value(agentContextKey{}).(egressproxyapi.Agent)
	return a.AgentID, string(a.Part)
}

type idleConn struct {
	net.Conn
	activity *tunnelActivity
}

func (c *idleConn) CloseWrite() error {
	if v, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return v.CloseWrite()
	}
	return c.Conn.Close()
}
func (c *idleConn) CloseRead() error {
	if v, ok := c.Conn.(interface{ CloseRead() error }); ok {
		return v.CloseRead()
	}
	return c.Conn.Close()
}

type releaseConn struct {
	net.Conn
	release func()
}

func (c *releaseConn) Close() error { err := c.Conn.Close(); c.release(); return err }

func (c *idleConn) Read(b []byte) (int, error) {
	n, e := c.Conn.Read(b)
	if n > 0 {
		c.activity.touch()
	}
	return n, e
}
func (c *idleConn) Write(b []byte) (int, error) {
	n, e := c.Conn.Write(b)
	if n > 0 {
		c.activity.touch()
	}
	return n, e
}

type tunnelActivity struct {
	mu    sync.Mutex
	conns []net.Conn
}

func (a *tunnelActivity) touch() {
	a.mu.Lock()
	deadline := time.Now().Add(time.Hour)
	for _, c := range a.conns {
		_ = c.SetDeadline(deadline)
	}
	a.mu.Unlock()
}

type activityConn struct{ net.Conn }

func newActivityConn(c net.Conn) net.Conn {
	wrapped := &activityConn{Conn: c}
	_ = wrapped.SetDeadline(time.Now().Add(time.Hour))
	return wrapped
}
func (c *activityConn) Read(b []byte) (int, error) {
	n, e := c.Conn.Read(b)
	if n > 0 {
		_ = c.SetDeadline(time.Now().Add(time.Hour))
	}
	return n, e
}
func (c *activityConn) Write(b []byte) (int, error) {
	n, e := c.Conn.Write(b)
	if n > 0 {
		_ = c.SetDeadline(time.Now().Add(time.Hour))
	}
	return n, e
}

func copyTunnel(remote net.Conn, buffered *bufio.Reader, client net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, err := io.Copy(remote, buffered)
		if err != nil && !errors.Is(err, io.EOF) {
			_ = client.Close()
			_ = remote.Close()
			return
		}
		if c, ok := remote.(interface{ CloseWrite() error }); ok {
			_ = c.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		_, err := io.Copy(client, remote)
		if err != nil && !errors.Is(err, io.EOF) {
			_ = client.Close()
			_ = remote.Close()
			return
		}
		_ = client.SetReadDeadline(time.Now().Add(time.Minute))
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
	case errors.Is(err, ErrWaiterLimit):
		status, message = http.StatusServiceUnavailable, "proxy is busy waiting for pod registration; try again later"
	case isTimeout(err):
		status, message = http.StatusGatewayTimeout, "destination timed out; try again"
	}
	writeLine(w, status, message)
}

func isTimeout(err error) bool { var ne net.Error; return errors.As(err, &ne) && ne.Timeout() }

var ErrTooManyConnections = errors.New("proxy connection limit reached")

func writeLine(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Connection", "close")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, "%s\n", message)
}
