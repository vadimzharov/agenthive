package egressproxy

import (
	"net/netip"
	"testing"
)

func TestCheckRefusedRangeBoundaries(t *testing.T) {
	ranges := []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8",
		"169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24",
		"192.168.0.0/16", "192.88.99.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24",
		"224.0.0.0/4", "240.0.0.0/4", "::/96", "64:ff9b::/96", "64:ff9b:1::/48",
		"100::/64", "2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20",
		"fc00::/7", "fe80::/10", "fec0::/10", "ff00::/8",
	}
	for _, raw := range ranges {
		p := netip.MustParsePrefix(raw)
		first := p.Masked().Addr()
		last := lastAddr(p)
		for _, addr := range []netip.Addr{first, last} {
			if Check(addr, nil) == nil {
				t.Errorf("accepted boundary %s in %s", addr, p)
			}
		}
		for _, neighbor := range neighbors(first, last) {
			if neighborPublic(neighbor) && Check(neighbor, nil) != nil {
				t.Errorf("refused neighbor %s of %s", neighbor, p)
			}
		}
	}
}

func neighbors(first, last netip.Addr) []netip.Addr {
	var out []netip.Addr
	if a := first.Prev(); a.IsValid() {
		out = append(out, a)
	}
	if a := last.Next(); a.IsValid() {
		out = append(out, a)
	}
	return out
}

func neighborPublic(a netip.Addr) bool {
	if a.Is6() && !globalIPv6.Contains(a) {
		return false
	}
	for _, p := range refusedPrefixes {
		if p.Contains(a) {
			return false
		}
	}
	return a.IsGlobalUnicast()
}

func lastAddr(p netip.Prefix) netip.Addr {
	a := p.Masked().Addr().As16()
	if p.Addr().Is4() {
		b := p.Masked().Addr().As4()
		for i := p.Bits(); i < 32; i++ {
			b[i/8] |= 1 << (7 - uint(i%8))
		}
		return netip.AddrFrom4(b)
	}
	for i := p.Bits(); i < 128; i++ {
		a[i/8] |= 1 << (7 - uint(i%8))
	}
	return netip.AddrFrom16(a)
}

func TestCheckSpecialFormsAndBlocked(t *testing.T) {
	for _, raw := range []string{"fe80::1%eth0", "64:ff9b::808:808", "64:ff9b:1::808:808", "2002:0808:0808::", "2001:0:0808:0808::", "::8.8.8.8"} {
		if err := Check(netip.MustParseAddr(raw), nil); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	if err := Check(netip.MustParseAddr("8.8.8.8"), []netip.Prefix{netip.MustParsePrefix("8.8.8.0/24")}); err == nil {
		t.Fatal("accepted cluster-blocked address")
	}
}

func FuzzCheckNeverAcceptsRefused(f *testing.F) {
	for _, raw := range []string{"8.8.8.8", "10.0.0.1", "2001:4860:4860::8888", "fc00::1", "64:ff9b::808:808", "2002:0808:0808::"} {
		f.Add(raw)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		a, err := netip.ParseAddr(raw)
		if err != nil {
			return
		}
		if Check(a, nil) != nil {
			return
		}
		if a != a.Unmap() {
			t.Fatalf("accepted mapped address %s", a)
		}
		for _, p := range refusedPrefixes {
			if p.Contains(a) {
				t.Fatalf("accepted %s in %s", a, p)
			}
		}
		// This independent list prevents the fuzz oracle from simply reusing
		// the production prefixes. Wrapped IPv4 extraction is checked too.
		for _, cidr := range []string{"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4", "fc00::/7", "fe80::/10", "fec0::/10", "ff00::/8", "2001::/23", "2001:db8::/32", "2002::/16", "64:ff9b::/96", "64:ff9b:1::/48"} {
			p := netip.MustParsePrefix(cidr)
			if p.Contains(a) {
				t.Fatalf("accepted independently refused %s in %s", a, p)
			}
		}
		if a.Is6() {
			if v4, ok := extractWrappedIPv4(a); ok && Check(v4, nil) != nil {
				t.Fatalf("accepted address whose wrapped IPv4 is refused: %s -> %s", a, v4)
			}
		}
		if a.Is6() && !globalIPv6.Contains(a) {
			t.Fatalf("accepted non-global IPv6 %s", a)
		}
	})
}

func extractWrappedIPv4(a netip.Addr) (netip.Addr, bool) {
	if !a.Is6() {
		return netip.Addr{}, false
	}
	b := a.As16()
	for _, raw := range []string{"::/96", "64:ff9b::/96", "64:ff9b:1::/48"} {
		p := netip.MustParsePrefix(raw)
		if p.Contains(a) {
			return netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]}), true
		}
	}
	if netip.MustParsePrefix("2002::/16").Contains(a) {
		return netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]}), true
	}
	if netip.MustParsePrefix("2001::/32").Contains(a) {
		return netip.AddrFrom4([4]byte{^b[12], ^b[13], ^b[14], ^b[15]}), true
	}
	return netip.Addr{}, false
}
