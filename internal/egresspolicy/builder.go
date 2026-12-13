// Package egresspolicy builds the NetworkPolicies used when agent egress is
// restricted. It performs no Kubernetes API calls.
package egresspolicy

import (
	"fmt"
	"net/netip"
	"sort"

	"github.com/vadimzharov/agenthive/internal/egressrequirements"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const (
	ManagedLabel = "agenthive.io/egress-policy"
	ManagedValue = "true"
)

// Input contains the resolved, effective policy requirements for one agent.
type Input struct {
	Namespace            string
	Presets              map[string][]networkingv1.NetworkPolicyEgressRule
	Capabilities         []egressrequirements.Requirement
	DNSNamespaceSelector *metav1.LabelSelector
	DNSPodSelector       *metav1.LabelSelector
	KubeAPIServerIPs     []netip.Prefix
	Cilium               bool
}

// Build returns policies for the agent namespace and its optional sandbox
// namespace. Required presets must already have been included in Presets.
func Build(in Input) ([]*networkingv1.NetworkPolicy, error) {
	if in.Namespace == "" {
		return nil, fmt.Errorf("namespace is required")
	}
	policies := []*networkingv1.NetworkPolicy{
		policy(in.Namespace, "egress-default-deny", nil, nil),
		policy(in.Namespace, "egress-allow-same-namespace", []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}}}}, nil),
	}
	if in.DNSNamespaceSelector != nil && in.DNSPodSelector != nil {
		policies = append(policies, policy(in.Namespace, "egress-allow-dns", []networkingv1.NetworkPolicyEgressRule{{
			To:    []networkingv1.NetworkPolicyPeer{{NamespaceSelector: in.DNSNamespaceSelector, PodSelector: in.DNSPodSelector}},
			Ports: []networkingv1.NetworkPolicyPort{port(corev1.ProtocolUDP, 53), port(corev1.ProtocolTCP, 53)},
		}}, nil))
	}
	for _, prefix := range in.KubeAPIServerIPs {
		p := prefix.Masked()
		policies = append(policies, policy(in.Namespace, "egress-allow-kube-apiserver", []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: p.String()}}}}}, nil))
	}
	for _, req := range in.Capabilities {
		if req.Workload != egressrequirements.AgentWorkload {
			continue
		}
		peer, err := requirementPeer(req)
		if err != nil {
			return nil, err
		}
		ports := make([]networkingv1.NetworkPolicyPort, 0, len(req.Ports))
		for _, p := range req.Ports {
			ports = append(ports, port(p.Protocol, p.Port))
		}
		name := "egress-allow-cap-" + req.Capability
		rule := networkingv1.NetworkPolicyEgressRule{To: []networkingv1.NetworkPolicyPeer{peer}, Ports: ports}
		policies = append(policies, policy(in.Namespace, name, []networkingv1.NetworkPolicyEgressRule{rule}, map[string]string{"agenthive.io/capability": req.Capability}))
	}
	keys := make([]string, 0, len(in.Presets))
	for name := range in.Presets {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	for _, name := range keys {
		policies = append(policies, policy(in.Namespace, "egress-allow-preset-"+name, in.Presets[name], map[string]string{"agenthive.io/egress-preset": name}))
	}
	return policies, nil
}

func policy(ns, name string, egress []networkingv1.NetworkPolicyEgressRule, extra map[string]string) *networkingv1.NetworkPolicy {
	labels := map[string]string{ManagedLabel: ManagedValue}
	for k, v := range extra {
		labels[k] = v
	}
	types := []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}
	return &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, Labels: labels}, Spec: networkingv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{}, PolicyTypes: types, Egress: egress}}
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
		return networkingv1.NetworkPolicyPeer{}, fmt.Errorf("capability %q kube-apiserver requirements must be resolved to cluster endpoint CIDRs", req.Capability)
	default:
		return networkingv1.NetworkPolicyPeer{}, fmt.Errorf("capability %q has unsupported target kind %q", req.Capability, req.Target.Kind)
	}
}
