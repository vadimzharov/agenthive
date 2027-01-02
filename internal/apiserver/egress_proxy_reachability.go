package apiserver

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"time"

	"github.com/vadimzharov/agenthive/internal/egressproxy"
)

type proxyReachability struct {
	Result string `json:"result"`
	Host   string `json:"host"`
}

// checkProxyReachability mirrors the proxy's destination checks. A DNS failure
// is deliberately unknown: it does not establish that the proxy would refuse.
func checkProxyReachability(ctx context.Context, raw string, blocked []netip.Prefix, lookup func(context.Context, string) ([]netip.Addr, error)) proxyReachability {
	result := proxyReachability{Result: "refused"}
	u, err := url.Parse(raw)
	if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return result
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	target, err := egressproxy.ParseTarget(net.JoinHostPort(u.Hostname(), port), "cluster.local")
	if err != nil {
		return result
	}
	result.Host = target.Host
	if target.IP.IsValid() {
		if egressproxy.Check(target.IP, blocked) == nil {
			result.Result = "ok"
		}
		return result
	}
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			return ips, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ips, err := lookup(ctx, target.Host+".")
	if err != nil || len(ips) == 0 {
		result.Result = "unknown"
		return result
	}
	for _, ip := range ips {
		if egressproxy.Check(ip, blocked) != nil {
			return result
		}
	}
	result.Result = "ok"
	return result
}
