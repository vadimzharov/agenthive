package netdiagram

import (
	"net/netip"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// PresetOpensInternetDirectly reports whether a preset has an unrestricted
// egress rule that covers all public addresses. Ports must be unrestricted;
// presets that only permit selected ports do not open the whole internet.
func PresetOpensInternetDirectly(preset *v1alpha1.EgressPreset) bool {
	if preset == nil {
		return false
	}
	for _, rule := range preset.Spec.Egress {
		if len(rule.Ports) != 0 {
			continue
		}
		if len(rule.To) == 0 {
			return true
		}
	}
	policy := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"agenthive.io/egress-preset": preset.Name}},
		Spec: networkingv1.NetworkPolicySpec{
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
			Egress:      preset.Spec.Egress,
		},
	}
	state, _ := addressState(publicPrefixes(), []*networkingv1.NetworkPolicy{policy})
	return state == StateAllowed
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
