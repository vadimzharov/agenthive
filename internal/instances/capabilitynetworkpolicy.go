package instances

import (
	"context"
	"fmt"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// ensureCapabilityAccessPolicies creates NetworkPolicies in the capability
// namespace for each access entry in the capability definition. Each
// access.from entry generates an ingress allow rule from the peer(s) to
// the capability's pods.
func (p *Provisioner) ensureCapabilityAccessPolicies(ctx context.Context, instanceNS string, cap *v1alpha1.AgentCapability, capNS string) error {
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

			if err := upsert(ctx, func() error {
				_, err := p.k8s.NetworkingV1().NetworkPolicies(capNS).Create(ctx, np, metav1.CreateOptions{})
				return err
			}, func() error {
				_, err := p.k8s.NetworkingV1().NetworkPolicies(capNS).Update(ctx, np, metav1.UpdateOptions{})
				return err
			}); err != nil {
				return fmt.Errorf("applying capability access NetworkPolicy %s/%s: %w", capNS, npName, err)
			}
		}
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
