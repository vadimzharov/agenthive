package apiserver

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/egressproxy"
	"github.com/vadimzharov/agenthive/internal/egressproxyapi"
	"github.com/vadimzharov/agenthive/internal/netdiagram"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type proxyReachability struct {
	Result       string   `json:"result"`
	Host         string   `json:"host"`
	Presets      []string `json:"presets,omitempty"`
	NeedsNoProxy bool     `json:"needsNoProxy,omitempty"`
	valid        bool
	addresses    []netip.Addr
}

type proxyTargetLookup func(context.Context, string) ([]netip.Addr, error)

type egressProxyCheckRequest struct {
	URL           string   `json:"url"`
	EgressPresets []string `json:"egressPresets"`
	NoProxy       []string `json:"noProxy"`
}

var egressProxyCheckSlots = make(chan struct{}, 10)

func presetOpensTarget(preset v1alpha1.EgressPreset, host string, port uint16, ips []netip.Addr) bool {
	for _, group := range preset.Spec.Hosts {
		if portsContain(group.Ports, port) {
			for _, name := range group.Names {
				if name == host || len(name) > 2 && name[:2] == "*." && strings.HasSuffix(host, name[1:]) && len(host) > len(name)-1 {
					return true
				}
			}
		}
	}
	for _, rule := range preset.Spec.Egress {
		if !ruleAllowsPort(rule.Ports, port) {
			continue
		}
		if len(rule.To) == 0 {
			return true
		}
		for _, peer := range rule.To {
			if peer.IPBlock == nil {
				continue
			}
			prefix, err := netip.ParsePrefix(peer.IPBlock.CIDR)
			if err != nil {
				continue
			}
			for _, ip := range ips {
				allowed := prefix.Contains(ip)
				for _, except := range peer.IPBlock.Except {
					if p, err := netip.ParsePrefix(except); err == nil && p.Contains(ip) {
						allowed = false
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

func portsContain(ports []networkingv1.NetworkPolicyPort, port uint16) bool {
	return len(ports) == 0 || ruleAllowsPort(ports, port)
}

func ruleAllowsPort(ports []networkingv1.NetworkPolicyPort, port uint16) bool {
	if len(ports) == 0 {
		return true
	}
	for _, p := range ports {
		if p.Protocol != nil && *p.Protocol != corev1.ProtocolTCP {
			continue
		}
		if p.Port == nil {
			return true
		}
		if p.Port.Type == intstr.Int {
			if p.Port.IntVal == int32(port) {
				return true
			}
		} else if n, err := strconv.Atoi(p.Port.StrVal); err == nil && n == int(port) {
			return true
		}
	}
	return false
}

func (s *Server) handleCheckEgressProxy(w http.ResponseWriter, r *http.Request) {
	var req egressProxyCheckRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.EgressPresets == nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("egressPresets is required"))
		return
	}
	select {
	case egressProxyCheckSlots <- struct{}{}:
		defer func() { <-egressProxyCheckSlots }()
	default:
		writeError(w, http.StatusTooManyRequests, fmt.Errorf("too many proxy checks; retry shortly"))
		return
	}
	if s.definitionClient == nil {
		writeError(w, http.StatusServiceUnavailable, fmt.Errorf("egress preset storage is unavailable"))
		return
	}
	blocked, err := s.egressProxyBlockedCIDRs(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	var all v1alpha1.EgressPresetList
	if err := s.definitionClient.List(r.Context(), &all, client.InNamespace(s.definitionNS)); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	fleetRequired := false
	if s.agentSettings != nil {
		setting, settingErr := s.agentSettings.GetNetworkPolicySetting(r.Context())
		if settingErr != nil {
			writeError(w, http.StatusInternalServerError, settingErr)
			return
		}
		fleetRequired = setting.EgressProxyMode == "required"
	}
	checked := s.checkProxyTarget(r.Context(), req.URL, blocked, all.Items, req.EgressPresets, req.NoProxy, fleetRequired, s.egressProxyLookup)
	if !checked.valid {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid URL"))
		return
	}
	result := struct {
		Result       string   `json:"result"`
		Host         string   `json:"host"`
		Presets      []string `json:"presets"`
		NeedsNoProxy bool     `json:"needsNoProxy"`
	}{checked.Result, checked.Host, checked.Presets, checked.NeedsNoProxy}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) presetOpensService(ctx context.Context, preset v1alpha1.EgressPreset, host string, port uint16) bool {
	if s.provisioner == nil {
		return false
	}
	parts := strings.Split(strings.TrimSuffix(strings.ToLower(host), "."), ".")
	if len(parts) < 3 || parts[2] != "svc" {
		return false
	}
	nsName, serviceName := parts[1], parts[0]
	core := s.provisioner.KubernetesClient().CoreV1()
	service, err := core.Services(nsName).Get(ctx, serviceName, metav1.GetOptions{})
	serviceReadable := err == nil && service.Spec.Type != corev1.ServiceTypeExternalName
	if err == nil && !serviceReadable {
		return false
	}
	var policyPort intstr.IntOrString = intstr.FromInt32(int32(port))
	if serviceReadable {
		foundPort := false
		for _, servicePort := range service.Spec.Ports {
			if servicePort.Port == int32(port) {
				foundPort = true
				policyPort = servicePort.TargetPort
				if policyPort.Type == intstr.Int && policyPort.IntVal == 0 {
					policyPort = intstr.FromInt32(servicePort.Port)
				}
				break
			}
		}
		if !foundPort {
			return false
		}
	}
	namespace, err := core.Namespaces().Get(ctx, nsName, metav1.GetOptions{})
	if err != nil {
		return false
	}
	for _, rule := range preset.Spec.Egress {
		if !ruleAllowsServicePort(rule.Ports, policyPort) {
			continue
		}
		if len(rule.To) == 0 {
			return true
		}
		for _, peer := range rule.To {
			if peer.NamespaceSelector == nil && peer.PodSelector == nil {
				return true
			}
			if peer.NamespaceSelector == nil {
				continue
			}
			nsSelector, err := metav1.LabelSelectorAsSelector(peer.NamespaceSelector)
			if err != nil || !nsSelector.Matches(labels.Set(namespace.Labels)) {
				continue
			}
			if peer.PodSelector == nil {
				return true
			}
			if !serviceReadable {
				continue
			}
			podSelector, err := metav1.LabelSelectorAsSelector(peer.PodSelector)
			if err == nil && podSelector.Matches(labels.Set(service.Spec.Selector)) {
				return true
			}
		}
	}
	return false
}

func ruleAllowsServicePort(ports []networkingv1.NetworkPolicyPort, port intstr.IntOrString) bool {
	if len(ports) == 0 {
		return true
	}
	for _, candidate := range ports {
		if candidate.Protocol != nil && *candidate.Protocol != corev1.ProtocolTCP {
			continue
		}
		if candidate.Port == nil || candidate.Port.Type == intstr.Int && port.Type == intstr.Int && candidate.Port.IntVal == port.IntVal || candidate.Port.Type == intstr.String && port.Type == intstr.String && candidate.Port.StrVal == port.StrVal {
			return true
		}
	}
	return false
}

func (s *Server) checkProxyTarget(ctx context.Context, raw string, blocked []netip.Prefix, all []v1alpha1.EgressPreset, selectedNames, ownNoProxy []string, fleetRequired bool, lookup func(context.Context, string) ([]netip.Addr, error)) proxyReachability {
	domain := "cluster.local"
	if s.provisioner != nil && s.provisioner.ClusterDomain() != "" {
		domain = s.provisioner.ClusterDomain()
	}
	checked := checkProxyReachabilityDomain(ctx, raw, blocked, lookup, domain)
	checked.Presets = []string{}
	if !checked.valid {
		return checked
	}
	urlValue, _ := url.Parse(raw)
	port := uint16(443)
	if urlValue.Scheme == "http" {
		port = 80
	}
	if rawPort := urlValue.Port(); rawPort != "" {
		if n, err := strconv.Atoi(rawPort); err == nil && n > 0 && n <= 65535 {
			port = uint16(n)
		}
	}
	selected := map[string]bool{}
	for _, name := range selectedNames {
		selected[name] = true
	}
	noProxy := []string{"localhost", "127.0.0.1", "::1", ".svc", ".cluster.local"}
	if domain != "" {
		noProxy = append(noProxy, "."+domain, ".svc."+domain)
	}
	if s.provisioner != nil {
		if host := s.provisioner.KubernetesAPIHost(); host != "" {
			noProxy = append(noProxy, host)
		}
	}
	if addr, err := netip.ParseAddr(checked.Host); err == nil && egressproxy.Check(addr, blocked) != nil {
		noProxy = append(noProxy, checked.Host)
	}
	noProxy = append(noProxy, ownNoProxy...)
	opened := false
	for _, preset := range all {
		applies := selected[preset.Name] || preset.Spec.Attach == "required"
		if fleetRequired && netdiagram.PresetOpensInternetDirectly(&preset) {
			applies = false
		}
		if applies {
			noProxy = append(noProxy, preset.Spec.NoProxy...)
		}
		matches := presetOpensTarget(preset, checked.Host, port, checked.addresses) || s.presetOpensService(ctx, preset, checked.Host, port)
		if !matches {
			continue
		}
		if preset.Spec.Attach != "required" && !(fleetRequired && netdiagram.PresetOpensInternetDirectly(&preset)) {
			checked.Presets = append(checked.Presets, preset.Name)
		}
		if applies {
			opened = true
		}
	}
	sort.Strings(checked.Presets)
	checked.NeedsNoProxy = !hostCoveredByNoProxy(checked.Host, noProxy)
	if checked.Result == "refused" && opened {
		checked.Result = "opened"
	}
	return checked
}

func hostCoveredByNoProxy(host string, entries []string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, entry := range entries {
		entry = strings.ToLower(strings.TrimSuffix(entry, "."))
		if host == strings.TrimPrefix(entry, ".") || strings.HasPrefix(entry, ".") && strings.HasSuffix(host, entry) {
			return true
		}
	}
	return false
}

func (s *Server) egressProxyBlockedCIDRs(ctx context.Context) ([]netip.Prefix, error) {
	if s.egressProxyClient == nil {
		return nil, nil
	}
	deployment, err := s.egressProxyClient.AppsV1().Deployments(s.egressProxyNS).Get(ctx, egressproxyapi.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, container := range deployment.Spec.Template.Spec.Containers {
		for _, arg := range container.Args {
			if strings.HasPrefix(arg, "--blocked-cidrs=") {
				var out []netip.Prefix
				for _, raw := range strings.Split(strings.TrimPrefix(arg, "--blocked-cidrs="), ",") {
					if raw == "" {
						continue
					}
					prefix, err := netip.ParsePrefix(raw)
					if err != nil {
						return nil, fmt.Errorf("invalid installed egress proxy CIDR")
					}
					out = append(out, prefix)
				}
				return out, nil
			}
		}
	}
	return nil, nil
}

// checkProxyReachability mirrors the proxy's destination checks. A DNS failure
// is deliberately unknown: it does not establish that the proxy would refuse.
func checkProxyReachability(ctx context.Context, raw string, blocked []netip.Prefix, lookup func(context.Context, string) ([]netip.Addr, error)) proxyReachability {
	return checkProxyReachabilityDomain(ctx, raw, blocked, lookup, "cluster.local")
}

func checkProxyReachabilityDomain(ctx context.Context, raw string, blocked []netip.Prefix, lookup func(context.Context, string) ([]netip.Addr, error), clusterDomain string) proxyReachability {
	result := proxyReachability{Result: "refused"}
	u, err := url.Parse(raw)
	if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return result
	}
	result.Host = strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if result.Host == "" || strings.ContainsAny(result.Host, " /\\?#") {
		return result
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return result
	}
	result.valid = true
	target, err := egressproxy.ParseTarget(net.JoinHostPort(u.Hostname(), port), clusterDomain)
	if err != nil {
		message := err.Error()
		if !strings.Contains(message, "is internal") && !strings.Contains(message, "port 25 is refused") {
			result.valid = false
		}
		return result
	}
	result.Host = target.Host
	if target.IP.IsValid() {
		result.addresses = []netip.Addr{target.IP}
		if egressproxy.Check(target.IP, blocked) == nil {
			result.Result = "ok"
		}
		return result
	}
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			return ips, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ips, err := lookup(ctx, target.Host+".")
	if err != nil || len(ips) == 0 {
		result.Result = "unknown"
		return result
	}
	result.addresses = ips
	for _, ip := range ips {
		if egressproxy.Check(ip, blocked) != nil {
			return result
		}
	}
	result.Result = "ok"
	return result
}
