package netdiagram

import (
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/egresspolicy"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// EgressInput is the policy state for one workload. A nil policy slice means
// egress is open; an empty but non-nil slice means no policy was found.
type EgressInput struct {
	Namespace          string
	AgentHiveNamespace string
	PodCIDRs           []netip.Prefix
	AddressFamilies    []AddressFamily
	Policies           []*networkingv1.NetworkPolicy
	Cilium             []*unstructured.Unstructured
	HasCilium          bool
	Proxied            bool
	ProxyDown          bool
	PresetsNotApplied  []string
}

// AnalyzeEgress reports broad destination classes from the applied policies.
// It intentionally describes policy intent, not observed connectivity.
func AnalyzeEgress(in EgressInput) []Line {
	families := addressFamilies(in)
	presetPolicies := make([]*networkingv1.NetworkPolicy, 0, len(in.Policies))
	for _, policy := range in.Policies {
		if policy != nil && policy.Labels[egresspolicy.PresetLabel] != "" {
			presetPolicies = append(presetPolicies, policy)
		}
	}
	base := map[string]Line{}
	for _, item := range []struct {
		id       string
		prefixes []netip.Prefix
	}{{"internet", filterAddressFamilies(publicPrefixes(), families)}, {"private", filterAddressFamilies(privatePrefixes(), families)}, {"metadata", filterAddressFamilies(metadataPrefixes(), families)}} {
		state, places := addressState(item.prefixes, presetPolicies)
		if state == StateAllowed {
			places = nil
		}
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
		return proxyLines(orderedLines(base), in, presetPolicies)
	}
	clusterPlaces, agentPlaces, dnsPlaces, kubernetesPlaces, ownPlaces := []Place{}, []Place{}, []Place{}, []Place{}, []Place{}
	kubernetesCilium := false
	allNamespaces, allPorts, selectorAllNamespaces := false, false, false
	allDestinationPorts := []string(nil)
	for _, policy := range in.Policies {
		// The way to the proxy is the Internet line, not another app in the
		// cluster or AgentHive's API.
		if policy == nil || !selectsEgress(policy) || policy.Name == egresspolicy.ProxyPolicyName {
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
				} else {
					allDestinationPorts = append(allDestinationPorts, ports...)
				}
				continue
			}
			ports := policyPorts(rule.Ports)
			for _, peer := range rule.To {
				if peer.IPBlock != nil {
					if policy.Labels[egresspolicy.KubeAPIServerLabel] == "true" {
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
				name := selector.MatchLabels["kubernetes.io/metadata.name"]
				podSelector := peer.PodSelector
				podLabels := selectorLabels(podSelector, false)
				namespaceLabels := selectorLabels(selector, true)
				if name == "" && len(namespaceLabels) == 0 && len(podLabels) == 0 {
					if len(ports) == 0 {
						selectorAllNamespaces = true
					} else {
						clusterPlaces = append(clusterPlaces, Place{Kind: "pods", Value: "all namespaces", PodLabels: podLabels, Ports: ports})
					}
					continue
				}
				place := Place{Kind: "namespace", Value: name, Namespace: name, NamespaceLabels: namespaceLabels, PodLabels: podLabels, Ports: ports}
				if name == "" {
					place.Kind = "pods"
					place.Value = "selected namespaces"
				}
				if preset != "" || (capability == "" && policy.Name != "allow-egress-base") {
					clusterPlaces = append(clusterPlaces, place)
				}
				// A preset that opens AgentHive's namespace is a choice, shown on the
				// cluster line, not a connection the agent always has.
				if preset == "" && (capability == "agenthive-access" || name == in.AgentHiveNamespace) {
					agentPlaces = append(agentPlaces, place)
				}
				if name == "kube-system" && policy.Name == "allow-egress-base" {
					dnsPlaces = append(dnsPlaces, Place{Kind: "pods", Value: "kube-system/kube-dns", Ports: ports})
				}
				if policy.Labels[egresspolicy.KubeAPIServerLabel] == "true" {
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
	if len(allDestinationPorts) > 0 {
		for _, id := range []string{"internet", "private", "metadata"} {
			line := base[id]
			if line.State != StateAllowed {
				line.State = StatePartly
				line.Places = append(line.Places, Place{Kind: "cidr", Value: "all addresses", Ports: allDestinationPorts})
				base[id] = line
			}
		}
		if !allNamespaces && !selectorAllNamespaces {
			clusterPlaces = append(clusterPlaces, Place{Kind: "pods", Value: "all namespaces", Ports: allDestinationPorts})
		}
	}
	if allPorts {
		for _, id := range []string{"internet", "private", "metadata"} {
			base[id] = Line{ID: id, State: StateAllowed, Reason: "policy"}
		}
	}
	if allNamespaces || selectorAllNamespaces {
		base["cluster"] = Line{ID: "cluster", State: StateAllowed, Reason: "policy"}
		base["agenthive"] = Line{ID: "agenthive", State: StateAllowed, Reason: "policy"}
		base["dns"] = Line{ID: "dns", State: StateAllowed, Reason: "policy"}
		base["kubernetes"] = Line{ID: "kubernetes", State: StateAllowed, Reason: "policy"}
	} else {
		base["cluster"] = lineForPlaces("cluster", clusterPlaces)
		base["agenthive"] = lineForRequirement("agenthive", agentPlaces)
		base["dns"] = lineForRequirement("dns", dnsPlaces)
		base["kubernetes"] = lineForRequirement("kubernetes", kubernetesPlaces)
	}
	if allPorts {
		base["own"] = Line{ID: "own", State: StateAllowed, Reason: "policy"}
	} else {
		base["own"] = lineForRequirement("own", ownPlaces)
	}
	if in.HasCilium && len(in.Cilium) > 0 {
		places := ciliumPlaces(in.Cilium)
		if len(places) > 0 {
			line := base["internet"]
			fullyOpen := line.State == StateAllowed
			if !fullyOpen {
				line.State = StatePartly
				line.Reason = "presets"
			}
			if !fullyOpen {
				line.Places = append(line.Places, places...)
			}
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
						line := Line{ID: "kubernetes", State: StateAllowed, Reason: "cilium-entity", Places: []Place{{Kind: "pods", Value: "kube-apiserver", Ports: ciliumPorts(rule)}}, Rules: []string{policy.GetName()}}
						base["kubernetes"] = line
						kubernetesCilium = true
					}
				}
			}
		}
	}
	if len(in.PodCIDRs) > 0 {
		podState, podPlaces := addressState(in.PodCIDRs, presetPolicies)
		if podState != StateBlocked && !in.HasCilium {
			current := base["cluster"]
			switch {
			case current.State == StateAllowed:
				// A CIDR rule cannot reduce access already opened by a namespace selector.
			case podState == StateAllowed:
				base["cluster"] = Line{ID: "cluster", State: StateAllowed, Reason: "pod-cidr"}
			case current.State == StateBlocked:
				base["cluster"] = Line{ID: "cluster", State: StatePartly, Reason: "pod-cidr", Places: podPlaces}
			default:
				current.Places = mergePlaces(current.Places, podPlaces)
				base["cluster"] = current
			}
		}
	}
	if len(in.PodCIDRs) == 0 && !in.HasCilium && base["private"].State == StateAllowed {
		base["cluster"] = Line{ID: "cluster", State: StateAllowed, Reason: "private-ranges"}
	}
	if in.HasCilium { // IP ranges do not select pods in the cluster under Cilium.
		if len(clusterPlaces) == 0 && !allNamespaces && !selectorAllNamespaces {
			base["cluster"] = Line{ID: "cluster", State: StateBlocked, Reason: "policy"}
		}
	}
	if len(kubernetesPlaces) > 0 {
		base["kubernetes"] = lineForRequirement("kubernetes", kubernetesPlaces)
	}
	if len(ownPlaces) > 0 {
		base["own"] = lineForRequirement("own", ownPlaces)
	}
	if len(dnsPlaces) > 0 {
		base["dns"] = lineForRequirement("dns", dnsPlaces)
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
	if len(kubernetesPlaces) == 0 && !kubernetesCilium {
		delete(base, "kubernetes")
	}
	return proxyLines(orderedLines(base), in, presetPolicies)
}

// proxyLines adds the egress proxy to an agent's outbound lines. What the
// policies open to the internet without the proxy becomes a line of its own.
func proxyLines(lines []Line, in EgressInput, presets []*networkingv1.NetworkPolicy) []Line {
	if !in.Proxied {
		return lines
	}
	index := slices.IndexFunc(lines, func(line Line) bool { return line.ID == "internet" })
	if index < 0 {
		return lines
	}
	direct := lines[index]
	lines[index] = Line{ID: "internet", State: StateAllowed, Reason: "proxy", Via: "proxy", NotApplied: append([]string(nil), in.PresetsNotApplied...)}
	if in.ProxyDown {
		lines[index].State, lines[index].Reason = StateProblem, "proxy-down"
	}
	if direct.State == StateBlocked {
		return lines
	}
	direct.ID = "internet-direct"
	direct.Presets = sortedUnique(direct.Presets)
	if around := presetsAroundProxy(in.Cilium, presets); len(around) != 0 {
		direct = Line{ID: direct.ID, State: StateProblem, Reason: "around-proxy", Presets: around}
	} else if direct.State == StateAllowed {
		direct.State, direct.Reason, direct.Places = StateProblem, "around-proxy", nil
	}
	return slices.Insert(lines, index+1, direct)
}

// presetsAroundProxy names the applied presets that open the internet directly.
func presetsAroundProxy(cilium []*unstructured.Unstructured, presets []*networkingv1.NetworkPolicy) []string {
	var names []string
	for _, policy := range presets {
		if PresetOpensInternetDirectly(&v1alpha1.EgressPreset{Spec: v1alpha1.EgressPresetSpec{Egress: policy.Spec.Egress}}) {
			names = append(names, policy.Labels[egresspolicy.PresetLabel])
		}
	}
	for _, policy := range cilium {
		if policy == nil || policy.GetLabels()[egresspolicy.PresetLabel] == "" {
			continue
		}
		for _, place := range ciliumPlaces([]*unstructured.Unstructured{policy}) {
			if opensMostHosts(place.Value) {
				names = append(names, policy.GetLabels()[egresspolicy.PresetLabel])
			}
		}
	}
	return sortedUnique(names)
}

func sortedUnique(names []string) []string {
	out := slices.Clone(names)
	slices.Sort(out)
	return slices.Compact(out)
}

func AddressFamiliesFromPodCIDRs(cidrs []netip.Prefix) []AddressFamily {
	set := map[AddressFamily]bool{}
	for _, cidr := range cidrs {
		if cidr.Addr().Is4() {
			set[AddressFamilyIPv4] = true
		} else if cidr.IsValid() {
			set[AddressFamilyIPv6] = true
		}
	}
	out := make([]AddressFamily, 0, len(set))
	if set[AddressFamilyIPv4] {
		out = append(out, AddressFamilyIPv4)
	}
	if set[AddressFamilyIPv6] {
		out = append(out, AddressFamilyIPv6)
	}
	return out
}

func addressFamilies(in EgressInput) map[AddressFamily]bool {
	families := map[AddressFamily]bool{}
	for _, family := range in.AddressFamilies {
		if family == AddressFamilyIPv4 || family == AddressFamilyIPv6 {
			families[family] = true
		}
	}
	if len(families) == 0 {
		for _, family := range AddressFamiliesFromPodCIDRs(in.PodCIDRs) {
			families[family] = true
		}
	}
	if len(families) == 0 {
		families[AddressFamilyIPv4] = true
	}
	return families
}

func filterAddressFamilies(prefixes []netip.Prefix, families map[AddressFamily]bool) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(prefixes))
	for _, prefix := range prefixes {
		family := AddressFamilyIPv6
		if prefix.Addr().Is4() {
			family = AddressFamilyIPv4
		}
		if families[family] {
			out = append(out, prefix)
		}
	}
	return out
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
		if p.EndPort != nil && p.Port != nil {
			value += "-" + strconv.FormatInt(int64(*p.EndPort), 10)
		}
		if value == "" {
			out = append(out, proto)
		} else {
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

func lineForRequirement(id string, places []Place) Line {
	if len(places) == 0 {
		return Line{ID: id, State: StateBlocked, Reason: "policy"}
	}
	return Line{ID: id, State: StateAllowed, Reason: "policy", Places: places}
}

func selectorLabels(selector *metav1.LabelSelector, skipNamespaceName bool) []string {
	if selector == nil {
		return nil
	}
	labels := make([]string, 0, len(selector.MatchLabels)+len(selector.MatchExpressions))
	keys := make([]string, 0, len(selector.MatchLabels))
	for key := range selector.MatchLabels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if skipNamespaceName && key == "kubernetes.io/metadata.name" {
			continue
		}
		labels = append(labels, key+"="+selector.MatchLabels[key])
	}
	expressions := make([]string, 0, len(selector.MatchExpressions))
	for _, requirement := range selector.MatchExpressions {
		if skipNamespaceName && requirement.Key == "kubernetes.io/metadata.name" {
			continue
		}
		value := requirement.Key
		switch requirement.Operator {
		case metav1.LabelSelectorOpIn:
			value += " in (" + strings.Join(requirement.Values, ", ") + ")"
		case metav1.LabelSelectorOpNotIn:
			value += " not in (" + strings.Join(requirement.Values, ", ") + ")"
		case metav1.LabelSelectorOpExists:
			value = "exists " + value
		case metav1.LabelSelectorOpDoesNotExist:
			value = "not exists " + value
		}
		expressions = append(expressions, value)
	}
	sort.Strings(expressions)
	return append(labels, expressions...)
}

func mergePlaces(existing, additional []Place) []Place {
	out := append([]Place(nil), existing...)
	for _, place := range additional {
		found := false
		for _, prior := range out {
			if prior.Kind == place.Kind && prior.Value == place.Value && strings.Join(prior.Ports, "\x00") == strings.Join(place.Ports, "\x00") && strings.Join(prior.Except, "\x00") == strings.Join(place.Except, "\x00") {
				found = true
				break
			}
		}
		if !found {
			out = append(out, place)
		}
	}
	return out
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
		return policy.Labels[egresspolicy.KubeAPIServerLabel] == "true"
	}
	if id == "own" {
		return policy.Name == "allow-egress-same-namespace" || capability == "buildkit"
	}
	if id == "cluster" && (policy.Name == "allow-egress-base" || policy.Name == egresspolicy.ProxyPolicyName || capability != "") {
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
				if peer.NamespaceSelector != nil {
					return true
				}
			}
		}
		// An IP range opens cluster pods only without Cilium, and only if it
		// covers their addresses: "Internet only" leaves them out.
		if in.HasCilium {
			return false
		}
		if len(in.PodCIDRs) > 0 {
			state, _ := addressState(in.PodCIDRs, []*networkingv1.NetworkPolicy{policy})
			return state != StateBlocked
		}
		state, _ := addressState(filterAddressFamilies(privatePrefixes(), addressFamilies(in)), []*networkingv1.NetworkPolicy{policy})
		return state == StateAllowed
	}
	if id == "internet" && PresetOpensInternetDirectly(&v1alpha1.EgressPreset{
		ObjectMeta: metav1.ObjectMeta{Name: preset},
		Spec:       v1alpha1.EgressPresetSpec{Egress: policy.Spec.Egress},
	}) {
		return true
	}
	var targets []netip.Prefix
	families := addressFamilies(in)
	switch id {
	case "internet":
		targets = filterAddressFamilies(publicPrefixes(), families)
	case "private":
		targets = filterAddressFamilies(privatePrefixes(), families)
	case "metadata":
		targets = filterAddressFamilies(metadataPrefixes(), families)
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
				ports := policyPorts(rule.Ports)
				matches := false
				parts := subtractPrefixes(prefix, excepts)
				for _, part := range parts {
					for _, target := range targets {
						if prefixOverlaps(part, target) {
							matches = true
							break
						}
					}
					if len(ports) == 0 {
						allowed = append(allowed, part)
					}
				}
				if matches {
					hasMatch = true
					places = append(places, Place{Kind: "cidr", Value: prefix.String(), Ports: ports, Except: peer.IPBlock.Except})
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
	agentPeers, clusterPeers, otherPeers := []Place{}, []Place{}, []Place{}
	for _, peer := range peers {
		if peer.IPBlock != nil {
			place := Place{Kind: "cidr", Value: peer.IPBlock.CIDR}
			configured = append(configured, place)
			otherPeers = append(otherPeers, place)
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
		name := selector.MatchLabels["kubernetes.io/metadata.name"]
		namespaceLabels := selectorLabels(selector, true)
		podLabels := selectorLabels(peer.PodSelector, false)
		if name == "" && len(namespaceLabels) == 0 {
			if len(podLabels) == 0 {
				allNamespaces = true
				configured = append(configured, Place{Kind: "pods", Value: "all namespaces"})
				continue
			}
			place := Place{Kind: "pods", Value: "all namespaces", PodLabels: podLabels}
			configured = append(configured, place)
			clusterPeers = append(clusterPeers, place)
			agentPeers = append(agentPeers, place)
			otherPeers = append(otherPeers, place)
			continue
		}
		if name != "" {
			if name == agentHiveNamespace {
				agentHive = true
				continue
			}
			if name == namespace || name == namespace+"-sandbox" {
				sameNS = true
				continue
			}
			place := Place{Kind: "namespace", Value: name, Namespace: name, NamespaceLabels: namespaceLabels, PodLabels: podLabels}
			configured = append(configured, place)
			clusterPeers = append(clusterPeers, place)
			if strings.HasPrefix(name, "hive-") {
				agentPeers = append(agentPeers, place)
			} else {
				otherPeers = append(otherPeers, place)
			}
			continue
		}
		place := Place{Kind: "pods", Value: "selected namespaces", NamespaceLabels: namespaceLabels, PodLabels: podLabels}
		configured = append(configured, place)
		clusterPeers = append(clusterPeers, place)
		agentPeers = append(agentPeers, place)
		otherPeers = append(otherPeers, place)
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
	stateFor := func(places []Place) State {
		if allNamespaces {
			return StateAllowed
		}
		if len(places) > 0 {
			return StatePartly
		}
		return StateBlocked
	}
	return []Line{{ID: "agenthive", State: agentHiveState, Reason: "policy"}, {ID: "public", State: publicState, Reason: publicReason, Places: publicPlaces}, {ID: "agents", State: stateFor(agentPeers), Reason: "policy", Places: agentPeers}, {ID: "cluster", State: stateFor(clusterPeers), Reason: "policy", Places: clusterPeers}, {ID: "self", State: selfState, Reason: "policy"}, {ID: "others", State: stateFor(otherPeers), Reason: "policy", Places: otherPeers}}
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
