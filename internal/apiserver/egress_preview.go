package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"sort"
	"sync"
	"time"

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

type proxyModelUnreachableAgent struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	URL          string `json:"url"`
	NeedsNoProxy bool   `json:"needsNoProxy,omitempty"`
}

type proxyPresetNotApplied struct {
	Preset string `json:"preset"`
	Agents int    `json:"agents"`
}

type proxyChangeSet struct {
	SwitchOn          []egressPreviewAgent         `json:"switchOn"`
	SwitchOff         []egressPreviewAgent         `json:"switchOff"`
	PresetsNotApplied []proxyPresetNotApplied      `json:"presetsNotApplied"`
	ModelUnreachable  []proxyModelUnreachableAgent `json:"modelUnreachable"`
	NoInternet        []egressPreviewAgent         `json:"noInternet"`
}

func previewProxySwitches(list []*instances.Instance, oldMode, newMode string, presets []v1alpha1.EgressPreset) proxyChangeSet {
	changes := proxyChangeSet{SwitchOn: []egressPreviewAgent{}, SwitchOff: []egressPreviewAgent{}, PresetsNotApplied: []proxyPresetNotApplied{}, NoInternet: []egressPreviewAgent{}, ModelUnreachable: []proxyModelUnreachableAgent{}}
	for _, inst := range list {
		if finishedProxyPreviewTask(inst) {
			continue
		}
		newValue := instances.EffectiveEgressProxy(newMode, inst.Spec.EgressProxy)
		if inst.Spec.EgressProxyApplied == newValue {
			continue
		}
		if newValue {
			changes.SwitchOn = append(changes.SwitchOn, previewAgent(inst))
		} else {
			changes.SwitchOff = append(changes.SwitchOff, previewAgent(inst))
		}
	}
	if newMode == "required" && oldMode != "required" {
		counts := map[string]int{}
		for _, preset := range presets {
			if !netdiagram.PresetOpensInternetDirectly(&preset) {
				continue
			}
			for _, inst := range list {
				if proxyAgentCountable(inst.Spec) && instances.EffectiveEgressProxy(newMode, inst.Spec.EgressProxy) && (containsString(inst.EffectiveEgressPresets, preset.Name) || containsString(inst.Spec.EgressPresets, preset.Name)) {
					counts[preset.Name]++
				}
			}
		}
		for _, preset := range presets {
			if counts[preset.Name] > 0 && netdiagram.PresetOpensInternetDirectly(&preset) {
				changes.PresetsNotApplied = append(changes.PresetsNotApplied, proxyPresetNotApplied{preset.Name, counts[preset.Name]})
			}
		}
		sort.Slice(changes.PresetsNotApplied, func(i, j int) bool { return changes.PresetsNotApplied[i].Preset < changes.PresetsNotApplied[j].Preset })
	}
	sort.Slice(changes.SwitchOn, func(i, j int) bool { return changes.SwitchOn[i].ID < changes.SwitchOn[j].ID })
	sort.Slice(changes.SwitchOff, func(i, j int) bool { return changes.SwitchOff[i].ID < changes.SwitchOff[j].ID })
	return changes
}

func (s *Server) previewNoInternet(ctx context.Context, list []*instances.Instance, current, proposed instances.NetworkPolicySetting, attach map[string]string, presets []v1alpha1.EgressPreset) ([]egressPreviewAgent, error) {
	out := []egressPreviewAgent{}
	if proposed.AgentEgress != "restricted" {
		return out, nil
	}
	direct := map[string]bool{}
	for _, preset := range presets {
		if netdiagram.PresetOpensInternetDirectly(&preset) {
			direct[preset.Name] = true
		}
	}
	for _, inst := range list {
		if finishedProxyPreviewTask(inst) {
			continue
		}
		oldProxy := inst.Spec.EgressProxyApplied
		newProxy := instances.EffectiveEgressProxy(proposed.EgressProxyMode, inst.Spec.EgressProxy)
		if newProxy || !(oldProxy || current.AgentEgress == "open") {
			continue
		}
		spec := inst.Spec
		if current.AgentEgress != "restricted" && proposed.AgentEgress == "restricted" && len(spec.EgressPresets) == 0 {
			defaults, err := s.provisioner.DefaultEgressPresetNamesForProxyMode(ctx, spec, attach, proposed.EgressProxyMode)
			if err != nil {
				return nil, err
			}
			spec.EgressPresets = defaults
		}
		effective, err := s.provisioner.EffectiveEgressPresetsWithAttach(ctx, spec, attach)
		if err != nil {
			return nil, err
		}
		opens := false
		for _, preset := range effective {
			if direct[preset.Name] {
				opens = true
				break
			}
		}
		if !opens {
			out = append(out, previewAgent(inst))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *Server) proxyModelUnreachable(ctx context.Context, list []*instances.Instance, mode string, presets []v1alpha1.EgressPreset, blocked []netip.Prefix) []proxyModelUnreachableAgent {
	type resultEntry struct {
		check   proxyReachability
		urlSafe string
	}
	unique := map[string]bool{}
	for _, inst := range list {
		if finishedProxyPreviewTask(inst) {
			continue
		}
		if instances.EffectiveEgressProxy(mode, inst.Spec.EgressProxy) && inst.Spec.LLMBaseURL != "" {
			unique[inst.Spec.LLMBaseURL] = true
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	results := make(map[string]resultEntry, len(unique))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for raw := range unique {
		wg.Add(1)
		go func(raw string) {
			defer wg.Done()
			u, err := url.Parse(raw)
			if err != nil {
				return
			}
			u.User = nil
			check := s.checkProxyTarget(ctx, raw, blocked, presets, nil, nil, mode == "required", nil)
			mu.Lock()
			results[raw] = resultEntry{check: check, urlSafe: u.String()}
			mu.Unlock()
		}(raw)
	}
	wg.Wait()
	out := []proxyModelUnreachableAgent{}
	for _, inst := range list {
		if finishedProxyPreviewTask(inst) || !instances.EffectiveEgressProxy(mode, inst.Spec.EgressProxy) || inst.Spec.LLMBaseURL == "" {
			continue
		}
		check, exists := results[inst.Spec.LLMBaseURL]
		if !exists || check.check.Result != "refused" && !(check.check.Result == "opened" && check.check.NeedsNoProxy) {
			continue
		}
		var selected []string
		for _, preset := range presets {
			if containsString(inst.EffectiveEgressPresets, preset.Name) {
				selected = append(selected, preset.Name)
			}
		}
		lookup := func(context.Context, string) ([]netip.Addr, error) {
			if len(check.check.addresses) == 0 {
				return nil, fmt.Errorf("model lookup result unavailable")
			}
			return check.check.addresses, nil
		}
		check.check = s.checkProxyTarget(ctx, inst.Spec.LLMBaseURL, blocked, presets, selected, inst.Spec.NoProxy, mode == "required", lookup)
		if check.check.Result == "refused" || check.check.NeedsNoProxy {
			out = append(out, proxyModelUnreachableAgent{ID: inst.Spec.ID, Name: inst.Spec.Name, URL: check.urlSafe, NeedsNoProxy: check.check.NeedsNoProxy})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func finishedProxyPreviewTask(inst *instances.Instance) bool {
	return !proxyAgentCountable(inst.Spec)
}

func previewAgent(i *instances.Instance) egressPreviewAgent {
	return egressPreviewAgent{ID: i.Spec.ID, Name: i.Spec.Name, Owner: instances.EffectiveOwner(i.Spec.Owner)}
}

// handlePreviewNetworkPolicy calculates the instance set affected by a proposed
// mode/preset change without persisting settings or reconciling policies.
func (s *Server) handlePreviewNetworkPolicy(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode            string                         `json:"mode"`
		IngressFrom     *[]instances.NetworkPolicyPeer `json:"ingressFrom"`
		AgentEgress     string                         `json:"agentEgress"`
		EgressProxyMode string                         `json:"egressProxyMode"`
		Attach          map[string]string              `json:"attach"`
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
	presetNoProxy := map[string][]string{}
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
			presetNoProxy[preset.Name] = preset.Spec.NoProxy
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
	if req.EgressProxyMode == "" {
		req.EgressProxyMode = current.EgressProxyMode
	}
	if req.EgressProxyMode != "off" && req.EgressProxyMode != "optional" && req.EgressProxyMode != "default" && req.EgressProxyMode != "required" {
		writeError(w, 422, fmt.Errorf("egressProxyMode must be off, optional, default, or required"))
		return
	}
	if err := s.provisioner.ValidateNetworkPolicySetting(r.Context(), instances.NetworkPolicySetting{Mode: req.Mode, IngressFrom: *req.IngressFrom, AgentEgress: req.AgentEgress, EgressProxyMode: req.EgressProxyMode}); err != nil {
		var proxyNotInstalled instances.EgressProxyNotInstalledError
		var validation instances.NetworkPolicyValidationError
		if errors.As(err, &proxyNotInstalled) || errors.As(err, &validation) {
			writeError(w, 422, err)
		} else {
			writeError(w, 500, err)
		}
		return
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
		attachChanged, attachErr := instanceAttachChanged(r.Context(), s.provisioner, i, req.Attach, currentPresetAttach)
		if attachErr != nil {
			writeError(w, 500, attachErr)
			return
		}
		if current.Mode != req.Mode || current.AgentEgress != req.AgentEgress || current.EgressProxyMode != req.EgressProxyMode || !reflect.DeepEqual(current.IngressFrom, *req.IngressFrom) || attachChanged {
			changed = append(changed, previewAgent(i))
		}
		specForPreview := i.Spec
		if req.AgentEgress == "restricted" && current.AgentEgress != "restricted" && len(specForPreview.EgressPresets) == 0 {
			defaults, defaultErr := s.provisioner.DefaultEgressPresetNamesForProxyMode(r.Context(), specForPreview, presetAttach, req.EgressProxyMode)
			if defaultErr != nil {
				writeError(w, 500, defaultErr)
				return
			}
			specForPreview.EgressPresets = defaults
		}
		effective, effectiveErr := s.provisioner.EffectiveEgressPresetsWithAttach(r.Context(), specForPreview, presetAttach)
		if effectiveErr != nil {
			writeError(w, 500, effectiveErr)
			return
		}
		allowedNames := make([]string, 0, len(effective))
		for _, preset := range effective {
			allowedNames = append(allowedNames, preset.Name)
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
		if req.AgentEgress == "restricted" && !instances.EffectiveEgressProxy(req.EgressProxyMode, i.Spec.EgressProxy) && !npmAllowed && (i.Spec.AgentType == instances.AgentClaude || i.Spec.AgentType == instances.AgentCodex || string(i.Spec.AgentType) == "pi") {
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
	diagram, err := networkSettingsPreviewDiagram(s.provisioner, podCIDRs, effectivePreviewMode, req.AgentEgress, *req.IngressFrom, presetListFromMaps(presetRules, presetHosts, presetAttach, presetNoProxy), available, req.EgressProxyMode)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	savedDiagram, err := networkSettingsPreviewDiagram(s.provisioner, podCIDRs, effectiveSavedMode, current.AgentEgress, current.IngressFrom, presetListFromMaps(presetRules, presetHosts, currentPresetAttach, presetNoProxy), available, current.EgressProxyMode)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	proposedPresets := presetListFromMaps(presetRules, presetHosts, presetAttach, presetNoProxy).Items
	proxyChanges := previewProxySwitches(list, current.EgressProxyMode, req.EgressProxyMode, proposedPresets)
	blockedCIDRs, err := s.egressProxyBlockedCIDRs(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	proxyChanges.ModelUnreachable = s.proxyModelUnreachable(r.Context(), list, req.EgressProxyMode, proposedPresets, blockedCIDRs)
	proxyChanges.NoInternet, err = s.previewNoInternet(r.Context(), list, current, instances.NetworkPolicySetting{AgentEgress: req.AgentEgress, EgressProxyMode: req.EgressProxyMode}, presetAttach, proposedPresets)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	proxySpecs, listErr := s.provisioner.ListStoredSpecs(r.Context())
	if listErr != nil {
		writeError(w, 500, listErr)
		return
	}
	writeJSON(w, 200, map[string]any{"changedAgents": changed, "defaultPresetsAdded": defaults, "warnings": warnings, "diagram": diagram, "savedDiagram": savedDiagram, "egressProxyMode": req.EgressProxyMode, "egressProxyAgents": proxyAgentCounts(proxySpecs, req.EgressProxyMode), "egressProxyChanges": proxyChanges})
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
		before, after := []string{}, []string{}
		if setting.AgentEgress == "restricted" {
			if oldExists && instances.EgressPresetApplies(old, i.Spec.EgressPresets) {
				before = presetPolicyNames(name, old.Spec, ciliumAvailable)
			}
			if instances.EgressPresetApplies(proposed, i.Spec.EgressPresets) {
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

// presetPolicyNames lists the shared NetworkPolicy names for one preset.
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
	proxyState, err := s.instanceProxyState(r.Context(), inst, setting.EgressProxyMode)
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
	effective, err := s.provisioner.EffectiveEgressPresets(r.Context(), inst.Spec)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	effectiveNames := make([]string, 0, len(effective))
	for _, preset := range effective {
		effectiveNames = append(effectiveNames, preset.Name)
	}
	ignoredPresets, err := s.directPresetSkipReasons(r.Context(), effectiveNames, inst.Spec.EgressProxyApplied && setting.EgressProxyMode == "required")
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
			ignored := ignoredPresets
			if entry.role == "build" && inst.Spec.EgressProxyApplied {
				ignored, err = s.directPresetSkipReasons(r.Context(), build.BuildEgressPresets, true)
				if err != nil {
					writeError(w, 500, err)
					return
				}
			}
			running, hasProxyStatus := proxyState["running"].(bool)
			diagrams[entry.role] = netdiagram.Diagram{In: netdiagram.AnalyzeIngress(ns, s.provisioner.AgentHiveNamespace(), effectiveMode, policyObjects, setting.Mode == "restricted-cilium" && available, len(ports) > 0), Out: netdiagram.AnalyzeEgress(netdiagram.EgressInput{Namespace: ns, AgentHiveNamespace: s.provisioner.AgentHiveNamespace(), PodCIDRs: podCIDRs, AddressFamilies: netdiagram.AddressFamiliesFromPodCIDRs(podCIDRs), Policies: policyObjects, Cilium: ciliumItems, HasCilium: available, Proxied: inst.Spec.EgressProxyApplied, ProxyDown: hasProxyStatus && inst.Spec.EgressProxyApplied && !running, PresetsNotApplied: mapKeys(ignored)})}
		}
	}
	writeJSON(w, 200, map[string]any{"mode": setting.AgentEgress, "effectivePresets": effective, "buildEgress": build.BuildEgressPresets, "childrenList": access.ChildEgressPresets, "requirements": networkRequirements(requirements), "namespaces": namespaces, "applied": condition(inst, "EgressPoliciesApplied"), "ciliumAvailable": available, "diagrams": diagrams, "egressProxy": proxyState})
}

type proxyNoProxyEntry struct {
	Value  string `json:"value"`
	Source string `json:"source"`
	Preset string `json:"preset,omitempty"`
}

func (s *Server) instanceProxyState(ctx context.Context, inst *instances.Instance, mode string) (map[string]any, error) {
	effective := instances.EffectiveEgressProxy(mode, inst.Spec.EgressProxy)
	status, err := s.egressProxyStatus(ctx)
	if err != nil {
		log.Printf("read egress proxy deployment status for instance network: %v", err)
	}
	statusErr := err
	entries, err := s.provisioner.EffectiveNoProxy(ctx, inst.Spec)
	if err != nil {
		return nil, err
	}
	effectivePresets, err := s.provisioner.EffectiveEgressPresets(ctx, inst.Spec)
	if err != nil {
		return nil, err
	}
	effectivePresetNames := make([]string, 0, len(effectivePresets))
	for _, preset := range effectivePresets {
		effectivePresetNames = append(effectivePresetNames, preset.Name)
	}
	sources := map[string]proxyNoProxyEntry{}
	for _, value := range inst.Spec.NoProxy {
		sources[value] = proxyNoProxyEntry{Value: value, Source: "agent"}
	}
	if s.definitionClient != nil {
		var all v1alpha1.EgressPresetList
		if err := s.definitionClient.List(ctx, &all, client.InNamespace(s.definitionNS)); err != nil {
			return nil, err
		}
		for _, preset := range all.Items {
			if instances.EgressPresetApplies(preset, inst.Spec.EgressPresets) {
				for _, value := range preset.Spec.NoProxy {
					if _, exists := sources[value]; !exists {
						sources[value] = proxyNoProxyEntry{Value: value, Source: "preset", Preset: preset.Name}
					}
				}
			}
		}
	}
	entriesWithSource := make([]proxyNoProxyEntry, 0, len(entries))
	for _, value := range entries {
		entry, ok := sources[value]
		if !ok {
			entry = proxyNoProxyEntry{Value: value, Source: "agenthive"}
		}
		entriesWithSource = append(entriesWithSource, entry)
	}
	model := map[string]any{"result": "unknown", "host": "", "presets": []string{}}
	if effective && inst.Spec.LLMBaseURL != "" && statusErr == nil {
		blocked, blockedErr := s.egressProxyBlockedCIDRs(ctx)
		if blockedErr != nil {
			log.Printf("read egress proxy blocked CIDRs for instance network: %v", blockedErr)
		} else {
			var all []v1alpha1.EgressPreset
			if s.definitionClient != nil {
				var presetList v1alpha1.EgressPresetList
				if listErr := s.definitionClient.List(ctx, &presetList, client.InNamespace(s.definitionNS)); listErr != nil {
					return nil, listErr
				}
				all = presetList.Items
			}
			check := s.checkProxyTarget(ctx, inst.Spec.LLMBaseURL, blocked, all, effectivePresetNames, inst.Spec.NoProxy, mode == "required", nil)
			model["result"], model["host"], model["presets"], model["needsNoProxy"] = check.Result, check.Host, check.Presets, check.NeedsNoProxy
		}
	}
	result := map[string]any{"mode": mode, "effective": effective, "applied": inst.Spec.EgressProxyApplied, "pending": effective != inst.Spec.EgressProxyApplied, "noProxy": entriesWithSource, "model": model}
	if statusErr == nil {
		result["running"] = status.Installed && status.ReadyPods > 0
	}
	return result, nil
}

func (s *Server) directPresetSkipReasons(ctx context.Context, presetNames []string, required bool) (map[string]string, error) {
	if !required {
		return nil, nil
	}
	if s.definitionClient == nil {
		return nil, fmt.Errorf("egress preset storage is unavailable")
	}
	ignored := map[string]string{}
	for _, name := range presetNames {
		var preset v1alpha1.EgressPreset
		if err := s.definitionClient.Get(ctx, types.NamespacedName{Namespace: s.definitionNS, Name: name}, &preset); apierrors.IsNotFound(err) {
			continue // A deleted preset opens nothing.
		} else if err != nil {
			return nil, err
		}
		if netdiagram.PresetOpensInternetDirectly(&preset) {
			ignored[name] = "This preset opens the internet directly and does not apply while the proxy is required."
		}
	}
	return ignored, nil
}

func mapKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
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
		EgressProxy   *bool    `json:"egressProxy"`
		NoProxy       []string `json:"noProxy"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, 400, err)
		return
	}
	setting, available, err := s.provisioner.NetworkPolicySettings(r.Context())
	if err != nil {
		writeError(w, 500, err)
		return
	}
	previewSpec := *spec
	previewSpec.EgressPresets = req.EgressPresets
	if req.EgressProxy != nil {
		previewSpec.EgressProxy = req.EgressProxy
	}
	if req.NoProxy != nil {
		previewSpec.NoProxy = req.NoProxy
	}
	previewSpec.EgressProxyApplied = instances.EffectiveEgressProxy(setting.EgressProxyMode, previewSpec.EgressProxy)
	policies, cnps, err := s.provisioner.PreviewEgressPolicyObjectsForSpec(r.Context(), previewSpec, req.EgressPresets)
	if err != nil {
		var selectionErr instances.EgressPresetSelectionError
		if errors.As(err, &selectionErr) {
			writeError(w, 400, err)
		} else {
			writeError(w, 500, err)
		}
		return
	}
	proxyState, err := s.instanceProxyState(r.Context(), &instances.Instance{Spec: previewSpec}, setting.EgressProxyMode)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	ignoredPresets, err := s.directPresetSkipReasons(r.Context(), req.EgressPresets, instances.EffectiveEgressProxy(setting.EgressProxyMode, previewSpec.EgressProxy) && setting.EgressProxyMode == "required")
	if err != nil {
		writeError(w, 500, err)
		return
	}
	var build struct {
		BuildEgressPresets []string `json:"buildEgressPresets"`
	}
	_ = json.Unmarshal(previewSpec.Capabilities["buildkit"], &build)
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
		roleIgnored := ignoredPresets
		if item.role == "build" {
			roleIgnored, err = s.directPresetSkipReasons(r.Context(), build.BuildEgressPresets, instances.EffectiveEgressProxy(setting.EgressProxyMode, previewSpec.EgressProxy))
			if err != nil {
				writeError(w, 500, err)
				return
			}
		}
		// Presets never change who can connect in, so that side always comes
		// from the policies in the cluster, as in the saved diagram.
		live, err := s.provisioner.KubernetesClient().NetworkingV1().NetworkPolicies(item.namespace).List(r.Context(), metav1.ListOptions{})
		if err != nil {
			writeError(w, 500, err)
			return
		}
		livePolicies := make([]*networkingv1.NetworkPolicy, 0, len(live.Items))
		for i := range live.Items {
			livePolicies = append(livePolicies, &live.Items[i])
		}
		running, hasProxyStatus := proxyState["running"].(bool)
		diagrams[item.role] = netdiagram.Diagram{In: netdiagram.AnalyzeIngress(item.namespace, s.provisioner.AgentHiveNamespace(), s.provisioner.EffectiveIngressMode(setting.Mode), livePolicies, setting.Mode == "restricted-cilium" && available, len(ports) > 0), Out: netdiagram.AnalyzeEgress(netdiagram.EgressInput{Namespace: item.namespace, AgentHiveNamespace: s.provisioner.AgentHiveNamespace(), PodCIDRs: podCIDRs, AddressFamilies: netdiagram.AddressFamiliesFromPodCIDRs(podCIDRs), Policies: byNS[item.namespace], Cilium: ciliumByNS[item.namespace], HasCilium: available, Proxied: previewSpec.EgressProxyApplied, ProxyDown: hasProxyStatus && previewSpec.EgressProxyApplied && !running, PresetsNotApplied: mapKeys(roleIgnored)})}
	}
	writeJSON(w, 200, map[string]any{"diagrams": diagrams, "egressPresets": req.EgressPresets, "egressProxy": proxyState})
}

func instanceAttachChanged(ctx context.Context, provisioner *instances.Provisioner, agent *instances.Instance, proposed, saved map[string]string) (bool, error) {
	if agent == nil {
		return false, nil
	}
	before, err := provisioner.EffectiveEgressPresetsWithAttach(ctx, agent.Spec, saved)
	if err != nil {
		return false, err
	}
	after, err := provisioner.EffectiveEgressPresetsWithAttach(ctx, agent.Spec, proposed)
	if err != nil {
		return false, err
	}
	if len(before) != len(after) {
		return true, nil
	}
	for i := range before {
		if before[i].Name != after[i].Name {
			return true, nil
		}
	}
	return false, nil
}

func presetListFromMaps(rules map[string][]networkingv1.NetworkPolicyEgressRule, hosts map[string][]v1alpha1.EgressPresetHost, attach map[string]string, noProxy ...map[string][]string) v1alpha1.EgressPresetList {
	list := v1alpha1.EgressPresetList{}
	noProxyNames := map[string][]string{}
	if len(noProxy) > 0 {
		noProxyNames = noProxy[0]
	}
	for name, mode := range attach {
		list.Items = append(list.Items, v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: v1alpha1.EgressPresetSpec{Attach: mode, Egress: rules[name], Hosts: hosts[name], NoProxy: noProxyNames[name]}})
	}
	return list
}

func networkSettingsPreviewDiagram(provisioner *instances.Provisioner, podCIDRs []netip.Prefix, mode, egress string, ingressFrom []instances.NetworkPolicyPeer, presets v1alpha1.EgressPresetList, cilium bool, egressProxyMode string) (netdiagram.Diagram, error) {
	ingressPolicies := provisioner.PreviewIngressPolicyObjects("network-preview", "network-preview", mode, ingressFrom, []int32{1})
	gateway := mode == "restricted-cilium" && cilium
	out := netdiagram.AnalyzeEgress(netdiagram.EgressInput{})
	proxyEnabled := egressProxyMode == "default" || egressProxyMode == "required"
	if egress == "restricted" || proxyEnabled {
		selected := map[string][]networkingv1.NetworkPolicyEgressRule{}
		hosts := map[string][]v1alpha1.EgressPresetHost{}
		ignored := map[string]string{}
		selectedForNewAgent := []string{}
		for _, preset := range presets.Items {
			if preset.Spec.Attach == "default" && !(egressProxyMode == "default" && netdiagram.PresetOpensInternetDirectly(&preset)) {
				selectedForNewAgent = append(selectedForNewAgent, preset.Name)
			}
		}
		for _, preset := range presets.Items {
			if instances.EgressPresetApplies(preset, selectedForNewAgent) {
				if egressProxyMode == "required" && netdiagram.PresetOpensInternetDirectly(&preset) {
					ignored[preset.Name] = "required"
					continue
				}
				selected[preset.Name] = preset.Spec.Egress
				if cilium {
					hosts[preset.Name] = preset.Spec.Hosts
				}
			}
		}
		policies, cnps, err := egresspolicy.BuildObjects(egresspolicy.Input{Namespace: "network-preview", Presets: selected, PresetHosts: hosts, DNSNamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"}}, DNSPodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}}, Cilium: cilium, ProxyEnabled: proxyEnabled, ProxyNamespace: provisioner.AgentHiveNamespace()})
		if err != nil {
			return netdiagram.Diagram{}, err
		}
		out = netdiagram.AnalyzeEgress(netdiagram.EgressInput{Namespace: "network-preview", AgentHiveNamespace: provisioner.AgentHiveNamespace(), PodCIDRs: podCIDRs, AddressFamilies: netdiagram.AddressFamiliesFromPodCIDRs(podCIDRs), Policies: policies, Cilium: cnps, HasCilium: cilium, Proxied: proxyEnabled, PresetsNotApplied: mapKeys(ignored)})
		for i := range out {
			if out[i].State != netdiagram.StateBlocked {
				continue
			}
			for _, preset := range presets.Items {
				if preset.Spec.Attach != "optional" {
					continue
				}
				if egressProxyMode == "required" && netdiagram.PresetOpensInternetDirectly(&preset) {
					continue
				}
				withPreset := map[string][]networkingv1.NetworkPolicyEgressRule{}
				withHosts := map[string][]v1alpha1.EgressPresetHost{}
				selectedForCandidate := append([]string(nil), selectedForNewAgent...)
				selectedForCandidate = append(selectedForCandidate, preset.Name)
				for _, candidate := range presets.Items {
					if instances.EgressPresetApplies(candidate, selectedForCandidate) {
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
