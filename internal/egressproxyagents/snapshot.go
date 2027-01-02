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
		if !ok || part == egressproxyapi.PartSandbox && namespaceLabels[pod.Namespace][capabilityLabel] != "k8s-sandbox" {
			continue
		}
		for _, status := range pod.Status.PodIPs {
			ip, err := netip.ParseAddr(status.IP)
			if err != nil {
				logInvalidAddress(logger, status.IP, err.Error())
				continue
			}
			ip = ip.Unmap()
			if reason := invalidAddressReason(ip); reason != "" {
				logInvalidAddress(logger, status.IP, reason)
				continue
			}
			byIP[ip] = append(byIP[ip], egressproxyapi.Agent{IP: ip, AgentID: id, Part: part})
		}
	}

	agents := make([]egressproxyapi.Agent, 0, len(byIP))
	for ip, candidates := range byIP {
		if len(candidates) == 1 {
			agents = append(agents, candidates[0])
			continue
		}
		// Same-IP candidates are resolved using pod state, not map order.
		var selected *egressproxyapi.Agent
		selectedRank := 0
		ambiguous := false
		for _, candidate := range candidates {
			for _, pod := range pods {
				if pod == nil || pod.Status.Phase != corev1.PodRunning && pod.Status.Phase != corev1.PodPending || pod.DeletionTimestamp != nil {
					continue
				}
				id, part, ok := identifyPod(pod.Namespace, namespaceLabels[pod.Namespace])
				if !ok || id != candidate.AgentID || part != candidate.Part || part == egressproxyapi.PartSandbox && namespaceLabels[pod.Namespace][capabilityLabel] != "k8s-sandbox" {
					continue
				}
				contains := false
				for _, podIP := range pod.Status.PodIPs {
					parsed, err := netip.ParseAddr(podIP.IP)
					contains = contains || err == nil && invalidAddressReason(parsed.Unmap()) == "" && parsed.Unmap() == ip
				}
				if contains {
					rank := 2
					if pod.Status.Phase == corev1.PodRunning {
						rank = 4
					}
					if candidate.Part == egressproxyapi.PartSandbox {
						rank--
					}
					if rank > selectedRank {
						copy := candidate
						selected, selectedRank, ambiguous = &copy, rank, false
					} else if rank == selectedRank && selected != nil && *selected != candidate {
						ambiguous = true
					}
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

func invalidAddressReason(ip netip.Addr) string {
	switch {
	case !ip.IsValid():
		return "address is invalid"
	case ip.Zone() != "":
		return "zone-scoped address is not a pod address"
	case ip.IsUnspecified():
		return "unspecified address is not a pod address"
	case ip.IsLoopback():
		return "loopback address is not a pod address"
	case ip.IsMulticast():
		return "multicast address is not a pod address"
	default:
		return ""
	}
}

func logInvalidAddress(logger *slog.Logger, address, reason string) {
	if logger != nil {
		logger.Warn("omitting invalid egress proxy pod address", "address", address, "reason", reason)
	}
}

func identifyPod(namespace string, labels map[string]string) (string, egressproxyapi.Part, bool) {
	id := labels[instanceIDLabel]
	if !strings.HasPrefix(namespace, "hive-") || id == "" {
		return "", "", false
	}
	switch namespace {
	case "hive-" + id:
		return id, egressproxyapi.PartAgent, true
	case "hive-" + id + "-build":
		return id, egressproxyapi.PartBuild, true
	case "hive-" + id + "-sandbox":
		return id, egressproxyapi.PartSandbox, true
	default:
		return "", "", false
	}
}
