// Package egressproxyagents builds the pod address snapshot sent to each
// egress proxy.
package egressproxyagents

import (
	"log/slog"
	"net/netip"
	"sort"
	"strings"

	"github.com/vadimzharov/agenthive/internal/egressproxyapi"
	corev1 "k8s.io/api/core/v1"
)

const (
	instanceIDLabel = "agenthive.io/instance-id"
	capabilityLabel = "agenthive.io/capability"
)

// SnapshotFromPods selects agent, build, and Kubernetes sandbox pod addresses.
// Namespace labels are supplied separately so callers can reuse a namespace
// informer without passing full Namespace objects into this function.
func SnapshotFromPods(pods []*corev1.Pod, namespaceLabels map[string]map[string]string, logger *slog.Logger) egressproxyapi.Snapshot {
	byIP := make(map[netip.Addr][]egressproxyapi.Agent)
	for _, pod := range pods {
		if pod == nil || pod.Spec.HostNetwork || pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
			continue
		}
		id, part, ok := identifyPod(pod.Namespace, namespaceLabels[pod.Namespace])
		if !ok || part == egressproxyapi.PartSandbox && pod.Labels[capabilityLabel] != "k8s-sandbox" {
			continue
		}
		for _, status := range pod.Status.PodIPs {
			ip, err := netip.ParseAddr(status.IP)
			if err == nil && ip.IsValid() {
				byIP[ip.Unmap()] = append(byIP[ip.Unmap()], egressproxyapi.Agent{IP: ip.Unmap(), AgentID: id, Part: part})
			}
		}
	}

	var agents []egressproxyapi.Agent
	for ip, candidates := range byIP {
		if len(candidates) == 1 {
			agents = append(agents, candidates[0])
			continue
		}
		// Same-IP candidates are resolved using pod state, not map order.
		var selected *egressproxyapi.Agent
		ambiguous := false
		for _, candidate := range candidates {
			for _, pod := range pods {
				if pod == nil || pod.Status.Phase != corev1.PodRunning || pod.DeletionTimestamp != nil {
					continue
				}
				id, part, ok := identifyPod(pod.Namespace, namespaceLabels[pod.Namespace])
				if !ok || id != candidate.AgentID || part != candidate.Part || part == egressproxyapi.PartSandbox && pod.Labels[capabilityLabel] != "k8s-sandbox" {
					continue
				}
				contains := false
				for _, podIP := range pod.Status.PodIPs {
					parsed, err := netip.ParseAddr(podIP.IP)
					contains = contains || err == nil && parsed.Unmap() == ip
				}
				if contains {
					if selected != nil && *selected != candidate {
						ambiguous = true
					}
					copy := candidate
					selected = &copy
				}
			}
		}
		if selected != nil && !ambiguous {
			agents = append(agents, *selected)
		} else if logger != nil {
			logger.Warn("omitting ambiguous egress proxy pod address", "address", ip.String())
		}
	}
	sort.Slice(agents, func(i, j int) bool { return agents[i].IP.Less(agents[j].IP) })
	return egressproxyapi.Snapshot{Agents: agents}
}

func identifyPod(namespace string, labels map[string]string) (string, egressproxyapi.Part, bool) {
	if !strings.HasPrefix(namespace, "hive-") || labels[instanceIDLabel] == "" {
		return "", "", false
	}
	suffix := strings.TrimPrefix(namespace, "hive-")
	part := egressproxyapi.PartAgent
	id := suffix
	switch {
	case strings.HasSuffix(suffix, "-build"):
		id = strings.TrimSuffix(suffix, "-build")
		part = egressproxyapi.PartBuild
	case strings.HasSuffix(suffix, "-sandbox"):
		id = strings.TrimSuffix(suffix, "-sandbox")
		part = egressproxyapi.PartSandbox
	}
	if id == "" || labels[instanceIDLabel] != id {
		return "", "", false
	}
	return id, part, true
}
