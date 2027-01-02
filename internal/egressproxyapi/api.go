// Package egressproxyapi is the contract between AgentHive and the optional
// egress proxy: names, ports and the list of agent pods that AgentHive sends
// to every proxy pod. AgentHive calls the proxy; the proxy never calls
// AgentHive and has no rights in Kubernetes. See docs/design/egress-proxy.md.
package egressproxyapi

import (
	"errors"
	"fmt"
	"net/netip"
)

const (
	// Name is the Kubernetes Deployment, Service, Secret, NetworkPolicy and
	// PodDisruptionBudget of the proxy, and the value of its pods' "app" label.
	Name = "agenthive-egress-proxy"

	// ProxyPort accepts agents' requests (plain HTTP: CONNECT and absolute URLs).
	ProxyPort = 3128
	// ControlPort accepts AgentHive's requests (HTTPS with a bearer secret).
	ControlPort = 8444

	// AgentsPath replaces the list of agent pods: PUT with a Snapshot, answers
	// 204. 400 means the snapshot is invalid and the old one stays in use.
	AgentsPath = "/v1/agents"
	// LivePath answers 200 while the process runs. No authentication.
	LivePath = "/healthz"
	// ReadyPath answers 200 once the proxy has a snapshot and isn't draining,
	// otherwise 503. No authentication.
	ReadyPath = "/readyz"

	// MaxSnapshotBytes is the largest request body AgentsPath accepts.
	MaxSnapshotBytes = 16 << 20
)

// Part says which of an agent's namespaces a pod runs in. The browser and
// code-server share the agent's pod, so they count as PartAgent.
type Part string

const (
	PartAgent   Part = "agent"
	PartBuild   Part = "build"
	PartSandbox Part = "sandbox"
)

// Agent is one pod that may use the proxy.
type Agent struct {
	// IP is one address of the pod. A dual-stack pod has two entries.
	IP netip.Addr `json:"ip"`
	// AgentID is the agent's ID, without the "hive-" prefix.
	AgentID string `json:"agentId"`
	Part    Part   `json:"part"`
}

// Snapshot is the complete list of agent pods. It replaces the previous one.
// An empty list is valid: no agent runs.
type Snapshot struct {
	Agents []Agent `json:"agents"`
}

// Validate checks a snapshot on both sides. An address must belong to exactly
// one pod, because the proxy knows its callers only by address.
func (s Snapshot) Validate() error {
	if s.Agents == nil {
		return errors.New("agents is missing")
	}
	seen := make(map[netip.Addr]struct{}, len(s.Agents))
	for i, a := range s.Agents {
		if !a.IP.IsValid() || a.IP != a.IP.Unmap() || a.IP.Zone() != "" || a.IP.IsUnspecified() || a.IP.IsLoopback() || a.IP.IsMulticast() {
			return fmt.Errorf("agents[%d]: %q is not a pod address", i, a.IP)
		}
		if a.AgentID == "" {
			return fmt.Errorf("agents[%d]: agentId is missing", i)
		}
		switch a.Part {
		case PartAgent, PartBuild, PartSandbox:
		default:
			return fmt.Errorf("agents[%d]: unknown part %q", i, a.Part)
		}
		if _, dup := seen[a.IP]; dup {
			return fmt.Errorf("agents[%d]: %s is listed twice", i, a.IP)
		}
		seen[a.IP] = struct{}{}
	}
	return nil
}
