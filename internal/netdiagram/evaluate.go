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
	Policies  []*networkingv1.NetworkPolicy
	Cilium    []*unstructured.Unstructured
	HasCilium bool
}

// AnalyzeEgress reports broad destination classes from the applied policies.
// It intentionally describes policy intent, not observed connectivity.
func AnalyzeEgress(in EgressInput) []Line {
	hasEgressPolicy := false
	for _, policy := range in.Policies {
		if policy != nil && selectsEgress(policy) {
			hasEgressPolicy = true
		}
	}
	if !hasEgressPolicy && len(in.Cilium) == 0 {
		return []Line{
			{ID: "internet", State: StateAllowed, Reason: "open"},
			{ID: "private", State: StateAllowed, Reason: "open"},
			{ID: "metadata", State: StateAllowed, Reason: "open"},
			{ID: "cluster", State: StateAllowed, Reason: "open"},
			{ID: "own", State: StateAllowed, Reason: "open"},
			{ID: "kubernetes", State: StateAllowed, Reason: "open"},
			{ID: "agenthive", State: StateAllowed, Reason: "open"},
			{ID: "dns", State: StateAllowed, Reason: "open"},
		}
	}
	all := []Line{}
	for _, item := range []struct {
		id       string
		prefixes []netip.Prefix
	}{{"internet", publicPrefixes()}, {"private", privatePrefixes()}, {"metadata", metadataPrefixes()}} {
		state, places := addressState(item.prefixes, in.Policies)
		if in.HasCilium && item.id == "internet" && len(in.Cilium) > 0 {
			state, places = StatePartly, ciliumPlaces(in.Cilium)
		}
		all = append(all, Line{ID: item.id, State: state, Reason: "policy", Places: places})
	}
	// Selector destinations are reported from the actual egress peers.
	var namespaces, pods []string
	for _, p := range in.Policies {
		if p == nil || !selectsEgress(p) {
			continue
		}
		for _, rule := range p.Spec.Egress {
			if len(rule.To) == 0 {
				all = append(all[:3], Line{ID: "internet", State: StateAllowed, Reason: "policy"}, Line{ID: "private", State: StateAllowed, Reason: "policy"}, Line{ID: "metadata", State: StateAllowed, Reason: "policy"})
				continue
			}
			for _, peer := range rule.To {
				if peer.NamespaceSelector != nil {
					namespaces = append(namespaces, "namespace selector")
				}
				if peer.PodSelector != nil && peer.NamespaceSelector == nil {
					pods = append(pods, "same namespace")
				}
			}
		}
	}
	clusterState := StateBlocked
	if len(namespaces) > 0 {
		clusterState = StatePartly
	}
	if in.HasCilium {
		// Cilium IP ranges do not select cluster pods; only explicit selectors do.
		clusterState = StateBlocked
		if len(namespaces) > 0 {
			clusterState = StatePartly
		}
	}
	all = append(all,
		Line{ID: "cluster", State: clusterState, Reason: "policy", Places: uniquePlaces("namespace", namespaces)},
		Line{ID: "own", State: StatePartly, Reason: "same-namespace", Places: []Place{{Kind: "pods", Value: "same namespace"}}},
		Line{ID: "kubernetes", State: StateBlocked, Reason: "policy"},
		Line{ID: "agenthive", State: StateBlocked, Reason: "policy"},
		Line{ID: "dns", State: StatePartly, Reason: "policy", Places: []Place{{Kind: "pods", Value: "kube-system/kube-dns", Ports: []string{"UDP 53", "TCP 53"}}}},
	)
	return all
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
	for _, p := range policies {
		if p == nil || !selectsEgress(p) {
			continue
		}
		for _, rule := range p.Spec.Egress {
			for _, peer := range rule.To {
				if peer.IPBlock != nil {
					prefix, err := netip.ParsePrefix(peer.IPBlock.CIDR)
					if err == nil {
						allowed = append(allowed, prefix.Masked())
					}
				}
			}
		}
	}
	if len(allowed) == 0 {
		return StateBlocked, nil
	}
	covered := true
	for _, target := range targets {
		if !prefixCovered(target, allowed) {
			covered = false
			break
		}
	}
	places := make([]Place, 0, len(allowed))
	for _, p := range allowed {
		places = append(places, Place{Kind: "cidr", Value: p.String()})
	}
	if covered {
		return StateAllowed, places
	}
	return StatePartly, places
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
func AnalyzeIngress(namespace, mode string, policies []*networkingv1.NetworkPolicy, gateway bool, hasPorts bool) []Line {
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
			if name == "agenthive" {
				agentHive = true
			}
		}
	}
	publicState, publicReason := StateBlocked, "no-peers"
	if len(places) > 0 {
		publicState, publicReason = StatePartly, "ingress-peers"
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
