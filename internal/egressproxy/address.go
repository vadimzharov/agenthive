// Package egressproxy implements the HTTP forward proxy used by AgentHive.
package egressproxy

import (
	"errors"
	"net/netip"
)

// AddressError describes why an address cannot be reached through the proxy.
type AddressError struct{ Reason string }

func (e *AddressError) Error() string { return e.Reason }

var refusedPrefixes = mustPrefixes([]string{
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8",
	"169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24",
	"192.168.0.0/16", "192.88.99.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24",
	"224.0.0.0/4", "240.0.0.0/4",
	"::/96", "::ffff:0:0/96", "64:ff9b::/96", "64:ff9b:1::/48",
	"100::/64", "2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20",
	"fc00::/7", "fe80::/10", "fec0::/10", "ff00::/8",
})

var globalIPv6 = netip.MustParsePrefix("2000::/3")

// Check reports whether addr is a public unicast address outside blocked.
func Check(addr netip.Addr, blocked []netip.Prefix) error {
	if !addr.IsValid() {
		return &AddressError{"invalid address"}
	}
	if addr.Zone() != "" {
		return &AddressError{"zoned addresses are refused"}
	}
	addr = addr.Unmap()
	if addr.Is4In6() {
		return &AddressError{"IPv4-mapped addresses are refused"}
	}
	if addr.Is6() && !globalIPv6.Contains(addr) {
		return &AddressError{"address is not public unicast"}
	}
	if !addr.IsGlobalUnicast() {
		return &AddressError{"address is not public unicast"}
	}
	for _, p := range refusedPrefixes {
		if p.Contains(addr) {
			return &AddressError{"address is not public unicast"}
		}
	}
	for _, p := range blocked {
		if p.IsValid() && p.Contains(addr) {
			return &AddressError{"address is blocked by cluster policy"}
		}
	}
	return nil
}

// IsAddressError reports whether err is a policy refusal.
func IsAddressError(err error) bool { var target *AddressError; return errors.As(err, &target) }

func mustPrefixes(values []string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(values))
	for _, value := range values {
		out = append(out, netip.MustParsePrefix(value))
	}
	return out
}
