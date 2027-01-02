package netdiagram

import (
	"net/netip"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

// PresetOpensInternetDirectly reports whether any preset rule creates a broad
// direct internet path. Exceptions and ports do not make a broad range safe.
func PresetOpensInternetDirectly(preset *v1alpha1.EgressPreset) bool {
	if preset == nil {
		return false
	}
	for _, rule := range preset.Spec.Egress {
		if len(rule.To) == 0 {
			return true
		}
		for _, peer := range rule.To {
			if peer.IPBlock == nil {
				continue
			}
			prefix, err := netip.ParsePrefix(peer.IPBlock.CIDR)
			if err == nil && (prefix.Addr().Is4() && prefix.Bits() < 8 || prefix.Addr().Is6() && prefix.Bits() < 16) && ContainsPublicAddresses(prefix) {
				return true
			}
		}
	}
	for _, host := range preset.Spec.Hosts {
		for _, name := range host.Names {
			if name == "*" || name == "*.*" || name == "**" {
				return true
			}
		}
	}
	return false
}

// ContainsPublicAddresses reports whether a CIDR overlaps the public address
// space used by the network diagram.
func ContainsPublicAddresses(prefix netip.Prefix) bool {
	if !prefix.IsValid() {
		return false
	}
	for _, public := range publicPrefixes() {
		if prefixOverlaps(prefix.Masked(), public) {
			return true
		}
	}
	return false
}
