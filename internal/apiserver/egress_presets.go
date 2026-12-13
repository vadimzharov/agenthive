package apiserver

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"strings"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func (s *Server) reconcileEgressPresets(ctx context.Context) {
	if s.provisioner != nil {
		s.provisioner.ReconcileAllAgentEgress(ctx)
	}
}

func builtInEgressPreset(name, namespace string) *v1alpha1.EgressPreset {
	var cidrs []string
	switch name {
	case "unrestricted":
		cidrs = []string{"0.0.0.0/0", "::/0"}
	case "internet-only":
		cidrs = []string{"0.0.0.0/0", "::/0"}
	default:
		return nil
	}
	for i, cidr := range cidrs {
		except := []string(nil)
		if name == "internet-only" && i == 0 {
			except = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "169.254.0.0/16"}
		}
		if name == "internet-only" && i == 1 {
			except = []string{"fc00::/7", "fe80::/10"}
		}
		returnPreset := &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name}, Spec: v1alpha1.EgressPresetSpec{DisplayName: map[string]string{"internet-only": "Internet only", "unrestricted": "Unrestricted"}[name], Attach: "optional", Egress: []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: cidr, Except: except}}}}}}}
		if i == 0 {
			return returnPreset
		}
	}
	return nil
}

func (s *Server) egressClient(w http.ResponseWriter) (client.Client, string, bool) {
	if s.definitionClient == nil {
		writeError(w, http.StatusServiceUnavailable, fmt.Errorf("egress preset storage is unavailable"))
		return nil, "", false
	}
	return s.definitionClient, s.agentSettings.Namespace(), true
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
	writeJSON(w, 200, list.Items)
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
	writeJSON(w, 200, item)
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
	if err := validateEgressPreset(r, c, &item); err != nil {
		writeError(w, 422, err)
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
	s.reconcileEgressPresets(r.Context())
	writeJSON(w, 201, item)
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
	if err := validateEgressPreset(r, c, &item); err != nil {
		writeError(w, 422, err)
		return
	}
	if err := c.Update(r.Context(), &item); err != nil {
		writeError(w, 500, err)
		return
	}
	s.reconcileEgressPresets(r.Context())
	writeJSON(w, 200, item)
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
	var agents v1alpha1.AgentInstanceList
	if err := c.List(r.Context(), &agents, client.InNamespace(ns)); err != nil {
		writeError(w, 500, err)
		return
	}
	if preset.Spec.Attach == "required" && len(agents.Items) > 0 {
		names := make([]string, 0, len(agents.Items))
		for _, agent := range agents.Items {
			names = append(names, agent.Spec.Name)
		}
		writeJSON(w, http.StatusConflict, map[string]any{"error": "egress preset is required by every agent", "agents": names})
		return
	}
	var users []string
	for _, agent := range agents.Items {
		for _, selected := range agent.Spec.EgressPresets {
			if selected == item.Name {
				users = append(users, agent.Spec.Name)
				break
			}
		}
	}
	if len(users) > 0 {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "egress preset is in use", "agents": users})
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
	desired := builtInEgressPreset(r.PathValue("name"), ns)
	if desired == nil {
		writeError(w, 404, fmt.Errorf("no built-in egress preset named %q", r.PathValue("name")))
		return
	}
	var live v1alpha1.EgressPreset
	if err := c.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: desired.Name}, &live); err != nil {
		if apierrors.IsNotFound(err) {
			writeError(w, 404, err)
		} else {
			writeError(w, 500, err)
		}
		return
	}
	live.Spec = desired.Spec
	if err := c.Update(r.Context(), &live); err != nil {
		writeError(w, 500, err)
		return
	}
	s.reconcileEgressPresets(r.Context())
	writeJSON(w, 200, live)
}

func validateEgressPreset(r *http.Request, c client.Client, p *v1alpha1.EgressPreset) error {
	if problems := validation.IsDNS1123Subdomain(p.Name); len(problems) > 0 {
		return fmt.Errorf("invalid name: %s", strings.Join(problems, "; "))
	}
	if p.Spec.Attach != "required" && p.Spec.Attach != "default" && p.Spec.Attach != "optional" {
		return fmt.Errorf("attach must be required, default, or optional")
	}
	if len(p.Spec.Hosts) > 0 {
		return fmt.Errorf("hosts are reserved until Cilium FQDN support is available")
	}
	for _, rule := range p.Spec.Egress {
		if len(rule.To) == 0 {
			return fmt.Errorf("egress rules must specify at least one destination")
		}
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
