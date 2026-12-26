package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"sort"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/egresspolicy"
	"github.com/vadimzharov/agenthive/internal/egressrequirements"
	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/netdiagram"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type egressPreviewAgent struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Owner string `json:"owner"`
}

func previewAgent(i *instances.Instance) egressPreviewAgent {
	return egressPreviewAgent{ID: i.Spec.ID, Name: i.Spec.Name, Owner: instances.EffectiveOwner(i.Spec.Owner)}
}

// handlePreviewNetworkPolicy calculates the instance set affected by a proposed
// mode/preset change without persisting settings or reconciling policies.
func (s *Server) handlePreviewNetworkPolicy(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode        string                         `json:"mode"`
		IngressFrom *[]instances.NetworkPolicyPeer `json:"ingressFrom"`
		AgentEgress string                         `json:"agentEgress"`
		Attach      map[string]string              `json:"attach"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, err)
		return
	}
	if req.Mode != "open" && req.Mode != "restricted" && req.Mode != "restricted-cilium" {
		writeError(w, 422, fmt.Errorf("mode must be open, restricted, or restricted-cilium"))
		return
	}
	if req.IngressFrom == nil {
		writeError(w, 400, fmt.Errorf("ingressFrom is required"))
		return
	}
	list, err := s.provisioner.List(r.Context())
	if err != nil {
		writeError(w, 500, err)
		return
	}
	presetRules := map[string][]networkingv1.NetworkPolicyEgressRule{}
	presetHosts := map[string][]v1alpha1.EgressPresetHost{}
	presetAttach := map[string]string{}
	currentPresetAttach := map[string]string{}
	if s.definitionClient != nil {
		var all v1alpha1.EgressPresetList
		if err := s.definitionClient.List(r.Context(), &all, client.InNamespace(s.definitionNS)); err != nil {
			writeError(w, 500, err)
			return
		}
		for _, preset := range all.Items {
			presetRules[preset.Name] = preset.Spec.Egress
			presetHosts[preset.Name] = preset.Spec.Hosts
			presetAttach[preset.Name] = preset.Spec.Attach
			currentPresetAttach[preset.Name] = preset.Spec.Attach
		}
	}
	npmRegistry := "https://registry.npmjs.org"
	if s.agentSettings != nil {
		configured, e := s.agentSettings.GetNPMRegistry(r.Context())
		if e != nil {
			writeError(w, 500, e)
			return
		}
		if configured != "" {
			npmRegistry = configured
		}
	}
	current, available, err := s.provisioner.NetworkPolicySettings(r.Context())
	if err != nil {
		writeError(w, 500, err)
		return
	}
	if req.AgentEgress == "" {
		req.AgentEgress = current.AgentEgress
	}
	if req.Mode == "restricted-cilium" && !available {
		writeError(w, 422, fmt.Errorf("restricted-cilium requires the CiliumNetworkPolicy CRD"))
		return
	}
	for name, attach := range req.Attach {
		if _, ok := presetAttach[name]; !ok {
			writeError(w, 400, fmt.Errorf("unknown egress preset %q", name))
			return
		}
		if attach != "required" && attach != "default" && attach != "optional" {
			writeError(w, 400, fmt.Errorf("attach[%q] must be required, default, or optional", name))
			return
		}
		presetAttach[name] = attach
	}
	if req.AgentEgress != "open" && req.AgentEgress != "restricted" {
		writeError(w, 422, fmt.Errorf("agentEgress must be open or restricted"))
		return
	}
	changed := make([]egressPreviewAgent, 0)
	warnings := make([]map[string]any, 0)
	for _, i := range list {
		if current.Mode != req.Mode || current.AgentEgress != req.AgentEgress || !reflect.DeepEqual(current.IngressFrom, *req.IngressFrom) || instanceAttachChanged(i, req.Attach, currentPresetAttach) {
			changed = append(changed, previewAgent(i))
		}
		urls := []string{i.Spec.RepoURL}
		for _, repo := range i.Spec.Repos {
			urls = append(urls, repo.URL)
		}
		endpoints := append([]string{}, urls...)
		if s.agentSettings != nil {
			llm, e := s.agentSettings.GetLLMEndpoints(r.Context())
			if e != nil {
				writeError(w, 500, e)
				return
			}
			for _, endpoint := range llm {
				endpoints = append(endpoints, endpoint.BaseURL)
			}
		}
		for _, raw := range endpoints {
			u, e := url.Parse(raw)
			if e != nil {
				continue
			}
			host := u.Hostname()
			ip, e := netip.ParseAddr(host)
			allowedNames := append([]string{}, i.EffectiveEgressPresets...)
			if req.AgentEgress == "restricted" {
				for name, attach := range presetAttach {
					if attach == "required" || attach == "default" {
						allowedNames = append(allowedNames, name)
					}
				}
			}
			if e == nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()) && !presetAllowsIP(ip, allowedNames, presetRules) {
				warnings = append(warnings, map[string]any{"agent": previewAgent(i), "reason": "repository or LLM endpoint resolves to a private address not allowed by the effective egress presets"})
				break
			}
		}
		allowedNames := append([]string{}, i.EffectiveEgressPresets...)
		if req.AgentEgress == "restricted" {
			for name, attach := range presetAttach {
				if attach == "required" || attach == "default" {
					allowedNames = append(allowedNames, name)
				}
			}
		}
		npmIP := netip.MustParseAddr("1.1.1.1")
		if u, e := url.Parse(npmRegistry); e == nil && u.Hostname() != "" {
			if ip, parseErr := netip.ParseAddr(u.Hostname()); parseErr == nil {
				npmIP = ip
			}
		}
		npmAllowed := presetAllowsIP(npmIP, allowedNames, presetRules)
		if req.AgentEgress == "restricted" && !npmAllowed && (i.Spec.AgentType == instances.AgentClaude || i.Spec.AgentType == instances.AgentCodex || string(i.Spec.AgentType) == "pi") {
			warnings = append(warnings, map[string]any{"agent": previewAgent(i), "reason": "agent installs from npm at startup and no effective preset reaches the configured npm registry"})
		}
	}
	sort.Slice(changed, func(a, b int) bool { return changed[a].ID < changed[b].ID })
	defaults := []string{}
	if req.AgentEgress == "restricted" && current.AgentEgress != "restricted" {
		for name, attach := range presetAttach {
			if attach == "default" {
				defaults = append(defaults, name)
			}
		}
		sort.Strings(defaults)
	}
	effectivePreviewMode, effectiveSavedMode := req.Mode, current.Mode
	if s.authMode == AuthModeNone {
		effectivePreviewMode, effectiveSavedMode = "open", "open"
	}
	podCIDRs, err := clusterPodCIDRs(r.Context(), s.provisioner.KubernetesClient())
	if err != nil {
		writeError(w, 500, err)
		return
	}
	diagram, err := networkSettingsPreviewDiagram(s.provisioner, podCIDRs, effectivePreviewMode, req.AgentEgress, *req.IngressFrom, presetListFromMaps(presetRules, presetHosts, presetAttach), available)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	savedDiagram, err := networkSettingsPreviewDiagram(s.provisioner, podCIDRs, effectiveSavedMode, current.AgentEgress, current.IngressFrom, presetListFromMaps(presetRules, presetHosts, currentPresetAttach), available)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"changedAgents": changed, "defaultPresetsAdded": defaults, "warnings": warnings, "diagram": diagram, "savedDiagram": savedDiagram})
}

func presetAllowsIP(ip netip.Addr, names []string, presets map[string][]networkingv1.NetworkPolicyEgressRule) bool {
	for _, name := range names {
		for _, rule := range presets[name] {
			for _, peer := range rule.To {
				if peer.IPBlock == nil {
					continue
				}
				prefix, err := netip.ParsePrefix(peer.IPBlock.CIDR)
				if err != nil || !prefix.Contains(ip) {
					continue
				}
				allowed := true
				for _, excluded := range peer.IPBlock.Except {
					if p, e := netip.ParsePrefix(excluded); e == nil && p.Contains(ip) {
						allowed = false
						break
					}
				}
				if allowed {
					return true
				}
			}
		}
	}
	return false
}

func (s *Server) handlePreviewEgressPreset(w http.ResponseWriter, r *http.Request) {
	var raw map[string]json.RawMessage
	if err := decodeJSON(r, &raw); err != nil {
		writeError(w, 400, err)
		return
	}
	name := r.PathValue("name")
	var proposed v1alpha1.EgressPreset
	if p, ok := raw["preset"]; ok {
		if err := json.Unmarshal(p, &proposed); err != nil {
			writeError(w, 400, err)
			return
		}
	} else if spec, ok := raw["spec"]; ok {
		if err := json.Unmarshal(spec, &proposed.Spec); err != nil {
			writeError(w, 400, err)
			return
		}
	} else if attach, ok := raw["attach"]; ok {
		if err := json.Unmarshal(attach, &proposed.Spec.Attach); err != nil {
			writeError(w, 400, err)
			return
		}
	} else if len(raw) != 0 {
		if err := json.Unmarshal(marshalPreviewBody(raw), &proposed); err != nil {
			writeError(w, 400, err)
			return
		}
	}
	if proposed.Name == "" {
		proposed.Name = name
	}
	if proposed.Name != name {
		writeError(w, 422, fmt.Errorf("preset name must match URL"))
		return
	}
	if s.definitionClient == nil {
		writeError(w, 503, fmt.Errorf("egress preset storage is unavailable"))
		return
	}
	var old v1alpha1.EgressPreset
	oldExists := s.definitionClient.Get(r.Context(), types.NamespacedName{Namespace: s.definitionNS, Name: name}, &old) == nil
	list, err := s.provisioner.List(r.Context())
	if err != nil {
		writeError(w, 500, err)
		return
	}
	affected := make([]map[string]any, 0)
	setting, _, _ := s.provisioner.NetworkPolicySettings(r.Context())
	for _, i := range list {
		selected := containsString(i.Spec.EgressPresets, name)
		oldApplies := selected || (oldExists && (old.Spec.Attach == "required" || (setting.AgentEgress == "restricted" && old.Spec.Attach == "default")))
		newApplies := selected || proposed.Spec.Attach == "required" || (setting.AgentEgress == "restricted" && proposed.Spec.Attach == "default")
		added, removed := []string{}, []string{}
		policyName := "egress-allow-preset-" + name
		if newApplies && !oldApplies {
			added = append(added, policyName)
		}
		if oldApplies && !newApplies {
			removed = append(removed, policyName)
		}
		if len(added)+len(removed) > 0 {
			affected = append(affected, map[string]any{"agent": previewAgent(i), "policiesAdded": added, "policiesRemoved": removed})
		}
	}
	warnings, err := s.egressPresetWarnings(r.Context(), &proposed)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"affectedAgents": affected, "warnings": warnings})
}

func marshalPreviewBody(v any) []byte { b, _ := json.Marshal(v); return b }

func (s *Server) handleInstanceNetwork(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	inst, err := s.provisioner.GetByID(r.Context(), spec.ID)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	setting, available, err := s.provisioner.NetworkPolicySettings(r.Context())
	if err != nil {
		writeError(w, 500, err)
		return
	}
	var access, build struct {
		ChildEgressPresets []string `json:"childEgressPresets"`
		BuildEgressPresets []string `json:"buildEgressPresets"`
	}
	_ = json.Unmarshal(inst.Spec.Capabilities["agenthive-access"], &access)
	_ = json.Unmarshal(inst.Spec.Capabilities["buildkit"], &build)
	selected := map[string]bool{}
	for _, n := range inst.Spec.EgressPresets {
		selected[n] = true
	}
	effective := make([]map[string]string, 0)
	if s.definitionClient != nil {
		var all v1alpha1.EgressPresetList
		if err := s.definitionClient.List(r.Context(), &all, client.InNamespace(s.definitionNS)); err != nil {
			writeError(w, 500, err)
			return
		}
		for _, p := range all.Items {
			source := ""
			if p.Spec.Attach == "required" {
				source = "required"
			} else if selected[p.Name] {
				source = "chosen"
			} else if setting.AgentEgress == "restricted" && p.Spec.Attach == "default" {
				source = "default"
			}
			if source != "" {
				effective = append(effective, map[string]string{"name": p.Name, "displayName": p.Spec.DisplayName, "source": source})
			}
		}
	}
	requirements, err := s.provisioner.EgressRequirements(r.Context(), spec.ID)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	if requirements == nil {
		requirements = []egressrequirements.Requirement{}
	}
	if build.BuildEgressPresets == nil {
		build.BuildEgressPresets = []string{}
	}
	if access.ChildEgressPresets == nil {
		access.ChildEgressPresets = []string{}
	}
	namespaces := make([]map[string]any, 0, 3)
	diagrams := map[string]any{"sandbox": nil, "build": nil}
	podCIDRs, err := clusterPodCIDRs(r.Context(), s.provisioner.KubernetesClient())
	if err != nil {
		writeError(w, 500, err)
		return
	}
	ports, err := s.provisioner.ExposedPorts(r.Context(), spec.ID)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	effectiveMode := s.provisioner.EffectiveIngressMode(setting.Mode)
	for _, entry := range []struct{ role, name string }{{"agent", spec.Namespace}, {"build", spec.Namespace + "-build"}, {"sandbox", spec.Namespace + "-sandbox"}} {
		ns := entry.name
		items := []networkingv1.NetworkPolicy{}
		list, e := s.provisioner.KubernetesClient().NetworkingV1().NetworkPolicies(ns).List(r.Context(), metav1.ListOptions{})
		if e == nil {
			items = list.Items
		} else if !apierrors.IsNotFound(e) {
			writeError(w, 500, e)
			return
		}
		policies := make([]map[string]any, 0, len(items))
		ciliumItems := []*unstructured.Unstructured{}
		for _, p := range items {
			if p.Labels[egresspolicy.ManagedLabel] == egresspolicy.ManagedValue {
				policies = append(policies, map[string]any{"name": p.Name, "kind": "NetworkPolicy"})
			}
		}
		if s.definitionClient != nil {
			var cnps unstructured.UnstructuredList
			cnps.SetAPIVersion("cilium.io/v2")
			cnps.SetKind("CiliumNetworkPolicyList")
			if e := s.definitionClient.List(r.Context(), &cnps, client.InNamespace(ns)); e == nil {
				for _, obj := range cnps.Items {
					if obj.GetLabels()[egresspolicy.ManagedLabel] == egresspolicy.ManagedValue {
						copy := obj.DeepCopy()
						ciliumItems = append(ciliumItems, copy)
						policies = append(policies, map[string]any{"name": obj.GetName(), "kind": "CiliumNetworkPolicy"})
					}
				}
			}
		}
		namespaces = append(namespaces, map[string]any{"role": entry.role, "name": ns, "policies": policies})
		policyObjects := make([]*networkingv1.NetworkPolicy, 0, len(items))
		for i := range items {
			policyObjects = append(policyObjects, &items[i])
		}
		includeDiagram := entry.role == "agent"
		if !includeDiagram {
			_, namespaceErr := s.provisioner.KubernetesClient().CoreV1().Namespaces().Get(r.Context(), ns, metav1.GetOptions{})
			includeDiagram = namespaceErr == nil
		}
		if includeDiagram {
			diagrams[entry.role] = netdiagram.Diagram{In: netdiagram.AnalyzeIngress(ns, s.provisioner.AgentHiveNamespace(), effectiveMode, policyObjects, setting.Mode == "restricted-cilium" && available, len(ports) > 0), Out: netdiagram.AnalyzeEgress(netdiagram.EgressInput{Namespace: ns, AgentHiveNamespace: s.provisioner.AgentHiveNamespace(), PodCIDRs: podCIDRs, AddressFamilies: netdiagram.AddressFamiliesFromPodCIDRs(podCIDRs), Policies: policyObjects, Cilium: ciliumItems, HasCilium: available})}
		}
	}
	writeJSON(w, 200, map[string]any{"mode": setting.AgentEgress, "effectivePresets": effective, "buildEgress": build.BuildEgressPresets, "childrenList": access.ChildEgressPresets, "requirements": networkRequirements(requirements), "namespaces": namespaces, "applied": condition(inst, "EgressPoliciesApplied"), "ciliumAvailable": available, "diagrams": diagrams})
}

func networkRequirements(requirements []egressrequirements.Requirement) []map[string]any {
	out := make([]map[string]any, 0, len(requirements))
	for _, r := range requirements {
		target := map[string]any{"kind": r.Target.Kind}
		if r.Target.Host != "" {
			target["host"] = r.Target.Host
		}
		if r.Target.CIDR != nil {
			target["cidr"] = r.Target.CIDR.String()
		}
		if r.Target.NamespaceSelector != nil {
			target["namespaceSelector"] = r.Target.NamespaceSelector
		}
		if r.Target.PodSelector != nil {
			target["podSelector"] = r.Target.PodSelector
		}
		ports := make([]map[string]any, 0, len(r.Ports))
		for _, p := range r.Ports {
			ports = append(ports, map[string]any{"protocol": p.Protocol, "port": p.Port})
		}
		out = append(out, map[string]any{"capability": r.Capability, "workload": r.Workload, "target": target, "ports": ports})
	}
	return out
}

func condition(i *instances.Instance, typ string) any {
	for _, c := range i.Conditions {
		if c.Type == typ {
			return c
		}
	}
	return nil
}

// handlePreviewInstanceNetwork previews an agent's proposed preset selection.
func (s *Server) handlePreviewInstanceNetwork(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	var req struct {
		EgressPresets []string `json:"egressPresets"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, err)
		return
	}
	policies, cnps, err := s.provisioner.PreviewEgressPolicyObjects(r.Context(), spec.ID, req.EgressPresets)
	if err != nil {
		var selectionErr instances.EgressPresetSelectionError
		if errors.As(err, &selectionErr) {
			writeError(w, 400, err)
		} else {
			writeError(w, 500, err)
		}
		return
	}
	setting, available, err := s.provisioner.NetworkPolicySettings(r.Context())
	if err != nil {
		writeError(w, 500, err)
		return
	}
	ports, err := s.provisioner.ExposedPorts(r.Context(), spec.ID)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	byNS := map[string][]*networkingv1.NetworkPolicy{}
	for _, policy := range policies {
		byNS[policy.Namespace] = append(byNS[policy.Namespace], policy)
	}
	ciliumByNS := map[string][]*unstructured.Unstructured{}
	for _, policy := range cnps {
		ciliumByNS[policy.GetNamespace()] = append(ciliumByNS[policy.GetNamespace()], policy)
	}
	diagrams := map[string]any{"sandbox": nil, "build": nil}
	podCIDRs, err := clusterPodCIDRs(r.Context(), s.provisioner.KubernetesClient())
	if err != nil {
		writeError(w, 500, err)
		return
	}
	for _, item := range []struct{ role, namespace string }{{"agent", spec.Namespace}, {"sandbox", spec.Namespace + "-sandbox"}, {"build", spec.Namespace + "-build"}} {
		include := item.role == "agent"
		if !include {
			_, getErr := s.provisioner.KubernetesClient().CoreV1().Namespaces().Get(r.Context(), item.namespace, metav1.GetOptions{})
			include = getErr == nil
		}
		if !include {
			continue
		}
		policies := append([]*networkingv1.NetworkPolicy(nil), byNS[item.namespace]...)
		livePolicies, listErr := s.provisioner.KubernetesClient().NetworkingV1().NetworkPolicies(item.namespace).List(r.Context(), metav1.ListOptions{})
		if listErr == nil {
			for i := range livePolicies.Items {
				live := &livePolicies.Items[i]
				if live.Name == "allow-exposed-ports" {
					policies = append(policies, live)
				}
			}
		} else if !apierrors.IsNotFound(listErr) {
			writeError(w, 500, listErr)
			return
		}
		diagrams[item.role] = netdiagram.Diagram{In: netdiagram.AnalyzeIngress(item.namespace, s.provisioner.AgentHiveNamespace(), s.provisioner.EffectiveIngressMode(setting.Mode), policies, setting.Mode == "restricted-cilium" && available, len(ports) > 0), Out: netdiagram.AnalyzeEgress(netdiagram.EgressInput{Namespace: item.namespace, AgentHiveNamespace: s.provisioner.AgentHiveNamespace(), PodCIDRs: podCIDRs, AddressFamilies: netdiagram.AddressFamiliesFromPodCIDRs(podCIDRs), Policies: policies, Cilium: ciliumByNS[item.namespace], HasCilium: available})}
	}
	writeJSON(w, 200, map[string]any{"diagrams": diagrams, "egressPresets": req.EgressPresets})
}

func instanceAttachChanged(agent *instances.Instance, proposed, saved map[string]string) bool {
	explicit := map[string]bool{}
	if agent != nil {
		for _, name := range agent.Spec.EgressPresets {
			explicit[name] = true
		}
	}
	for name, mode := range proposed {
		if saved[name] == mode {
			continue
		}
		wasSelected := explicit[name] || saved[name] == "required"
		willBeSelected := explicit[name] || mode == "required"
		if wasSelected != willBeSelected {
			return true
		}
	}
	return false
}

func presetListFromMaps(rules map[string][]networkingv1.NetworkPolicyEgressRule, hosts map[string][]v1alpha1.EgressPresetHost, attach map[string]string) v1alpha1.EgressPresetList {
	list := v1alpha1.EgressPresetList{}
	for name, mode := range attach {
		list.Items = append(list.Items, v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: v1alpha1.EgressPresetSpec{Attach: mode, Egress: rules[name], Hosts: hosts[name]}})
	}
	return list
}

func networkSettingsPreviewDiagram(provisioner *instances.Provisioner, podCIDRs []netip.Prefix, mode, egress string, ingressFrom []instances.NetworkPolicyPeer, presets v1alpha1.EgressPresetList, cilium bool) (netdiagram.Diagram, error) {
	ingressPolicies := provisioner.PreviewIngressPolicyObjects("network-preview", "network-preview", mode, ingressFrom, []int32{1})
	gateway := mode == "restricted-cilium" && cilium
	out := netdiagram.AnalyzeEgress(netdiagram.EgressInput{})
	if egress == "restricted" {
		selected := map[string][]networkingv1.NetworkPolicyEgressRule{}
		hosts := map[string][]v1alpha1.EgressPresetHost{}
		for _, preset := range presets.Items {
			if preset.Spec.Attach == "required" || preset.Spec.Attach == "default" {
				selected[preset.Name] = preset.Spec.Egress
				if cilium {
					hosts[preset.Name] = preset.Spec.Hosts
				}
			}
		}
		policies, cnps, err := egresspolicy.BuildObjects(egresspolicy.Input{Namespace: "network-preview", Presets: selected, PresetHosts: hosts, DNSNamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"}}, DNSPodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}}, Cilium: cilium})
		if err != nil {
			return netdiagram.Diagram{}, err
		}
		out = netdiagram.AnalyzeEgress(netdiagram.EgressInput{Namespace: "network-preview", AgentHiveNamespace: provisioner.AgentHiveNamespace(), PodCIDRs: podCIDRs, AddressFamilies: netdiagram.AddressFamiliesFromPodCIDRs(podCIDRs), Policies: policies, Cilium: cnps, HasCilium: cilium})
		for i := range out {
			if out[i].State != netdiagram.StateBlocked {
				continue
			}
			for _, preset := range presets.Items {
				if preset.Spec.Attach != "optional" {
					continue
				}
				withPreset := map[string][]networkingv1.NetworkPolicyEgressRule{}
				withHosts := map[string][]v1alpha1.EgressPresetHost{}
				for _, candidate := range presets.Items {
					if candidate.Spec.Attach == "required" || candidate.Spec.Attach == "default" || candidate.Name == preset.Name {
						withPreset[candidate.Name] = candidate.Spec.Egress
						if cilium {
							withHosts[candidate.Name] = candidate.Spec.Hosts
						}
					}
				}
				candidatePolicies, candidateCNPs, err := egresspolicy.BuildObjects(egresspolicy.Input{Namespace: "network-preview", Presets: withPreset, PresetHosts: withHosts, DNSNamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"}}, DNSPodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}}, Cilium: cilium})
				if err != nil {
					return netdiagram.Diagram{}, err
				}
				candidateLines := netdiagram.AnalyzeEgress(netdiagram.EgressInput{Namespace: "network-preview", AgentHiveNamespace: provisioner.AgentHiveNamespace(), PodCIDRs: podCIDRs, AddressFamilies: netdiagram.AddressFamiliesFromPodCIDRs(podCIDRs), Policies: candidatePolicies, Cilium: candidateCNPs, HasCilium: cilium})
				for _, candidate := range candidateLines {
					if candidate.ID == out[i].ID && candidate.State != netdiagram.StateBlocked {
						out[i].State = netdiagram.StateOwnerCanAdd
						out[i].Reason = "optional-preset"
						out[i].CanAdd = append(out[i].CanAdd, preset.Name)
						break
					}
				}
			}
		}
	}
	return netdiagram.Diagram{In: netdiagram.AnalyzeIngress("network-preview", provisioner.AgentHiveNamespace(), mode, ingressPolicies, gateway, true), Out: out}, nil
}

func clusterPodCIDRs(ctx context.Context, kube kubernetes.Interface) ([]netip.Prefix, error) {
	list, err := kube.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := []netip.Prefix{}
	for _, node := range list.Items {
		values := append([]string{}, node.Spec.PodCIDRs...)
		if node.Spec.PodCIDR != "" {
			values = append(values, node.Spec.PodCIDR)
		}
		for _, raw := range values {
			prefix, e := netip.ParsePrefix(raw)
			if e == nil && !seen[prefix.Masked().String()] {
				seen[prefix.Masked().String()] = true
				out = append(out, prefix.Masked())
			}
		}
	}
	return out, nil
}
