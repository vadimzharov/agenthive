package instances

import (
	"context"
	"fmt"
	"log"

	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

// ensureCapabilityAccessPolicies creates NetworkPolicies in the capability
// namespace for each access entry in the capability definition. Each
// access.from entry generates an ingress allow rule from the peer(s) to
// the capability's pods. Also creates the same-namespace policy and
// fleet peers policy (when namespace.ingressFromFleetPeers is true).
func (p *Provisioner) ensureCapabilityAccessPolicies(ctx context.Context, instanceNS string, cap *v1alpha1.AgentCapability, capNS string) error {
	// 1. Same-namespace traffic policy (always, for pods in the capability
	// namespace talking to each other: an app and its database).
	if err := p.upsertNetworkPolicy(ctx, capNS, &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "allow-same-namespace",
			Namespace: capNS,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{{
				From: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}},
			}},
		},
	}); err != nil {
		return fmt.Errorf("applying capability same-namespace NetworkPolicy %s: %w", capNS, err)
	}

	// 2. Fleet ingressFrom peers (when namespace.ingressFromFleetPeers is true).
	if cap.Spec.Namespace != nil && cap.Spec.Namespace.IngressFromFleetPeers {
		if err := p.ensureCapabilityFleetPeersPolicy(ctx, capNS, cap); err != nil {
			return err
		}
	}

	// 3. Migrate: delete the old allow-sandbox-ingress policy (one-time).
	if err := p.deleteAgentHivePolicy(ctx, capNS, "allow-sandbox-ingress"); err != nil {
		log.Printf("capability network policy: namespace %s: %v", capNS, err)
	}

	if cap.Spec.Agent == nil {
		return nil
	}

	for _, access := range cap.Spec.Agent.Access {
		for _, from := range access.From {
			peer, err := resolveAccessPeer(from, instanceNS, cap)
			if err != nil {
				return err
			}

			npName := "allow-" + cap.Spec.ShortName + "-from-" + from
			var ports []networkingv1.NetworkPolicyPort
			if access.Port != 0 {
				ports = []networkingv1.NetworkPolicyPort{
					{Port: ptrIntOrString(intstr.FromInt32(access.Port))},
				}
			}

			np := &networkingv1.NetworkPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Name:      npName,
					Namespace: capNS,
					Labels:    map[string]string{managedByLabel: managedByValue},
				},
				Spec: networkingv1.NetworkPolicySpec{
					PodSelector: metav1.LabelSelector{},
					PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
					Ingress: []networkingv1.NetworkPolicyIngressRule{{
						From:  []networkingv1.NetworkPolicyPeer{peer},
						Ports: ports,
					}},
				},
			}

			if err := p.upsertNetworkPolicy(ctx, capNS, np); err != nil {
				return fmt.Errorf("applying capability access NetworkPolicy %s/%s: %w", capNS, npName, err)
			}
		}
	}

	return nil
}

// ensureCapabilityFleetPeersPolicy creates a NetworkPolicy that allows
// ingress from the fleet-wide ingressFrom peers (e.g. the ingress
// controller) into the capability namespace.
func (p *Provisioner) ensureCapabilityFleetPeersPolicy(ctx context.Context, capNS string, cap *v1alpha1.AgentCapability) error {
	setting := p.networkPolicySetting.Load()
	var peers []NetworkPolicyPeer
	if setting != nil {
		peers = setting.IngressFrom
	}
	if len(peers) == 0 {
		return p.deleteAgentHivePolicy(ctx, capNS, "allow-"+cap.Spec.ShortName+"-from-fleet-peers")
	}
	name := "allow-" + cap.Spec.ShortName + "-from-fleet-peers"
	if existing, err := p.k8s.NetworkingV1().NetworkPolicies(capNS).Get(ctx, name, metav1.GetOptions{}); err == nil && existing.Labels[managedByLabel] != managedByValue {
		return nil
	} else if err != nil && !apierrors.IsNotFound(err) {
		return err
	}

	ingressRules := make([]networkingv1.NetworkPolicyIngressRule, 0, len(peers))
	for _, peer := range peers {
		ingressRules = append(ingressRules, networkingv1.NetworkPolicyIngressRule{
			From: []networkingv1.NetworkPolicyPeer{peer.toPeer()},
		})
	}

	np := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: capNS,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			Ingress:     ingressRules,
		},
	}

	return p.upsertNetworkPolicy(ctx, capNS, np)
}

// upsertNetworkPolicy creates or updates a NetworkPolicy.
func (p *Provisioner) upsertNetworkPolicy(ctx context.Context, namespace string, np *networkingv1.NetworkPolicy) error {
	if err := upsert(ctx, func() error {
		_, err := p.k8s.NetworkingV1().NetworkPolicies(namespace).Create(ctx, np, metav1.CreateOptions{})
		return err
	}, func() error {
		_, err := p.k8s.NetworkingV1().NetworkPolicies(namespace).Update(ctx, np, metav1.UpdateOptions{})
		return err
	}); err != nil {
		return err
	}
	return nil
}

// resolveAccessPeer resolves a peer name from an access.from entry to a
// NetworkPolicyPeer.
func resolveAccessPeer(peerName, instanceNS string, cap *v1alpha1.AgentCapability) (networkingv1.NetworkPolicyPeer, error) {
	switch peerName {
	case "agent":
		// Allow from the agent namespace (all pods in hive-<id>).
		return networkingv1.NetworkPolicyPeer{
			NamespaceSelector: &metav1.LabelSelector{
				MatchLabels: map[string]string{"kubernetes.io/metadata.name": instanceNS},
			},
		}, nil
	case "buildkit":
		// Allow from buildkitd in hive-<id>-build.
		return buildkitdPeer(instanceNS), nil
	default:
		// Assume it's another extension's shortName — allow from all pods
		// in that extension's namespace.
		return networkingv1.NetworkPolicyPeer{
			NamespaceSelector: &metav1.LabelSelector{
				MatchLabels: map[string]string{"kubernetes.io/metadata.name": instanceNS + "-" + peerName},
			},
		}, nil
	}
}

// cleanupCapabilityAccessPolicies removes AgentHive-labelled access
// NetworkPolicies from the capability namespace.
func (p *Provisioner) cleanupCapabilityAccessPolicies(ctx context.Context, capNS string, cap *v1alpha1.AgentCapability) {
	// Remove same-namespace policy.
	_ = p.deleteAgentHivePolicy(ctx, capNS, "allow-same-namespace")

	// Remove fleet peers policy.
	_ = p.deleteAgentHivePolicy(ctx, capNS, "allow-"+cap.Spec.ShortName+"-from-fleet-peers")

	if cap.Spec.Agent == nil {
		return
	}
	for _, access := range cap.Spec.Agent.Access {
		for _, from := range access.From {
			npName := "allow-" + cap.Spec.ShortName + "-from-" + from
			if err := p.deleteAgentHivePolicy(ctx, capNS, npName); err != nil {
				// Logged at call site.
			}
		}
	}
}

// ensureCapabilityReachAgentPolicy adds an ingress rule to the agent
// namespace's allow-exposed-ports policy when the capability has
// namespace.reachAgent: true (restricted mode only). The sandbox needs
// this so its workloads can call back into the agent's services.
func (p *Provisioner) ensureCapabilityReachAgentPolicy(ctx context.Context, instanceNS string, cap *v1alpha1.AgentCapability, capNS string) error {
	if cap.Spec.Namespace == nil || !cap.Spec.Namespace.ReachAgent {
		return nil
	}

	// This is handled in the agent namespace's ensureNetworkPolicies
	// by iterating over capabilities with reachAgent. The actual policy
	// update happens there. This function is a no-op placeholder that
	// signals the need for the rule.
	return nil
}

// _ is used to suppress unused import errors for apierrors.
var _ = apierrors.IsNotFound(nil)
