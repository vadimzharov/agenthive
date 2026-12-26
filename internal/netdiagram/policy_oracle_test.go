package netdiagram

import (
	"net/netip"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/egresspolicy"
	"github.com/vadimzharov/agenthive/internal/egresspresetseeds"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
)

// This deliberately evaluates the generated policy objects directly. It does
// not call addressState or any of the diagram's prefix helpers.
func TestDiagramAddressStatesMatchIndependentPolicyOracle(t *testing.T) {
	builtins := egresspresetseeds.Builtins("agenthive")
	selections := [][]*v1alpha1.EgressPreset{{builtins[0]}, {builtins[1]}, {builtins[0], builtins[1]}}
	classes := map[string][]netip.Prefix{"internet": publicPrefixes(), "private": privatePrefixes(), "metadata": metadataPrefixes()}
	for _, selected := range selections {
		for _, cilium := range []bool{false, true} {
			name := selected[0].Name
			if len(selected) == 2 {
				name += "+" + selected[1].Name
			}
			t.Run(name+map[bool]string{false: "/standard", true: "/cilium"}[cilium], func(t *testing.T) {
				presets := map[string][]networkingv1.NetworkPolicyEgressRule{}
				for _, preset := range selected {
					presets[preset.Name] = preset.Spec.Egress
				}
				policies, _, err := egresspolicy.BuildObjects(egresspolicy.Input{Namespace: "agent", Presets: presets, Cilium: cilium})
				if err != nil {
					t.Fatal(err)
				}
				lines := AnalyzeEgress(EgressInput{Policies: policies, HasCilium: cilium})
				for _, line := range lines {
					if _, ok := classes[line.ID]; !ok {
						continue
					}
					want := oracleClassState(classes[line.ID], policies)
					if line.State != want {
						t.Errorf("%s=%s, policy oracle=%s", line.ID, line.State, want)
					}
				}
			})
		}
	}
}

func oracleClassState(class []netip.Prefix, policies []*networkingv1.NetworkPolicy) State {
	addresses := map[netip.Addr]bool{}
	for _, prefix := range class {
		addresses[prefix.Addr()] = true
		addresses[oracleLastAddress(prefix)] = true
	}
	if len(addresses) == 0 {
		return StateBlocked
	}
	any, all := false, true
	for address := range addresses {
		for _, port := range []int32{53, 80, 443, 1234} {
			allowed := oracleCanReach(address, port, policies)
			any = any || allowed
			all = all && allowed
		}
	}
	if all {
		return StateAllowed
	}
	if any {
		return StatePartly
	}
	return StateBlocked
}

func oracleLastAddress(prefix netip.Prefix) netip.Addr {
	bytes := prefix.Addr().As16()
	start := 0
	if prefix.Addr().Is4() {
		v := prefix.Addr().As4()
		bytes = [16]byte{}
		copy(bytes[12:], v[:])
		start = 96
	}
	for bit := prefix.Bits() + start; bit < 128; bit++ {
		bytes[bit/8] |= byte(1 << (7 - bit%8))
	}
	if prefix.Addr().Is4() {
		var v [4]byte
		copy(v[:], bytes[12:])
		return netip.AddrFrom4(v)
	}
	return netip.AddrFrom16(bytes)
}

func oracleCanReach(address netip.Addr, port int32, policies []*networkingv1.NetworkPolicy) bool {
	for _, policy := range policies {
		if policy == nil || !oracleSelectsEgress(policy) {
			continue
		}
		for _, rule := range policy.Spec.Egress {
			if !oraclePortMatches(rule.Ports, port) {
				continue
			}
			for _, peer := range rule.To {
				if peer.IPBlock == nil {
					continue
				}
				prefix, err := netip.ParsePrefix(peer.IPBlock.CIDR)
				if err != nil || !prefix.Contains(address) {
					continue
				}
				excluded := false
				for _, raw := range peer.IPBlock.Except {
					if except, err := netip.ParsePrefix(raw); err == nil && except.Contains(address) {
						excluded = true
					}
				}
				if !excluded {
					return true
				}
			}
		}
	}
	return false
}

func oracleSelectsEgress(policy *networkingv1.NetworkPolicy) bool {
	for _, typ := range policy.Spec.PolicyTypes {
		if typ == networkingv1.PolicyTypeEgress {
			return true
		}
	}
	return false
}

func oraclePortMatches(ports []networkingv1.NetworkPolicyPort, port int32) bool {
	if len(ports) == 0 {
		return true
	}
	for _, item := range ports {
		if item.Protocol != nil && *item.Protocol != corev1.ProtocolTCP {
			continue
		}
		if item.Port == nil {
			return true
		}
		if item.Port.Type == 0 && item.Port.IntVal == port {
			if item.EndPort == nil || port <= *item.EndPort {
				return true
			}
		}
	}
	return false
}
