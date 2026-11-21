package instances

import (
	"context"
	"fmt"
	"log"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/discovery"

	networkingv1 "k8s.io/api/networking/v1"
)

// ciliumNetworkPolicyGVR is the CiliumNetworkPolicy resource.
var ciliumNetworkPolicyGVR = schema.GroupVersionResource{
	Group:    "cilium.io",
	Version:  "v2",
	Resource: "ciliumnetworkpolicies",
}

// exposedPortsMode returns the effective exposedPorts mode for the given
// auth mode. Under auth.mode=none, restricted is ignored and "open" is used.
func exposedPortsMode(authMode, configured string) string {
	if authMode == "none" && configured == "restricted" {
		return "open"
	}
	return configured
}

// ensureNetworkPolicies isolates each instance's namespace from every other
// one. When exposedPorts is "restricted" (multi-user mode), the allow-exposed-ports
// policy is scoped to specific source namespaces. When "open" (single-user or
// auth.mode=none), the policy allows from any source (current behavior).
//
// The sandbox namespace also gets policies in restricted mode:
// default-deny-ingress + allow from parent instance namespace + same namespace.
func (p *Provisioner) ensureNetworkPolicies(ctx context.Context, namespace, workloadName string) error {
	mode := exposedPortsMode(p.cfg.AuthMode, p.cfg.ExposedPorts)

	if mode == "restricted" {
		return p.ensureNetworkPoliciesRestricted(ctx, namespace, workloadName)
	}

	// Open mode: current unrestricted behavior.
	return p.ensureNetworkPoliciesOpen(ctx, namespace, workloadName)
}

// ensureNetworkPoliciesOpen is the current unrestricted behavior (auth.mode=none).
func (p *Provisioner) ensureNetworkPoliciesOpen(ctx context.Context, namespace, workloadName string) error {
	denyAll := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "default-deny-ingress",
			Namespace: namespace,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
		},
	}

	allowIngress := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "allow-exposed-ports",
			Namespace: namespace,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": workloadName}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{{
				Ports: []networkingv1.NetworkPolicyPort{
					{Port: ptrIntOrString(intstr.FromInt32(4096))},
					{Port: ptrIntOrString(intstr.FromInt32(7681))},
					{Port: ptrIntOrString(intstr.FromInt32(8080))},
					{Port: ptrIntOrString(intstr.FromInt32(5800))},
				},
			}},
		},
	}

	allowBuildkitd := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "allow-buildkitd-from-same-namespace",
			Namespace: namespace,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": namespace + "-buildkitd"}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{{
				From: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}},
				Ports: []networkingv1.NetworkPolicyPort{
					{Port: ptrIntOrString(intstr.FromInt32(1234))},
				},
			}},
		},
	}

	allowRegistry := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "allow-registry-from-same-namespace",
			Namespace: namespace,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": namespace + "-registry"}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{{
				From: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}},
				Ports: []networkingv1.NetworkPolicyPort{
					{Port: ptrIntOrString(intstr.FromInt32(5000))},
				},
			}},
		},
	}

	for _, np := range []*networkingv1.NetworkPolicy{denyAll, allowIngress, allowBuildkitd, allowRegistry} {
		np := np
		if err := upsert(ctx, func() error {
			_, err := p.k8s.NetworkingV1().NetworkPolicies(namespace).Create(ctx, np, metav1.CreateOptions{})
			return err
		}, func() error {
			_, err := p.k8s.NetworkingV1().NetworkPolicies(namespace).Update(ctx, np, metav1.UpdateOptions{})
			return err
		}); err != nil {
			return fmt.Errorf("applying NetworkPolicy %q: %w", np.Name, err)
		}
	}
	return nil
}

// ensureNetworkPoliciesRestricted applies policies scoped to allowed sources
// only. The allow-exposed-ports policy restricts ingress to:
// - AgentHive's namespace (terminal/browser proxies)
// - Same namespace (in-namespace traffic)
// - Sandbox namespace (sandbox pods → agent services)
// - Configured ingressFrom peers
//
// Buildkitd/registry policies are extended with the sandbox namespace selector.
func (p *Provisioner) ensureNetworkPoliciesRestricted(ctx context.Context, namespace, workloadName string) error {
	// Default deny ingress (same as open mode).
	denyAll := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "default-deny-ingress",
			Namespace: namespace,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
		},
	}

	// Restricted allow-exposed-ports: scoped to specific sources.
	exposedPorts := []networkingv1.NetworkPolicyPort{
		{Port: ptrIntOrString(intstr.FromInt32(4096))},
		{Port: ptrIntOrString(intstr.FromInt32(7681))},
		{Port: ptrIntOrString(intstr.FromInt32(8080))},
		{Port: ptrIntOrString(intstr.FromInt32(5800))},
	}

	ingressRules := []networkingv1.NetworkPolicyIngressRule{
		// AgentHive's namespace (terminal, browser, shell proxies).
		{
			From: []networkingv1.NetworkPolicyPeer{{
				NamespaceSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"kubernetes.io/metadata.name": p.cfg.AgentHiveNamespace},
				},
			}},
			Ports: exposedPorts,
		},
		// Same namespace (agent → own services).
		{
			From:  []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}},
			Ports: exposedPorts,
		},
	}

	// Sandbox namespace (sandbox pods → agent services).
	sandboxNS := namespace + "-sandbox"
	ingressRules = append(ingressRules, networkingv1.NetworkPolicyIngressRule{
		From: []networkingv1.NetworkPolicyPeer{{
			NamespaceSelector: &metav1.LabelSelector{
				MatchLabels: map[string]string{"kubernetes.io/metadata.name": sandboxNS},
			},
		}},
		Ports: exposedPorts,
	})

	// Configured ingressFrom peers.
	for _, peer := range p.cfg.IngressFrom {
		ingressRules = append(ingressRules, networkingv1.NetworkPolicyIngressRule{
			From:  []networkingv1.NetworkPolicyPeer{peer.toPeer()},
			Ports: exposedPorts,
		})
	}

	allowIngress := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "allow-exposed-ports",
			Namespace: namespace,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": workloadName}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			Ingress:     ingressRules,
		},
	}

	// Buildkitd: extended with sandbox namespace.
	allowBuildkitd := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "allow-buildkitd-from-same-namespace",
			Namespace: namespace,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": namespace + "-buildkitd"}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{{
				From: []networkingv1.NetworkPolicyPeer{
					{PodSelector: &metav1.LabelSelector{}},
					{NamespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{"kubernetes.io/metadata.name": sandboxNS},
					}},
				},
				Ports: []networkingv1.NetworkPolicyPort{
					{Port: ptrIntOrString(intstr.FromInt32(1234))},
				},
			}},
		},
	}

	// Registry: extended with sandbox namespace.
	allowRegistry := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "allow-registry-from-same-namespace",
			Namespace: namespace,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": namespace + "-registry"}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{{
				From: []networkingv1.NetworkPolicyPeer{
					{PodSelector: &metav1.LabelSelector{}},
					{NamespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{"kubernetes.io/metadata.name": sandboxNS},
					}},
				},
				Ports: []networkingv1.NetworkPolicyPort{
					{Port: ptrIntOrString(intstr.FromInt32(5000))},
				},
			}},
		},
	}

	for _, np := range []*networkingv1.NetworkPolicy{denyAll, allowIngress, allowBuildkitd, allowRegistry} {
		np := np
		if err := upsert(ctx, func() error {
			_, err := p.k8s.NetworkingV1().NetworkPolicies(namespace).Create(ctx, np, metav1.CreateOptions{})
			return err
		}, func() error {
			_, err := p.k8s.NetworkingV1().NetworkPolicies(namespace).Update(ctx, np, metav1.UpdateOptions{})
			return err
		}); err != nil {
			return fmt.Errorf("applying NetworkPolicy %q: %w", np.Name, err)
		}
	}

	// Cilium Gateway add-on (best-effort, only when CRD exists and mode is auto).
	_ = p.ensureCiliumGatewayPolicy(ctx, namespace, exposedPorts)

	return nil
}

// ensureCiliumGatewayPolicy creates a CiliumNetworkPolicy with fromEntities:[ingress]
// to allow Gateway traffic in restricted mode. Standard NetworkPolicy cannot match
// Cilium Gateway traffic (the envoy runs hostNetwork). This is a best-effort
// add-on: if the CRD doesn't exist or the create fails, the policy is simply not created.
func (p *Provisioner) ensureCiliumGatewayPolicy(ctx context.Context, namespace string, exposedPorts []networkingv1.NetworkPolicyPort) error {
	if p.cfg.CiliumGatewayIngress == "false" {
		return nil
	}
	if !p.ciliumCRDExists {
		return nil
	}

	// Build CiliumNetworkPolicy as unstructured.
	cnp := &unstructured.Unstructured{
		Object: map[string]interface{}{
			"apiVersion": "cilium.io/v2",
			"kind":       "CiliumNetworkPolicy",
			"metadata": map[string]interface{}{
				"name":      "allow-gateway-ingress",
				"namespace": namespace,
				"labels": map[string]interface{}{
					managedByLabel: managedByValue,
				},
			},
			"spec": map[string]interface{}{
				"endpointSelector": map[string]interface{}{},
				"ingress": []interface{}{
					map[string]interface{}{
						"fromEntities": []interface{}{"ingress"},
						"toPorts": []interface{}{
							map[string]interface{}{
								"ports": portsToCiliumPorts(exposedPorts),
							},
						},
					},
				},
			},
		},
	}

	if err := p.upsertUnstructured(ctx, namespace, cnp); err != nil {
		return fmt.Errorf("applying CiliumNetworkPolicy: %w", err)
	}
	return nil
}

func portsToCiliumPorts(ports []networkingv1.NetworkPolicyPort) []interface{} {
	out := make([]interface{}, 0, len(ports))
	for _, p := range ports {
		port := map[string]interface{}{
			"port":     fmt.Sprintf("%d", p.Port.IntValue()),
			"protocol": "TCP",
		}
		out = append(out, port)
	}
	return out
}

func (p *Provisioner) upsertUnstructured(ctx context.Context, namespace string, obj *unstructured.Unstructured) error {
	gvr := schema.GroupVersionResource{
		Group:    "cilium.io",
		Version:  "v2",
		Resource: stringsLower(obj.GetKind()) + "s",
	}

	dynClient := p.dyn
	if dynClient == nil {
		return fmt.Errorf("dynamic client not available")
	}

	nsClient := dynClient.Resource(gvr).Namespace(namespace)
	_, err := nsClient.Create(ctx, obj, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		_, err = nsClient.Update(ctx, obj, metav1.UpdateOptions{})
	}
	return err
}

func stringsLower(s string) string {
	return strings.ToLower(s)
}

// ensureSandboxNetworkPolicies applies policies to the sandbox namespace in
// restricted mode: default-deny-ingress + allow from parent instance namespace
// + same namespace + ingressFrom peers.
func (p *Provisioner) ensureSandboxNetworkPolicies(ctx context.Context, sandboxNS, instanceNS string) error {
	// Default deny ingress.
	denyAll := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "default-deny-ingress",
			Namespace: sandboxNS,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
		},
	}

	// Allow from parent instance namespace, same namespace, and ingressFrom peers.
	ingressRules := []networkingv1.NetworkPolicyIngressRule{
		{
			From: []networkingv1.NetworkPolicyPeer{{
				NamespaceSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"kubernetes.io/metadata.name": instanceNS},
				},
			}},
		},
		{
			From: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}},
		},
	}

	for _, peer := range p.cfg.IngressFrom {
		ingressRules = append(ingressRules, networkingv1.NetworkPolicyIngressRule{
			From: []networkingv1.NetworkPolicyPeer{peer.toPeer()},
		})
	}

	allowIngress := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "allow-sandbox-ingress",
			Namespace: sandboxNS,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			Ingress:     ingressRules,
		},
	}

	for _, np := range []*networkingv1.NetworkPolicy{denyAll, allowIngress} {
		np := np
		if err := upsert(ctx, func() error {
			_, err := p.k8s.NetworkingV1().NetworkPolicies(sandboxNS).Create(ctx, np, metav1.CreateOptions{})
			return err
		}, func() error {
			_, err := p.k8s.NetworkingV1().NetworkPolicies(sandboxNS).Update(ctx, np, metav1.UpdateOptions{})
			return err
		}); err != nil {
			return fmt.Errorf("applying sandbox NetworkPolicy %q: %w", np.Name, err)
		}
	}

	// Cilium Gateway add-on for sandbox.
	if p.cfg.CiliumGatewayIngress != "false" && p.ciliumCRDExists {
		_ = p.ensureCiliumGatewayPolicy(ctx, sandboxNS, nil)
	}

	return nil
}

// ReconcileNetworkPolicies iterates over all instances and ensures their
// network policies match the current configuration. Called at startup.
// Errors on one instance don't stop processing the rest.
func (p *Provisioner) ReconcileNetworkPolicies(ctx context.Context) {
	mode := exposedPortsMode(p.cfg.AuthMode, p.cfg.ExposedPorts)
	if mode == "open" {
		// Clean up any leftover CiliumNetworkPolicy objects from a previous
		// restricted run.
		if p.ciliumCRDExists {
			p.deleteCiliumGatewayPolicies(ctx)
		}
	}

	instances, err := p.store.List(ctx)
	if err != nil {
		log.Printf("network policy reconcile: listing instances: %v", err)
		return
	}

	for _, spec := range instances {
		if err := p.ensureNetworkPolicies(ctx, spec.Namespace, spec.workloadName()); err != nil {
			log.Printf("network policy reconcile: instance %q: %v", spec.Name, err)
			continue
		}

		// Sandbox policies.
		if spec.K8sSandboxEnabled || spec.K8sSandboxNamespace != "" {
			sandboxNS := spec.sandboxNamespace()
			if mode == "restricted" {
				if err := p.ensureSandboxNetworkPolicies(ctx, sandboxNS, spec.Namespace); err != nil {
					log.Printf("network policy reconcile: sandbox %q: %v", spec.Name, err)
				}
			} else {
				p.cleanupSandboxNetworkPolicies(ctx, sandboxNS)
			}
		}
	}
}

// cleanupSandboxNetworkPolicies removes AgentHive-labelled sandbox policies
// when switching from restricted to open mode.
func (p *Provisioner) cleanupSandboxNetworkPolicies(ctx context.Context, sandboxNS string) {
	for _, name := range []string{"default-deny-ingress", "allow-sandbox-ingress"} {
		_ = p.deleteAgentHivePolicy(ctx, sandboxNS, name)
	}
	// Cilium add-on.
	if p.ciliumCRDExists {
		p.deleteCiliumGatewayPolicy(ctx, sandboxNS)
	}
}

// deleteAgentHivePolicy deletes a NetworkPolicy if it's AgentHive-labelled.
func (p *Provisioner) deleteAgentHivePolicy(ctx context.Context, namespace, name string) error {
	np, err := p.k8s.NetworkingV1().NetworkPolicies(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if np.Labels[managedByLabel] != managedByValue {
		return nil
	}
	return p.k8s.NetworkingV1().NetworkPolicies(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

// deleteCiliumGatewayPolicy deletes the AgentHive-labelled allow-gateway-ingress CiliumNetworkPolicy.
func (p *Provisioner) deleteCiliumGatewayPolicy(ctx context.Context, namespace string) error {
	gvr := schema.GroupVersionResource{
		Group:    "cilium.io",
		Version:  "v2",
		Resource: "ciliumnetworkpolicies",
	}
	dynClient := p.dyn
	if dynClient == nil {
		return nil
	}
	_, err := dynClient.Resource(gvr).Namespace(namespace).Get(ctx, "allow-gateway-ingress", metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return nil
	}
	return dynClient.Resource(gvr).Namespace(namespace).Delete(ctx, "allow-gateway-ingress", metav1.DeleteOptions{})
}

// deleteCiliumGatewayPolicies removes all AgentHive-labelled allow-gateway-ingress
// CiliumNetworkPolicies across all instance namespaces.
func (p *Provisioner) deleteCiliumGatewayPolicies(ctx context.Context) {
	instances, err := p.store.List(ctx)
	if err != nil {
		return
	}
	for _, spec := range instances {
		_ = p.deleteCiliumGatewayPolicy(ctx, spec.Namespace)
		if spec.K8sSandboxEnabled || spec.K8sSandboxNamespace != "" {
			_ = p.deleteCiliumGatewayPolicy(ctx, spec.sandboxNamespace())
		}
	}
}

// CheckCiliumCRD checks whether the CiliumNetworkPolicy CRD exists on the
// cluster, using the discovery client. Called once at startup.
func (p *Provisioner) CheckCiliumCRD(ctx context.Context) {
	discoveryClient, err := discovery.NewDiscoveryClientForConfig(p.restConfig)
	if err != nil {
		log.Printf("network policy: cannot create discovery client: %v", err)
		return
	}
	apiResources, err := discoveryClient.ServerResourcesForGroupVersion("cilium.io/v2")
	if err != nil {
		log.Printf("network policy: Cilium CRD not available (cluster may not have Cilium): %v", err)
		p.ciliumCRDExists = false
		return
	}
	for _, r := range apiResources.APIResources {
		if r.Name == "ciliumnetworkpolicies" {
			log.Printf("network policy: CiliumNetworkPolicy CRD found, Gateway add-on enabled (auto)")
			p.ciliumCRDExists = true
			return
		}
	}
	log.Printf("network policy: CiliumNetworkPolicy CRD not found, Gateway add-on disabled")
	p.ciliumCRDExists = false
}
