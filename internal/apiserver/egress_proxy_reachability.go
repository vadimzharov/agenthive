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
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type proxyReachability struct {
	Result  string   `json:"result"`
	Host    string   `json:"host"`
	Presets []string `json:"presets,omitempty"`
}

type egressProxyCheckRequest struct {
	URL           string   `json:"url"`
	EgressPresets []string `json:"egressPresets"`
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
	select {
	case egressProxyCheckSlots <- struct{}{}:
		defer func() { <-egressProxyCheckSlots }()
	default:
		writeError(w, http.StatusTooManyRequests, fmt.Errorf("too many proxy checks; retry shortly"))
		return
	}
	var req egressProxyCheckRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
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
	checked := checkProxyReachability(r.Context(), req.URL, blocked, nil)
	result := struct {
		Result  string   `json:"result"`
		Host    string   `json:"host"`
		Presets []string `json:"presets"`
	}{Result: checked.Result, Host: checked.Host, Presets: []string{}}
	if checked.Result != "refused" {
		writeJSON(w, http.StatusOK, result)
		return
	}
	var all v1alpha1.EgressPresetList
	if err := s.definitionClient.List(r.Context(), &all, client.InNamespace(s.definitionNS)); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	// Resolve again only to compare the refused host with selected preset ranges.
	var ips []netip.Addr
	if addr, err := netip.ParseAddr(checked.Host); err == nil {
		ips = []netip.Addr{addr}
	} else {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		ips, _ = net.DefaultResolver.LookupNetIP(ctx, "ip", checked.Host+".")
		cancel()
	}
	port := uint16(443)
	if u, err := url.Parse(req.URL); err == nil && u.Port() != "" {
		if n, err := strconv.Atoi(u.Port()); err == nil && n > 0 && n <= 65535 {
			port = uint16(n)
		}
	} else if u != nil && u.Scheme == "http" {
		port = 80
	}
	opened := false
	for _, preset := range all.Items {
		if presetOpensTarget(preset, checked.Host, port, ips) || s.presetOpensService(r.Context(), preset, checked.Host, port) {
			if preset.Spec.Attach != "required" {
				result.Presets = append(result.Presets, preset.Name)
			}
			if containsString(req.EgressPresets, preset.Name) || preset.Spec.Attach == "required" {
				opened = true
			}
		}
	}
	if opened {
		result.Result = "opened"
	}
	sort.Strings(result.Presets)
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) presetOpensService(ctx context.Context, preset v1alpha1.EgressPreset, host string, port uint16) bool {
	if s.provisioner == nil {
		return false
	}
	parts := strings.Split(strings.TrimSuffix(strings.ToLower(host), "."), ".")
	if len(parts) < 4 || parts[2] != "svc" {
		return false
	}
	nsName, serviceName := parts[1], parts[0]
	core := s.provisioner.KubernetesClient().CoreV1()
	service, err := core.Services(nsName).Get(ctx, serviceName, metav1.GetOptions{})
	if err != nil || service.Spec.Type == corev1.ServiceTypeExternalName {
		return false
	}
	namespace, err := core.Namespaces().Get(ctx, nsName, metav1.GetOptions{})
	if err != nil {
		return false
	}
	for _, rule := range preset.Spec.Egress {
		if !ruleAllowsPort(rule.Ports, port) {
			continue
		}
		for _, peer := range rule.To {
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
			podSelector, err := metav1.LabelSelectorAsSelector(peer.PodSelector)
			if err == nil && podSelector.Matches(labels.Set(service.Spec.Selector)) {
				return true
			}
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
	result := proxyReachability{Result: "refused"}
	u, err := url.Parse(raw)
	if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return result
	}
	result.Host = strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	target, err := egressproxy.ParseTarget(net.JoinHostPort(u.Hostname(), port), "cluster.local")
	if err != nil {
		return result
	}
	result.Host = target.Host
	if target.IP.IsValid() {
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
	for _, ip := range ips {
		if egressproxy.Check(ip, blocked) != nil {
			return result
		}
	}
	result.Result = "ok"
	return result
}
