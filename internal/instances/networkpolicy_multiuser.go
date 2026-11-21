package instances

import (
	"context"
	"fmt"
	"log"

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

	// Cilium Gateway add-on (only when the CRD was detected and mode is auto).
	// A failure here is logged, not returned: the standard policies above are
	// in place, and only public hostnames through Cilium's Gateway are affected.
	if err := p.ensureCiliumGatewayPolicy(ctx, namespace, exposedPorts); err != nil {
		log.Printf("network policy: namespace %q: %v", namespace, err)
	}

	return nil
}

// ensureCiliumGatewayPolicy creates a CiliumNetworkPolicy with fromEntities:[ingress]
// to allow Gateway traffic in restricted mode. Standard NetworkPolicy cannot match
// Cilium Gateway traffic (the envoy runs hostNetwork). It's skipped when
// ciliumGatewayIngress is "false" or the CRD wasn't detected at startup; with
// nil ports (sandbox namespaces) the rule allows every port.
func (p *Provisioner) ensureCiliumGatewayPolicy(ctx context.Context, namespace string, exposedPorts []networkingv1.NetworkPolicyPort) error {
	if p.cfg.CiliumGatewayIngress == "false" {
		return nil
	}
	if !p.ciliumCRDExists.Load() {
		return nil
	}
	rule := map[string]interface{}{"fromEntities": []interface{}{"ingress"}}
	if len(exposedPorts) > 0 {
		rule["toPorts"] = []interface{}{map[string]interface{}{"ports": portsToCiliumPorts(exposedPorts)}}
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
				"ingress":          []interface{}{rule},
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
	if p.dyn == nil {
		return fmt.Errorf("dynamic client not available")
	}
	client := p.dyn.Resource(ciliumNetworkPolicyGVR).Namespace(namespace)
	_, err := client.Create(ctx, obj, metav1.CreateOptions{})
	if !apierrors.IsAlreadyExists(err) {
		return err
	}
	// Custom resources don't accept an unconditional update: carry over the
	// live resourceVersion. Never take over a same-named policy someone else
	// created (no AgentHive label).
	existing, err := client.Get(ctx, obj.GetName(), metav1.GetOptions{})
	if err != nil {
		return err
	}
	if existing.GetLabels()[managedByLabel] != managedByValue {
		return fmt.Errorf("%s/%s exists without the %s=%s label; leaving it alone", namespace, obj.GetName(), managedByLabel, managedByValue)
	}
	obj.SetResourceVersion(existing.GetResourceVersion())
	_, err = client.Update(ctx, obj, metav1.UpdateOptions{})
	return err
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

	// Cilium Gateway add-on for sandbox: workloads the agent exposes there can
	// listen on any port, so the rule isn't port-scoped.
	if err := p.ensureCiliumGatewayPolicy(ctx, sandboxNS, nil); err != nil {
		log.Printf("network policy: sandbox namespace %q: %v", sandboxNS, err)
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
		if p.ciliumCRDExists.Load() {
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
		if err := p.deleteAgentHivePolicy(ctx, sandboxNS, name); err != nil {
			log.Printf("network policy reconcile: sandbox namespace %q, policy %q: %v", sandboxNS, name, err)
		}
	}
	// Cilium add-on.
	if p.ciliumCRDExists.Load() {
		if err := p.deleteCiliumGatewayPolicy(ctx, sandboxNS); err != nil {
			log.Printf("network policy: sandbox namespace %q: %v", sandboxNS, err)
		}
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

// deleteCiliumGatewayPolicy deletes the allow-gateway-ingress
// CiliumNetworkPolicy, but only when it carries AgentHive's managed-by label:
// an admin's own policy of the same name is left alone.
func (p *Provisioner) deleteCiliumGatewayPolicy(ctx context.Context, namespace string) error {
	if p.dyn == nil {
		return nil
	}
	client := p.dyn.Resource(ciliumNetworkPolicyGVR).Namespace(namespace)
	obj, err := client.Get(ctx, "allow-gateway-ingress", metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading CiliumNetworkPolicy: %w", err)
	}
	if obj.GetLabels()[managedByLabel] != managedByValue {
		return nil
	}
	err = client.Delete(ctx, "allow-gateway-ingress", metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("deleting CiliumNetworkPolicy: %w", err)
	}
	return nil
}

// deleteCiliumGatewayPolicies removes all AgentHive-labelled allow-gateway-ingress
// CiliumNetworkPolicies across all instance namespaces.
func (p *Provisioner) deleteCiliumGatewayPolicies(ctx context.Context) {
	instances, err := p.store.List(ctx)
	if err != nil {
		log.Printf("network policy reconcile: listing instances: %v", err)
		return
	}
	for _, spec := range instances {
		namespaces := []string{spec.Namespace}
		if spec.K8sSandboxEnabled || spec.K8sSandboxNamespace != "" {
			namespaces = append(namespaces, spec.sandboxNamespace())
		}
		for _, ns := range namespaces {
			if err := p.deleteCiliumGatewayPolicy(ctx, ns); err != nil {
				log.Printf("network policy reconcile: namespace %q: %v", ns, err)
			}
		}
	}
}

// CheckCiliumCRD checks whether the CiliumNetworkPolicy CRD exists on the
// cluster, using the discovery client. Called once at startup.
func (p *Provisioner) CheckCiliumCRD(ctx context.Context) {
	if p.cfg.CiliumGatewayIngress == "false" {
		log.Printf("network policy: Cilium Gateway add-on disabled (ciliumGatewayIngress=false)")
		p.ciliumCRDExists.Store(false)
		return
	}
	discoveryClient, err := discovery.NewDiscoveryClientForConfig(p.restConfig)
	if err != nil {
		log.Printf("network policy: cannot create discovery client: %v", err)
		return
	}
	apiResources, err := discoveryClient.ServerResourcesForGroupVersion("cilium.io/v2")
	if err != nil {
		log.Printf("network policy: Cilium CRD not available (cluster may not have Cilium): %v", err)
		p.ciliumCRDExists.Store(false)
		return
	}
	for _, r := range apiResources.APIResources {
		if r.Name == "ciliumnetworkpolicies" {
			log.Printf("network policy: CiliumNetworkPolicy CRD found, Gateway add-on enabled (auto)")
			p.ciliumCRDExists.Store(true)
			return
		}
	}
	log.Printf("network policy: CiliumNetworkPolicy CRD not found, Gateway add-on disabled")
	p.ciliumCRDExists.Store(false)
}
