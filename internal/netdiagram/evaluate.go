package netdiagram

import (
	"encoding/json"
	"net/netip"
	"sort"
	"strings"

	"github.com/vadimzharov/agenthive/internal/egresspolicy"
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
	allNamespaces, allPorts, selectorAllNamespaces := false, false, false
	for _, policy := range in.Policies {
		if policy == nil || !selectsEgress(policy) {
			continue
		}
		capability := policy.Labels[egresspolicy.CapabilityLabel]
		preset := policy.Labels[egresspolicy.PresetLabel]
		for _, rule := range policy.Spec.Egress {
			if len(rule.To) == 0 {
				ports := policyPorts(rule.Ports)
				if len(ports) == 0 {
					allPorts = true
					allNamespaces = true
					for _, id := range []string{"internet", "private", "metadata"} {
						base[id] = Line{ID: id, State: StateAllowed, Reason: "policy", Places: []Place{{Kind: "cidr", Value: "all addresses"}}}
					}
				} else {
					for _, id := range []string{"internet", "private", "metadata"} {
						base[id] = Line{ID: id, State: StatePartly, Reason: "policy", Places: []Place{{Kind: "cidr", Value: "all addresses", Ports: ports}}}
					}
				}
				continue
			}
			ports := policyPorts(rule.Ports)
			for _, peer := range rule.To {
				if peer.IPBlock != nil {
					if capability == "k8s-sandbox" {
						kubernetesPlaces = append(kubernetesPlaces, Place{Kind: "cidr", Value: peer.IPBlock.CIDR, Ports: ports})
					}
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
					if len(ports) == 0 {
						selectorAllNamespaces = true
					} else {
						clusterPlaces = append(clusterPlaces, Place{Kind: "pods", Value: "all namespaces", Ports: ports})
					}
					continue
				}
				name := selector.MatchLabels["kubernetes.io/metadata.name"]
				place := Place{Kind: "namespace", Value: name, Ports: ports}
				if name == "" {
					encoded, _ := json.Marshal(selector)
					place.Kind = "pods"
					place.Value = string(encoded)
				}
				if preset != "" || (capability == "" && policy.Name != "allow-egress-base") {
					clusterPlaces = append(clusterPlaces, place)
				}
				if capability == "agenthive-access" || name == in.AgentHiveNamespace {
					agentPlaces = append(agentPlaces, place)
				}
				if name == "kube-system" && policy.Name == "allow-egress-base" {
					dnsPlaces = append(dnsPlaces, Place{Kind: "pods", Value: "kube-system/kube-dns", Ports: ports})
				}
				if capability == "k8s-sandbox" {
					value := "Kubernetes API"
					kind := "pods"
					if peer.IPBlock != nil {
						value = peer.IPBlock.CIDR
						kind = "cidr"
					}
					kubernetesPlaces = append(kubernetesPlaces, Place{Kind: kind, Value: value, Ports: ports})
				}
				if name != "" && in.Namespace != "" && name == in.Namespace+"-build" {
					ownPlaces = append(ownPlaces, place)
				}
			}
		}
	}
	if allNamespaces || selectorAllNamespaces {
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
			line := base["internet"]
			line.State = StatePartly
			line.Reason = "presets"
			line.Places = append(line.Places, places...)
			for _, policy := range in.Cilium {
				if policy == nil {
					continue
				}
				rules, _, _ := unstructured.NestedSlice(policy.Object, "spec", "egress")
				hasHosts := false
				for _, raw := range rules {
					rule, ok := raw.(map[string]any)
					if !ok {
						continue
					}
					fqdn, _, _ := unstructured.NestedSlice(rule, "toFQDNs")
					if len(fqdn) > 0 {
						hasHosts = true
					}
				}
				if hasHosts {
					line.Rules = append(line.Rules, policy.GetName())
					if preset := policy.GetLabels()[egresspolicy.PresetLabel]; preset != "" {
						line.Presets = append(line.Presets, preset)
					}
				}
			}
			base["internet"] = line
		}
		for _, policy := range in.Cilium {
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
				for _, entity := range entities {
					if entity == "kube-apiserver" {
						line := Line{ID: "kubernetes", State: StatePartly, Reason: "cilium-entity", Places: []Place{{Kind: "pods", Value: "kube-apiserver"}}, Rules: []string{policy.GetName()}}
						base["kubernetes"] = line
					}
				}
			}
		}
	}
	if len(in.PodCIDRs) > 0 {
		podState, podPlaces := addressState(in.PodCIDRs, in.Policies)
		if podState != StateBlocked && !in.HasCilium {
			base["cluster"] = Line{ID: "cluster", State: podState, Reason: "pod-cidr", Places: podPlaces}
		}
	}
	if len(in.PodCIDRs) == 0 && !in.HasCilium && base["private"].State != StateBlocked {
		state := StatePartly
		if base["private"].State == StateAllowed {
			state = StateAllowed
		}
		base["cluster"] = Line{ID: "cluster", State: state, Reason: "private-ranges", Places: base["private"].Places}
	}
	if in.HasCilium { // IP ranges do not select pods in the cluster under Cilium.
		if len(clusterPlaces) == 0 && !allNamespaces {
			base["cluster"] = Line{ID: "cluster", State: StateBlocked, Reason: "policy"}
		}
	}
	if len(kubernetesPlaces) > 0 {
		base["kubernetes"] = lineForPlaces("kubernetes", kubernetesPlaces)
	}
	if len(ownPlaces) > 0 {
		for _, place := range ownPlaces {
			if len(place.Ports) == 0 {
				base["own"] = Line{ID: "own", State: StateAllowed, Reason: "policy", Places: ownPlaces}
				break
			}
		}
	}
	if len(dnsPlaces) > 0 {
		base["dns"] = Line{ID: "dns", State: StateAllowed, Reason: "base-policy", Places: dnsPlaces}
	}
	for id, line := range base {
		for _, policy := range in.Policies {
			if policy == nil || !selectsEgress(policy) || !policyRelevantForLine(id, policy, in) {
				continue
			}
			line.Rules = append(line.Rules, policy.Name)
			if name := policy.Labels[egresspolicy.PresetLabel]; name != "" {
				line.Presets = append(line.Presets, name)
			}
		}
		base[id] = line
	}
	if len(agentPlaces) == 0 {
		delete(base, "agenthive")
	}
	if len(kubernetesPlaces) == 0 {
		delete(base, "kubernetes")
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

func policyRelevantForLine(id string, policy *networkingv1.NetworkPolicy, in EgressInput) bool {
	preset := policy.Labels[egresspolicy.PresetLabel]
	capability := policy.Labels[egresspolicy.CapabilityLabel]
	if id == "dns" {
		return policy.Name == "allow-egress-base"
	}
	if id == "agenthive" {
		return capability == "agenthive-access"
	}
	if id == "kubernetes" {
		return capability == "k8s-sandbox"
	}
	if id == "own" {
		return policy.Name == "allow-egress-same-namespace" || capability == "buildkit"
	}
	if id == "cluster" && (policy.Name == "allow-egress-base" || capability != "") {
		return false
	}
	if preset == "" && id != "cluster" {
		return false
	}
	for _, rule := range policy.Spec.Egress {
		if len(rule.To) == 0 {
			return true
		}
	}
	if id == "cluster" {
		for _, rule := range policy.Spec.Egress {
			for _, peer := range rule.To {
				if peer.NamespaceSelector != nil || peer.IPBlock != nil {
					return true
				}
			}
		}
		return false
	}
	var targets []netip.Prefix
	switch id {
	case "internet":
		targets = publicPrefixes()
	case "private":
		targets = privatePrefixes()
	case "metadata":
		targets = metadataPrefixes()
	default:
		return false
	}
	state, _ := addressState(targets, []*networkingv1.NetworkPolicy{policy})
	return state != StateBlocked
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
				entry, ok := item.(map[string]any)
				if !ok {
					continue
				}
				host, _, _ := unstructured.NestedString(entry, "matchName")
				if host == "" {
					host, _, _ = unstructured.NestedString(entry, "matchPattern")
				}
				if host != "" && host != "*" {
					out = append(out, Place{Kind: "host", Value: host, Ports: ciliumPorts(rule)})
				}
			}
		}
	}
	return out
}

func ciliumPorts(rule map[string]any) []string {
	out := []string{}
	ports, _, _ := unstructured.NestedSlice(rule, "toPorts")
	for _, raw := range ports {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		items, _, _ := unstructured.NestedSlice(entry, "ports")
		for _, item := range items {
			port, ok := item.(map[string]any)
			if !ok {
				continue
			}
			number, _, _ := unstructured.NestedString(port, "port")
			proto, _, _ := unstructured.NestedString(port, "protocol")
			if number != "" {
				out = append(out, proto+" "+number)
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
					for _, target := range targets {
						if prefixOverlaps(part, target) {
							places = append(places, Place{Kind: "cidr", Value: part.String(), Ports: ports})
							hasMatch = true
							break
						}
					}
					if len(ports) == 0 {
						allowed = append(allowed, part)
					}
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
func publicPrefixes() []netip.Prefix {
	v4 := parsePrefixes("0.0.0.0/0")
	v4 = excludePrefixes(v4, parsePrefixes("0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4"))
	v6 := parsePrefixes("::/0")
	v6 = excludePrefixes(v6, parsePrefixes("::/128", "::1/128", "64:ff9b:1::/48", "100::/64", "2001:db8::/32", "fc00::/7", "fe80::/10", "ff00::/8"))
	return append(v4, v6...)
}
func excludePrefixes(roots, excludes []netip.Prefix) []netip.Prefix {
	out := []netip.Prefix{}
	for _, root := range roots {
		out = append(out, subtractPrefixes(root, excludes)...)
	}
	return out
}
func prefixOverlaps(a, b netip.Prefix) bool {
	if a.Addr().Is4() != b.Addr().Is4() {
		return false
	}
	return a.Contains(b.Addr()) || b.Contains(a.Addr())
}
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
	if strings.HasSuffix(namespace, "-build") {
		return []Line{{ID: "agenthive", State: StateBlocked, Reason: "build-ingress"}, {ID: "public", State: StateBlocked, Reason: "build-ingress"}, {ID: "agents", State: StateAllowed, Reason: "buildkit", Places: []Place{{Kind: "namespace", Value: strings.TrimSuffix(namespace, "-build"), Ports: []string{"TCP 1234"}}}}, {ID: "cluster", State: StateBlocked, Reason: "build-ingress"}, {ID: "self", State: StateBlocked, Reason: "build-ingress"}, {ID: "others", State: StateBlocked, Reason: "build-ingress"}}
	}
	if !hasPorts {
		return blockedIngress("no-ports")
	}
	if mode == "open" {
		return openIngress()
	}
	allowPolicies := []*networkingv1.NetworkPolicy{}
	for _, p := range policies {
		if p == nil || (p.Name != "allow-exposed-ports" && !strings.HasSuffix(p.Name, "-from-fleet-peers")) {
			continue
		}
		for _, typ := range p.Spec.PolicyTypes {
			if typ == networkingv1.PolicyTypeIngress {
				allowPolicies = append(allowPolicies, p)
				break
			}
		}
	}
	peers := []networkingv1.NetworkPolicyPeer{}
	for _, p := range allowPolicies {
		for _, rule := range p.Spec.Ingress {
			peers = append(peers, rule.From...)
		}
	}
	agentHive, sameNS, allNamespaces := false, false, false
	configured := []Place{}
	for _, peer := range peers {
		if peer.IPBlock != nil {
			configured = append(configured, Place{Kind: "cidr", Value: peer.IPBlock.CIDR})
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
			if name == agentHiveNamespace {
				agentHive = true
				continue
			}
			if name == namespace || name == namespace+"-sandbox" {
				sameNS = true
				continue
			}
			configured = append(configured, Place{Kind: "namespace", Value: name})
			continue
		}
		encoded, _ := json.Marshal(selector)
		configured = append(configured, Place{Kind: "pods", Value: string(encoded)})
	}
	peerState := StateBlocked
	if allNamespaces {
		peerState = StateAllowed
	} else if len(configured) > 0 {
		peerState = StatePartly
	}
	publicState, publicReason := StateProblem, "no-ingress-peer"
	if len(configured) > 0 || allNamespaces || gateway {
		publicState, publicReason = StatePartly, "ingress-peers"
	}
	publicPlaces := append([]Place(nil), configured...)
	if gateway {
		publicPlaces = append(publicPlaces, Place{Kind: "gateway", Value: "Cilium ingress"})
	}
	agentHiveState := StateBlocked
	if agentHive {
		agentHiveState = StateAllowed
	}
	selfState := StateBlocked
	if sameNS {
		selfState = StateAllowed
	}
	return []Line{{ID: "agenthive", State: agentHiveState, Reason: "policy"}, {ID: "public", State: publicState, Reason: publicReason, Places: publicPlaces}, {ID: "agents", State: peerState, Reason: "policy", Places: configured}, {ID: "cluster", State: peerState, Reason: "policy", Places: configured}, {ID: "self", State: selfState, Reason: "policy"}, {ID: "others", State: peerState, Reason: "policy", Places: configured}}
}
func blockedIngress(reason string) []Line {
	return []Line{{ID: "agenthive", State: StateBlocked, Reason: reason}, {ID: "public", State: StateBlocked, Reason: reason}, {ID: "agents", State: StateBlocked, Reason: reason}, {ID: "cluster", State: StateBlocked, Reason: reason}, {ID: "self", State: StateBlocked, Reason: reason}, {ID: "others", State: StateBlocked, Reason: reason}}
}
func openIngress() []Line {
	out := blockedIngress("open")
	for i := range out {
		out[i].State = StateAllowed
	}
	return out
}
