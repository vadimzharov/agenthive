package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/netip"
	"net/url"
	"sort"
	"strings"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/egresspolicy"
	"github.com/vadimzharov/agenthive/internal/egressrequirements"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func (p *Provisioner) capabilityEgressRequirements(ctx context.Context, spec StoredSpec) ([]egressrequirements.Requirement, error) {
	if p.extensionRenderer == nil {
		return nil, nil
	}
	ctxForCapabilities := egressrequirements.AgentContext{
		AgentNamespace:       spec.Namespace,
		BuildNamespace:       spec.Namespace + "-build",
		CapabilityNamespaces: map[string]string{},
	}
	for id, raw := range spec.Capabilities {
		if raw == nil || string(raw) == "null" || isHardcodedCatalogID(id) {
			continue
		}
		def, err := p.extensionRenderer.GetCapabilityCR(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("loading capability %q egress requirements: %w", id, err)
		}
		shortName := def.Spec.ShortName
		if shortName == "" {
			shortName = id
		}
		if def.Spec.Namespace != nil {
			ctxForCapabilities.CapabilityNamespaces[shortName] = capabilityNamespaceName(spec.Namespace, shortName)
		}
	}
	var requirements []egressrequirements.Requirement
	for id, raw := range spec.Capabilities {
		if raw == nil || string(raw) == "null" || isHardcodedCatalogID(id) {
			continue
		}
		def, err := p.extensionRenderer.GetCapabilityCR(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("loading capability %q egress requirements: %w", id, err)
		}
		items, err := egressrequirements.ForCapability(def, ctxForCapabilities)
		if err != nil {
			return nil, err
		}
		requirements = append(requirements, items...)
	}
	return requirements, nil
}

// EgressRequirements returns the declared egress requirements for an agent's
// selected extension capabilities, for read-only network diagnostics.
func (p *Provisioner) EgressRequirements(ctx context.Context, id string) ([]egressrequirements.Requirement, error) {
	spec, err := p.store.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	requirements, err := p.capabilityEgressRequirements(ctx, *spec)
	if err != nil {
		return nil, err
	}
	if _, enabled := spec.Capabilities["buildkit"]; enabled {
		requirements = append(requirements, buildkitClientEgressRequirement(spec.Namespace))
	}
	if _, enabled := spec.Capabilities["agenthive-access"]; enabled {
		requirements = append(requirements, egressrequirements.Requirement{Capability: "agenthive-access", Workload: egressrequirements.AgentWorkload, Target: egressrequirements.Target{Kind: egressrequirements.SelectorTarget, NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": p.cfg.AgentHiveNamespace}}, PodSelector: &metav1.LabelSelector{}}, Ports: []egressrequirements.Port{{Protocol: corev1.ProtocolTCP, Port: 8080}}})
	}
	return requirements, nil
}

// EffectiveIngressMode applies auth.mode=none's unrestricted behavior.
func (p *Provisioner) EffectiveIngressMode(configured string) string {
	return exposedPortsMode(p.cfg.AuthMode, configured)
}

// ExposedPorts returns the ports the provisioner includes in the workload ingress policy.
func (p *Provisioner) ExposedPorts(ctx context.Context, id string) ([]int32, error) {
	spec, err := p.store.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return p.exposedPortsForSpec(ctx, *spec)
}

type EgressPresetSelectionError struct{ Message string }

func (e EgressPresetSelectionError) Error() string { return e.Message }

func defaultChildEgressPresets(spec *StoredSpec) {
	raw, enabled := spec.Capabilities["agenthive-access"]
	if !enabled {
		return
	}
	var config map[string]json.RawMessage
	_ = json.Unmarshal(raw, &config)
	if config == nil {
		config = map[string]json.RawMessage{}
	}
	if _, exists := config["childEgressPresets"]; !exists {
		// A nil slice encodes as null, which validation refuses (#1285).
		presets := spec.EgressPresets
		if presets == nil {
			presets = []string{}
		}
		encoded, _ := json.Marshal(presets)
		config["childEgressPresets"] = encoded
	}
	encoded, _ := json.Marshal(config)
	spec.Capabilities["agenthive-access"] = encoded
}

// ReconcileAgentEgress applies current mode and preset rules to one stored agent.
func (p *Provisioner) ReconcileAgentEgress(ctx context.Context, id string) error {
	spec, err := p.store.GetByID(ctx, id)
	if err != nil {
		return err
	}
	return p.applyEgress(ctx, *spec)
}

// ReconcileAllAgentEgress applies the current mode and presets to every agent
// (after a preset or Cilium change) and continues after per-agent failures.
func (p *Provisioner) ReconcileAllAgentEgress(ctx context.Context) []NetworkPolicyFailure {
	return p.reconcileAgentEgress(ctx, false)
}

// RetryFailedAgentEgress re-applies egress only to agents whose last apply
// failed (EgressPoliciesApplied=False). It runs every minute; a success sets
// the condition back to True.
func (p *Provisioner) RetryFailedAgentEgress(ctx context.Context) []NetworkPolicyFailure {
	return p.reconcileAgentEgress(ctx, true)
}

func (p *Provisioner) reconcileAgentEgress(ctx context.Context, failedOnly bool) []NetworkPolicyFailure {
	items, err := p.store.ListSpecs(ctx)
	if err != nil {
		return []NetworkPolicyFailure{{Error: err.Error()}}
	}
	items = skipRestored(items) // #994
	var failures []NetworkPolicyFailure
	for _, spec := range items {
		if failedOnly && !egressPoliciesFailed(spec.Conditions) {
			continue
		}
		if err := p.applyEgress(ctx, spec); err != nil {
			failures = append(failures, NetworkPolicyFailure{Namespace: spec.Namespace, Error: err.Error()})
			_ = p.store.UpdateStatus(ctx, spec.ID, func(s *v1alpha1.AgentInstanceStatus) {
				apiMeta.SetStatusCondition(&s.Conditions, metav1.Condition{Type: "EgressPoliciesApplied", Status: metav1.ConditionFalse, Reason: "ApplyFailed", Message: err.Error(), ObservedGeneration: s.ObservedGeneration})
			})
		}
	}
	return failures
}

func egressPoliciesFailed(conditions []metav1.Condition) bool {
	for _, condition := range conditions {
		if condition.Type == "EgressPoliciesApplied" {
			return condition.Status == metav1.ConditionFalse
		}
	}
	return false
}

// RefreshEgressPresetValidity reports confirmed Cilium availability for
// presets that contain host rules. Discovery errors retain the previous state.
func (p *Provisioner) RefreshEgressPresetValidity(ctx context.Context) {
	if p.definitionClient == nil || !p.ciliumDiscoveryKnown.Load() {
		return
	}
	var list v1alpha1.EgressPresetList
	if err := p.definitionClient.List(ctx, &list, client.InNamespace(p.definitionNS)); err != nil {
		return
	}
	available := p.ciliumCRDExists.Load()
	for i := range list.Items {
		item := &list.Items[i]
		if len(item.Spec.Hosts) == 0 {
			continue
		}
		status, reason, message := metav1.ConditionTrue, "Validated", "Egress preset host names are supported"
		if !available {
			status, reason, message = metav1.ConditionFalse, "CiliumUnavailable", "host names need Cilium (not detected)"
		}
		current := apiMeta.FindStatusCondition(item.Status.Conditions, "Valid")
		if current != nil && current.Status == status && current.Reason == reason {
			continue
		}
		apiMeta.SetStatusCondition(&item.Status.Conditions, metav1.Condition{Type: "Valid", Status: status, Reason: reason, Message: message, ObservedGeneration: item.Generation})
		if err := p.definitionClient.Status().Update(ctx, item); err != nil {
			log.Printf("egress preset %s validity update: %v", item.Name, err)
		}
	}
}

func (p *Provisioner) defaultEgressPresetNames(ctx context.Context) []string {
	if p.definitionClient == nil {
		return nil
	}
	var list v1alpha1.EgressPresetList
	if err := p.definitionClient.List(ctx, &list, client.InNamespace(p.definitionNS)); err != nil {
		return nil
	}
	var names []string
	for _, item := range list.Items {
		if item.Spec.Attach == "default" {
			names = append(names, item.Name)
		}
	}
	sort.Strings(names)
	return names
}

func (p *Provisioner) validateEgressPresetSelection(ctx context.Context, names []string) error {
	if len(names) == 0 {
		return nil
	}
	if p.definitionClient == nil {
		return EgressPresetSelectionError{Message: "egress preset storage is unavailable"}
	}
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			return EgressPresetSelectionError{Message: fmt.Sprintf("duplicate egress preset %q", name)}
		}
		seen[name] = true
		var item v1alpha1.EgressPreset
		if err := p.definitionClient.Get(ctx, types.NamespacedName{Namespace: p.definitionNS, Name: name}, &item); err != nil {
			return EgressPresetSelectionError{Message: fmt.Sprintf("unknown egress preset %q", name)}
		}
		for _, condition := range item.Status.Conditions {
			if condition.Type == "Valid" && condition.Status != metav1.ConditionTrue {
				return EgressPresetSelectionError{Message: fmt.Sprintf("egress preset %q is not valid", name)}
			}
		}
	}
	return nil
}

func (p *Provisioner) validateBuildEgressPresetSelection(ctx context.Context, names []string) error {
	if err := p.validateEgressPresetSelection(ctx, names); err != nil {
		return err
	}
	for _, name := range names {
		var preset v1alpha1.EgressPreset
		if p.definitionClient != nil && p.definitionClient.Get(ctx, types.NamespacedName{Namespace: p.definitionNS, Name: name}, &preset) == nil && preset.Spec.Attach == "required" {
			return EgressPresetSelectionError{Message: fmt.Sprintf("required egress preset %q cannot be selected for build egress", name)}
		}
	}
	return nil
}

func (p *Provisioner) optionalEgressPresetNames(ctx context.Context, names []string) []string {
	if p.definitionClient == nil {
		return names
	}
	out := make([]string, 0, len(names))
	for _, name := range names {
		var preset v1alpha1.EgressPreset
		if err := p.definitionClient.Get(ctx, types.NamespacedName{Namespace: p.definitionNS, Name: name}, &preset); err == nil && preset.Spec.Attach != "required" {
			out = append(out, name)
		}
	}
	return out
}

func (p *Provisioner) effectiveEgressPresetNames(ctx context.Context, spec StoredSpec) []string {
	set := map[string]bool{}
	for _, name := range spec.EgressPresets {
		set[name] = true
	}
	if p.definitionClient != nil {
		var list v1alpha1.EgressPresetList
		if p.definitionClient.List(ctx, &list, client.InNamespace(p.definitionNS)) == nil {
			for _, preset := range list.Items {
				if preset.Spec.Attach == "required" {
					set[preset.Name] = true
				}
			}
		}
	}
	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func buildkitClientEgressRequirement(namespace string) egressrequirements.Requirement {
	return egressrequirements.Requirement{
		Capability: "buildkit",
		Workload:   egressrequirements.AgentWorkload,
		Target: egressrequirements.Target{
			Kind: egressrequirements.SelectorTarget,
			NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
				"kubernetes.io/metadata.name": namespace + "-build",
			}},
			PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
				"app": namespace + "-buildkitd",
			}},
		},
		Ports: []egressrequirements.Port{{Protocol: corev1.ProtocolTCP, Port: 1234}},
	}
}

func selectedBuildEgressPresets(names []string, presets []v1alpha1.EgressPreset, cilium bool) (map[string][]networkingv1.NetworkPolicyEgressRule, map[string][]v1alpha1.EgressPresetHost) {
	selected := make(map[string]bool, len(names))
	for _, name := range names {
		selected[name] = true
	}
	rules := make(map[string][]networkingv1.NetworkPolicyEgressRule, len(names))
	hosts := make(map[string][]v1alpha1.EgressPresetHost, len(names))
	for _, preset := range presets {
		if !selected[preset.Name] {
			continue
		}
		rules[preset.Name] = preset.Spec.Egress
		if cilium {
			hosts[preset.Name] = preset.Spec.Hosts
		}
	}
	return rules, hosts
}

func (p *Provisioner) applyEgress(ctx context.Context, spec StoredSpec) error {
	setting := p.networkPolicySetting.Load()
	mode := "open"
	if setting != nil {
		mode = setting.AgentEgress
	}
	wantedNP := map[string]*networkingv1.NetworkPolicy{}
	wantedCNP := map[string]*unstructured.Unstructured{}
	unappliedHostCapabilities := map[string]bool{}
	if mode == "restricted" {
		if len(spec.Capabilities["buildkit"]) > 0 && string(spec.Capabilities["buildkit"]) != "null" {
			if err := p.removeBuildkitdPolicyEgress(ctx, spec.Namespace+"-build", spec.Namespace+"-buildkitd-network-policy"); err != nil {
				return err
			}
		}
		presets := map[string][]networkingv1.NetworkPolicyEgressRule{}
		presetHosts := map[string][]v1alpha1.EgressPresetHost{}
		var allPresets []v1alpha1.EgressPreset
		if p.definitionClient != nil {
			var all v1alpha1.EgressPresetList
			if err := p.definitionClient.List(ctx, &all, client.InNamespace(p.definitionNS)); err != nil {
				return err
			}
			allPresets = all.Items
			selected := map[string]bool{}
			for _, name := range spec.EgressPresets {
				selected[name] = true
			}
			for _, preset := range all.Items {
				if preset.Spec.Attach == "required" || selected[preset.Name] {
					presets[preset.Name] = preset.Spec.Egress
					if p.ciliumCRDExists.Load() {
						presetHosts[preset.Name] = preset.Spec.Hosts
					}
				}
			}
		}
		dnsNS, dnsPods := &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"}}, &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}}
		requirements, err := p.capabilityEgressRequirements(ctx, spec)
		if err != nil {
			return err
		}
		for _, requirement := range requirements {
			if requirement.Target.Kind == egressrequirements.HostTarget && !p.ciliumCRDExists.Load() {
				unappliedHostCapabilities[requirement.Capability] = true
			}
		}
		if _, enabled := spec.Capabilities["agenthive-access"]; enabled {
			requirements = append(requirements, egressrequirements.Requirement{Capability: "agenthive-access", Workload: egressrequirements.AgentWorkload, Target: egressrequirements.Target{Kind: egressrequirements.SelectorTarget, NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": p.cfg.AgentHiveNamespace}}, PodSelector: &metav1.LabelSelector{}}, Ports: []egressrequirements.Port{{Protocol: "TCP", Port: 8080}}})
		}
		var apiServerIPs []netip.Prefix
		for _, requirement := range requirements {
			if requirement.Target.Kind == egressrequirements.KubeAPIServerTarget {
				if p.restConfig == nil {
					return fmt.Errorf("capability %q requires kube-apiserver access but the Kubernetes API endpoint is unavailable", requirement.Capability)
				}
				apiServerIPs, err = resolveKubeAPIServerIPs(ctx, p.restConfig.Host)
				if err != nil {
					return fmt.Errorf("resolving kube-apiserver endpoint: %w", err)
				}
				break
			}
		}
		if _, buildkitEnabled := spec.Capabilities["buildkit"]; buildkitEnabled {
			requirements = append(requirements, buildkitClientEgressRequirement(spec.Namespace))
			if _, registryEnabled := spec.Capabilities["registry"]; registryEnabled {
				registryNS := capabilityNamespaceName(spec.Namespace, "registry")
				requirements = append(requirements, egressrequirements.Requirement{Capability: "buildkit-registry", Workload: egressrequirements.BuildkitWorkload, Target: egressrequirements.Target{Kind: egressrequirements.SelectorTarget, NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": registryNS}}, PodSelector: &metav1.LabelSelector{}}, Ports: []egressrequirements.Port{{Protocol: "TCP", Port: 5000}}})
			}
		}
		buildPresetNames := []string{}
		if raw := spec.Capabilities["buildkit"]; len(raw) > 0 {
			var config struct {
				BuildEgressPresets []string `json:"buildEgressPresets"`
			}
			if err := json.Unmarshal(raw, &config); err != nil {
				return fmt.Errorf("decoding buildkit egress presets: %w", err)
			}
			buildPresetNames = config.BuildEgressPresets
		}
		buildPresets, buildPresetHosts := selectedBuildEgressPresets(buildPresetNames, allPresets, p.ciliumCRDExists.Load())
		buildNamespace := ""
		if rawBuildkit := spec.Capabilities["buildkit"]; len(rawBuildkit) > 0 && string(rawBuildkit) != "null" {
			buildNamespace = spec.Namespace + "-build"
		}
		input := egresspolicy.Input{Namespace: spec.Namespace, Presets: presets, PresetHosts: presetHosts, BuildNamespace: buildNamespace, BuildPresets: buildPresets, BuildPresetHosts: buildPresetHosts, DNSNamespaceSelector: dnsNS, DNSPodSelector: dnsPods, Capabilities: requirements, KubeAPIServerIPs: apiServerIPs, Cilium: p.ciliumCRDExists.Load()}

		if _, err := p.k8s.CoreV1().Namespaces().Get(ctx, spec.Namespace+"-sandbox", metav1.GetOptions{}); err == nil {
			input.SandboxNamespace = spec.Namespace + "-sandbox"
		}
		policies, cnps, err := egresspolicy.BuildObjects(input)
		if err != nil {
			return err
		}
		for _, policy := range policies {
			wantedNP[policy.Namespace+"/"+policy.Name] = policy
		}
		for _, policy := range cnps {
			wantedCNP[policy.GetNamespace()+"/"+policy.GetName()] = policy
		}
	}
	for key, desired := range wantedNP {
		current, err := p.k8s.NetworkingV1().NetworkPolicies(desired.Namespace).Get(ctx, desired.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			_, err = p.k8s.NetworkingV1().NetworkPolicies(desired.Namespace).Create(ctx, desired, metav1.CreateOptions{})
		} else if err == nil {
			current.Spec = desired.Spec
			current.Labels = desired.Labels
			_, err = p.k8s.NetworkingV1().NetworkPolicies(desired.Namespace).Update(ctx, current, metav1.UpdateOptions{})
		}
		if err != nil {
			return fmt.Errorf("upserting egress policy %s: %w", key, err)
		}
	}
	for _, ns := range []string{spec.Namespace, spec.Namespace + "-sandbox", spec.Namespace + "-build"} {
		items, err := p.k8s.NetworkingV1().NetworkPolicies(ns).List(ctx, metav1.ListOptions{LabelSelector: egresspolicy.ManagedLabel + "=" + egresspolicy.ManagedValue})
		if err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return err
		}
		for _, item := range items.Items {
			if _, ok := wantedNP[ns+"/"+item.Name]; !ok {
				if err := p.k8s.NetworkingV1().NetworkPolicies(ns).Delete(ctx, item.Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
					return err
				}
			}
		}
	}
	if p.dyn != nil && p.ciliumCRDExists.Load() {
		resource := p.dyn.Resource(schema.GroupVersionResource{Group: "cilium.io", Version: "v2", Resource: "ciliumnetworkpolicies"})
		for _, ns := range []string{spec.Namespace, spec.Namespace + "-sandbox", spec.Namespace + "-build"} {
			list, err := resource.Namespace(ns).List(ctx, metav1.ListOptions{LabelSelector: egresspolicy.ManagedLabel + "=" + egresspolicy.ManagedValue})
			if err != nil {
				if apierrors.IsNotFound(err) {
					continue
				}
				return err
			}
			for i := range list.Items {
				item := &list.Items[i]
				key := ns + "/" + item.GetName()
				if wanted := wantedCNP[key]; wanted != nil {
					wanted.SetResourceVersion(item.GetResourceVersion())
					_, err = resource.Namespace(ns).Update(ctx, wanted, metav1.UpdateOptions{})
					delete(wantedCNP, key)
				} else {
					err = resource.Namespace(ns).Delete(ctx, item.GetName(), metav1.DeleteOptions{})
				}
				if err != nil && !apierrors.IsNotFound(err) {
					return err
				}
			}
			for key, item := range wantedCNP {
				if item.GetNamespace() == ns {
					_, err = resource.Namespace(ns).Create(ctx, item, metav1.CreateOptions{})
					if err != nil && !apierrors.IsAlreadyExists(err) {
						return err
					}
					delete(wantedCNP, key)
				}
			}
		}
	}
	if p.store != nil {
		message := "egress policies match the selected mode and presets"
		if len(unappliedHostCapabilities) > 0 {
			names := make([]string, 0, len(unappliedHostCapabilities))
			for name := range unappliedHostCapabilities {
				names = append(names, name)
			}
			sort.Strings(names)
			message += "; host rules do not apply for capabilities: " + strings.Join(names, ", ")
		}
		_ = p.store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) {
			apiMeta.SetStatusCondition(&status.Conditions, metav1.Condition{Type: "EgressPoliciesApplied", Status: metav1.ConditionTrue, Reason: "Reconciled", Message: message, ObservedGeneration: status.ObservedGeneration})
		})
	}
	return nil
}

// removeBuildkitdPolicyEgress removes the chart's legacy allow-all egress rule
// when Restricted mode is applied. NetworkPolicies are additive, so leaving
// that rule in place would bypass the build namespace's selected presets.
func (p *Provisioner) removeBuildkitdPolicyEgress(ctx context.Context, namespace, name string) error {
	policies := p.k8s.NetworkingV1().NetworkPolicies(namespace)
	policy, err := policies.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(policy.Spec.Egress) == 0 && !containsPolicyType(policy.Spec.PolicyTypes, networkingv1.PolicyTypeEgress) {
		return nil
	}
	policy.Spec.Egress = nil
	policy.Spec.PolicyTypes = filterPolicyType(policy.Spec.PolicyTypes, networkingv1.PolicyTypeEgress)
	if _, err := policies.Update(ctx, policy, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("removing legacy buildkitd egress policy %s/%s: %w", namespace, name, err)
	}
	log.Printf("removed legacy allow-all egress from buildkitd NetworkPolicy %s/%s", namespace, name)
	return nil
}

func containsPolicyType(types []networkingv1.PolicyType, want networkingv1.PolicyType) bool {
	for _, typ := range types {
		if typ == want {
			return true
		}
	}
	return false
}

func filterPolicyType(types []networkingv1.PolicyType, omit networkingv1.PolicyType) []networkingv1.PolicyType {
	filtered := make([]networkingv1.PolicyType, 0, len(types))
	for _, typ := range types {
		if typ != omit {
			filtered = append(filtered, typ)
		}
	}
	return filtered
}

func resolveKubeAPIServerIPs(ctx context.Context, host string) ([]netip.Prefix, error) {
	parsed, err := url.Parse(host)
	if err != nil {
		return nil, err
	}
	name := parsed.Hostname()
	if name == "" {
		name = host
	}
	if address, err := netip.ParseAddr(name); err == nil {
		bits := 128
		if address.Is4() {
			bits = 32
		}
		return []netip.Prefix{netip.PrefixFrom(address, bits)}, nil
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", name)
	if err != nil {
		return nil, err
	}
	seen := map[netip.Addr]bool{}
	prefixes := make([]netip.Prefix, 0, len(addresses))
	for _, address := range addresses {
		address = address.Unmap()
		if seen[address] {
			continue
		}
		seen[address] = true
		bits := 128
		if address.Is4() {
			bits = 32
		}
		prefixes = append(prefixes, netip.PrefixFrom(address, bits))
	}
	if len(prefixes) == 0 {
		return nil, fmt.Errorf("endpoint %q resolved to no IP addresses", name)
	}
	return prefixes, nil
}

// ValidateEgressPresetSelection applies the same validation used by instance saves.
func (p *Provisioner) ValidateEgressPresetSelection(ctx context.Context, names []string) error {
	return p.validateEgressPresetSelection(ctx, names)
}

// PreviewEgressPolicyObjects builds the policies for a proposed agent preset
// selection without changing cluster state.
func (p *Provisioner) PreviewEgressPolicyObjects(ctx context.Context, id string, names []string) ([]*networkingv1.NetworkPolicy, []*unstructured.Unstructured, error) {
	if err := p.validateEgressPresetSelection(ctx, names); err != nil {
		return nil, nil, err
	}
	spec, err := p.store.GetByID(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	setting := p.networkPolicySetting.Load()
	if setting == nil || setting.AgentEgress != "restricted" {
		return nil, nil, nil
	}
	selected := map[string]bool{}
	for _, name := range names {
		selected[name] = true
	}
	presetRules := map[string][]networkingv1.NetworkPolicyEgressRule{}
	presetHosts := map[string][]v1alpha1.EgressPresetHost{}
	var all v1alpha1.EgressPresetList
	if p.definitionClient != nil {
		if err := p.definitionClient.List(ctx, &all, client.InNamespace(p.definitionNS)); err != nil {
			return nil, nil, err
		}
		for _, item := range all.Items {
			if item.Spec.Attach == "required" || selected[item.Name] {
				presetRules[item.Name] = item.Spec.Egress
				if p.ciliumCRDExists.Load() {
					presetHosts[item.Name] = item.Spec.Hosts
				}
			}
		}
	}
	requirements, err := p.EgressRequirements(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if _, buildkit := spec.Capabilities["buildkit"]; buildkit {
		if _, registry := spec.Capabilities["registry"]; registry {
			ns := capabilityNamespaceName(spec.Namespace, "registry")
			requirements = append(requirements, egressrequirements.Requirement{Capability: "buildkit-registry", Workload: egressrequirements.BuildkitWorkload, Target: egressrequirements.Target{Kind: egressrequirements.SelectorTarget, NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": ns}}, PodSelector: &metav1.LabelSelector{}}, Ports: []egressrequirements.Port{{Protocol: corev1.ProtocolTCP, Port: 5000}}})
		}
	}
	var apiIPs []netip.Prefix
	for _, req := range requirements {
		if req.Target.Kind == egressrequirements.KubeAPIServerTarget {
			if p.restConfig == nil {
				return nil, nil, fmt.Errorf("kube-apiserver endpoint is unavailable")
			}
			apiIPs, err = resolveKubeAPIServerIPs(ctx, p.restConfig.Host)
			if err != nil {
				return nil, nil, err
			}
			break
		}
	}
	var buildNames []string
	if raw := spec.Capabilities["buildkit"]; len(raw) > 0 {
		var cfg struct {
			BuildEgressPresets []string `json:"buildEgressPresets"`
		}
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return nil, nil, err
		}
		buildNames = cfg.BuildEgressPresets
	}
	buildRules, buildHosts := selectedBuildEgressPresets(buildNames, all.Items, p.ciliumCRDExists.Load())
	buildNS := ""
	if raw := spec.Capabilities["buildkit"]; len(raw) > 0 && string(raw) != "null" {
		buildNS = spec.Namespace + "-build"
	}
	input := egresspolicy.Input{Namespace: spec.Namespace, Presets: presetRules, PresetHosts: presetHosts, BuildNamespace: buildNS, BuildPresets: buildRules, BuildPresetHosts: buildHosts, DNSNamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"}}, DNSPodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}}, Capabilities: requirements, KubeAPIServerIPs: apiIPs, Cilium: p.ciliumCRDExists.Load()}
	if _, err := p.k8s.CoreV1().Namespaces().Get(ctx, spec.Namespace+"-sandbox", metav1.GetOptions{}); err == nil {
		input.SandboxNamespace = spec.Namespace + "-sandbox"
	}
	return egresspolicy.BuildObjects(input)
}
