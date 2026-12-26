package netdiagram

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/egresspolicy"
	"github.com/vadimzharov/agenthive/internal/egresspresetseeds"
	"github.com/vadimzharov/agenthive/internal/egressrequirements"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
)

// This deliberately evaluates generated policy objects directly. Its address
// samples and policy matcher are independent of the diagram state functions.
func TestDiagramAddressStatesMatchIndependentPolicyOracle(t *testing.T) {
	builtins := egresspresetseeds.Builtins("agenthive")
	selections := [][]*v1alpha1.EgressPreset{{builtins[0]}, {builtins[1]}, {builtins[0], builtins[1]}}
	classes := oracleAddressClasses()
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
					families := []AddressFamily{AddressFamilyIPv4}
					want := oracleClassState(oracleFamilyPrefixes(classes[line.ID], families), policies)
					if line.State != want {
						t.Errorf("%s=%s, policy oracle=%s", line.ID, line.State, want)
					}
				}
			})
		}
	}
}

func TestDiagramMatchesOracleAcrossRulesAndOrderings(t *testing.T) {
	v4 := func(cidr string) networkingv1.NetworkPolicyPeer {
		return networkingv1.NetworkPolicyPeer{IPBlock: &networkingv1.IPBlock{CIDR: cidr}}
	}
	rule := func(to []networkingv1.NetworkPolicyPeer, ports ...networkingv1.NetworkPolicyPort) networkingv1.NetworkPolicyEgressRule {
		return networkingv1.NetworkPolicyEgressRule{To: to, Ports: ports}
	}
	ns := func(name string) networkingv1.NetworkPolicyPeer {
		selector := &metav1.LabelSelector{}
		if name != "" {
			selector.MatchLabels = map[string]string{"kubernetes.io/metadata.name": name}
		}
		return networkingv1.NetworkPolicyPeer{NamespaceSelector: selector}
	}
	app := networkingv1.NetworkPolicyPeer{NamespaceSelector: &metav1.LabelSelector{}, PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "web"}}}
	end := int32(90)
	cases := []struct {
		name  string
		rules []networkingv1.NetworkPolicyEgressRule
	}{
		{"no-to-all-ports", []networkingv1.NetworkPolicyEgressRule{rule(nil)}},
		{"no-to-one-port", []networkingv1.NetworkPolicyEgressRule{rule(nil, networkingv1.NetworkPolicyPort{Port: ptrInt(443)})}},
		{"all-namespaces", []networkingv1.NetworkPolicyEgressRule{rule([]networkingv1.NetworkPolicyPeer{ns("")})}},
		{"one-namespace", []networkingv1.NetworkPolicyEgressRule{rule([]networkingv1.NetworkPolicyPeer{ns("litellm")})}},
		{"namespace-and-pod-labels", []networkingv1.NetworkPolicyEgressRule{rule([]networkingv1.NetworkPolicyPeer{app})}},
		{"ipv4-all", []networkingv1.NetworkPolicyEgressRule{rule([]networkingv1.NetworkPolicyPeer{v4("0.0.0.0/0")})}},
		{"both-address-families", []networkingv1.NetworkPolicyEgressRule{rule([]networkingv1.NetworkPolicyPeer{v4("0.0.0.0/0"), v4("::/0")})}},
		{"one-private-address", []networkingv1.NetworkPolicyEgressRule{rule([]networkingv1.NetworkPolicyPeer{v4("10.42.1.1/32")})}},
		{"part-pod-range", []networkingv1.NetworkPolicyEgressRule{rule([]networkingv1.NetworkPolicyPeer{v4("10.42.0.0/25")})}},
		{"one-port", []networkingv1.NetworkPolicyEgressRule{rule([]networkingv1.NetworkPolicyPeer{v4("0.0.0.0/0")}, networkingv1.NetworkPolicyPort{Port: ptrInt(443)})}},
		{"udp-only", []networkingv1.NetworkPolicyEgressRule{rule([]networkingv1.NetworkPolicyPeer{v4("0.0.0.0/0")}, networkingv1.NetworkPolicyPort{Protocol: ptrProtocol(corev1.ProtocolUDP)})}},
		{"port-range", []networkingv1.NetworkPolicyEgressRule{rule([]networkingv1.NetworkPolicyPeer{v4("0.0.0.0/0")}, networkingv1.NetworkPolicyPort{Port: ptrInt(80), EndPort: &end})}},
	}
	selections := []struct {
		name  string
		rules []networkingv1.NetworkPolicyEgressRule
	}{}
	for i, item := range cases {
		selections = append(selections, struct {
			name  string
			rules []networkingv1.NetworkPolicyEgressRule
		}{item.name, item.rules})
		for j := i + 1; j < len(cases); j++ {
			forward := append(append([]networkingv1.NetworkPolicyEgressRule{}, item.rules...), cases[j].rules...)
			reverse := append(append([]networkingv1.NetworkPolicyEgressRule{}, cases[j].rules...), item.rules...)
			selections = append(selections, struct {
				name  string
				rules []networkingv1.NetworkPolicyEgressRule
			}{item.name + "+" + cases[j].name, forward}, struct {
				name  string
				rules []networkingv1.NetworkPolicyEgressRule
			}{cases[j].name + "+" + item.name, reverse})
		}
	}
	for _, selection := range selections {
		for _, cilium := range []bool{false, true} {
			for _, hasPodRanges := range []bool{false, true} {
				for _, dualStack := range []bool{false, true} {
					name := selection.name + map[bool]string{false: "/plain", true: "/cilium"}[cilium] + map[bool]string{false: "/unknown-pods", true: "/known-pods"}[hasPodRanges] + map[bool]string{false: "/ipv4", true: "/dual-stack"}[dualStack]
					t.Run(name, func(t *testing.T) {
						policies, _, err := egresspolicy.BuildObjects(egresspolicy.Input{Namespace: "hive-agent", Presets: map[string][]networkingv1.NetworkPolicyEgressRule{"matrix": selection.rules}, Cilium: cilium})
						if err != nil {
							t.Fatal(err)
						}
						families := []AddressFamily{AddressFamilyIPv4}
						if dualStack {
							families = []AddressFamily{AddressFamilyIPv4, AddressFamilyIPv6}
						}
						var podCIDRs []netip.Prefix
						if hasPodRanges {
							podCIDRs = []netip.Prefix{netip.MustParsePrefix("10.42.0.0/24")}
							families = AddressFamiliesFromPodCIDRs(podCIDRs)
						}
						lines := AnalyzeEgress(EgressInput{Namespace: "hive-agent", Policies: policies, PodCIDRs: podCIDRs, AddressFamilies: families, HasCilium: cilium})
						classes := oracleAddressClasses()
						for _, line := range lines {
							if class, ok := classes[line.ID]; ok {
								if want := oracleClassState(oracleFamilyPrefixes(class, families), policies); line.State != want {
									t.Errorf("%s=%s, oracle=%s", line.ID, line.State, want)
								}
							}
							if line.ID == "cluster" {
								want := oracleClusterState(policies, cilium)
								if !hasPodRanges {
									want = oracleUnknownClusterState(policies, families, cilium)
								}
								if line.State != want {
									t.Errorf("cluster=%s, oracle=%s", line.State, want)
								}
							}
						}
					})
				}
			}
		}
	}
}

func oracleUnknownClusterState(policies []*networkingv1.NetworkPolicy, families []AddressFamily, cilium bool) State {
	selectorPolicies := make([]*networkingv1.NetworkPolicy, 0, len(policies))
	for _, policy := range policies {
		if policy == nil {
			continue
		}
		copy := policy.DeepCopy()
		copy.Spec.Egress = nil
		for _, rule := range policy.Spec.Egress {
			if len(rule.To) == 0 {
				copy.Spec.Egress = append(copy.Spec.Egress, rule)
				continue
			}
			filtered := rule
			filtered.To = nil
			for _, peer := range rule.To {
				if peer.IPBlock == nil {
					filtered.To = append(filtered.To, peer)
				}
			}
			if len(filtered.To) > 0 {
				copy.Spec.Egress = append(copy.Spec.Egress, filtered)
			}
		}
		selectorPolicies = append(selectorPolicies, copy)
	}
	selectorState := oracleClusterState(selectorPolicies, true)
	privateState := StateBlocked
	if !cilium {
		privateState = oracleClassState(oracleFamilyPrefixes(oracleAddressClasses()["private"], families), policies)
	}
	if selectorState == StateAllowed || privateState == StateAllowed {
		return StateAllowed
	}
	if selectorState == StatePartly {
		return StatePartly
	}
	return StateBlocked
}

func TestDiagramCapabilityDestinationsMatchPolicyOracle(t *testing.T) {
	capabilities := []egressrequirements.Requirement{
		{Capability: "agenthive-access", Workload: egressrequirements.AgentWorkload, Target: egressrequirements.Target{Kind: egressrequirements.SelectorTarget, NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "agenthive"}}, PodSelector: &metav1.LabelSelector{}}, Ports: []egressrequirements.Port{{Protocol: corev1.ProtocolTCP, Port: 8080}}},
		{Capability: "custom-control", Workload: egressrequirements.AgentWorkload, Target: egressrequirements.Target{Kind: egressrequirements.KubeAPIServerTarget}, Ports: []egressrequirements.Port{{Protocol: corev1.ProtocolTCP, Port: 6443}}},
	}
	for _, cilium := range []bool{false, true} {
		policies, cnp, err := egresspolicy.BuildObjects(egresspolicy.Input{Namespace: "hive-agent", Capabilities: capabilities, KubeAPIServerIPs: []netip.Prefix{netip.MustParsePrefix("192.0.2.10/32")}, DNSNamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"}}, DNSPodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}}, Cilium: cilium})
		if err != nil {
			t.Fatal(err)
		}
		lines := AnalyzeEgress(EgressInput{Namespace: "hive-agent", AgentHiveNamespace: "agenthive", Policies: policies, Cilium: cnp, HasCilium: cilium})
		for _, line := range lines {
			var reachable bool
			switch line.ID {
			case "own":
				reachable = oracleCanReachPod(oraclePod{namespace: "hive-agent", namespaceLabels: map[string]string{"kubernetes.io/metadata.name": "hive-agent"}, labels: map[string]string{}, ip: netip.MustParseAddr("10.42.0.10")}, corev1.ProtocolTCP, 1234, policies, cilium)
			case "agenthive":
				reachable = oracleCanReachPod(oraclePod{namespace: "agenthive", namespaceLabels: map[string]string{"kubernetes.io/metadata.name": "agenthive"}, labels: map[string]string{"app": "api"}, ip: netip.MustParseAddr("10.42.0.11")}, corev1.ProtocolTCP, 8080, policies, cilium)
			case "dns":
				pod := oraclePod{namespace: "kube-system", namespaceLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"}, labels: map[string]string{"k8s-app": "kube-dns"}, ip: netip.MustParseAddr("10.42.0.12")}
				reachable = oracleCanReachPod(pod, corev1.ProtocolUDP, 53, policies, cilium) && oracleCanReachPod(pod, corev1.ProtocolTCP, 53, policies, cilium)
			case "kubernetes":
				if cilium {
					reachable = oracleCanReachCiliumEntity("kube-apiserver", corev1.ProtocolTCP, 6443, cnp)
				} else {
					reachable = oracleCanReachAddress(netip.MustParseAddr("192.0.2.10"), corev1.ProtocolTCP, 6443, policies)
				}
			}
			if line.ID == "own" || line.ID == "agenthive" || line.ID == "dns" || line.ID == "kubernetes" {
				want := StateBlocked
				if reachable {
					want = StateAllowed
				}
				if line.State != want {
					t.Errorf("cilium=%v %s=%s, oracle=%s", cilium, line.ID, line.State, want)
				}
			}
		}
	}
}

func oracleClassState(class []netip.Prefix, policies []*networkingv1.NetworkPolicy) State {
	addresses := map[netip.Addr]bool{}
	for _, prefix := range class {
		addresses[prefix.Addr()] = true
		addresses[oracleLastAddress(prefix)] = true
	}
	for _, policy := range policies {
		for _, rule := range policy.Spec.Egress {
			for _, peer := range rule.To {
				if peer.IPBlock == nil {
					continue
				}
				prefix, err := netip.ParsePrefix(peer.IPBlock.CIDR)
				if err == nil {
					for _, address := range []netip.Addr{prefix.Addr(), oracleLastAddress(prefix)} {
						if addressInClass(address, class) {
							addresses[address] = true
						}
					}
				}
				for _, raw := range peer.IPBlock.Except {
					if prefix, err := netip.ParsePrefix(raw); err == nil {
						for _, address := range []netip.Addr{prefix.Addr(), oracleLastAddress(prefix)} {
							if addressInClass(address, class) {
								addresses[address] = true
							}
						}
					}
				}
			}
		}
	}
	if len(addresses) == 0 {
		return StateBlocked
	}
	any, all := false, true
	for address := range addresses {
		for _, protocol := range []corev1.Protocol{corev1.ProtocolTCP, corev1.ProtocolUDP} {
			for _, port := range []int32{53, 80, 443, 1234, 6443} {
				allowed := oracleCanReachAddress(address, protocol, port, policies)
				any = any || allowed
				all = all && allowed
			}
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

func oracleFamilyPrefixes(prefixes []netip.Prefix, families []AddressFamily) []netip.Prefix {
	set := map[AddressFamily]bool{}
	for _, family := range families {
		set[family] = true
	}
	var out []netip.Prefix
	for _, prefix := range prefixes {
		family := AddressFamilyIPv6
		if prefix.Addr().Is4() {
			family = AddressFamilyIPv4
		}
		if set[family] {
			out = append(out, prefix)
		}
	}
	return out
}

func oracleAddressClasses() map[string][]netip.Prefix {
	makePrefixes := func(values ...string) []netip.Prefix {
		out := make([]netip.Prefix, 0, len(values))
		for _, value := range values {
			out = append(out, netip.MustParsePrefix(value))
		}
		return out
	}
	return map[string][]netip.Prefix{
		"internet": makePrefixes("8.8.8.0/24", "1.1.1.0/24", "2606:4700::/32", "2001:4860::/32"),
		"private":  makePrefixes("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "fc00::/7"),
		"metadata": makePrefixes("169.254.169.254/32", "fd00:ec2::254/128"),
	}
}

func addressInClass(address netip.Addr, class []netip.Prefix) bool {
	for _, prefix := range class {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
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

func oracleCanReachAddress(address netip.Addr, protocol corev1.Protocol, port int32, policies []*networkingv1.NetworkPolicy) bool {
	for _, policy := range policies {
		if policy == nil || !oracleSelectsEgress(policy) {
			continue
		}
		for _, rule := range policy.Spec.Egress {
			if !oraclePortMatches(rule.Ports, protocol, port) {
				continue
			}
			if len(rule.To) == 0 {
				return true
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

func oracleClusterState(policies []*networkingv1.NetworkPolicy, cilium bool) State {
	pods := []oraclePod{
		{namespace: "hive-other", namespaceLabels: map[string]string{"kubernetes.io/metadata.name": "hive-other"}, labels: map[string]string{"app": "web"}, ip: netip.MustParseAddr("10.42.0.10")},
		{namespace: "hive-other", namespaceLabels: map[string]string{"kubernetes.io/metadata.name": "hive-other"}, labels: map[string]string{"app": "agent"}, ip: netip.MustParseAddr("10.42.0.20")},
		{namespace: "litellm", namespaceLabels: map[string]string{"kubernetes.io/metadata.name": "litellm"}, labels: map[string]string{"app": "web"}, ip: netip.MustParseAddr("10.42.0.200")},
		{namespace: "litellm", namespaceLabels: map[string]string{"kubernetes.io/metadata.name": "litellm"}, labels: map[string]string{"app": "proxy"}, ip: netip.MustParseAddr("10.42.0.210")},
		{namespace: "other-app", namespaceLabels: map[string]string{"kubernetes.io/metadata.name": "other-app"}, labels: map[string]string{"app": "api"}, ip: netip.MustParseAddr("10.42.0.220")},
	}
	any, all := false, true
	for _, pod := range pods {
		for _, protocol := range []corev1.Protocol{corev1.ProtocolTCP, corev1.ProtocolUDP} {
			for _, port := range []int32{53, 80, 443, 1234, 6443} {
				allowed := oracleCanReachPod(pod, protocol, port, policies, cilium)
				any = any || allowed
				all = all && allowed
			}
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

type oraclePod struct {
	namespace       string
	namespaceLabels map[string]string
	labels          map[string]string
	ip              netip.Addr
}

func oracleCanReachPod(pod oraclePod, protocol corev1.Protocol, port int32, policies []*networkingv1.NetworkPolicy, cilium bool) bool {
	for _, policy := range policies {
		if policy == nil || !oracleSelectsEgress(policy) {
			continue
		}
		for _, rule := range policy.Spec.Egress {
			if !oraclePortMatches(rule.Ports, protocol, port) {
				continue
			}
			if len(rule.To) == 0 {
				return true
			}
			for _, peer := range rule.To {
				if peer.IPBlock != nil {
					if cilium {
						continue
					}
					prefix, err := netip.ParsePrefix(peer.IPBlock.CIDR)
					if err != nil || !prefix.Contains(pod.ip) {
						continue
					}
					excluded := false
					for _, raw := range peer.IPBlock.Except {
						if prefix, err := netip.ParsePrefix(raw); err == nil && prefix.Contains(pod.ip) {
							excluded = true
						}
					}
					if !excluded {
						return true
					}
					continue
				}
				if peer.NamespaceSelector == nil {
					if peer.PodSelector != nil && pod.namespace == "hive-agent" && oracleSelectorMatches(peer.PodSelector, pod.labels) {
						return true
					}
					continue
				}
				if !oracleSelectorMatches(peer.NamespaceSelector, pod.namespaceLabels) {
					continue
				}
				if peer.PodSelector == nil || oracleSelectorMatches(peer.PodSelector, pod.labels) {
					return true
				}
			}
		}
	}
	return false
}

func oracleCanReachCiliumEntity(entity string, protocol corev1.Protocol, port int32, policies []*unstructured.Unstructured) bool {
	for _, policy := range policies {
		if policy == nil {
			continue
		}
		rules, _, _ := unstructured.NestedSlice(policy.Object, "spec", "egress")
		for _, raw := range rules {
			rule, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			entities, _, _ := unstructured.NestedStringSlice(rule, "toEntities")
			matches := false
			for _, candidate := range entities {
				if candidate == entity {
					matches = true
				}
			}
			if !matches {
				continue
			}
			entries, _, _ := unstructured.NestedSlice(rule, "toPorts")
			if len(entries) == 0 {
				return true
			}
			for _, rawEntry := range entries {
				entry, ok := rawEntry.(map[string]any)
				if !ok {
					continue
				}
				ports, _, _ := unstructured.NestedSlice(entry, "ports")
				for _, rawPort := range ports {
					item, ok := rawPort.(map[string]any)
					if !ok {
						continue
					}
					number, _, _ := unstructured.NestedString(item, "port")
					proto, _, _ := unstructured.NestedString(item, "protocol")
					if number == fmt.Sprint(port) && (proto == "" || proto == string(protocol)) {
						return true
					}
				}
			}
		}
	}
	return false
}

func oracleCanReachCiliumHost(host string, protocol corev1.Protocol, port int32, policies []*unstructured.Unstructured) bool {
	for _, policy := range policies {
		if policy == nil {
			continue
		}
		rules, _, _ := unstructured.NestedSlice(policy.Object, "spec", "egress")
		for _, raw := range rules {
			rule, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			fqdnEntries, _, _ := unstructured.NestedSlice(rule, "toFQDNs")
			matched := false
			for _, rawEntry := range fqdnEntries {
				entry, ok := rawEntry.(map[string]any)
				if !ok {
					continue
				}
				name, _, _ := unstructured.NestedString(entry, "matchName")
				pattern, _, _ := unstructured.NestedString(entry, "matchPattern")
				matched = matched || name == host || (pattern != "" && strings.HasSuffix(host, strings.TrimPrefix(pattern, "*")))
			}
			if matched && oracleCiliumPortsAllow(rule, protocol, port) {
				return true
			}
		}
	}
	return false
}

func oracleCiliumPortsAllow(rule map[string]any, protocol corev1.Protocol, port int32) bool {
	entries, _, _ := unstructured.NestedSlice(rule, "toPorts")
	if len(entries) == 0 {
		return true
	}
	for _, rawEntry := range entries {
		entry, ok := rawEntry.(map[string]any)
		if !ok {
			continue
		}
		ports, _, _ := unstructured.NestedSlice(entry, "ports")
		for _, rawPort := range ports {
			item, ok := rawPort.(map[string]any)
			if !ok {
				continue
			}
			number, _, _ := unstructured.NestedString(item, "port")
			proto, _, _ := unstructured.NestedString(item, "protocol")
			if number == fmt.Sprint(port) && (proto == "" || proto == string(protocol)) {
				return true
			}
		}
	}
	return false
}

func oracleSelectorMatches(selector *metav1.LabelSelector, values map[string]string) bool {
	compiled, err := metav1.LabelSelectorAsSelector(selector)
	return err == nil && compiled.Matches(labels.Set(values))
}

func oracleSelectsEgress(policy *networkingv1.NetworkPolicy) bool {
	for _, typ := range policy.Spec.PolicyTypes {
		if typ == networkingv1.PolicyTypeEgress {
			return true
		}
	}
	return false
}

func oraclePortMatches(ports []networkingv1.NetworkPolicyPort, protocol corev1.Protocol, port int32) bool {
	if len(ports) == 0 {
		return true
	}
	for _, item := range ports {
		itemProtocol := corev1.ProtocolTCP
		if item.Protocol != nil {
			itemProtocol = *item.Protocol
		}
		if itemProtocol != protocol {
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
