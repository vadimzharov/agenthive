package apiserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"sort"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/instances"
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
		Mode        string `json:"mode"`
		AgentEgress string `json:"agentEgress"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, err)
		return
	}
	if req.Mode != "open" && req.Mode != "restricted" {
		writeError(w, 422, fmt.Errorf("mode must be open or restricted"))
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
	changed := make([]egressPreviewAgent, 0)
	warnings := make([]map[string]any, 0)
	for _, i := range list {
		if current.Mode != req.Mode || (req.AgentEgress != "" && current.AgentEgress != req.AgentEgress) {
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
		if req.Mode == "restricted" && len(i.Spec.EgressPresets) == 0 && (i.Spec.AgentType == instances.AgentClaude || i.Spec.AgentType == instances.AgentCodex || string(i.Spec.AgentType) == "pi") {
			warnings = append(warnings, map[string]any{"agent": previewAgent(i), "reason": "agent installs from npm at startup and no effective preset reaches the configured npm registry"})
		}
	}
	sort.Slice(changed, func(a, b int) bool { return changed[a].ID < changed[b].ID })
	defaults := []string{}
	if req.Mode == "restricted" && s.definitionClient != nil {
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
	var proposed v1alpha1.EgressPreset
	if err := decodeJSON(r, &proposed); err != nil {
		writeError(w, 400, err)
		return
	}
	name := r.PathValue("name")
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
	oldErr := s.definitionClient.Get(r.Context(), types.NamespacedName{Namespace: s.definitionNS, Name: name}, &old)
	list, err := s.provisioner.List(r.Context())
	if err != nil {
		writeError(w, 500, err)
		return
	}
	affected := make([]map[string]any, 0)
	for _, i := range list {
		used := containsString(i.Spec.EgressPresets, name) || proposed.Spec.Attach == "required" || (proposed.Spec.Attach == "default" && !containsString(i.Spec.EgressPresets, name))
		if used {
			affected = append(affected, map[string]any{"agent": previewAgent(i), "policiesAdded": []string{"egress-allow-preset-" + name}, "policiesRemoved": []string{}})
		}
	}
	warnings := []string{}
	if _, err := s.egressPresetWarnings(r.Context(), &proposed); err == nil {
		warnings = append(warnings, "Review private-address and npm registry access before saving this preset.")
	}
	_ = oldErr
	writeJSON(w, 200, map[string]any{"affectedAgents": affected, "warnings": warnings})
}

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
	effective := append([]string{}, inst.Spec.EgressPresets...)
	writeJSON(w, 200, map[string]any{"mode": setting.AgentEgress, "effectivePresets": effective, "buildEgress": build.BuildEgressPresets, "childrenList": access.ChildEgressPresets, "requirements": []any{}, "namespaces": map[string]any{"agent": map[string]any{"name": spec.Namespace, "policies": []any{}, "EgressPoliciesApplied": condition(inst, "EgressPoliciesApplied")}, "build": map[string]any{"name": spec.Namespace + "-build", "policies": []any{}}}, "ciliumAvailable": available})
}

func condition(i *instances.Instance, typ string) any {
	for _, c := range i.Conditions {
		if c.Type == typ {
			return c
		}
	}
	return nil
}
