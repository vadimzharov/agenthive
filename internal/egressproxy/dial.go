package egressproxy

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Resolver is the subset of net.Resolver used by the proxy and its tests.
type Resolver interface {
	LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
}

// Dialer resolves a name once, filters every answer, then dials only checked IPs.
type Dialer struct {
	Resolver Resolver
	Blocked  []netip.Prefix
	Timeout  time.Duration
	// dialIP is a test-only transport hook. It cannot be configured from flags or environment.
	dialIP func(context.Context, netip.Addr, uint16) (net.Conn, error)
}

func (d Dialer) Connect(ctx context.Context, target Target) (net.Conn, netip.Addr, error) {
	ctx, totalCancel := context.WithTimeout(ctx, 30*time.Second)
	defer totalCancel()
	addresses := []netip.Addr{target.IP}
	if !target.IP.IsValid() {
		resolver := d.Resolver
		if resolver == nil {
			resolver = net.DefaultResolver
		}
		var err error
		addresses, err = resolver.LookupNetIP(ctx, "ip", target.Host+".")
		if err != nil {
			return nil, netip.Addr{}, fmt.Errorf("resolve destination: %w", err)
		}
	}
	if len(addresses) > 8 {
		addresses = addresses[:8]
	}
	checked := make([]netip.Addr, 0, len(addresses))
	for _, addr := range addresses {
		if Check(addr, d.Blocked) == nil {
			checked = append(checked, addr.Unmap())
		}
	}
	if len(checked) == 0 {
		return nil, netip.Addr{}, &AddressError{"destination resolves only to refused addresses; the agent needs a preset"}
	}
	timeout := d.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	var lastErr error
	for _, addr := range checked {
		attemptCtx, cancel := context.WithTimeout(ctx, timeout)
		if d.dialIP != nil {
			conn, err := d.dialIP(attemptCtx, addr, target.Port)
			cancel()
			if err == nil {
				return conn, addr, nil
			}
			lastErr = err
			continue
		}
		dialer := net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			actual, err := netip.ParseAddr(strings.Trim(host, "[]"))
			if err != nil {
				return err
			}
			return Check(actual, d.Blocked)
		}}
		conn, err := dialer.DialContext(attemptCtx, "tcp", net.JoinHostPort(addr.String(), strconv.Itoa(int(target.Port))))
		cancel()
		if err == nil {
			return conn, addr, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return nil, netip.Addr{}, ctx.Err()
		}
	}
	return nil, netip.Addr{}, fmt.Errorf("connect to destination: %w", lastErr)
}
