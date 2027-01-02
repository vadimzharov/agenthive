package instances

import (
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// NetworkPolicyPeer is a raw NetworkPolicyPeer object, matching the
// ingressFrom chart value shape (namespaceSelector, podSelector, ipBlock).
type NetworkPolicyPeer struct {
	NamespaceSelector *metav1.LabelSelector `json:"namespaceSelector,omitempty"`
	PodSelector       *metav1.LabelSelector `json:"podSelector,omitempty"`
	IPBlock           *networkingv1.IPBlock `json:"ipBlock,omitempty"`
}

// toPeer converts to a k8s NetworkPolicyPeer for use in policy specs.
func (p NetworkPolicyPeer) toPeer() networkingv1.NetworkPolicyPeer {
	return networkingv1.NetworkPolicyPeer{
		NamespaceSelector: p.NamespaceSelector,
		PodSelector:       p.PodSelector,
		IPBlock:           p.IPBlock,
	}
}

// ProvisionerConfig holds AgentHive-wide defaults -- the knobs an
// operator sets once for the whole control plane, as opposed to the
// per-instance fields an admin sets per deployment through the UI (see
// CreateRequest).
type ProvisionerConfig struct {
	// ClusterDomain is the DNS suffix used by cluster Services.
	ClusterDomain string
	// ChatEnabled records whether the optional Chat service is enabled by the
	// AgentHive chart, independently of whether the service is reachable.
	ChatEnabled bool
	// AgentHiveCLIImage is the control plane image used to install the ah CLI
	// into instances with AgentHive access or Chat enabled.
	AgentHiveCLIImage AgentHiveCLIImage
	// DefaultToolsDeliveryMode applies only when creating an agent without an explicit mode.
	DefaultToolsDeliveryMode string
	// Default image repository/tag are now per-agent-type (see agents.go's
	// definitions), not a single fleet-wide default -- opencode and
	// Claude Code aren't the same image, so there's no one sane global
	// default to hold here anymore.

	DefaultStorageConfigSize      string
	DefaultStorageDataSize        string
	DefaultStorageWorkspaceSize   string
	DefaultTemporaryWorkspaceSize string

	DefaultResourceRequestsCPU    string
	DefaultResourceRequestsMemory string
	DefaultResourceLimitsMemory   string

	// GatewayParentRefs is only the out-of-the-box DEFAULT for where
	// every agent HTTPRoute points its parentRefs -- what applies until an
	// admin saves Settings -> Routing (see routing.go's
	// defaultRoutingSettings / AgentSettingsStore.GetRoutingSettings),
	// which can replace these refs or switch to classic Ingress entirely.
	// Leaving this empty makes the unsaved default Ingress instead.
	GatewayParentRefs []GatewayParentRef

	// Per-namespace ResourceQuota/LimitRange ceilings -- see
	// namespace.go's ensureQuota. Deliberately simple fleet-wide constants
	// for v1, not yet overridable per instance.
	QuotaMaxPods         string
	QuotaCPURequests     string
	QuotaMemoryRequests  string
	QuotaMemoryLimits    string
	QuotaStorageRequests string
	QuotaMaxPVCs         string

	// Network policy settings for instance namespace isolation (issue #229).
	// AuthMode is the current auth mode (none/local/proxy).
	AuthMode          string
	SurfacePublicHost string
	WebhookPublicHost string
	// NetworkPolicyMode is an optional explicit initial mode (open, restricted,
	// restricted-cilium); persisted settings take precedence after startup.
	NetworkPolicyMode string
	// IngressFrom is a list of raw NetworkPolicyPeer objects
	// (namespaceSelector/podSelector/ipBlock) used as additional ingress
	// allow rules in restricted mode.
	IngressFrom []NetworkPolicyPeer

	// AgentHiveNamespace is the namespace AgentHive itself runs in, used
	// as the source namespace for the terminal/browser proxies.
	AgentHiveNamespace string
}

// GatewayParentRef mirrors one entry of the chart's httpRoute.parentRefs /
// codeServerHttpRoute.parentRefs list (see charts/agenthive-instance/
// values.yaml) -- Namespace/SectionName are optional there too.
type GatewayParentRef struct {
	Name        string `json:"name"`
	Namespace   string `json:"namespace,omitempty"`
	SectionName string `json:"sectionName,omitempty"`
}

// DefaultConfig returns sane out-of-the-box values. Storage size values are
// fallback defaults; effective fleet defaults are persisted in agent-settings.
func DefaultConfig() ProvisionerConfig {
	return ProvisionerConfig{
		ClusterDomain:                 "cluster.local",
		DefaultToolsDeliveryMode:      "copy",
		DefaultStorageConfigSize:      "10Gi",
		DefaultStorageDataSize:        "40Gi",
		DefaultStorageWorkspaceSize:   "40Gi",
		DefaultTemporaryWorkspaceSize: "10Gi",

		DefaultResourceRequestsCPU:    "250m",
		DefaultResourceRequestsMemory: "512Mi",
		DefaultResourceLimitsMemory:   "2Gi",

		// No GatewayParentRefs: cluster-specific, so it comes from the
		// agenthive chart's instanceDefaults.gatewayParentRefs (env
		// AGENTHIVE_DEFAULT_GATEWAY_PARENT_REFS, see cmd/agenthive).
		// Unset means agent routes default to Ingress.

		QuotaMaxPods:         "10",
		QuotaCPURequests:     "4",
		QuotaMemoryRequests:  "8Gi",
		QuotaMemoryLimits:    "16Gi",
		QuotaStorageRequests: "100Gi",
		QuotaMaxPVCs:         "10",
	}
}

// AgentHiveCLIImage identifies the AgentHive image containing the ah binary.
type AgentHiveCLIImage struct {
	Repository string
	Tag        string
	PullPolicy string
}
