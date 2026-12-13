// Package egressrequirements describes the network connections a capability
// needs under "Agent egress: Restricted" (#100), as normalized intent. It is
// shared by the capability side (#884: declared egress, access.from) and the
// policy builder (#883), and returns no Kubernetes objects.
package egressrequirements

import (
	"net/netip"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Workload is the source of a connection.
type Workload string

const (
	// AgentWorkload is the agent pod (and its sidecars, task Jobs and the
	// clone Job) in hive-<id>.
	AgentWorkload Workload = "agent"
	// BuildkitWorkload is buildkitd in hive-<id>-build.
	BuildkitWorkload Workload = "buildkit"
)

// TargetKind says which field of Target is set.
type TargetKind string

const (
	KubeAPIServerTarget TargetKind = "kube-apiserver"
	SelectorTarget      TargetKind = "selector"
	CIDRTarget          TargetKind = "cidr"
	// HostTarget is reserved for #887 (Cilium toFQDNs).
	HostTarget TargetKind = "host"
)

// Port is one destination port.
type Port struct {
	Protocol corev1.Protocol
	Port     int32
}

// Target is the destination of a requirement. Exactly the field that
// matches Kind is set.
type Target struct {
	Kind              TargetKind
	NamespaceSelector *metav1.LabelSelector
	PodSelector       *metav1.LabelSelector
	CIDR              *netip.Prefix
	Host              string
}

// Requirement is one connection a capability needs.
type Requirement struct {
	// Capability is the capability's short name; the builder names the
	// policy allow-egress-cap-<Capability>.
	Capability string
	Workload   Workload
	Target     Target
	Ports      []Port
}

// AgentContext is what ForCapability needs to resolve namespaces.
type AgentContext struct {
	AgentNamespace       string
	BuildNamespace       string
	CapabilityNamespaces map[string]string // capability short name -> per-agent namespace
}
