package apiserver

import (
	"encoding/json"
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
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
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
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, err)
		return
	}
	if req.Mode != "open" && req.Mode != "restricted" && req.Mode != "restricted-cilium" {
		writeError(w, 422, fmt.Errorf("mode must be open, restricted or restricted-cilium"))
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
	presetAttach := map[string]string{}
	if s.definitionClient != nil {
		var all v1alpha1.EgressPresetList
		if err := s.definitionClient.List(r.Context(), &all, client.InNamespace(s.definitionNS)); err != nil {
			writeError(w, 500, err)
			return
		}
		for _, preset := range all.Items {
			presetRules[preset.Name] = preset.Spec.Egress
			presetAttach[preset.Name] = preset.Spec.Attach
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
	current, ciliumAvailable, err := s.provisioner.NetworkPolicySettings(r.Context())
	if err != nil {
		writeError(w, 500, err)
		return
	}
	if req.Mode == "restricted-cilium" && !ciliumAvailable {
		writeError(w, 422, fmt.Errorf("restricted-cilium requires the CiliumNetworkPolicy CRD"))
		return
	}
	if req.AgentEgress == "" {
		req.AgentEgress = current.AgentEgress
	}
	if req.AgentEgress != "open" && req.AgentEgress != "restricted" {
		writeError(w, 422, fmt.Errorf("agentEgress must be open or restricted"))
		return
	}
	changed := make([]egressPreviewAgent, 0)
	warnings := make([]map[string]any, 0)
	// Switching from Open to Restricted adds the Default presets to agents
	// whose preset list is empty (see SetNetworkPolicySettings).
	defaults := []string{}
	if req.AgentEgress == "restricted" && current.AgentEgress != "restricted" {
		for name, attach := range presetAttach {
			if attach == "default" {
				defaults = append(defaults, name)
			}
		}
		sort.Strings(defaults)
	}
	for _, i := range list {
		if current.Mode != req.Mode || current.AgentEgress != req.AgentEgress || !reflect.DeepEqual(current.IngressFrom, *req.IngressFrom) {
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
		// Required presets and the agent's own list.
		allowedNames := append([]string{}, i.EffectiveEgressPresets...)
		if len(i.Spec.EgressPresets) == 0 {
			allowedNames = append(allowedNames, defaults...)
		}
		for _, raw := range endpoints {
			u, e := url.Parse(raw)
			if e != nil {
				continue
			}
			host := u.Hostname()
			ip, e := netip.ParseAddr(host)
			if e == nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()) && !presetAllowsIP(ip, allowedNames, presetRules) {
				warnings = append(warnings, map[string]any{"agent": previewAgent(i), "reason": "repository or LLM endpoint resolves to a private address not allowed by the effective egress presets"})
				break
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
	writeJSON(w, 200, map[string]any{"changedAgents": changed, "defaultPresetsAdded": defaults, "warnings": warnings})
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
	setting, ciliumAvailable, err := s.provisioner.NetworkPolicySettings(r.Context())
	if err != nil {
		writeError(w, 500, err)
		return
	}
	var old v1alpha1.EgressPreset
	oldExists := s.definitionClient.Get(r.Context(), types.NamespacedName{Namespace: s.definitionNS, Name: name}, &old) == nil
	if _, attachOnly := raw["attach"]; attachOnly && len(raw) == 1 && oldExists {
		attach := proposed.Spec.Attach
		proposed.Spec = *old.Spec.DeepCopy()
		proposed.Spec.Attach = attach
	}
	list, err := s.provisioner.List(r.Context())
	if err != nil {
		writeError(w, 500, err)
		return
	}
	affected := make([]map[string]any, 0)
	for _, i := range list {
		selected := containsString(i.Spec.EgressPresets, name)
		// Without restricted egress no preset has a policy. Changing a preset
		// to or from Default doesn't change any existing agent's list.
		before, after := []string{}, []string{}
		if setting.AgentEgress == "restricted" {
			if oldExists && (selected || old.Spec.Attach == "required") {
				before = presetPolicyNames(name, old.Spec, ciliumAvailable)
			}
			if selected || proposed.Spec.Attach == "required" {
				after = presetPolicyNames(name, proposed.Spec, ciliumAvailable)
			}
		}
		added, removed := []string{}, []string{}
		for _, policy := range after {
			if !containsString(before, policy) {
				added = append(added, policy)
			}
		}
		for _, policy := range before {
			if !containsString(after, policy) {
				removed = append(removed, policy)
			}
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

// presetPolicyNames lists the policies a preset gets in each namespace.
func presetPolicyNames(name string, spec v1alpha1.EgressPresetSpec, cilium bool) []string {
	names := []string{egresspolicy.PresetPolicyName(name)}
	if cilium && len(spec.Hosts) > 0 {
		names = append(names, egresspolicy.PresetCiliumPolicyName(name))
	}
	return names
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
	effectivePresets, err := s.provisioner.EffectiveEgressPresets(r.Context(), inst.Spec)
	if err != nil {
		writeError(w, 500, err)
		return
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
						policies = append(policies, map[string]any{"name": obj.GetName(), "kind": "CiliumNetworkPolicy"})
					}
				}
			}
		}
		namespaces = append(namespaces, map[string]any{"role": entry.role, "name": ns, "policies": policies})
	}
	writeJSON(w, 200, map[string]any{"mode": setting.AgentEgress, "effectivePresets": effectivePresets, "buildEgress": build.BuildEgressPresets, "childrenList": access.ChildEgressPresets, "requirements": networkRequirements(requirements), "namespaces": namespaces, "applied": condition(inst, "EgressPoliciesApplied"), "ciliumAvailable": available})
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
