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
	"github.com/vadimzharov/agenthive/internal/instances"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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
	if req.Mode != "open" && req.Mode != "restricted" {
		writeError(w, 422, fmt.Errorf("mode must be open or restricted"))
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
	current, _, err := s.provisioner.NetworkPolicySettings(r.Context())
	if err != nil {
		writeError(w, 500, err)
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
	for _, i := range list {
		if current.Mode != req.Mode || current.AgentEgress != req.AgentEgress || !reflect.DeepEqual(current.IngressFrom, *req.IngressFrom) {
			changed = append(changed, previewAgent(i))
		}
		urls := []string{i.Spec.RepoURL}
		for _, repo := range i.Spec.Repos {
			urls = append(urls, repo.URL)
		}
		for _, raw := range urls {
			u, e := url.Parse(raw)
			if e != nil {
				continue
			}
			host := u.Hostname()
			ip, e := netip.ParseAddr(host)
			if e == nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()) {
				warnings = append(warnings, map[string]any{"agent": previewAgent(i), "reason": "repository remote resolves to a private address not allowed by the effective egress presets"})
				break
			}
		}
		if req.AgentEgress == "restricted" && len(i.EffectiveEgressPresets) == 0 && (i.Spec.AgentType == instances.AgentClaude || i.Spec.AgentType == instances.AgentCodex || string(i.Spec.AgentType) == "pi") {
			warnings = append(warnings, map[string]any{"agent": previewAgent(i), "reason": "agent installs from npm at startup and no effective preset reaches the configured npm registry"})
		}
	}
	sort.Slice(changed, func(a, b int) bool { return changed[a].ID < changed[b].ID })
	defaults := []string{}
	if req.AgentEgress == "restricted" && current.AgentEgress != "restricted" && s.definitionClient != nil {
		var presets v1alpha1.EgressPresetList
		if err := s.definitionClient.List(r.Context(), &presets, client.InNamespace(s.definitionNS)); err != nil {
			writeError(w, 500, err)
			return
		}
		for _, p := range presets.Items {
			if p.Spec.Attach == "default" {
				defaults = append(defaults, p.Name)
			}
		}
		sort.Strings(defaults)
	}
	writeJSON(w, 200, map[string]any{"changedAgents": changed, "defaultPresetsAdded": defaults, "warnings": warnings})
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
				effective = append(effective, map[string]string{"name": p.Name, "source": source})
			}
		}
	}
	requirements, err := s.provisioner.EgressRequirements(r.Context(), spec.ID)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	namespaces := map[string]any{}
	for _, ns := range []string{spec.Namespace, spec.Namespace + "-build", spec.Namespace + "-sandbox"} {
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
			if p.Labels["app.kubernetes.io/managed-by"] == "agenthive" {
				policies = append(policies, map[string]any{"name": p.Name, "namespace": ns, "spec": p.Spec})
			}
		}
		namespaces[ns] = map[string]any{"policies": policies, "EgressPoliciesApplied": condition(inst, "EgressPoliciesApplied")}
	}
	writeJSON(w, 200, map[string]any{"mode": setting.AgentEgress, "effectivePresets": effective, "buildEgress": build.BuildEgressPresets, "childrenList": access.ChildEgressPresets, "requirements": requirements, "namespaces": namespaces, "ciliumAvailable": available})
}

func condition(i *instances.Instance, typ string) any {
	for _, c := range i.Conditions {
		if c.Type == typ {
			return c
		}
	}
	return nil
}
