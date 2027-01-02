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
	"github.com/vadimzharov/agenthive/internal/netdiagram"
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

// EgressRequirements returns the complete set of requirements applied for an agent.
func (p *Provisioner) EgressRequirements(ctx context.Context, id string) ([]egressrequirements.Requirement, error) {
	spec, err := p.store.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return p.egressRequirementsForSpec(ctx, *spec)
}

func (p *Provisioner) egressRequirementsForSpec(ctx context.Context, spec StoredSpec) ([]egressrequirements.Requirement, error) {
	requirements, err := p.capabilityEgressRequirements(ctx, spec)
	if err != nil {
		return nil, err
	}
	if _, enabled := spec.Capabilities["buildkit"]; enabled {
		requirements = append(requirements, buildkitClientEgressRequirement(spec.Namespace))
	}
	if agentGetsAH(spec) {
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

func (p *Provisioner) defaultEgressPresetNames(ctx context.Context) ([]string, error) {
	return p.defaultEgressPresetNamesWithAttach(ctx, nil)
}

func (p *Provisioner) defaultEgressPresetNamesWithAttach(ctx context.Context, overrides map[string]string) ([]string, error) {
	if p.definitionClient == nil {
		return nil, nil
	}
	var list v1alpha1.EgressPresetList
	if err := p.definitionClient.List(ctx, &list, client.InNamespace(p.definitionNS)); err != nil {
		return nil, fmt.Errorf("listing default egress presets: %w", err)
	}
	var names []string
	for _, item := range list.Items {
		attach := item.Spec.Attach
		if override, ok := overrides[item.Name]; ok {
			attach = override
		}
		if attach == "default" {
			names = append(names, item.Name)
		}
	}
	sort.Strings(names)
	return names, nil
}

func (p *Provisioner) defaultEgressPresetNamesForAgent(ctx context.Context, spec StoredSpec, overrides map[string]string) ([]string, error) {
	setting := p.networkPolicySetting.Load()
	mode := "off"
	if setting != nil {
		mode = setting.EgressProxyMode
	}
	return p.DefaultEgressPresetNamesForProxyMode(ctx, spec, overrides, mode)
}

// DefaultEgressPresetNamesForProxyMode previews the same defaults used when an
// agent enters restricted egress, including proxy-mode filtering.
func (p *Provisioner) DefaultEgressPresetNamesForProxyMode(ctx context.Context, spec StoredSpec, overrides map[string]string, mode string) ([]string, error) {
	names := p.defaultEgressPresetNamesWithAttach(ctx, overrides)
	if !EffectiveEgressProxy(mode, spec.EgressProxy) && !spec.EgressProxyApplied {
		return names, nil
	}
	return p.withoutDirectInternetPresets(ctx, names)
}

func (p *Provisioner) directInternetPresetNames(ctx context.Context, names []string) ([]string, error) {
	if p.definitionClient == nil {
		if len(names) == 0 {
			return nil, nil
		}
		return nil, EgressPresetSelectionError{Message: "egress preset storage is unavailable"}
	}
	var direct []string
	for _, name := range names {
		var preset v1alpha1.EgressPreset
		if err := p.definitionClient.Get(ctx, types.NamespacedName{Namespace: p.definitionNS, Name: name}, &preset); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return nil, fmt.Errorf("reading egress preset %q: %w", name, err)
		}
		if netdiagram.PresetOpensInternetDirectly(&preset) {
			direct = append(direct, name)
		}
	}
	sort.Strings(direct)
	return direct, nil
}

func (p *Provisioner) withoutDirectInternetPresets(ctx context.Context, names []string) ([]string, error) {
	direct := map[string]bool{}
	directNames, err := p.directInternetPresetNames(ctx, names)
	if err != nil {
		return nil, err
	}
	for _, name := range directNames {
		direct[name] = true
	}
	out := make([]string, 0, len(names))
	for _, name := range names {
		if !direct[name] {
			out = append(out, name)
		}
	}
	return out, nil
}

// FilterDirectInternetEgressPresets removes presets that open direct internet
// access, for automatically inherited selections while the proxy is required.
func (p *Provisioner) FilterDirectInternetEgressPresets(ctx context.Context, names []string) ([]string, error) {
	return p.withoutDirectInternetPresets(ctx, names)
}

func (p *Provisioner) validateProxyPresetSelection(ctx context.Context, names []string, mode string) error {
	if mode != "required" {
		return nil
	}
	direct, err := p.directInternetPresetNames(ctx, names)
	if err != nil {
		return err
	}
	if len(direct) > 0 {
		return EgressPresetSelectionError{Message: fmt.Sprintf("egress presets that open the internet directly cannot be selected while the egress proxy mode is required: %s", strings.Join(direct, ", "))}
	}
	return nil
}

func (p *Provisioner) proxyPresetWarnings(ctx context.Context, spec StoredSpec) ([]string, error) {
	setting := p.networkPolicySetting.Load()
	mode := "off"
	if setting != nil {
		mode = setting.EgressProxyMode
	}
	if mode == "required" || (!EffectiveEgressProxy(mode, spec.EgressProxy) && !spec.EgressProxyApplied) {
		return nil, nil
	}
	return p.directInternetPresetNames(ctx, spec.EgressPresets)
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

// EgressPresetSource describes an effective preset and why it applies.
type EgressPresetSource struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	Source      string `json:"source"`
}

func selectedEgressPresets(names []string) map[string]bool {
	selected := make(map[string]bool, len(names))
	for _, name := range names {
		selected[name] = true
	}
	return selected
}

func egressPresetApplies(preset v1alpha1.EgressPreset, selected map[string]bool) bool {
	return preset.Spec.Attach == "required" || selected[preset.Name]
}

// EgressPresetApplies reports whether a preset is included for the selected
// agent preset names using the policy builder's effective selection rule.
func EgressPresetApplies(preset v1alpha1.EgressPreset, selectedNames []string) bool {
	return egressPresetApplies(preset, selectedEgressPresets(selectedNames))
}

// EffectiveEgressPresets reports presets selected by the same rule used to
// build agent policies, including the source of each selection.
func (p *Provisioner) EffectiveEgressPresets(ctx context.Context, spec StoredSpec) ([]EgressPresetSource, error) {
	return p.EffectiveEgressPresetsWithAttach(ctx, spec, nil)
}

// EffectiveEgressPresetsWithAttach previews effective presets with proposed
// Attach modes, using the same selection rule as policy generation.
func (p *Provisioner) EffectiveEgressPresetsWithAttach(ctx context.Context, spec StoredSpec, overrides map[string]string) ([]EgressPresetSource, error) {
	out := []EgressPresetSource{}
	if p.definitionClient == nil {
		return out, nil
	}
	var list v1alpha1.EgressPresetList
	if err := p.definitionClient.List(ctx, &list, client.InNamespace(p.definitionNS)); err != nil {
		return nil, err
	}
	selected := selectedEgressPresets(spec.EgressPresets)
	for _, preset := range list.Items {
		if attach, ok := overrides[preset.Name]; ok {
			preset.Spec.Attach = attach
		}
		if !egressPresetApplies(preset, selected) {
			continue
		}
		source := "chosen"
		if preset.Spec.Attach == "required" || preset.Spec.Attach == "default" {
			source = preset.Spec.Attach
		}
		out = append(out, EgressPresetSource{Name: preset.Name, DisplayName: preset.Spec.DisplayName, Source: source})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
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

// isAgentEgressLocked returns true when the fleet's agent egress setting is
// "restricted". #1007 will make this per-agent.
func isAgentEgressLocked(setting *NetworkPolicySetting) bool {
	return setting != nil && setting.AgentEgress == "restricted"
}

func shouldApplyRestrictedEgress(setting *NetworkPolicySetting, spec StoredSpec) bool {
	return isAgentEgressLocked(setting) || proxied(spec)
}

func shouldWarnUnappliedHostRequirement(requirement egressrequirements.Requirement, cilium, proxyApplied bool) bool {
	return requirement.Target.Kind == egressrequirements.HostTarget && !cilium && !proxyApplied
}

// proxied reports whether the running workload was rendered with the proxy.
// Desired settings are deliberately not consulted here; only pod replacement
// operations may change EgressProxyApplied.
func proxied(spec StoredSpec) bool { return spec.EgressProxyApplied }

func (p *Provisioner) applyEgress(ctx context.Context, spec StoredSpec) error {
	setting := p.networkPolicySetting.Load()
	locked := isAgentEgressLocked(setting) || proxied(spec)
	wantedNP := map[string]*networkingv1.NetworkPolicy{}
	wantedCNP := map[string]*unstructured.Unstructured{}
	unappliedHostCapabilities := map[string]bool{}

	// Set or remove the egress-locked label on the sandbox namespace before
	// applying/cleaning up policies, so the ValidatingAdmissionPolicy sees
	// the correct state.
	sandboxNS := spec.sandboxNamespace()
	if locked {
		if err := p.setSandboxEgressLocked(ctx, sandboxNS, true); err != nil {
			return err
		}
	} else {
		if err := p.setSandboxEgressLocked(ctx, sandboxNS, false); err != nil {
			return err
		}
	}

	if locked {
		if len(spec.Capabilities["buildkit"]) > 0 && string(spec.Capabilities["buildkit"]) != "null" {
			if err := p.removeBuildkitdPolicyEgress(ctx, spec.Namespace+"-build", spec.Namespace+"-buildkitd-network-policy"); err != nil {
				return err
			}
		}
		policies, cnps, err := p.buildEgressPolicyObjects(ctx, spec, spec.EgressPresets)
		if err != nil {
			return err
		}
		requirements, err := p.egressRequirementsForSpec(ctx, spec)
		if err != nil {
			return err
		}
		for _, requirement := range requirements {
			if shouldWarnUnappliedHostRequirement(requirement, p.ciliumCRDExists.Load(), proxied(spec)) {
				unappliedHostCapabilities[requirement.Capability] = true
			}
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

	// In locked sandbox namespaces, clean up unmanaged NetworkPolicies that
	// have an egress part. A two-direction policy keeps its ingress part and
	// loses egress; an egress-only policy is deleted. Managed policies and
	// other namespaces are never touched.
	if locked {
		if err := p.cleanupSandboxUnmanagedEgress(ctx, sandboxNS); err != nil {
			return err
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

// setSandboxEgressLocked adds (when locked) or removes the
// agenthive.io/egress-locked label from the sandbox namespace. A missing
// namespace is not an error (the sandbox may not exist yet).
func (p *Provisioner) setSandboxEgressLocked(ctx context.Context, sandboxNS string, locked bool) error {
	ns, err := p.k8s.CoreV1().Namespaces().Get(ctx, sandboxNS, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil // sandbox may not exist yet
	}
	if err != nil {
		return fmt.Errorf("getting sandbox namespace %s for egress-locked label: %w", sandboxNS, err)
	}
	current, ok := ns.Labels[egresspolicy.EgressLockedLabel]
	if locked && current != "true" {
		if ns.Labels == nil {
			ns.Labels = map[string]string{}
		}
		ns.Labels[egresspolicy.EgressLockedLabel] = "true"
		if _, err := p.k8s.CoreV1().Namespaces().Update(ctx, ns, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("setting egress-locked on sandbox namespace %s: %w", sandboxNS, err)
		}
		log.Printf("sandbox namespace %s: egress locked", sandboxNS)
	} else if !locked && ok {
		delete(ns.Labels, egresspolicy.EgressLockedLabel)
		if _, err := p.k8s.CoreV1().Namespaces().Update(ctx, ns, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("clearing egress-locked from sandbox namespace %s: %w", sandboxNS, err)
		}
		log.Printf("sandbox namespace %s: egress unlocked", sandboxNS)
	}
	return nil
}

// cleanupSandboxUnmanagedEgress removes egress rules from unmanaged
// NetworkPolicies in a locked sandbox namespace. A policy for both directions
// keeps its ingress part and loses egress; an egress-only policy is deleted.
// Managed policies (labelled by AgentHive) and CiliumNetworkPolicies are
// never touched.
func (p *Provisioner) cleanupSandboxUnmanagedEgress(ctx context.Context, sandboxNS string) error {
	items, err := p.k8s.NetworkingV1().NetworkPolicies(sandboxNS).List(ctx, metav1.ListOptions{})
	if apierrors.IsNotFound(err) {
		return nil // sandbox namespace doesn't exist
	}
	if err != nil {
		return fmt.Errorf("listing NetworkPolicies in sandbox %s: %w", sandboxNS, err)
	}
	for i := range items.Items {
		policy := &items.Items[i]
		// Skip AgentHive-managed policies.
		if policy.Labels != nil && policy.Labels[egresspolicy.ManagedLabel] == egresspolicy.ManagedValue {
			continue
		}
		// Skip policies that have no egress part.
		if !containsPolicyType(policy.Spec.PolicyTypes, networkingv1.PolicyTypeEgress) && len(policy.Spec.Egress) == 0 {
			continue
		}
		// Egress-only policy: delete it.
		if len(policy.Spec.PolicyTypes) == 1 && policy.Spec.PolicyTypes[0] == networkingv1.PolicyTypeEgress {
			log.Printf("sandbox namespace %s: deleting egress-only NetworkPolicy %s", sandboxNS, policy.Name)
			if err := p.k8s.NetworkingV1().NetworkPolicies(sandboxNS).Delete(ctx, policy.Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
				return fmt.Errorf("deleting egress-only NetworkPolicy %s in sandbox %s: %w", policy.Name, sandboxNS, err)
			}
			continue
		}
		// Both directions: keep ingress, remove egress.
		log.Printf("sandbox namespace %s: removing egress from NetworkPolicy %s", sandboxNS, policy.Name)
		policy.Spec.Egress = nil
		policy.Spec.PolicyTypes = filterPolicyType(policy.Spec.PolicyTypes, networkingv1.PolicyTypeEgress)
		if _, err := p.k8s.NetworkingV1().NetworkPolicies(sandboxNS).Update(ctx, policy, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("removing egress from NetworkPolicy %s in sandbox %s: %w", policy.Name, sandboxNS, err)
		}
	}

	// Warn about unmanaged CiliumNetworkPolicies (we don't delete them here,
	// the admission policy prevents new ones).
	if p.dyn != nil && p.ciliumCRDExists.Load() {
		resource := p.dyn.Resource(schema.GroupVersionResource{Group: "cilium.io", Version: "v2", Resource: "ciliumnetworkpolicies"})
		list, err := resource.Namespace(sandboxNS).List(ctx, metav1.ListOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("listing CiliumNetworkPolicies in sandbox %s: %w", sandboxNS, err)
		}
		for i := range list.Items {
			item := &list.Items[i]
			labels := item.GetLabels()
			if labels == nil || labels[egresspolicy.ManagedLabel] != egresspolicy.ManagedValue {
				log.Printf("sandbox namespace %s: unmanaged CiliumNetworkPolicy %s exists (agent egress is restricted)", sandboxNS, item.GetName())
			}
		}
	}
	return nil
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
	return p.buildEgressPolicyObjects(ctx, *spec, names)
}

// PreviewEgressPolicyObjectsForSpec builds policies for a proposed instance
// spec without requiring that the instance already exists in the store.
func (p *Provisioner) PreviewEgressPolicyObjectsForSpec(ctx context.Context, spec StoredSpec, names []string) ([]*networkingv1.NetworkPolicy, []*unstructured.Unstructured, error) {
	if err := p.validateEgressPresetSelection(ctx, names); err != nil {
		return nil, nil, err
	}
	spec.EgressPresets = append([]string(nil), names...)
	setting := p.networkPolicySetting.Load()
	if !shouldApplyRestrictedEgress(setting, spec) {
		return nil, nil, nil
	}
	return p.buildEgressPolicyObjects(ctx, spec, names)
}

func (p *Provisioner) buildEgressPolicyObjects(ctx context.Context, spec StoredSpec, names []string) ([]*networkingv1.NetworkPolicy, []*unstructured.Unstructured, error) {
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
			if egressPresetApplies(item, selected) {
				if proxied(spec) && p.proxyRequired() && netdiagram.PresetOpensInternetDirectly(&item) {
					continue
				}
				presetRules[item.Name] = item.Spec.Egress
				if p.ciliumCRDExists.Load() {
					presetHosts[item.Name] = item.Spec.Hosts
				}
			}
		}
	}
	requirements, err := p.egressRequirementsForSpec(ctx, spec)
	if err != nil {
		return nil, nil, err
	}
	if proxied(spec) {
		requirements = proxiedEgressRequirements(requirements)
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
	if proxied(spec) {
		for name := range buildRules {
			for _, preset := range all.Items {
				if preset.Name == name && netdiagram.PresetOpensInternetDirectly(&preset) {
					delete(buildRules, name)
					delete(buildHosts, name)
					break
				}
			}
		}
	}
	buildNS := ""
	if raw := spec.Capabilities["buildkit"]; len(raw) > 0 && string(raw) != "null" {
		buildNS = spec.Namespace + "-build"
	}
	input := egresspolicy.Input{Namespace: spec.Namespace, Presets: presetRules, PresetHosts: presetHosts, BuildNamespace: buildNS, BuildPresets: buildRules, BuildPresetHosts: buildHosts, DNSNamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"}}, DNSPodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}}, Capabilities: requirements, KubeAPIServerIPs: apiIPs, Cilium: p.ciliumCRDExists.Load(), ProxyEnabled: proxied(spec), ProxyNamespace: p.definitionNS}
	if _, err := p.k8s.CoreV1().Namespaces().Get(ctx, spec.Namespace+"-sandbox", metav1.GetOptions{}); err == nil {
		input.SandboxNamespace = spec.Namespace + "-sandbox"
	}
	return egresspolicy.BuildObjects(input)
}

func (p *Provisioner) proxyRequired() bool {
	setting := p.networkPolicySetting.Load()
	return setting != nil && setting.EgressProxyMode == "required"
}

func publicCIDR(prefix *netip.Prefix) bool {
	return prefix != nil && netdiagram.ContainsPublicAddresses(*prefix)
}

func proxiedEgressRequirements(requirements []egressrequirements.Requirement) []egressrequirements.Requirement {
	filtered := make([]egressrequirements.Requirement, 0, len(requirements))
	for _, req := range requirements {
		if req.Target.Kind == egressrequirements.HostTarget || (req.Target.Kind == egressrequirements.CIDRTarget && publicCIDR(req.Target.CIDR)) {
			continue
		}
		filtered = append(filtered, req)
	}
	return filtered
}
