package netdiagram

import (
	"net/netip"
	"sort"

	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// EgressInput is the policy state for one workload. A nil policy slice means
// egress is open; an empty but non-nil slice means no policy was found.
type EgressInput struct {
	Namespace          string
	AgentHiveNamespace string
	PodCIDRs           []netip.Prefix
	Policies           []*networkingv1.NetworkPolicy
	Cilium             []*unstructured.Unstructured
	HasCilium          bool
}

// AnalyzeEgress reports broad destination classes from the applied policies.
// It intentionally describes policy intent, not observed connectivity.
func AnalyzeEgress(in EgressInput) []Line {
	base := map[string]Line{}
	for _, item := range []struct {
		id       string
		prefixes []netip.Prefix
	}{{"internet", publicPrefixes()}, {"private", privatePrefixes()}, {"metadata", metadataPrefixes()}} {
		state, places := addressState(item.prefixes, in.Policies)
		base[item.id] = Line{ID: item.id, State: state, Reason: "policy", Places: places}
	}
	hasPolicy := false
	for _, policy := range in.Policies {
		if policy != nil && selectsEgress(policy) {
			hasPolicy = true
		}
	}
	if !hasPolicy && len(in.Cilium) == 0 {
		for _, id := range []string{"internet", "private", "metadata", "cluster", "own", "kubernetes", "agenthive", "dns"} {
			base[id] = Line{ID: id, State: StateAllowed, Reason: "open"}
		}
		return orderedLines(base)
	}
	clusterPlaces, agentPlaces, dnsPlaces, kubernetesPlaces, ownPlaces := []Place{}, []Place{}, []Place{}, []Place{}, []Place{}
	allNamespaces, allPorts := false, false
	for _, policy := range in.Policies {
		if policy == nil || !selectsEgress(policy) {
			continue
		}
		for _, rule := range policy.Spec.Egress {
			if len(rule.To) == 0 {
				if len(rule.Ports) == 0 {
					allPorts = true
					allNamespaces = true
				}
				continue
			}
			ports := policyPorts(rule.Ports)
			for _, peer := range rule.To {
				if peer.IPBlock != nil {
					continue
				}
				if peer.NamespaceSelector == nil && peer.PodSelector != nil {
					ownPlaces = append(ownPlaces, Place{Kind: "pods", Value: "same namespace", Ports: ports})
					continue
				}
				if peer.NamespaceSelector == nil {
					continue
				}
				selector := peer.NamespaceSelector
				if len(selector.MatchLabels) == 0 && len(selector.MatchExpressions) == 0 {
					allNamespaces = true
					continue
				}
				name := selector.MatchLabels["kubernetes.io/metadata.name"]
				place := Place{Kind: "namespace", Value: name, Ports: ports}
				if name == "" {
					place.Value = "namespace selector"
				}
				clusterPlaces = append(clusterPlaces, place)
				if name == in.AgentHiveNamespace {
					agentPlaces = append(agentPlaces, place)
				}
				if name == "kube-system" {
					dnsPlaces = append(dnsPlaces, Place{Kind: "pods", Value: "kube-system/kube-dns", Ports: ports})
					kubernetesPlaces = append(kubernetesPlaces, place)
				}
				if name != "" && in.Namespace != "" && name == in.Namespace+"-build" {
					ownPlaces = append(ownPlaces, place)
				}
			}
		}
	}
	if allNamespaces {
		base["cluster"] = Line{ID: "cluster", State: StateAllowed, Reason: "policy"}
		base["agenthive"] = Line{ID: "agenthive", State: StateAllowed, Reason: "policy"}
		base["dns"] = Line{ID: "dns", State: StateAllowed, Reason: "policy"}
		base["kubernetes"] = Line{ID: "kubernetes", State: StateAllowed, Reason: "policy"}
	} else {
		base["cluster"] = lineForPlaces("cluster", clusterPlaces)
		base["agenthive"] = lineForPlaces("agenthive", agentPlaces)
		base["dns"] = lineForPlaces("dns", dnsPlaces)
		base["kubernetes"] = lineForPlaces("kubernetes", kubernetesPlaces)
	}
	if allPorts {
		base["own"] = Line{ID: "own", State: StateAllowed, Reason: "policy"}
	} else {
		base["own"] = lineForPlaces("own", ownPlaces)
	}
	if in.HasCilium && len(in.Cilium) > 0 {
		places := ciliumPlaces(in.Cilium)
		if len(places) > 0 {
			base["internet"] = Line{ID: "internet", State: StatePartly, Reason: "presets", Places: places}
		}
	}
	if len(in.PodCIDRs) > 0 {
		podState, podPlaces := addressState(in.PodCIDRs, in.Policies)
		if podState != StateBlocked && !in.HasCilium {
			base["cluster"] = Line{ID: "cluster", State: podState, Reason: "pod-cidr", Places: podPlaces}
		}
	}
	if in.HasCilium { // IP ranges do not select pods in the cluster under Cilium.
		if len(clusterPlaces) == 0 && !allNamespaces {
			base["cluster"] = Line{ID: "cluster", State: StateBlocked, Reason: "policy"}
		}
	}
	return orderedLines(base)
}

func orderedLines(lines map[string]Line) []Line {
	ids := []string{"internet", "private", "metadata", "cluster", "own", "kubernetes", "agenthive", "dns"}
	out := make([]Line, 0, len(ids))
	for _, id := range ids {
		if line, ok := lines[id]; ok {
			out = append(out, line)
		}
	}
	return out
}
func policyPorts(ports []networkingv1.NetworkPolicyPort) []string {
	out := make([]string, 0, len(ports))
	for _, p := range ports {
		proto := "TCP"
		if p.Protocol != nil {
			proto = string(*p.Protocol)
		}
		value := ""
		if p.Port != nil {
			value = p.Port.String()
		}
		if value != "" {
			out = append(out, proto+" "+value)
		}
	}
	return out
}
func lineForPlaces(id string, places []Place) Line {
	if len(places) == 0 {
		return Line{ID: id, State: StateBlocked, Reason: "policy"}
	}
	return Line{ID: id, State: StatePartly, Reason: "policy", Places: places}
}

func selectsEgress(p *networkingv1.NetworkPolicy) bool {
	for _, typ := range p.Spec.PolicyTypes {
		if typ == networkingv1.PolicyTypeEgress {
			return true
		}
	}
	return false
}

func ciliumPlaces(policies []*unstructured.Unstructured) []Place {
	var out []Place
	for _, p := range policies {
		if p == nil {
			continue
		}
		rules, _, _ := unstructured.NestedSlice(p.Object, "spec", "egress")
		for _, raw := range rules {
			rule, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			fqdn, _, _ := unstructured.NestedSlice(rule, "toFQDNs")
			for _, item := range fqdn {
				host, _, _ := unstructured.NestedString(item.(map[string]any), "matchName")
				if host != "" {
					out = append(out, Place{Kind: "host", Value: host})
				}
			}
		}
	}
	return out
}

func uniquePlaces(kind string, values []string) []Place {
	set := map[string]bool{}
	for _, v := range values {
		set[v] = true
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]Place, 0, len(keys))
	for _, k := range keys {
		out = append(out, Place{Kind: kind, Value: k})
	}
	return out
}

func addressState(targets []netip.Prefix, policies []*networkingv1.NetworkPolicy) (State, []Place) {
	var allowed []netip.Prefix
	var places []Place
	hasMatch := false
	for _, p := range policies {
		if p == nil || !selectsEgress(p) {
			continue
		}
		for _, rule := range p.Spec.Egress {
			for _, peer := range rule.To {
				if peer.IPBlock == nil {
					continue
				}
				prefix, err := netip.ParsePrefix(peer.IPBlock.CIDR)
				if err != nil {
					continue
				}
				prefix = prefix.Masked()
				excepts := []netip.Prefix{}
				for _, raw := range peer.IPBlock.Except {
					if ex, e := netip.ParsePrefix(raw); e == nil {
						excepts = append(excepts, ex.Masked())
					}
				}
				parts := subtractPrefixes(prefix, excepts)
				ports := policyPorts(rule.Ports)
				for _, part := range parts {
					places = append(places, Place{Kind: "cidr", Value: part.String(), Ports: ports})
					if len(ports) == 0 {
						allowed = append(allowed, part)
					}
				}
				if len(parts) > 0 {
					hasMatch = true
				}
			}
		}
	}
	if !hasMatch {
		return StateBlocked, nil
	}
	fully := true
	for _, target := range targets {
		if !prefixCovered(target, allowed) {
			fully = false
			break
		}
	}
	if fully {
		return StateAllowed, places
	}
	return StatePartly, places
}

func subtractPrefixes(root netip.Prefix, excludes []netip.Prefix) []netip.Prefix {
	blocked := false
	overlap := false
	for _, ex := range excludes {
		if ex.Addr().Is4() != root.Addr().Is4() {
			continue
		}
		if ex.Bits() <= root.Bits() && ex.Contains(root.Addr()) {
			blocked = true
			break
		}
		if root.Bits() <= ex.Bits() && root.Contains(ex.Addr()) {
			overlap = true
		}
	}
	if blocked {
		return nil
	}
	if !overlap {
		return []netip.Prefix{root}
	}
	if root.Bits() == root.Addr().BitLen() {
		return nil
	}
	left, right := split(root)
	out := subtractPrefixes(left, excludes)
	return append(out, subtractPrefixes(right, excludes)...)
}

func prefixCovered(target netip.Prefix, allowed []netip.Prefix) bool {
	for _, p := range allowed {
		if p.Addr().Is4() == target.Addr().Is4() && p.Bits() <= target.Bits() && p.Contains(target.Addr()) {
			return true
		}
	}
	if target.Bits() == target.Addr().BitLen() {
		return false
	}
	left, right := split(target)
	return prefixCovered(left, allowed) && prefixCovered(right, allowed)
}

func split(p netip.Prefix) (netip.Prefix, netip.Prefix) {
	bits := p.Bits() + 1
	a := p.Addr()
	b := a
	idx := p.Bits()
	bytes := a.As16()
	if a.Is4() {
		v := a.As4()
		bytes = [16]byte{}
		copy(bytes[12:], v[:])
		idx += 96
	}
	bytes[idx/8] ^= byte(1 << (7 - idx%8))
	if a.Is4() {
		var v [4]byte
		copy(v[:], bytes[12:])
		b = netip.AddrFrom4(v)
	} else {
		b = netip.AddrFrom16(bytes)
	}
	return netip.PrefixFrom(a, bits).Masked(), netip.PrefixFrom(b, bits).Masked()
}

func privatePrefixes() []netip.Prefix {
	return parsePrefixes("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "fc00::/7")
}
func metadataPrefixes() []netip.Prefix {
	return parsePrefixes("169.254.169.254/32", "fd00:ec2::254/128")
}
func publicPrefixes() []netip.Prefix { return parsePrefixes("0.0.0.0/0", "::/0") }
func parsePrefixes(values ...string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(values))
	for _, v := range values {
		if p, err := netip.ParsePrefix(v); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// AnalyzeIngress derives source lines from the ingress policy applied to a
// workload. mode is the effective fleet ingress mode.
func AnalyzeIngress(namespace, agentHiveNamespace, mode string, policies []*networkingv1.NetworkPolicy, gateway bool, hasPorts bool) []Line {
	if !hasPorts {
		return []Line{{ID: "agenthive", State: StateBlocked, Reason: "no-ports"}, {ID: "public", State: StateBlocked, Reason: "no-ports"}, {ID: "agents", State: StateBlocked, Reason: "no-ports"}, {ID: "cluster", State: StateBlocked, Reason: "no-ports"}, {ID: "self", State: StateBlocked, Reason: "no-ports"}, {ID: "others", State: StateBlocked, Reason: "no-ports"}}
	}
	if mode == "open" || len(policies) == 0 {
		return []Line{{ID: "agenthive", State: StateAllowed, Reason: "open"}, {ID: "public", State: StateAllowed, Reason: "open"}, {ID: "agents", State: StateAllowed, Reason: "open"}, {ID: "cluster", State: StateAllowed, Reason: "open"}, {ID: "self", State: StateAllowed, Reason: "open"}, {ID: "others", State: StateAllowed, Reason: "open"}}
	}
	peers := []networkingv1.NetworkPolicyPeer{}
	for _, p := range policies {
		if p == nil {
			continue
		}
		for _, typ := range p.Spec.PolicyTypes {
			if typ != networkingv1.PolicyTypeIngress {
				continue
			}
			for _, rule := range p.Spec.Ingress {
				peers = append(peers, rule.From...)
			}
		}
	}
	agentHive, sameNS, allNamespaces := false, false, false
	var places []Place
	for _, peer := range peers {
		if peer.IPBlock != nil {
			places = append(places, Place{Kind: "cidr", Value: peer.IPBlock.CIDR})
			continue
		}
		if peer.NamespaceSelector == nil && peer.PodSelector != nil {
			sameNS = true
			continue
		}
		if peer.NamespaceSelector == nil {
			continue
		}
		selector := peer.NamespaceSelector
		if len(selector.MatchLabels) == 0 && len(selector.MatchExpressions) == 0 {
			allNamespaces = true
			continue
		}
		if name := selector.MatchLabels["kubernetes.io/metadata.name"]; name != "" {
			places = append(places, Place{Kind: "namespace", Value: name})
			if name == agentHiveNamespace {
				agentHive = true
			}
		}
	}
	publicState, publicReason := StateBlocked, "no-peers"
	if len(places) > 0 || allNamespaces {
		publicState, publicReason = StatePartly, "ingress-peers"
		if allNamespaces {
			places = append(places, Place{Kind: "pods", Value: "all namespaces"})
		}
	}
	if gateway {
		publicState, publicReason = StatePartly, "gateway"
	}
	if publicState == StateBlocked && !gateway {
		publicState, publicReason = StateProblem, "no-ingress-peer"
	}
	state := StateBlocked
	if allNamespaces {
		state = StateAllowed
	} else if len(places) > 0 {
		state = StatePartly
	}
	agentHiveState := StateBlocked
	if agentHive {
		agentHiveState = StateAllowed
	}
	selfState := StateBlocked
	if sameNS {
		selfState = StateAllowed
	}
	return []Line{{ID: "agenthive", State: agentHiveState, Reason: "policy"}, {ID: "public", State: publicState, Reason: publicReason, Places: places}, {ID: "agents", State: state, Reason: "policy", Places: places}, {ID: "cluster", State: state, Reason: "policy", Places: places}, {ID: "self", State: selfState, Reason: "policy"}, {ID: "others", State: state, Reason: "policy", Places: places}}
}
