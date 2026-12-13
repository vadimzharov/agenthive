package egressrequirements

import (
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

// ForCapability returns normalized egress requirements declared by a capability.
// Access rules are represented as egress from their named source workload to
// the capability namespace, followed by the capability's explicit egress.
func ForCapability(def *v1alpha1.AgentCapability, ctx AgentContext) ([]Requirement, error) {
	if def == nil {
		return nil, fmt.Errorf("capability definition is nil")
	}
	capability := def.Spec.ShortName
	if capability == "" {
		capability = def.Name
	}
	requirements := make([]Requirement, 0)
	if agent := def.Spec.Agent; agent != nil {
		if len(agent.Access) > 0 {
			namespace, ok := ctx.CapabilityNamespaces[capability]
			if !ok || namespace == "" {
				return nil, fmt.Errorf("namespace for capability %q is missing", capability)
			}
			target := Target{
				Kind: SelectorTarget,
				NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
					"kubernetes.io/metadata.name": namespace,
				}},
			}
			for _, access := range agent.Access {
				if access.Port < 0 || access.Port > 65535 {
					return nil, fmt.Errorf("capability %q access port must be between 0 and 65535", capability)
				}
				for _, source := range access.From {
					var workload Workload
					switch source {
					case "agent":
						workload = AgentWorkload
					case "buildkit":
						workload = BuildkitWorkload
					default:
						return nil, fmt.Errorf("capability %q has unsupported access.from source %q", capability, source)
					}
					var ports []Port
					if access.Port > 0 {
						ports = []Port{{Protocol: corev1.ProtocolTCP, Port: access.Port}}
					}
					requirements = append(requirements, Requirement{
						Capability: capability,
						Workload:   workload,
						Target:     target,
						Ports:      ports,
					})
				}
			}
		}
		for _, declared := range agent.Egress {
			if len(declared.To.Hosts) > 0 {
				for _, host := range declared.To.Hosts {
					if err := validateHost(host); err != nil {
						return nil, fmt.Errorf("capability %q: %w", capability, err)
					}
					target := Target{Kind: HostTarget, Host: host}
					ports := make([]Port, 0, len(declared.Ports))
					for _, p := range declared.Ports {
						protocol := corev1.Protocol(p.Protocol)
						if p.Port < 1 || p.Port > 65535 || (protocol != corev1.ProtocolTCP && protocol != corev1.ProtocolUDP && protocol != corev1.ProtocolSCTP) {
							return nil, fmt.Errorf("capability %q has an invalid egress port", capability)
						}
						ports = append(ports, Port{Protocol: protocol, Port: p.Port})
					}
					requirements = append(requirements, Requirement{Capability: capability, Workload: AgentWorkload, Target: target, Ports: ports})
				}
				continue
			}
			target, err := normalizeTarget(declared.To)
			if err != nil {
				return nil, fmt.Errorf("capability %q: %w", capability, err)
			}
			ports := make([]Port, 0, len(declared.Ports))
			for _, p := range declared.Ports {
				protocol := corev1.Protocol(p.Protocol)
				if p.Port < 1 || p.Port > 65535 || (protocol != corev1.ProtocolTCP && protocol != corev1.ProtocolUDP && protocol != corev1.ProtocolSCTP) {
					return nil, fmt.Errorf("capability %q has an invalid egress port", capability)
				}
				ports = append(ports, Port{Protocol: protocol, Port: p.Port})
			}
			requirements = append(requirements, Requirement{Capability: capability, Workload: AgentWorkload, Target: target, Ports: ports})
		}
	}
	return normalizeRequirements(requirements)
}

func validateHost(host string) error {
	wild := strings.HasPrefix(host, "*.")
	plain := strings.TrimPrefix(host, "*.")
	if (strings.Contains(host, "*") && !wild) || len(validation.IsDNS1123Subdomain(plain)) > 0 {
		return fmt.Errorf("invalid host name %q", host)
	}
	if net.ParseIP(plain) != nil {
		return fmt.Errorf("host name %q is an IP literal", host)
	}
	return nil
}

func normalizeTarget(in v1alpha1.EgressTarget) (Target, error) {
	count := 0
	if in.KubeAPIServer != nil {
		count++
	}
	if in.Selector != nil {
		count++
	}
	if in.CIDR != "" {
		count++
	}
	if len(in.Hosts) > 0 {
		count++
	}
	if count != 1 {
		return Target{}, fmt.Errorf("egress target must specify exactly one target kind")
	}
	switch {
	case in.KubeAPIServer != nil:
		return Target{Kind: KubeAPIServerTarget}, nil
	case in.Selector != nil:
		ns := in.Selector.NamespaceSelector
		if len(ns.MatchLabels) == 0 && len(ns.MatchExpressions) == 0 {
			return Target{}, fmt.Errorf("selector requires a non-empty namespace selector")
		}
		if _, err := metav1.LabelSelectorAsSelector(&ns); err != nil {
			return Target{}, fmt.Errorf("invalid namespace selector: %w", err)
		}
		var pod *metav1.LabelSelector
		if in.Selector.PodSelector != nil {
			pod = in.Selector.PodSelector.DeepCopy()
			if _, err := metav1.LabelSelectorAsSelector(pod); err != nil {
				return Target{}, fmt.Errorf("invalid pod selector: %w", err)
			}
		}
		return Target{Kind: SelectorTarget, NamespaceSelector: ns.DeepCopy(), PodSelector: pod}, nil
	case in.CIDR != "":
		prefix, err := netip.ParsePrefix(in.CIDR)
		if err != nil || prefix != prefix.Masked() {
			return Target{}, fmt.Errorf("invalid CIDR target %q", in.CIDR)
		}
		return Target{Kind: CIDRTarget, CIDR: &prefix}, nil
	case len(in.Hosts) == 1:
		if err := validateHost(in.Hosts[0]); err != nil {
			return Target{}, err
		}
		return Target{Kind: HostTarget, Host: in.Hosts[0]}, nil
	default:
		return Target{}, fmt.Errorf("host targets must specify exactly one name")
	}
}

func normalizeRequirements(in []Requirement) ([]Requirement, error) {
	type keyed struct {
		key string
		req Requirement
	}
	items := make([]keyed, 0, len(in))
	seen := map[string]bool{}
	for _, req := range in {
		sort.Slice(req.Ports, func(i, j int) bool {
			if req.Ports[i].Protocol != req.Ports[j].Protocol {
				return req.Ports[i].Protocol < req.Ports[j].Protocol
			}
			return req.Ports[i].Port < req.Ports[j].Port
		})
		b, err := json.Marshal(req)
		if err != nil {
			return nil, err
		}
		key := string(b)
		if !seen[key] {
			seen[key] = true
			items = append(items, keyed{key: key, req: req})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].key < items[j].key })
	out := make([]Requirement, len(items))
	for i := range items {
		out[i] = items[i].req
	}
	return out, nil
}
