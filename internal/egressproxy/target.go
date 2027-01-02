package egressproxy

import (
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

// Target is the validated destination of a proxy request.
type Target struct {
	Host string
	Port uint16
	IP   netip.Addr
}

// ParseTarget validates host:port without performing DNS lookups.
func ParseTarget(raw, clusterDomain string) (Target, error) {
	host, portText, err := net.SplitHostPort(raw)
	if err != nil || host == "" {
		return Target{}, &AddressError{"invalid destination; check the host and port"}
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return Target{}, &AddressError{"invalid destination port"}
	}
	if port == 25 {
		return Target{}, &AddressError{"port 25 is refused"}
	}
	t := Target{Host: host, Port: uint16(port)}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" {
			return Target{}, &AddressError{"zoned destinations are refused"}
		}
		t.IP, t.Host = ip.Unmap(), ip.Unmap().String()
		return t, nil
	}
	if host != strings.ToLower(host) {
		return Target{}, &AddressError{"invalid destination host"}
	}
	host = strings.TrimSuffix(host, ".")
	if len(host) > 253 {
		return Target{}, &AddressError{"invalid destination host"}
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" {
			return Target{}, &AddressError{"invalid destination host"}
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
				return Target{}, &AddressError{"invalid destination host"}
			}
		}
	}
	domain := strings.Trim(strings.ToLower(clusterDomain), ".")
	if host == "localhost" || !strings.Contains(host, ".") || strings.HasSuffix(host, ".svc") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") || domain != "" && (host == domain || strings.HasSuffix(host, "."+domain)) {
		return Target{}, &AddressError{fmt.Sprintf("destination %q is internal; the agent needs a preset", host)}
	}
	return t, nil
}

func (t Target) Address() string { return net.JoinHostPort(t.Host, strconv.Itoa(int(t.Port))) }
