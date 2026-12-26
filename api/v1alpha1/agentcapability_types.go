package v1alpha1

import (
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// AgentCapability is a user-defined capability that can be attached to
// instances. Built-in capabilities (k8s-awareness, code-server, etc.)
// are seeded as AgentCapability objects at startup; custom ones can be
// created by an admin.
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=agc,categories=agenthive
// +kubebuilder:metadata:annotations="helm.sh/resource-policy=keep"
// +kubebuilder:printcolumn:name="Display",type=string,JSONPath=`.spec.displayName`
// +kubebuilder:printcolumn:name="Category",type=string,JSONPath=`.spec.category`,priority=1
// +kubebuilder:printcolumn:name="Valid",type=string,JSONPath=`.status.conditions[?(@.type=="Valid")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type AgentCapability struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// +required
	Spec AgentCapabilitySpec `json:"spec"`
	// +optional
	Status AgentCapabilityStatus `json:"status,omitempty"`
}

// AgentCapabilityList is a list of AgentCapability.
//
// +kubebuilder:object:root=true
type AgentCapabilityList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []AgentCapability `json:"items"`
}

// AgentCapabilitySpec is the desired state of a capability.
type AgentCapabilitySpec struct {
	// --- catalog metadata ---

	// DisplayName is the human-readable name shown in the catalog.
	// +required
	// +kubebuilder:validation:MinLength=1
	DisplayName string `json:"displayName"`

	// ShortName is a DNS label (≤20 chars) used as a namespace suffix
	// (e.g. hive-<id>-pg). "build" is reserved for core buildkit.
	// Empty means the capability has no namespace of its own.
	// +optional
	// +kubebuilder:validation:MaxLength=20
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	ShortName string `json:"shortName,omitempty"`

	// Category groups capabilities in the catalog (e.g. "Dev tools",
	// "Kubernetes", "Data").
	// +required
	// +kubebuilder:validation:MinLength=1
	Category string `json:"category"`

	// HiveLabel is the short label shown in the instance list (≤6 chars).
	// +optional
	// +kubebuilder:validation:MaxLength=6
	HiveLabel string `json:"hiveLabel,omitempty"`

	// Summary is the one-line description shown in the catalog list.
	// +required
	// +kubebuilder:validation:MinLength=1
	Summary string `json:"summary"`

	// Description is the full markdown description shown by the View
	// button.
	// +optional
	Description string `json:"description,omitempty"`

	// Compatibility describes which agent types and modes this capability
	// supports.
	// +optional
	Compatibility *CapabilityCompatSpec `json:"compatibility,omitempty"`

	// Requires describes dependencies (toolbox, admin-only).
	// +optional
	Requires *CapabilityRequiresSpec `json:"requires,omitempty"`

	// Settings is the per-instance settings schema.
	// +optional
	// +listType=atomic
	Settings []SettingSpec `json:"settings,omitempty"`

	// FleetSettings is the fleet-wide settings schema.
	// +optional
	// +listType=atomic
	FleetSettings []SettingSpec `json:"fleetSettings,omitempty"`

	// Secrets are generated secrets per instance.
	// +optional
	// +listType=atomic
	Secrets []SecretSpec `json:"secrets,omitempty"`

	// Namespace describes the capability's own namespace (unused in PR 1).
	// +optional
	Namespace *CapabilityNamespaceSpec `json:"namespace,omitempty"`

	// Chart describes the capability's Helm chart (unused in PR 1).
	// +optional
	Chart *CapabilityChartSpec `json:"chart,omitempty"`

	// Agent describes what reaches the agent pod.
	// +optional
	Agent *AgentSpec `json:"agent,omitempty"`

	// Skill is the SKILL.md content for the agent.
	// +optional
	Skill *SkillSpec `json:"skill,omitempty"`

	// Backend is reserved for future use.
	// +optional
	Backend *BackendSpec `json:"backend,omitempty"`
}

// CapabilityCompatSpec describes which agent types and modes a capability supports.
type CapabilityCompatSpec struct {
	// AgentTypes is the list of supported agent types. "*" means all.
	// +optional
	// +listType=atomic
	AgentTypes []string `json:"agentTypes,omitempty"`

	// Modes is the list of supported modes (persistent, task).
	// +optional
	// +listType=atomic
	Modes []string `json:"modes,omitempty"`
}

// CapabilityRequiresSpec describes what a capability depends on.
type CapabilityRequiresSpec struct {
	// Toolbox means this capability requires the agent-tools toolbox.
	// +optional
	Toolbox bool `json:"toolbox,omitempty"`

	// EnvCredentialKeys lists environment variable names that attached env
	// credentials must provide when this capability is enabled.
	// +optional
	// +listType=atomic
	EnvCredentialKeys []string `json:"envCredentialKeys,omitempty"`

	// AdminOnly means only admins can attach this capability.
	// +optional
	AdminOnly bool `json:"adminOnly,omitempty"`

	// Tools lists commands required from the agent-tools toolbox.
	// +optional
	// +listType=atomic
	Tools []string `json:"tools,omitempty"`
}

// SettingSpec describes one fleet or per-instance setting.
type SettingSpec struct {
	// Key is the setting identifier.
	// +required
	// +kubebuilder:validation:MinLength=1
	Key string `json:"key"`

	// Type is the setting type: string, bool, int, enum, image,
	// resources, surface, quantity, credentialRefs, quota.
	// +required
	// +kubebuilder:validation:MinLength=1
	Type string `json:"type"`

	// Default is the default value (JSON-encoded).
	// +optional
	Default apiextensionsv1.JSON `json:"default,omitempty"`

	// Label is the human-readable label.
	// +optional
	Label string `json:"label,omitempty"`

	// Help is the tooltip text.
	// +optional
	Help string `json:"help,omitempty"`

	// AdminOnly restricts the setting to admins.
	// +optional
	AdminOnly bool `json:"adminOnly,omitempty"`

	// CreateOnly means the setting can only be set at create time.
	// +optional
	CreateOnly bool `json:"createOnly,omitempty"`

	// Required means the setting must have a non-default value.
	// +optional
	Required bool `json:"required,omitempty"`

	// Values is the list of allowed values (for enum type).
	// +optional
	// +listType=atomic
	Values []string `json:"values,omitempty"`

	// Min is the maximum length for string settings.
	// +optional
	Min *int `json:"min,omitempty"`

	// Max is the maximum length for string settings.
	// +optional
	Max *int `json:"max,omitempty"`

	// Pattern is the regex pattern for string settings.
	// +optional
	Pattern string `json:"pattern,omitempty"`

	// CredentialType is the credential type (for credentialRefs).
	// +optional
	CredentialType string `json:"credentialType,omitempty"`

	// Password marks the setting as a password field.
	// +optional
	Password bool `json:"password,omitempty"`

	// HostSuffix is the host suffix for surface settings.
	// +optional
	HostSuffix string `json:"hostSuffix,omitempty"`

	// DefaultExternal preselects external exposure when this surface is added.
	// +optional
	DefaultExternal bool `json:"defaultExternal,omitempty"`

	// HostAdminOnly restricts host overrides to admins.
	// +optional
	HostAdminOnly bool `json:"hostAdminOnly,omitempty"`

	// UI is the custom frontend component.
	// +optional
	UI *UISpec `json:"ui,omitempty"`
}

// UISpec is the custom frontend component for a setting.
type UISpec struct {
	// Component is the frontend component name.
	// +required
	Component string `json:"component"`
}

// SecretSpec describes a generated secret per instance.
type SecretSpec struct {
	// Name is the secret identifier.
	// +required
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// Length is the number of random characters to generate.
	// +optional
	Length int `json:"length,omitempty"`
}

// CapabilityNamespaceSpec describes the capability's own namespace.
type CapabilityNamespaceSpec struct {
	// PodSecurity is the pod security standard (restricted, baseline).
	// +optional
	PodSecurity string `json:"podSecurity,omitempty"`

	// Quota is the ResourceQuota for the namespace.
	// +optional
	Quota map[string]string `json:"quota,omitempty"`

	// DeletePolicy is the namespace deletion policy (delete, retain).
	// +optional
	DeletePolicy string `json:"deletePolicy,omitempty"`

	// ReachAgent, when true, causes the agent namespace's exposed-ports
	// NetworkPolicy (restricted mode) to admit traffic from this
	// capability namespace.
	// +optional
	ReachAgent bool `json:"reachAgent,omitempty"`

	// IngressFromFleetPeers, when true, adds the fleet-wide
	// ingressFrom peers (e.g. the ingress controller) to the
	// capability namespace's ingress allow policy, so workloads
	// deployed in the namespace can be exposed externally.
	// +optional
	IngressFromFleetPeers bool `json:"ingressFromFleetPeers,omitempty"`
}

// CapabilityChartSpec describes the capability's Helm chart.
type CapabilityChartSpec struct {
	// Oci is the OCI registry path for the chart.
	// +optional
	Oci string `json:"oci,omitempty"`

	// Version is the chart version.
	// +optional
	Version string `json:"version,omitempty"`

	// Digest is the chart image digest.
	// +optional
	Digest string `json:"digest,omitempty"`

	// CredentialRef is the registry credential reference.
	// +optional
	CredentialRef *string `json:"credentialRef,omitempty"`

	// Values is the Helm values YAML template.
	// +optional
	Values string `json:"values,omitempty"`

	// Readiness is the readiness check config.
	// +optional
	Readiness *ReadinessSpec `json:"readiness,omitempty"`
}

// ReadinessSpec describes the chart readiness check.
type ReadinessSpec struct {
	// Timeout is the readiness timeout duration.
	// +optional
	Timeout string `json:"timeout,omitempty"`
}

// AgentSpec describes what reaches the agent pod.
type AgentSpec struct {
	// Env are environment variables for the agent container.
	// +optional
	// +listType=atomic
	Env []EnvEntry `json:"env,omitempty"`

	// EnvFromCredential are environment variables from credentials.
	// +optional
	// +listType=atomic
	EnvFromCredential []EnvFromCredentialEntry `json:"envFromCredential,omitempty"`

	// Access describes network policy rules.
	// +optional
	// +listType=atomic
	Access []AccessEntry `json:"access,omitempty"`

	// Egress declares destinations this capability needs under restricted egress.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=32
	Egress []EgressEntry `json:"egress,omitempty"`

	// Role is the RBAC role for the agent in the capability's namespace.
	// +optional
	Role *RoleSpec `json:"role,omitempty"`

	// ServiceAccountToken mounts the agent's SA token.
	// +optional
	ServiceAccountToken bool `json:"serviceAccountToken,omitempty"`

	// InitContainers are init containers for the agent pod.
	// +optional
	// +listType=atomic
	InitContainers []ContainerSpec `json:"initContainers,omitempty"`

	// Sidecars are additional containers in the agent pod.
	// +optional
	// +listType=atomic
	Sidecars []ContainerSpec `json:"sidecars,omitempty"`

	// Volumes are volumes for the agent pod.
	// +optional
	// +listType=atomic
	Volumes []VolumeSpec `json:"volumes,omitempty"`

	// Files are files to mount into the agent container.
	// +optional
	// +listType=atomic
	Files []FileSpec `json:"files,omitempty"`

	// PodSecurity is the pod security level for init containers and sidecars.
	// +optional
	PodSecurity string `json:"podSecurity,omitempty"`

	// Surfaces are web UIs exposed through AgentHive's routing.
	// +optional
	// +listType=atomic
	Surfaces []SurfaceSpec `json:"surfaces,omitempty"`
}

// EgressEntry declares one destination and the ports the agent may reach.
type EgressEntry struct {
	// To identifies exactly one destination kind.
	// +required
	To EgressTarget `json:"to"`
	// Ports are the allowed destination ports.
	// +required
	// +listType=atomic
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	Ports []EgressPort `json:"ports"`
}

// EgressTarget identifies a single egress destination.
// +kubebuilder:validation:XValidation:rule="(has(self.kubeAPIServer) ? 1 : 0) + (has(self.selector) ? 1 : 0) + (has(self.cidr) ? 1 : 0) + (has(self.hosts) && size(self.hosts) > 0 ? 1 : 0) == 1",message="exactly one target kind must be set"
type EgressTarget struct {
	// KubeAPIServer allows the Kubernetes API server.
	// +optional
	KubeAPIServer *KubeAPIServerTarget `json:"kubeAPIServer,omitempty"`
	// Selector targets pods selected within selected namespaces.
	// +optional
	Selector *EgressSelector `json:"selector,omitempty"`
	// CIDR is an IP network in CIDR notation.
	// +optional
	CIDR string `json:"cidr,omitempty"`
	// Hosts is reserved for hostname policies and is rejected until #887.
	// +optional
	Hosts []string `json:"hosts,omitempty"`
}

// KubeAPIServerTarget is an empty marker object for the Kubernetes API target.
type KubeAPIServerTarget struct{}

// EgressSelector selects namespaces and optionally pods within them.
type EgressSelector struct {
	// NamespaceSelector must select at least one namespace label.
	// +required
	NamespaceSelector metav1.LabelSelector `json:"namespaceSelector"`
	// PodSelector optionally limits matching pods.
	// +optional
	PodSelector *metav1.LabelSelector `json:"podSelector,omitempty"`
}

// EgressPort is one allowed transport protocol and destination port.
type EgressPort struct {
	// Protocol is TCP, UDP, or SCTP.
	// +required
	// +kubebuilder:validation:Enum=TCP;UDP;SCTP
	Protocol string `json:"protocol"`
	// Port is in the range 1-65535.
	// +required
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	Port int32 `json:"port"`
}

// EnvEntry is an environment variable for the agent container.
type EnvEntry struct {
	// Name is the environment variable name.
	// +required
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// Value is the template value for the environment variable.
	// +optional
	Value string `json:"value,omitempty"`
}

// EnvFromCredentialEntry is an environment variable from a credential.
type EnvFromCredentialEntry struct {
	// Type is the credential type.
	// +required
	Type string `json:"type"`

	// Keys are the credential keys to expose.
	// +optional
	// +listType=atomic
	Keys []string `json:"keys,omitempty"`
}

// AccessEntry describes a network policy rule.
type AccessEntry struct {
	// Port is the target port.
	// +optional
	Port int32 `json:"port,omitempty"`

	// From is the list of sources allowed to access this port.
	// +optional
	// +listType=atomic
	From []string `json:"from,omitempty"`
}

// RoleSpec describes an RBAC role.
type RoleSpec struct {
	// ClusterRole is the name of a ClusterRole to bind to the agent's
	// ServiceAccount in the capability namespace. Mutually exclusive with
	// Rules (inline rules are not supported until #192).
	// +optional
	ClusterRole string `json:"clusterRole,omitempty"`

	// Rules are the RBAC rules (not supported until #192).
	// +optional
	// +listType=atomic
	Rules []RoleRuleSpec `json:"rules,omitempty"`
}

// RoleRuleSpec is a single RBAC rule.
type RoleRuleSpec struct {
	// APIGroups are the API groups.
	// +optional
	// +listType=atomic
	APIGroups []string `json:"apiGroups,omitempty"`

	// Resources are the resource types.
	// +optional
	// +listType=atomic
	Resources []string `json:"resources,omitempty"`

	// Verbs are the allowed verbs.
	// +optional
	// +listType=atomic
	Verbs []string `json:"verbs,omitempty"`
}

// ContainerSpec describes a container in the agent pod.
type ContainerSpec struct {
	// Name is the container name.
	// +required
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// Image is the container image (template string).
	// +required
	// +kubebuilder:validation:MinLength=1
	Image string `json:"image"`

	// Command is the container command.
	// +optional
	// +listType=atomic
	Command []string `json:"command,omitempty"`

	// Args are the container arguments.
	// +optional
	// +listType=atomic
	Args []string `json:"args,omitempty"`

	// Env are the container environment variables.
	// +optional
	// +listType=atomic
	Env []EnvEntry `json:"env,omitempty"`

	// EnvFrom are the env-from sources (Secret or ConfigMap references).
	// +optional
	// +listType=atomic
	EnvFrom []EnvFromSourceSpec `json:"envFrom,omitempty"`

	// ReadinessProbe is the readiness probe for the container.
	// +optional
	ReadinessProbe *ProbeSpec `json:"readinessProbe,omitempty"`

	// LivenessProbe is the liveness probe for the container.
	// +optional
	LivenessProbe *ProbeSpec `json:"livenessProbe,omitempty"`

	// Ports are the container ports.
	// +optional
	// +listType=atomic
	Ports []ContainerPortSpec `json:"ports,omitempty"`

	// VolumeMounts are the container volume mounts.
	// +optional
	// +listType=atomic
	VolumeMounts []VolumeMountSpec `json:"volumeMounts,omitempty"`

	// Resources is the resource limits/requests template.
	// +optional
	Resources string `json:"resources,omitempty"`

	// SecurityContext is the container security context.
	// +optional
	SecurityContext apiextensionsv1.JSON `json:"securityContext,omitempty"`
}

// ContainerPortSpec describes a container port.
type ContainerPortSpec struct {
	// Name is the port name.
	// +optional
	Name string `json:"name,omitempty"`

	// ContainerPort is the port number.
	// +required
	ContainerPort int32 `json:"containerPort"`
}

// EnvFromSourceSpec describes an env-from source (Secret or ConfigMap ref).
type EnvFromSourceSpec struct {
	// SecretRef is the Secret to load all env vars from.
	// +optional
	SecretRef *EnvFromSecretRef `json:"secretRef,omitempty"`

	// ConfigMapRef is the ConfigMap to load all env vars from.
	// +optional
	ConfigMapRef *EnvFromConfigMapRef `json:"configMapRef,omitempty"`
}

// EnvFromSecretRef is a reference to a Secret for env-from.
type EnvFromSecretRef struct {
	// Name is the Secret name.
	// +required
	Name string `json:"name"`
}

// EnvFromConfigMapRef is a reference to a ConfigMap for env-from.
type EnvFromConfigMapRef struct {
	// Name is the ConfigMap name.
	// +required
	Name string `json:"name"`
}

// ProbeSpec describes a container probe (readiness or liveness).
type ProbeSpec struct {
	// TCPSocket is the TCP socket probe config.
	// +optional
	TCPSocket *ProbeTCPSocket `json:"tcpSocket,omitempty"`

	// InitialDelaySeconds is the number of seconds after the container has started before the probe is initiated.
	// +optional
	InitialDelaySeconds int32 `json:"initialDelaySeconds,omitempty"`

	// PeriodSeconds is how often (in seconds) to perform the probe.
	// +optional
	PeriodSeconds int32 `json:"periodSeconds,omitempty"`
}

// ProbeTCPSocket describes a TCP socket probe.
type ProbeTCPSocket struct {
	// Port is the port number or name.
	// +required
	Port string `json:"port"`
}

// VolumeMountSpec describes a volume mount.
type VolumeMountSpec struct {
	// Name is the volume name.
	// +required
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// MountPath is the mount path in the container.
	// +required
	// +kubebuilder:validation:MinLength=1
	MountPath string `json:"mountPath"`

	// ReadOnly mounts the volume read-only (for example, the workspace
	// for a sidecar that only serves or inspects files).
	// +optional
	ReadOnly bool `json:"readOnly,omitempty"`
}

// VolumeSpec describes a volume for the agent pod.
type VolumeSpec struct {
	// Name is the volume name.
	// +required
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// Persistent is the persistent volume config.
	// +optional
	Persistent *PersistentVolumeSpec `json:"persistent,omitempty"`
}

// PersistentVolumeSpec describes a persistent volume.
type PersistentVolumeSpec struct {
	// Size is the PVC size.
	// +optional
	Size string `json:"size,omitempty"`

	// GrowExisting, when "true", lets an existing claim grow to Size.
	// Without it an existing claim keeps its live size.
	// +optional
	GrowExisting string `json:"growExisting,omitempty"`
}

// FileSpec describes a file to mount into the agent container.
type FileSpec struct {
	// Path is the mount path in the container.
	// +required
	// +kubebuilder:validation:MinLength=1
	Path string `json:"path"`

	// Content is the file content (template string).
	// +optional
	Content string `json:"content,omitempty"`

	// Secret is the secret name to mount.
	// +optional
	Secret string `json:"secret,omitempty"`
}

// SurfaceSpec describes a web UI surface.
type SurfaceSpec struct {
	// Key is the surface identifier.
	// +required
	// +kubebuilder:validation:MinLength=1
	Key string `json:"key"`

	// Port is the container port number.
	// +required
	Port int32 `json:"port"`

	// PortName is the named port on the container (e.g. "code-server").
	// Used as the Service targetPort. If empty, Port is used as a numeric
	// targetPort instead.
	// +optional
	PortName string `json:"portName,omitempty"`

	// Username is the HTTP Basic username the surface's own login asks
	// for, shown next to its URL and password in the UI. Empty when the
	// login only asks for a password (code-server).
	// +optional
	Username string `json:"username,omitempty"`

	// Proxy indicates whether AgentHive proxies this surface through
	// its own URL at /api/instances/{id}/surfaces/{capability}/{key}/.
	// When true, the Service is always created even without an external
	// URL. Only one surface per capability may have Proxy set, and only
	// when the capability defines exactly one surface.
	// +optional
	Proxy bool `json:"proxy,omitempty"`

	// SignIn declares that AgentHive may protect this surface and how
	// credentials and cookies are forwarded to it.
	// +optional
	SignIn *SurfaceSignInSpec `json:"signIn,omitempty"`
}

// SurfaceSignInSpec describes the sign-in contract supported by a surface.
type SurfaceSignInSpec struct {
	// Method is the authentication method supported by the surface.
	// +kubebuilder:validation:Enum=basic
	Method string `json:"method"`

	// ForwardCookies allows the surface's cookies to be forwarded, except
	// cookies reserved for AgentHive sign-in.
	// +optional
	ForwardCookies bool `json:"forwardCookies,omitempty"`
}

// SkillSpec describes the skill for the agent.
type SkillSpec struct {
	// Name is the skill identifier.
	// +required
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// Content is the SKILL.md content.
	// +optional
	Content string `json:"content,omitempty"`
}

// BackendSpec is reserved for future use.
type BackendSpec struct{}

// AgentCapabilityStatus is the observed state of an AgentCapability.
type AgentCapabilityStatus struct {
	// Conditions are the detailed state (Valid condition).
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// SeededHash is the SHA-256 of the built-in YAML at the time this
	// object was seeded. Empty for custom objects.
	// +optional
	SeededHash string `json:"seededHash,omitempty"`

	// BuiltInGeneration is the generation of the built-in definition
	// that was current when this object was last seeded or updated.
	// +optional
	BuiltInGeneration int64 `json:"builtInGeneration,omitempty"`

	// NewerBuiltInAvailable is true when the binary's built-in version
	// differs from the live object (admin-edited, not yet reset).
	// +optional
	NewerBuiltInAvailable bool `json:"newerBuiltInAvailable,omitempty"`
}
