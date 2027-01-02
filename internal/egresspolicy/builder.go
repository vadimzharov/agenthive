// Package egresspolicy builds the NetworkPolicies used when agent egress is
// restricted. It performs no Kubernetes API calls.
package egresspolicy

import (
	"fmt"
	"net/netip"
	"sort"
	"strings"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/egressproxyapi"
	"github.com/vadimzharov/agenthive/internal/egressrequirements"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const (
	ManagedLabel       = "agenthive.io/egress-policy"
	ManagedValue       = "true"
	CapabilityLabel    = "agenthive.io/capability"
	PresetLabel        = "agenthive.io/egress-preset"
	KubeAPIServerLabel = "agenthive.io/egress-kube-apiserver"

	// ProxyPolicyName is the policy that lets an agent's pods reach the egress proxy.
	ProxyPolicyName = "allow-egress-proxy"
	// EgressLockedLabel marks a sandbox namespace whose egress is locked
	// by AgentHive (Restricted mode). The ValidatingAdmissionPolicy uses
	// this label to decide whether to enforce egress restrictions.
	EgressLockedLabel = "agenthive.io/egress-locked"
)

// PresetPolicyName returns the NetworkPolicy name for an egress preset.
func PresetPolicyName(preset string) string {
	return "allow-egress-preset-" + preset
}

// PresetCiliumPolicyName returns the CiliumNetworkPolicy name for an egress
// preset's host rules.
func PresetCiliumPolicyName(preset string) string {
	return "allow-egress-preset-" + preset + "-hosts"
}

// Input contains the resolved, effective policy requirements for one agent.
type Input struct {
	Namespace            string
	Presets              map[string][]networkingv1.NetworkPolicyEgressRule
	PresetHosts          map[string][]v1alpha1.EgressPresetHost
	Capabilities         []egressrequirements.Requirement
	DNSNamespaceSelector *metav1.LabelSelector
	DNSPodSelector       *metav1.LabelSelector
	KubeAPIServerIPs     []netip.Prefix
	SandboxNamespace     string
	BuildNamespace       string
	BuildPresets         map[string][]networkingv1.NetworkPolicyEgressRule
	BuildPresetHosts     map[string][]v1alpha1.EgressPresetHost
	Cilium               bool
	ProxyEnabled         bool
	ProxyNamespace       string
}

// Build returns policies for the agent namespace and its optional sandbox
// namespace. Required presets must already have been included in Presets.
func Build(in Input) ([]*networkingv1.NetworkPolicy, error) {
	policies, _, err := BuildObjects(in)
	return policies, err
}

// BuildObjects also returns Cilium policies required to preserve kube-apiserver
// access when Cilium's entity identity is needed alongside standard policies.
func BuildObjects(in Input) ([]*networkingv1.NetworkPolicy, []*unstructured.Unstructured, error) {
	if in.Namespace == "" {
		return nil, nil, fmt.Errorf("namespace is required")
	}
	policies := []*networkingv1.NetworkPolicy{
		policy(in.Namespace, "default-deny-egress", nil, nil),
		policy(in.Namespace, "allow-egress-same-namespace", []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}}}}, nil),
	}
	var ciliumPolicies []*unstructured.Unstructured
	if in.DNSNamespaceSelector != nil && in.DNSPodSelector != nil {
		policies = append(policies, policy(in.Namespace, "egress-allow-dns", []networkingv1.NetworkPolicyEgressRule{{
			To:    []networkingv1.NetworkPolicyPeer{{NamespaceSelector: in.DNSNamespaceSelector, PodSelector: in.DNSPodSelector}},
			Ports: []networkingv1.NetworkPolicyPort{port(corev1.ProtocolUDP, 53), port(corev1.ProtocolTCP, 53)},
		}}, nil))
		policies[len(policies)-1].Name = "allow-egress-base"
	}
	if in.ProxyEnabled {
		policies = append(policies, allowProxy(in.Namespace, in.ProxyNamespace))
	}
	capabilityRules := map[string][]networkingv1.NetworkPolicyEgressRule{}
	kubeAPICapabilities := map[string]bool{}
	ciliumByCapability := map[string][]any{}
	ciliumCapabilityDNS := map[string]bool{}
	for _, req := range in.Capabilities {
		if req.Workload != egressrequirements.AgentWorkload {
			continue
		}
		if req.Target.Kind == egressrequirements.KubeAPIServerTarget {
			kubeAPICapabilities[req.Capability] = true
			rule := networkingv1.NetworkPolicyEgressRule{}
			for _, prefix := range in.KubeAPIServerIPs {
				p := prefix.Masked()
				rule.To = append(rule.To, networkingv1.NetworkPolicyPeer{IPBlock: &networkingv1.IPBlock{CIDR: p.String()}})
			}
			if len(rule.To) == 0 {
				return nil, nil, fmt.Errorf("capability %q requires kube-apiserver endpoints", req.Capability)
			}
			for _, p := range req.Ports {
				rule.Ports = append(rule.Ports, port(p.Protocol, p.Port))
			}
			capabilityRules[req.Capability] = append(capabilityRules[req.Capability], rule)
			if in.Cilium {
				ports := make([]any, 0, len(req.Ports))
				for _, p := range req.Ports {
					protocol := p.Protocol
					if protocol == "" {
						protocol = corev1.ProtocolTCP
					}
					ports = append(ports, map[string]any{"port": fmt.Sprint(p.Port), "protocol": string(protocol)})
				}
				toPorts := []any{}
				if len(ports) > 0 {
					toPorts = append(toPorts, map[string]any{"ports": ports})
				}
				ciliumByCapability[req.Capability] = append(ciliumByCapability[req.Capability], map[string]any{"toEntities": []any{"kube-apiserver"}, "toPorts": toPorts})
			}
			continue
		}
		if req.Target.Kind == egressrequirements.HostTarget {
			if in.Cilium {
				if !ciliumCapabilityDNS[req.Capability] {
					ciliumByCapability[req.Capability] = append(ciliumByCapability[req.Capability], dnsProxyEntry())
					ciliumCapabilityDNS[req.Capability] = true
				}
				host := map[string]any{"matchName": req.Target.Host}
				if strings.HasPrefix(req.Target.Host, "*.") {
					host = map[string]any{"matchPattern": req.Target.Host}
				}
				entry := map[string]any{"toFQDNs": []any{host}}
				if len(req.Ports) > 0 {
					ports := []any{}
					for _, p := range req.Ports {
						protocol := p.Protocol
						if protocol == "" {
							protocol = corev1.ProtocolTCP
						}
						ports = append(ports, map[string]any{"port": fmt.Sprint(p.Port), "protocol": string(protocol)})
					}
					entry["toPorts"] = []any{map[string]any{"ports": ports}}
				}
				ciliumByCapability[req.Capability] = append(ciliumByCapability[req.Capability], entry)
			}
			continue
		}
		peer, err := requirementPeer(req)
		if err != nil {
			return nil, nil, err
		}
		ports := make([]networkingv1.NetworkPolicyPort, 0, len(req.Ports))
		for _, p := range req.Ports {
			ports = append(ports, port(p.Protocol, p.Port))
		}
		rule := networkingv1.NetworkPolicyEgressRule{To: []networkingv1.NetworkPolicyPeer{peer}, Ports: ports}
		capabilityRules[req.Capability] = append(capabilityRules[req.Capability], rule)
	}
	capabilityNames := make([]string, 0, len(capabilityRules))
	for name := range capabilityRules {
		capabilityNames = append(capabilityNames, name)
	}
	for name := range ciliumByCapability {
		if _, exists := capabilityRules[name]; !exists {
			capabilityNames = append(capabilityNames, name)
		}
	}
	sort.Strings(capabilityNames)
	for _, name := range capabilityNames {
		labels := map[string]string{CapabilityLabel: name}
		if kubeAPICapabilities[name] {
			labels[KubeAPIServerLabel] = "true"
		}
		policies = append(policies, policy(in.Namespace, "allow-egress-cap-"+name, capabilityRules[name], labels))
	}
	for _, name := range capabilityNames {
		egress := ciliumByCapability[name]
		if len(egress) == 0 {
			continue
		}
		ciliumPolicies = append(ciliumPolicies, &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "cilium.io/v2", "kind": "CiliumNetworkPolicy",
			"metadata": map[string]any{"name": "allow-egress-cap-" + name, "namespace": in.Namespace, "labels": map[string]any{ManagedLabel: ManagedValue, "app.kubernetes.io/managed-by": "agenthive", CapabilityLabel: name}},
			"spec":     map[string]any{"endpointSelector": map[string]any{}, "egress": egress},
		}})
	}
	keys := make([]string, 0, len(in.Presets))
	for name := range in.Presets {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	for _, name := range keys {
		policies = append(policies, policy(in.Namespace, PresetPolicyName(name), in.Presets[name], map[string]string{PresetLabel: name}))
		if in.Cilium && len(in.PresetHosts[name]) > 0 {
			ciliumPolicies = append(ciliumPolicies, hostPolicies(in.Namespace, name, in.PresetHosts[name])...)
		}
	}
	if in.BuildNamespace != "" {
		policies = append(policies, policy(in.BuildNamespace, "default-deny-egress", nil, nil))
		if in.DNSNamespaceSelector != nil && in.DNSPodSelector != nil {
			policies = append(policies, policy(in.BuildNamespace, "allow-egress-base", []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{NamespaceSelector: in.DNSNamespaceSelector, PodSelector: in.DNSPodSelector}}, Ports: []networkingv1.NetworkPolicyPort{port(corev1.ProtocolUDP, 53), port(corev1.ProtocolTCP, 53)}}}, nil))
		}
		if in.ProxyEnabled {
			policies = append(policies, allowProxy(in.BuildNamespace, in.ProxyNamespace))
		}
		buildRules := map[string][]networkingv1.NetworkPolicyEgressRule{}
		for _, req := range in.Capabilities {
			if req.Workload != egressrequirements.BuildkitWorkload {
				continue
			}
			peer, err := requirementPeer(req)
			if err != nil {
				return nil, nil, err
			}
			ports := make([]networkingv1.NetworkPolicyPort, 0, len(req.Ports))
			for _, p := range req.Ports {
				ports = append(ports, port(p.Protocol, p.Port))
			}
			buildRules[req.Capability] = append(buildRules[req.Capability], networkingv1.NetworkPolicyEgressRule{To: []networkingv1.NetworkPolicyPeer{peer}, Ports: ports})
		}
		for _, name := range sortedRuleNames(buildRules) {
			policies = append(policies, policy(in.BuildNamespace, "allow-egress-cap-"+name, buildRules[name], map[string]string{CapabilityLabel: name}))
		}
		buildPresetNames := make([]string, 0, len(in.BuildPresets))
		for name := range in.BuildPresets {
			buildPresetNames = append(buildPresetNames, name)
		}
		sort.Strings(buildPresetNames)
		for _, name := range buildPresetNames {
			policies = append(policies, policy(in.BuildNamespace, PresetPolicyName(name), in.BuildPresets[name], map[string]string{PresetLabel: name}))
			if in.Cilium && len(in.BuildPresetHosts[name]) > 0 {
				ciliumPolicies = append(ciliumPolicies, hostPolicies(in.BuildNamespace, name, in.BuildPresetHosts[name])...)
			}
		}
	}
	if in.SandboxNamespace != "" {
		policies = append(policies,
			policy(in.SandboxNamespace, "default-deny-egress", nil, nil),
			policy(in.SandboxNamespace, "allow-egress-same-namespace", []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}}}}, nil))
		if in.DNSNamespaceSelector != nil && in.DNSPodSelector != nil {
			policies = append(policies, policy(in.SandboxNamespace, "allow-egress-base", []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{NamespaceSelector: in.DNSNamespaceSelector, PodSelector: in.DNSPodSelector}}, Ports: []networkingv1.NetworkPolicyPort{port(corev1.ProtocolUDP, 53), port(corev1.ProtocolTCP, 53)}}}, nil))
		}
		if in.ProxyEnabled {
			policies = append(policies, allowProxy(in.SandboxNamespace, in.ProxyNamespace))
		}
		for _, name := range keys {
			policies = append(policies, policy(in.SandboxNamespace, PresetPolicyName(name), in.Presets[name], map[string]string{PresetLabel: name}))
			if in.Cilium && len(in.PresetHosts[name]) > 0 {
				ciliumPolicies = append(ciliumPolicies, hostPolicies(in.SandboxNamespace, name, in.PresetHosts[name])...)
			}
		}
	}
	return policies, ciliumPolicies, nil
}

func sortedRuleNames(m map[string][]networkingv1.NetworkPolicyEgressRule) []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// hostPolicies builds the Cilium DNS-proxy allowance and one FQDN policy
// entry per declared host group. It is kept separate from standard policy
// assembly to keep host support additive.
func hostPolicies(namespace, preset string, groups []v1alpha1.EgressPresetHost) []*unstructured.Unstructured {
	result := []*unstructured.Unstructured{}
	egress := []any{dnsProxyEntry()}
	for _, group := range groups {
		names := make([]any, 0, len(group.Names))
		for _, name := range group.Names {
			if strings.HasPrefix(name, "*.") {
				names = append(names, map[string]any{"matchPattern": name})
			} else {
				names = append(names, map[string]any{"matchName": name})
			}
		}
		entry := map[string]any{"toFQDNs": names}
		if len(group.Ports) > 0 {
			ports := make([]any, 0, len(group.Ports))
			for _, p := range group.Ports {
				protocol := corev1.ProtocolTCP
				if p.Protocol != nil {
					protocol = *p.Protocol
				}
				if p.Port != nil {
					ports = append(ports, map[string]any{"port": p.Port.String(), "protocol": string(protocol)})
				}
			}
			entry["toPorts"] = []any{map[string]any{"ports": ports}}
		}
		egress = append(egress, entry)
	}
	result = append(result, &unstructured.Unstructured{Object: map[string]any{"apiVersion": "cilium.io/v2", "kind": "CiliumNetworkPolicy", "metadata": map[string]any{"name": PresetCiliumPolicyName(preset), "namespace": namespace, "labels": map[string]any{ManagedLabel: ManagedValue, "app.kubernetes.io/managed-by": "agenthive", PresetLabel: preset}}, "spec": map[string]any{"endpointSelector": map[string]any{}, "egress": egress}}})
	return result
}

func dnsProxyEntry() map[string]any {
	return map[string]any{"toEndpoints": []any{map[string]any{"matchLabels": map[string]any{"k8s:io.kubernetes.pod.namespace": "kube-system", "k8s:k8s-app": "kube-dns"}}}, "toPorts": []any{map[string]any{"ports": []any{map[string]any{"port": "53", "protocol": "UDP"}, map[string]any{"port": "53", "protocol": "TCP"}}, "rules": map[string]any{"dns": []any{map[string]any{"matchPattern": "*"}}}}}}
}

func policy(ns, name string, egress []networkingv1.NetworkPolicyEgressRule, extra map[string]string) *networkingv1.NetworkPolicy {
	labels := map[string]string{ManagedLabel: ManagedValue, "app.kubernetes.io/managed-by": "agenthive"}
	for k, v := range extra {
		labels[k] = v
	}
	types := []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}
	return &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, Labels: labels}, Spec: networkingv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{}, PolicyTypes: types, Egress: egress}}
}

func allowProxy(namespace, proxyNamespace string) *networkingv1.NetworkPolicy {
	return policy(namespace, ProxyPolicyName, []networkingv1.NetworkPolicyEgressRule{{
		To: []networkingv1.NetworkPolicyPeer{{
			NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": proxyNamespace}},
			PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"app": egressproxyapi.Name}},
		}},
		Ports: []networkingv1.NetworkPolicyPort{port(corev1.ProtocolTCP, int32(egressproxyapi.ProxyPort))},
	}}, nil)
}

func port(protocol corev1.Protocol, p int32) networkingv1.NetworkPolicyPort {
	if protocol == "" {
		protocol = corev1.ProtocolTCP
	}
	value := intstr.FromInt32(p)
	return networkingv1.NetworkPolicyPort{Protocol: &protocol, Port: &value}
}

func requirementPeer(req egressrequirements.Requirement) (networkingv1.NetworkPolicyPeer, error) {
	switch req.Target.Kind {
	case egressrequirements.SelectorTarget:
		return networkingv1.NetworkPolicyPeer{NamespaceSelector: req.Target.NamespaceSelector, PodSelector: req.Target.PodSelector}, nil
	case egressrequirements.CIDRTarget:
		if req.Target.CIDR == nil {
			return networkingv1.NetworkPolicyPeer{}, fmt.Errorf("capability %q has CIDR target without a prefix", req.Capability)
		}
		p := req.Target.CIDR.Masked()
		return networkingv1.NetworkPolicyPeer{IPBlock: &networkingv1.IPBlock{CIDR: p.String()}}, nil
	case egressrequirements.KubeAPIServerTarget:
		return networkingv1.NetworkPolicyPeer{}, fmt.Errorf("capability %q kube-apiserver target requires endpoint resolution", req.Capability)
	default:
		return networkingv1.NetworkPolicyPeer{}, fmt.Errorf("capability %q has unsupported target kind %q", req.Capability, req.Target.Kind)
	}
}
