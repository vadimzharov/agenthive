package apiserver

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/internal/instances"
)

const (
	defaultProxyAccessCheckInterval = time.Minute
	defaultProxyAccessCheckTimeout  = 5 * time.Second
	proxyAccessTransientErrorLimit  = 3
)

// proxyAccessWriter records the client connection after ReverseProxy upgrades
// it, so an authorization check can close an already-open WebSocket.
type proxyAccessWriter struct {
	http.ResponseWriter
	conn     chan net.Conn
	upgraded chan struct{}
	onHijack func()
}

func (w *proxyAccessWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *proxyAccessWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("response writer does not support hijacking")
	}
	c, rw, err := h.Hijack()
	if err == nil {
		if w.upgraded != nil {
			close(w.upgraded)
		}
		select {
		case w.conn <- c:
			if w.onHijack != nil {
				w.onHijack()
			}
		default:
			_ = c.Close()
		}
	}
	return c, rw, err
}

// serveSurfaceProxy tracks any protocol that ReverseProxy upgrades. The
// monitor starts only after the response writer actually hijacks the socket.
func (s *Server) serveSurfaceProxy(w http.ResponseWriter, r *http.Request, claims ProxyTokenClaims, proxy http.Handler) {
	s.serveSurfaceProxyWithLifetime(w, r, proxy, 0, func(ctx context.Context) (bool, error) {
		return s.proxyAccessAllowed(ctx, claims)
	}, nil)
}

func (s *Server) serveSurfaceProxyWithLifetime(w http.ResponseWriter, r *http.Request, proxy http.Handler, lifetime time.Duration, check func(context.Context) (bool, error), onHijack func()) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	tracked := &proxyAccessWriter{ResponseWriter: w, conn: make(chan net.Conn, 1), upgraded: make(chan struct{})}
	tracked.onHijack = func() {
		if onHijack != nil {
			onHijack()
		}
		s.proxyAccessMonitorWG.Add(1)
		go func() {
			defer s.proxyAccessMonitorWG.Done()
			monitorProxyAccessWithCheck(r.Context(), tracked.conn, s.proxyAccessCheckInterval, s.proxyAccessCheckTimeout, lifetime, check)
		}()
	}
	done := make(chan struct{})
	s.proxyAccessMonitorWG.Add(1)
	go func() {
		defer s.proxyAccessMonitorWG.Done()
		if monitorLongSurfaceResponse(ctx, done, tracked.upgraded, s.proxyAccessCheckInterval, s.proxyAccessCheckTimeout, lifetime, check) {
			cancel()
		}
	}()
	proxy.ServeHTTP(tracked, r.WithContext(ctx))
	close(done)
}

func monitorLongSurfaceResponse(ctx context.Context, done, upgraded <-chan struct{}, interval, timeout, lifetime time.Duration, check func(context.Context) (bool, error)) bool {
	if interval <= 0 {
		interval = defaultProxyAccessCheckInterval
	}
	if timeout <= 0 {
		timeout = defaultProxyAccessCheckTimeout
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var deadline <-chan time.Time
	var timer *time.Timer
	if lifetime > 0 {
		timer = time.NewTimer(lifetime)
		deadline = timer.C
		defer timer.Stop()
	}
	failures := 0
	for {
		select {
		case <-ctx.Done():
			return false
		case <-done:
			return false
		case <-upgraded:
			return false
		case <-deadline:
			return true
		case <-ticker.C:
			checkCtx, cancel := context.WithTimeout(ctx, timeout)
			allowed, err := check(checkCtx)
			cancel()
			if err == nil {
				failures = 0
				if !allowed {
					return true
				}
				continue
			}
			failures++
			if failures >= proxyAccessTransientErrorLimit {
				return true
			}
		}
	}
}

func (s *Server) monitorProxyAccess(ctx context.Context, claims ProxyTokenClaims, upgraded <-chan net.Conn) {
	monitorProxyAccessWithCheck(ctx, upgraded, s.proxyAccessCheckInterval, s.proxyAccessCheckTimeout, 0, func(checkCtx context.Context) (bool, error) {
		return s.proxyAccessAllowed(checkCtx, claims)
	})
}

func monitorProxyAccessWithCheck(ctx context.Context, upgraded <-chan net.Conn, interval, timeout, lifetime time.Duration, check func(context.Context) (bool, error)) {
	var conn net.Conn
	select {
	case conn = <-upgraded:
	case <-ctx.Done():
		return
	}
	defer conn.Close()
	if interval <= 0 {
		interval = defaultProxyAccessCheckInterval
	}
	if timeout <= 0 {
		timeout = defaultProxyAccessCheckTimeout
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var deadline <-chan time.Time
	var timer *time.Timer
	if lifetime > 0 {
		timer = time.NewTimer(lifetime)
		deadline = timer.C
		defer timer.Stop()
	}
	transientFailures := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-deadline:
			return
		case <-ticker.C:
			checkCtx, cancel := context.WithTimeout(ctx, timeout)
			allowed, err := check(checkCtx)
			cancel()
			if err == nil {
				transientFailures = 0
				if !allowed {
					return
				}
				continue
			}
			transientFailures++
			// Three consecutive timed checks tolerate a short API outage; a
			// longer outage closes the socket rather than keeping stale access.
			if transientFailures >= proxyAccessTransientErrorLimit {
				return
			}
		}
	}
}

func (s *Server) proxyAccessAllowed(ctx context.Context, claims ProxyTokenClaims) (bool, error) {
	spec, err := s.provisioner.GetStoredSpecByID(ctx, claims.InstanceID)
	if errors.Is(err, instances.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	role := claims.Role
	if strings.HasPrefix(claims.Subject, "local:") {
		if s.localAuth == nil {
			return false, nil
		}
		var known bool
		role, known = s.localAuth.RoleForSubject(claims.Subject)
		if !known {
			return false, nil
		}
	}
	if role == "" {
		role = roleFor(Identity{Subject: claims.Subject}, s.authMode)
	}
	if role == "admin" || instances.EffectiveOwner(spec.Owner) == instances.EffectiveOwner(claims.Subject) {
		return true, nil
	}
	return false, nil
}
