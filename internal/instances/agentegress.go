package instances

import (
	"context"
	"fmt"
	"sort"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/egresspolicy"
	"github.com/vadimzharov/agenthive/internal/egressrequirements"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// capabilityRequirements is the extension point for #884. Keep extension
// declarations out of the core policy builder until that contract lands.
var capabilityRequirements = func(context.Context, StoredSpec) []egressrequirements.Requirement { return nil } // TODO(#884)

type EgressPresetSelectionError struct{ Message string }

func (e EgressPresetSelectionError) Error() string { return e.Message }

// ReconcileAgentEgress applies current mode and preset rules to one stored agent.
func (p *Provisioner) ReconcileAgentEgress(ctx context.Context, id string) error {
	spec, err := p.store.GetByID(ctx, id)
	if err != nil {
		return err
	}
	return p.applyEgress(ctx, *spec)
}

// ReconcileAllAgentEgress continues after per-agent failures.
func (p *Provisioner) ReconcileAllAgentEgress(ctx context.Context) []NetworkPolicyFailure {
	items, err := p.store.List(ctx)
	if err != nil {
		return []NetworkPolicyFailure{{Error: err.Error()}}
	}
	var failures []NetworkPolicyFailure
	for _, spec := range items {
		if err := p.applyEgress(ctx, spec); err != nil {
			failures = append(failures, NetworkPolicyFailure{Namespace: spec.Namespace, Error: err.Error()})
			_ = p.store.UpdateStatus(ctx, spec.ID, func(s *v1alpha1.AgentInstanceStatus) {
				apiMeta.SetStatusCondition(&s.Conditions, metav1.Condition{Type: "EgressPoliciesApplied", Status: metav1.ConditionFalse, Reason: "ApplyFailed", Message: err.Error(), ObservedGeneration: s.ObservedGeneration})
			})
		}
	}
	return failures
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

func (p *Provisioner) applyEgress(ctx context.Context, spec StoredSpec) error {
	setting := p.networkPolicySetting.Load()
	mode := "open"
	if setting != nil {
		mode = setting.AgentEgress
	}
	wantedNP := map[string]*networkingv1.NetworkPolicy{}
	wantedCNP := map[string]*unstructured.Unstructured{}
	if mode == "restricted" {
		presets := map[string][]networkingv1.NetworkPolicyEgressRule{}
		if p.definitionClient != nil {
			var all v1alpha1.EgressPresetList
			if err := p.definitionClient.List(ctx, &all, client.InNamespace(p.definitionNS)); err != nil {
				return err
			}
			selected := map[string]bool{}
			for _, name := range spec.EgressPresets {
				selected[name] = true
			}
			for _, preset := range all.Items {
				if preset.Spec.Attach == "required" || selected[preset.Name] {
					valid := true
					for _, c := range preset.Status.Conditions {
						if c.Type == "Valid" && c.Status != metav1.ConditionTrue {
							valid = false
						}
					}
					if valid {
						presets[preset.Name] = preset.Spec.Egress
					}
				}
			}
		}
		dnsNS, dnsPods := &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"}}, &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}}
		requirements := capabilityRequirements(ctx, spec)
		if _, enabled := spec.Capabilities["agenthive-access"]; enabled {
			requirements = append(requirements, egressrequirements.Requirement{Capability: "agenthive-access", Workload: egressrequirements.AgentWorkload, Target: egressrequirements.Target{Kind: egressrequirements.SelectorTarget, NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": p.cfg.AgentHiveNamespace}}, PodSelector: &metav1.LabelSelector{}}, Ports: []egressrequirements.Port{{Protocol: "TCP", Port: 8080}}})
		}
		input := egresspolicy.Input{Namespace: spec.Namespace, Presets: presets, DNSNamespaceSelector: dnsNS, DNSPodSelector: dnsPods, Capabilities: requirements}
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
	for _, ns := range []string{spec.Namespace, spec.Namespace + "-sandbox"} {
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
		for _, ns := range []string{spec.Namespace, spec.Namespace + "-sandbox"} {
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
		_ = p.store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) {
			apiMeta.SetStatusCondition(&status.Conditions, metav1.Condition{Type: "EgressPoliciesApplied", Status: metav1.ConditionTrue, Reason: "Reconciled", Message: "egress policies match the selected mode and presets", ObservedGeneration: status.ObservedGeneration})
		})
	}
	return nil
}
