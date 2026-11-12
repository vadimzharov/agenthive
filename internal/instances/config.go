package instances

// ProvisionerConfig holds AgentHive-wide defaults -- the knobs an
// operator sets once for the whole control plane, as opposed to the
// per-instance fields an admin sets per deployment through the UI (see
// CreateRequest).
type ProvisionerConfig struct {
	// Default image repository/tag are now per-agent-type (see agents.go's
	// agentProfiles), not a single fleet-wide default -- opencode and
	// Claude Code aren't the same image, so there's no one sane global
	// default to hold here anymore.

	DefaultStorageConfigSize    string
	DefaultStorageDataSize      string
	DefaultStorageWorkspaceSize string

	DefaultResourceRequestsCPU    string
	DefaultResourceRequestsMemory string
	DefaultResourceLimitsMemory   string

	// GatewayParentRefs is where every instance's (and code-server's own)
	// HTTPRoute points its parentRefs -- see namespace.go/provisioner.go.
	// This is inherently cluster-specific (there's no portable default the
	// way DefaultImageRepository at least has a plausible one): it names
	// the actual Gateway object your cluster's Gateway API implementation
	// provides. Leave empty to not set httpRoute at all in the values
	// AgentHive sends the chart -- classic Ingress (see the chart's
	// own ingress.enabled default) stays the fallback a cluster without
	// Gateway API can still use by installing directly with
	// `helm install charts/agenthive-instance` rather than through
	// AgentHive.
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
}

// GatewayParentRef mirrors one entry of the chart's httpRoute.parentRefs /
// codeServerHttpRoute.parentRefs list (see charts/agenthive-instance/
// values.yaml) -- Namespace/SectionName are optional there too.
type GatewayParentRef struct {
	Name        string
	Namespace   string
	SectionName string
}

// DefaultConfig returns sane out-of-the-box values -- generous enough for
// one real opencode instance plus its buildkitd sidecar (see
// charts/agenthive-instance/values.yaml's own buildkit.resources), tight
// enough that a single instance can't quietly consume a whole shared
// cluster. Override via charts/agenthive/values.yaml in a real
// deployment.
func DefaultConfig() ProvisionerConfig {
	return ProvisionerConfig{
		DefaultStorageConfigSize:    "1Gi",
		DefaultStorageDataSize:      "5Gi",
		DefaultStorageWorkspaceSize: "20Gi",

		DefaultResourceRequestsCPU:    "250m",
		DefaultResourceRequestsMemory: "512Mi",
		DefaultResourceLimitsMemory:   "2Gi",

		// This deployment's own cluster convention (see
		// charts/agenthive's README section "Deployed on k8s-02") --
		// every *.apps.vadimtx.com HTTPRoute on this cluster points at
		// this same Gateway. Override when deploying elsewhere.
		GatewayParentRefs: []GatewayParentRef{{
			Name:        "cilium-gw",
			Namespace:   "cilium-system",
			SectionName: "https-gw",
		}},

		QuotaMaxPods:         "10",
		QuotaCPURequests:     "4",
		QuotaMemoryRequests:  "8Gi",
		QuotaMemoryLimits:    "16Gi",
		QuotaStorageRequests: "100Gi",
		QuotaMaxPVCs:         "10",
	}
}
