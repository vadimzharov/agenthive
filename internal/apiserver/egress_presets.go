package apiserver

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strings"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/egresspresetseeds"
	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/netdiagram"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func (s *Server) reconcileEgressPresets(ctx context.Context) {
	if s.provisioner != nil {
		s.provisioner.ReconcileAllAgentEgress(ctx)
	}
}

type ciliumAvailabilityUnknownError struct{}

func (ciliumAvailabilityUnknownError) Error() string {
	return "Cilium availability is not known yet; retry"
}

func (s *Server) egressClient(w http.ResponseWriter) (client.Client, string, bool) {
	if s.definitionClient == nil {
		writeError(w, http.StatusServiceUnavailable, fmt.Errorf("egress preset storage is unavailable"))
		return nil, "", false
	}
	return s.definitionClient, s.agentSettings.Namespace(), true
}

type egressPresetUsage struct {
	UsedBy              []string `json:"usedBy,omitempty"`
	UsedByBuildEgress   []string `json:"usedByBuildEgress,omitempty"`
	UsedByChildrenLists []string `json:"usedByChildrenLists,omitempty"`
	UsedBySettings      []string `json:"usedBySettings,omitempty"`
}
type egressPresetItem struct {
	v1alpha1.EgressPreset
	egressPresetUsage
	OpensInternetDirectly bool `json:"opensInternetDirectly"`
}

func (s *Server) egressPresetUsages(ctx context.Context, c client.Client, ns string, presets []v1alpha1.EgressPreset) (map[string]egressPresetUsage, error) {
	var agents v1alpha1.AgentInstanceList
	if err := c.List(ctx, &agents, client.InNamespace(ns)); err != nil {
		return nil, err
	}
	usage := make(map[string]egressPresetUsage, len(presets))
	for _, p := range presets {
		usage[p.Name] = egressPresetUsage{}
	}
	for _, a := range agents.Items {
		for _, p := range presets {
			u := usage[p.Name]
			if p.Spec.Attach != "required" && containsString(a.Spec.EgressPresets, p.Name) {
				u.UsedBy = append(u.UsedBy, a.Spec.Name)
			}
			var build struct {
				Names []string `json:"buildEgressPresets"`
			}
			_ = json.Unmarshal(a.Spec.Capabilities["buildkit"].Raw, &build)
			if containsString(build.Names, p.Name) {
				u.UsedByBuildEgress = append(u.UsedByBuildEgress, a.Spec.Name)
			}
			var access struct {
				Names []string `json:"childEgressPresets"`
			}
			_ = json.Unmarshal(a.Spec.Capabilities["agenthive-access"].Raw, &access)
			if containsString(access.Names, p.Name) {
				u.UsedByChildrenLists = append(u.UsedByChildrenLists, a.Spec.Name)
			}
			usage[p.Name] = u
		}
	}
	defaults, _, err := s.agentSettings.BuildEgressFleetSettings(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range presets {
		if containsString(defaults, p.Name) {
			u := usage[p.Name]
			u.UsedBySettings = append(u.UsedBySettings, "fleet default build egress")
			usage[p.Name] = u
		}
	}
	return usage, nil
}

func (s *Server) handleListEgressPresets(w http.ResponseWriter, r *http.Request) {
	c, ns, ok := s.egressClient(w)
	if !ok {
		return
	}
	var list v1alpha1.EgressPresetList
	if err := c.List(r.Context(), &list, client.InNamespace(ns)); err != nil {
		writeError(w, 500, err)
		return
	}
	usage, err := s.egressPresetUsages(r.Context(), c, ns, list.Items)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	items := make([]egressPresetItem, 0, len(list.Items))
	for _, p := range list.Items {
		items = append(items, egressPresetItem{EgressPreset: p, egressPresetUsage: usage[p.Name], OpensInternetDirectly: netdiagram.PresetOpensInternetDirectly(&p)})
	}
	writeJSON(w, 200, items)
}
func (s *Server) handleGetEgressPreset(w http.ResponseWriter, r *http.Request) {
	c, ns, ok := s.egressClient(w)
	if !ok {
		return
	}
	var item v1alpha1.EgressPreset
	if err := c.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: r.PathValue("name")}, &item); err != nil {
		if apierrors.IsNotFound(err) {
			writeError(w, 404, err)
		} else {
			writeError(w, 500, err)
		}
		return
	}
	usage, err := s.egressPresetUsages(r.Context(), c, ns, []v1alpha1.EgressPreset{item})
	if err != nil {
		writeError(w, 500, err)
		return
	}
	writeJSON(w, 200, egressPresetItem{EgressPreset: item, egressPresetUsage: usage[item.Name], OpensInternetDirectly: netdiagram.PresetOpensInternetDirectly(&item)})
}
func (s *Server) handleCreateEgressPreset(w http.ResponseWriter, r *http.Request) {
	var item v1alpha1.EgressPreset
	if err := decodeJSON(r, &item); err != nil {
		writeError(w, 400, err)
		return
	}
	c, ns, ok := s.egressClient(w)
	if !ok {
		return
	}
	item.Namespace = ns
	if err := s.validateEgressPreset(r, c, &item); err != nil {
		status := http.StatusUnprocessableEntity
		if _, ok := err.(ciliumAvailabilityUnknownError); ok {
			status = http.StatusServiceUnavailable
		}
		writeError(w, status, err)
		return
	}
	if err := c.Create(r.Context(), &item); err != nil {
		if apierrors.IsAlreadyExists(err) {
			writeError(w, 409, err)
		} else {
			writeError(w, 500, err)
		}
		return
	}
	if err := setEgressPresetValid(r.Context(), c, &item); err != nil {
		log.Printf("setting Valid status for saved egress preset %q failed: %v", item.Name, err)
	}
	s.reconcileEgressPresets(r.Context())
	warnings, err := s.egressPresetWarnings(r.Context(), &item)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	writeJSON(w, 201, egressPresetResponse{Preset: item, Warnings: warnings})
}
func (s *Server) handleUpdateEgressPreset(w http.ResponseWriter, r *http.Request) {
	var item v1alpha1.EgressPreset
	if err := decodeJSON(r, &item); err != nil {
		writeError(w, 400, err)
		return
	}
	c, ns, ok := s.egressClient(w)
	if !ok {
		return
	}
	name := r.PathValue("name")
	if item.Name != "" && item.Name != name {
		writeError(w, 422, fmt.Errorf("metadata.name must match URL"))
		return
	}
	var old v1alpha1.EgressPreset
	if err := c.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: name}, &old); err != nil {
		if apierrors.IsNotFound(err) {
			writeError(w, 404, err)
		} else {
			writeError(w, 500, err)
		}
		return
	}
	item.ObjectMeta = old.ObjectMeta
	item.Namespace = ns
	if err := s.validateEgressPreset(r, c, &item); err != nil {
		status := http.StatusUnprocessableEntity
		if _, ok := err.(ciliumAvailabilityUnknownError); ok {
			status = http.StatusServiceUnavailable
		}
		writeError(w, status, err)
		return
	}
	if err := c.Update(r.Context(), &item); err != nil {
		writeError(w, 500, err)
		return
	}
	if err := setEgressPresetValid(r.Context(), c, &item); err != nil {
		log.Printf("setting Valid status for saved egress preset %q failed: %v", item.Name, err)
	}
	s.reconcileEgressPresets(r.Context())
	warnings, err := s.egressPresetWarnings(r.Context(), &item)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	writeJSON(w, 200, egressPresetResponse{Preset: item, Warnings: warnings})
}
func (s *Server) handleDeleteEgressPreset(w http.ResponseWriter, r *http.Request) {
	c, ns, ok := s.egressClient(w)
	if !ok {
		return
	}
	item := &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: r.PathValue("name")}}
	var preset v1alpha1.EgressPreset
	if err := c.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: item.Name}, &preset); err != nil {
		if apierrors.IsNotFound(err) {
			writeError(w, 404, err)
		} else {
			writeError(w, 500, err)
		}
		return
	}
	usage, usageErr := s.egressPresetUsages(r.Context(), c, ns, []v1alpha1.EgressPreset{preset})
	if usageErr != nil {
		writeError(w, 500, usageErr)
		return
	}
	u := usage[item.Name]
	fleetDefault := len(u.UsedBySettings) > 0
	if len(u.UsedBy)+len(u.UsedByBuildEgress)+len(u.UsedByChildrenLists) > 0 || fleetDefault {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "egress preset is in use", "agents": u.UsedBy, "buildEgress": u.UsedByBuildEgress, "childrenLists": u.UsedByChildrenLists, "fleetDefault": fleetDefault})
		return
	}
	if err := c.Delete(r.Context(), item); err != nil {
		if apierrors.IsNotFound(err) {
			writeError(w, 404, err)
		} else {
			writeError(w, 500, err)
		}
		return
	}
	s.reconcileEgressPresets(r.Context())
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) handleResetEgressPreset(w http.ResponseWriter, r *http.Request) {
	c, ns, ok := s.egressClient(w)
	if !ok {
		return
	}
	name := r.PathValue("name")
	known := false
	for _, builtin := range egresspresetseeds.Builtins(ns) {
		known = known || builtin.Name == name
	}
	if !known {
		writeError(w, 404, fmt.Errorf("no built-in egress preset named %q", r.PathValue("name")))
		return
	}
	if err := egresspresetseeds.Reset(r.Context(), c, ns, name); err != nil {
		if apierrors.IsNotFound(err) {
			writeError(w, 404, err)
		} else {
			writeError(w, 500, err)
		}
		return
	}
	var live v1alpha1.EgressPreset
	if err := c.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: name}, &live); err != nil {
		if apierrors.IsNotFound(err) {
			writeError(w, 404, err)
		} else {
			writeError(w, 500, err)
		}
		return
	}
	s.reconcileEgressPresets(r.Context())
	writeJSON(w, 200, live)
}

func (s *Server) validateEgressPreset(r *http.Request, c client.Client, p *v1alpha1.EgressPreset) error {
	if err := instances.ValidateNoProxyEntries(p.Spec.NoProxy); err != nil {
		return fmt.Errorf("noProxy: %w", err)
	}
	if problems := validation.IsDNS1123Subdomain(p.Name); len(problems) > 0 {
		return fmt.Errorf("invalid name: %s", strings.Join(problems, "; "))
	}
	if p.Spec.Attach != "required" && p.Spec.Attach != "default" && p.Spec.Attach != "optional" {
		return fmt.Errorf("attach must be required, default, or optional")
	}
	if len(p.Spec.Hosts) > 16 {
		return fmt.Errorf("hosts supports at most 16 groups")
	}
	totalHosts := 0
	seenHosts := map[string]bool{}
	for gi, group := range p.Spec.Hosts {
		if len(group.Names) == 0 || len(group.Names) > 32 {
			return fmt.Errorf("host group %d must contain 1 to 32 names", gi+1)
		}
		if len(group.Ports) > 32 {
			return fmt.Errorf("host group %d supports at most 32 ports", gi+1)
		}
		totalHosts += len(group.Names)
		for _, name := range group.Names {
			wild := strings.HasPrefix(name, "*.")
			plain := strings.TrimPrefix(name, "*.")
			if (strings.Contains(name, "*") && !wild) || len(validation.IsDNS1123Subdomain(plain)) > 0 {
				return fmt.Errorf("invalid host name %q", name)
			}
			if net.ParseIP(plain) != nil {
				return fmt.Errorf("host name %q is an IP literal; use an IP range instead", name)
			}
			if seenHosts[name] {
				return fmt.Errorf("duplicate host name %q", name)
			}
			seenHosts[name] = true
		}
		for _, port := range group.Ports {
			if port.Port == nil || port.Port.Type != intstr.Int || port.Port.IntValue() < 1 || port.Port.IntValue() > 65535 || port.EndPort != nil {
				return fmt.Errorf("host ports must be single ports from 1 to 65535")
			}
			if port.Protocol != nil && *port.Protocol != corev1.ProtocolTCP && *port.Protocol != corev1.ProtocolUDP && *port.Protocol != corev1.ProtocolSCTP {
				return fmt.Errorf("host port protocol must be TCP, UDP, or SCTP")
			}
		}
	}
	if totalHosts > 128 {
		return fmt.Errorf("hosts supports at most 128 names total")
	}
	if totalHosts > 0 {
		if s.provisioner == nil {
			return ciliumAvailabilityUnknownError{}
		}
		_, available, err := s.provisioner.NetworkPolicySettings(r.Context())
		if err != nil {
			return fmt.Errorf("checking Cilium availability: %w", err)
		}
		if !s.provisioner.CiliumDiscoveryKnown() {
			return ciliumAvailabilityUnknownError{}
		}
		if !available {
			return fmt.Errorf("host names need Cilium (not detected)")
		}
	}
	for _, rule := range p.Spec.Egress {
		for _, peer := range rule.To {
			if peer.IPBlock != nil {
				prefix, err := netip.ParsePrefix(peer.IPBlock.CIDR)
				if err != nil {
					return fmt.Errorf("invalid CIDR %q", peer.IPBlock.CIDR)
				}
				for _, except := range peer.IPBlock.Except {
					if _, err := netip.ParsePrefix(except); err != nil {
						return fmt.Errorf("invalid excluded CIDR %q", except)
					}
				}
				_ = prefix
			}
		}
	}
	probe := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "egress-preset-validation", Namespace: p.Namespace}, Spec: networkingv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{}, PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, Egress: p.Spec.Egress}}
	return c.Create(r.Context(), probe, &client.CreateOptions{DryRun: []string{metav1.DryRunAll}})
}

type egressPresetResponse struct {
	Preset   v1alpha1.EgressPreset `json:"preset"`
	Warnings []string              `json:"warnings"`
}

func setEgressPresetValid(ctx context.Context, c client.Client, item *v1alpha1.EgressPreset) error {
	apiMeta.SetStatusCondition(&item.Status.Conditions, metav1.Condition{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Validated", Message: "Egress preset is valid", ObservedGeneration: item.Generation})
	if err := c.Status().Update(ctx, item); err != nil {
		return err
	}
	return nil
}

func (s *Server) egressPresetWarnings(ctx context.Context, preset *v1alpha1.EgressPreset) ([]string, error) {
	_, cilium, err := s.provisioner.NetworkPolicySettings(ctx)
	if err != nil {
		return nil, err
	}
	return warningsForEgressPreset(preset, cilium), nil
}

func warningsForEgressPreset(preset *v1alpha1.EgressPreset, cilium bool) []string {
	warnings := map[string]bool{}
	private := []netip.Prefix{}
	if cilium {
		for _, cidr := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "169.254.0.0/16", "fc00::/7", "fe80::/10"} {
			p, _ := netip.ParsePrefix(cidr)
			private = append(private, p)
		}
	}
	for _, rule := range preset.Spec.Egress {
		if len(rule.To) == 0 {
			warnings["An empty to list allows egress to every destination."] = true
		}
		for _, peer := range rule.To {
			if peer.IPBlock != nil && cilium {
				if p, e := netip.ParsePrefix(peer.IPBlock.CIDR); e == nil {
					for _, restricted := range private {
						if p.Contains(restricted.Addr()) || restricted.Contains(p.Addr()) {
							warnings["On Cilium, IP ranges never match cluster pods or nodes."] = true
							break
						}
					}
				}
			}
			if peer.NamespaceSelector != nil {
				if namespaceSelectorMaySelectHive(peer.NamespaceSelector) {
					warnings["This namespace selector can include hive-* agent namespaces."] = true
				}
				if len(peer.NamespaceSelector.MatchLabels) == 0 && len(peer.NamespaceSelector.MatchExpressions) == 0 && peer.PodSelector == nil {
					warnings["This peer selects every pod in every namespace."] = true
				}
			}
			if peer.NamespaceSelector == nil && peer.PodSelector == nil && peer.IPBlock == nil {
				warnings["An empty peer selects every destination."] = true
			}
		}
	}
	for _, group := range preset.Spec.Hosts {
		for _, name := range group.Names {
			if strings.HasPrefix(name, "*.") && !strings.Contains(strings.TrimPrefix(name, "*."), ".") {
				warnings["A wildcard such as *.com is very broad."] = true
			}
		}
	}
	out := make([]string, 0, len(warnings))
	for warning := range warnings {
		out = append(out, warning)
	}
	sort.Strings(out)
	return out
}

func namespaceSelectorMaySelectHive(selector *metav1.LabelSelector) bool {
	const nameLabel = "kubernetes.io/metadata.name"
	if exact, ok := selector.MatchLabels[nameLabel]; ok {
		return strings.HasPrefix(exact, "hive-")
	}
	for _, expression := range selector.MatchExpressions {
		if expression.Key != nameLabel {
			continue
		}
		switch expression.Operator {
		case metav1.LabelSelectorOpIn:
			for _, value := range expression.Values {
				if strings.HasPrefix(value, "hive-") {
					return true
				}
			}
			return false
		case metav1.LabelSelectorOpDoesNotExist:
			return false // namespace name is a standard namespace label
		case metav1.LabelSelectorOpNotIn, metav1.LabelSelectorOpExists:
			return true
		}
	}
	return true
}
