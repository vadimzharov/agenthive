package v1alpha1

import (
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// AgentInstance is one agent: the desired state AgentHive provisions into
// its own namespace (hive-<id>) as a Helm release of
// charts/agenthive-instance.
//
// The object's name is the instance's immutable ID, not its display name
// (docs/design/operator.md). The display name is spec.name, mirrored in
// the agenthive.io/instance label. Names stay unique through a separate
// name-claim object, not through this object's name.
//
// Never holds secret material: credentials are referenced by ID, with names retained for display, and
// passwords live only in Secrets.
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=agi,categories=agenthive
// +kubebuilder:metadata:annotations="helm.sh/resource-policy=keep"
// +kubebuilder:printcolumn:name="Agent",type=string,JSONPath=`.spec.name`
// +kubebuilder:printcolumn:name="Type",type=string,JSONPath=`.spec.agentType`
// +kubebuilder:printcolumn:name="Mode",type=string,JSONPath=`.spec.mode`,priority=1
// +kubebuilder:printcolumn:name="Namespace",type=string,JSONPath=`.spec.namespace`,priority=1
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:validation:XValidation:rule="self.metadata.name == self.spec.id",message="metadata.name must equal spec.id"
type AgentInstance struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// +required
	Spec AgentInstanceSpec `json:"spec"`
	// +optional
	Status AgentInstanceStatus `json:"status,omitempty"`
}

// AgentInstanceList is a list of AgentInstance.
//
// +kubebuilder:object:root=true
type AgentInstanceList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []AgentInstance `json:"items"`
}

// EnvVarSpec stores an explicit custom environment variable.
type EnvVarSpec struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// TolerationSpec stores a pod scheduling toleration (issue #793).
type TolerationSpec struct {
	Key               string `json:"key,omitempty"`
	Operator          string `json:"operator,omitempty"`
	Value             string `json:"value,omitempty"`
	Effect            string `json:"effect,omitempty"`
	TolerationSeconds *int64 `json:"tolerationSeconds,omitempty"`
}

// +kubebuilder:validation:XValidation:rule="has(self.mode) == has(oldSelf.mode) && (!has(self.mode) || self.mode == oldSelf.mode)",message="mode is immutable"
// +kubebuilder:validation:XValidation:rule="has(self.workloadName) == has(oldSelf.workloadName) && (!has(self.workloadName) || self.workloadName == oldSelf.workloadName)",message="workloadName is immutable"
// +kubebuilder:validation:XValidation:rule="has(self.storageClassName) == has(oldSelf.storageClassName) && (!has(self.storageClassName) || self.storageClassName == oldSelf.storageClassName)",message="storageClassName is immutable"
// +kubebuilder:validation:XValidation:rule="has(self.taskInstructions) == has(oldSelf.taskInstructions) && (!has(self.taskInstructions) || self.taskInstructions == oldSelf.taskInstructions || (has(self.taskRun) ? self.taskRun : 0) > (has(oldSelf.taskRun) ? oldSelf.taskRun : 0))",message="taskInstructions can only change on a new task run"
// +kubebuilder:validation:XValidation:rule="has(self.restoredConfigFrom) == has(oldSelf.restoredConfigFrom) && (!has(self.restoredConfigFrom) || self.restoredConfigFrom == oldSelf.restoredConfigFrom)",message="restoredConfigFrom is immutable"
// +kubebuilder:validation:XValidation:rule="has(self.repos) == has(oldSelf.repos) && (!has(self.repos) || self.repos == oldSelf.repos)",message="repos is immutable"
// +kubebuilder:validation:XValidation:rule="(has(self.cloneIntoSubdir) && self.cloneIntoSubdir) == (has(oldSelf.cloneIntoSubdir) && oldSelf.cloneIntoSubdir)",message="cloneIntoSubdir is immutable"
// +kubebuilder:validation:XValidation:rule="self.namespace == 'hive-' + self.id",message="namespace must be hive-<id>"
// AgentInstanceSpec is the desired state of an agent. Field names and JSON
// keys follow the REST API (and the StoredSpec records they replace), so
// the API's "spec" view and this object read the same.
//
// Fields that only Create can set are immutable here too.
type AgentInstanceSpec struct {
	// EgressPresets contains optional egress preset names selected for this agent.
	// +optional
	// +kubebuilder:validation:MaxItems=64
	EgressPresets []string `json:"egressPresets,omitempty"`
	// EgressProxy is the owner's requested proxy preference.
	// +optional
	EgressProxy *bool `json:"egressProxy,omitempty"`
	// NoProxy lists owner supplied hosts that bypass the proxy.
	// +optional
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:items:Pattern=`^\.?([a-z0-9]([-a-z0-9]*[a-z0-9])?\.)*[a-z0-9]([-a-z0-9]*[a-z0-9])?\.?$|^[0-9a-fA-F:.]+$`
	NoProxy []string `json:"noProxy,omitempty"`
	// ParentID is the immutable ID of the orchestrator that created this child.
	// +optional
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="parentId is immutable"
	ParentID string `json:"parentId,omitempty"`
	// WebhookID is the immutable ID of the webhook that created this instance.
	// +optional
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="webhookId is immutable"
	WebhookID string `json:"webhookId,omitempty"`
	// TaskTimeoutSeconds sets the task Job active deadline; zero leaves it unset.
	// +optional
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=86400
	TaskTimeoutSeconds int32 `json:"taskTimeoutSeconds,omitempty"`
	// WebhookDeleteAfter is the retention interval from task completion.
	// +optional
	WebhookDeleteAfter string `json:"webhookDeleteAfter,omitempty"`
	// Template is a display-only template name recorded at creation.
	Template string `json:"template,omitempty"`

	// VolumeClaimNames stores the PVC names managed for each persistent role.
	// +optional
	VolumeClaimNames map[string]string `json:"volumeClaimNames,omitempty"`
	// ---- Identity (set at create, never changes except name) ----

	// Name is the display and lookup name: the {name} in
	// /api/instances/{name}. Unique, enforced by AgentHive's name claims.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Name string `json:"name"`

	// ID is the instance's immutable random ID, and this object's name.
	// +required
	// +kubebuilder:validation:Pattern=`^[bcdfghjklmnpqrstvwxz2456789]{12}$`
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="id is immutable"
	ID string `json:"id"`

	// Namespace is the instance's own namespace, always hive-<id>.
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="namespace is immutable"
	Namespace string `json:"namespace"`

	// AgentType is the id of a valid AgentDefinition.
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="agentType is immutable"
	AgentType string `json:"agentType"`

	// Owner is the subject that owns this instance (e.g. "local:alice",
	// "proxy:uuid", "none:"). Set at create time from the caller's
	// identity. Empty means unowned (treated as "none:").
	// +optional
	Owner string `json:"owner,omitempty"`

	// Stopped scales the agent's workloads to zero. Additive: an edit,
	// a reconcile, or an AgentHive restart will not start a stopped
	// agent. See issue #220.
	// +optional
	Stopped bool `json:"stopped,omitempty"`

	// Mode is "persistent" (empty means the same) or "task" (a one-shot
	// Job). Immutable.
	// +optional
	// +kubebuilder:validation:Enum="";persistent;task
	Mode string `json:"mode,omitempty"`

	// WorkloadName is the agent StatefulSet's name. Empty means the
	// pre-#38 fixed name. Immutable.
	// +optional
	WorkloadName string `json:"workloadName,omitempty"`

	// ---- Images and runtime ----

	// +optional
	RuntimeClassName string `json:"runtimeClassName,omitempty"`
	// ReadOnlyRootFilesystem makes supported agent and init containers read-only.
	// +optional
	ReadOnlyRootFilesystem bool `json:"readOnlyRootFilesystem"`
	// Labels are custom labels for agent pods (issue #1099).
	// +optional
	// +kubebuilder:validation:MaxProperties=20
	Labels map[string]string `json:"labels,omitempty"`
	// NodeSelector controls pod scheduling (issue #793).
	// +optional
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`
	// Tolerations controls pod scheduling (issue #793).
	// +optional
	Tolerations []TolerationSpec `json:"tolerations,omitempty"`
	// +optional
	ImageRepository string `json:"imageRepository,omitempty"`
	// +optional
	ImageTag string `json:"imageTag,omitempty"`
	// +optional
	ToolsImageRepository string `json:"toolsImageRepository,omitempty"`
	// +optional
	ToolsImageTag string `json:"toolsImageTag,omitempty"`
	// FollowedToolboxImageID links this agent to a stable toolbox catalog entry.
	// Empty keeps the rendered tools image pinned.
	// +optional
	FollowedToolboxImageID string `json:"followedToolboxImageId,omitempty"`
	// FollowedToolboxImageName is the display name for the stable catalog reference.
	// +optional
	FollowedToolboxImageName string `json:"followedToolboxImageName,omitempty"`
	// ToolsDeliveryMode is how the toolbox reaches the pod. Empty means
	// "copy".
	// +optional
	// +kubebuilder:validation:Enum="";copy;image-volume
	ToolsDeliveryMode string `json:"toolsDeliveryMode,omitempty"`
	// ToolboxDisabled runs the agent on the minimal runtime only (#102).
	// +optional
	ToolboxDisabled bool `json:"toolboxDisabled,omitempty"`

	// ---- Storage ----

	// +optional
	StorageConfigSize string `json:"storageConfigSize,omitempty"`
	// +optional
	StorageDataSize string `json:"storageDataSize,omitempty"`
	// +optional
	StorageWorkspaceSize string `json:"storageWorkspaceSize,omitempty"`
	// StorageHomeSize limits the temporary home folder. Empty means the
	// fleet default, resolved at every render (#1396).
	// +optional
	StorageHomeSize string `json:"storageHomeSize,omitempty"`
	// KeepHomeFolders are folders, relative to home, that survive a restart
	// (#1092). Persistent agents only.
	// +optional
	// +listType=atomic
	KeepHomeFolders []string `json:"keepHomeFolders,omitempty"`
	// WorkspaceVolume is "persistent" (PVC, default) or "ephemeral"
	// (emptyDir with sizeLimit). Only valid with mode: task.
	// +optional
	// +kubebuilder:validation:Enum="";persistent;ephemeral
	WorkspaceVolume string `json:"workspaceVolume,omitempty"`
	// StorageClassName is the StorageClass of every PVC, resolved at
	// create. Empty means the cluster default. Immutable.
	// +optional
	StorageClassName string `json:"storageClassName,omitempty"`
	// VolumeRetentionPolicy is "" / "delete" (PVs deleted with the
	// instance) or "retain" (PVs survive namespace deletion as Released).
	// +optional
	// +kubebuilder:validation:Enum="";delete;retain
	VolumeRetentionPolicy string `json:"volumeRetentionPolicy,omitempty"`

	// ---- Agent configuration and LLM ----

	// OpencodeConfigJSON is opencode.json's content (opencode only).
	// +optional
	OpencodeConfigJSON string `json:"opencodeConfigJson,omitempty"`
	// +optional
	LLMBaseURL string `json:"llmBaseUrl,omitempty"`
	// +optional
	LLMModels []string `json:"llmModels,omitempty"`
	// +optional
	LLMSetDefault bool `json:"llmSetDefault,omitempty"`

	// ---- Routing ----

	// +optional
	IngressHost string `json:"ingressHost,omitempty"`
	// IngressAuth protects opencode's public web UI with AgentHive sign-in.
	// +optional
	// +kubebuilder:validation:Enum=password;agenthive
	IngressAuth string `json:"ingressAuth,omitempty"`

	// ---- Capabilities ----

	// +optional
	// +optional
	// +optional
	// +optional
	// BrowserHeadlessEnabled enables the headless browser sidecar
	// (CDP only, no noVNC). Mutually exclusive with BrowserEnabled.
	// +optional
	// +optional
	// +optional
	// +optional
	// +optional
	// K8sSandboxEnabled gives the agent admin in its own sandbox
	// namespace, hive-<id>-sandbox.
	// +optional
	// +optional

	// Capabilities is the per-capability settings map keyed by capability
	// id (e.g. "browser", "toolbox", "buildkit"). Each value is a free-form
	// JSON object: unknown fields are preserved for forward-compatibility
	// (#324).
	// +optional
	Capabilities map[string]apiextensionsv1.JSON `json:"capabilities,omitempty"`

	// ---- Workspace (create-only) ----

	// Repos are cloned into the workspace once, at create. Immutable.
	// +optional
	// +listType=atomic
	Repos []RepoSpec `json:"repos,omitempty"`
	// CloneIntoSubdir clones a single repo into its own subdirectory.
	// Immutable.
	// +optional
	CloneIntoSubdir bool `json:"cloneIntoSubdir,omitempty"`
	// RestoredConfigFrom is the saved config restored at create.
	// Immutable.
	// +optional
	RestoredConfigFrom string `json:"restoredConfigFrom,omitempty"`
	// RestoredConfigFromID is the stable ID of the saved config restored at create.
	// Immutable.
	// +optional
	RestoredConfigFromID string `json:"restoredConfigFromId,omitempty"`

	// ---- Resources ----

	// +optional
	ResourceRequestsCPU string `json:"resourceRequestsCpu,omitempty"`
	// +optional
	ResourceRequestsMemory string `json:"resourceRequestsMemory,omitempty"`
	// +optional
	ResourceLimitsMemory string `json:"resourceLimitsMemory,omitempty"`
	// +optional
	ResourceLimitsCPU string `json:"resourceLimitsCpu,omitempty"`

	// ---- References (IDs are stable; names remain for display) ----

	// +optional
	SSHCredentialName string `json:"sshCredentialName,omitempty"`
	// +optional
	SSHCredentialID string `json:"sshCredentialId,omitempty"`
	// +optional
	EnvCredentialNames []string `json:"envCredentialNames,omitempty"`
	// +optional
	EnvCredentialIDs []string `json:"envCredentialIds,omitempty"`
	// +optional
	FileCredentialNames []string `json:"fileCredentialNames,omitempty"`
	// +optional
	FileCredentialIDs []string `json:"fileCredentialIds,omitempty"`
	// Env is the ordered list of user supplied non-secret variables.
	// +optional
	// +listType=atomic
	Env []EnvVarSpec `json:"env,omitempty"`
	// +optional
	DockerConfigCredentialNames []string `json:"dockerConfigCredentialNames,omitempty"`
	// +optional
	// +optional
	CustomSkills []string `json:"customSkills,omitempty"`

	// ---- Task mode ----

	// TaskInstructions is the prompt a task-mode instance runs. Immutable
	// except via the rerun endpoint (issue #194).
	// +optional
	TaskInstructions string `json:"taskInstructions,omitempty"`
	// TaskRun is the monotonically increasing run counter for task-mode
	// instances. Absent (zero) is treated as run 1 for backwards
	// compatibility. Incremented by the rerun endpoint (issue #194). The controller uses it to distinguish
	// a new Job from the previous one and avoid stale-result races.
	// +optional
	TaskRun int `json:"taskRun,omitempty"`
	// TaskHandoff configures the task-mode handoff contract for each run.
	// +optional
	TaskHandoff *TaskModeHandoffRequest `json:"taskHandoff,omitempty"`
}

// TaskModeHandoffRequest configures the task-mode handoff contract.
type TaskModeHandoffRequest struct {
	Enabled *bool `json:"enabled,omitempty"`
	// +kubebuilder:validation:MaxLength=2048
	Request string `json:"request,omitempty"`
}

// TaskHandoffSummary is the compact handoff result for the current run.
type TaskHandoffSummary struct {
	Run int `json:"run"`
	// +kubebuilder:validation:Enum=pending;submitted;missing;invalid;disabled
	State string `json:"state"`
	// +kubebuilder:validation:Enum=unspecified;completed;partial;blocked;failed
	Outcome string `json:"outcome"`
}

// RepoSpec is one repository cloned into the workspace at create.
type RepoSpec struct {
	// +required
	// +kubebuilder:validation:MinLength=1
	URL string `json:"url"`
	// Ref is a branch, tag or commit. Empty means the default branch.
	// +optional
	Ref string `json:"ref,omitempty"`
}

// AgentInstanceStatus is the observed state, written by AgentHive (the
// store until #140, the controller after it), never by users.
type AgentInstanceStatus struct {
	// EgressProxyApplied records whether the running workload was rendered
	// with the egress proxy enabled. It changes only when the workload is
	// replaced, so policy reconciliation can follow the running pod.
	// +optional
	EgressProxyApplied bool `json:"egressProxyApplied,omitempty"`

	// TaskPod reports task-pod init progress until the agent container starts.
	// +optional
	TaskPod *TaskPodStatus `json:"taskPod,omitempty"`
	// TaskHandoff is the current task-mode run's compact handoff summary.
	// +optional
	TaskHandoff *TaskHandoffSummary `json:"taskHandoff,omitempty"`
	// Tasks contains the newest task-mode records, newest first.
	// +optional
	// +listType=atomic
	Tasks []AgentTaskRecord `json:"tasks,omitempty"`

	// ActiveTask is the compact task summary exposed with instance listings.
	// +optional
	ActiveTask *AgentActiveTask `json:"activeTask,omitempty"`

	// ObservedGeneration is the spec generation the status describes.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Phase is the summary shown in the UI: Provisioning, Running,
	// Degraded, Failed, Succeeded, Deleting or Unknown.
	// +optional
	Phase string `json:"phase,omitempty"`
	// Message explains Phase, when there's something to say.
	// +optional
	Message string `json:"message,omitempty"`

	// ObservedRequest is the last agenthive.io/request annotation the
	// controller handled, successfully or not. AgentHive's API sets the
	// annotation on every change and waits for it to show up here.
	// +optional
	ObservedRequest string `json:"observedRequest,omitempty"`
	// ReconcileError is why the last attempt to apply the spec failed.
	// Empty once an attempt succeeds. The controller keeps retrying.
	// +optional
	ReconcileError string `json:"reconcileError,omitempty"`
	// ReplacedStuckPods are the agent pods the last applied change
	// replaced because they never came up on the old template (#37).
	// +optional
	// +listType=atomic
	ReplacedStuckPods []ReplacedPod `json:"replacedStuckPods,omitempty"`

	// WorkloadPhase and WorkloadMessage are what the agent's workload
	// (StatefulSet, or Job in task mode) itself says, as last observed by
	// the controller: Running, Degraded, Provisioning, Succeeded, Failed or
	// Unknown. Phase combines this with the record's own state (being
	// created, updated or deleted, a failed change).
	// +optional
	WorkloadPhase string `json:"workloadPhase,omitempty"`
	// +optional
	WorkloadMessage string `json:"workloadMessage,omitempty"`
	// LastRunAgentImage is the agent container image from the latest pod
	// whose agent container actually started. Unlike the StatefulSet
	// template, this remains the source image while a stopped agent is
	// awaiting a new start. Empty for older records until observed.
	// +optional
	LastRunAgentImage string `json:"lastRunAgentImage,omitempty"`
	// LastRestart is why the agent's container or pod last ended without
	// anyone asking for it (#1396).
	// +optional
	LastRestart *LastRestart `json:"lastRestart,omitempty"`

	// Steps are the progress of the latest apply, in order (#141, #42).
	// +optional
	// +listType=atomic
	Steps []Step `json:"steps,omitempty"`
	// StepsRequest is the request (agenthive.io/request) Steps belong to.
	// +optional
	StepsRequest string `json:"stepsRequest,omitempty"`

	// Conditions are the detailed state: Applied (the spec is applied) and
	// Ready (the workload is up), with reasons (#141).
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// Provisioning is set while a create hasn't finished. Before the
	// controller (#140), an instance still Provisioning after AgentHive
	// restarts was interrupted, and Delete cleans it up.
	// +optional
	Provisioning bool `json:"provisioning,omitempty"`

	// SandboxNamespace is the k8s sandbox namespace while enabled.
	// +optional
	SandboxNamespace string `json:"sandboxNamespace,omitempty"`

	// AppliedCustomSkills maps each custom skill to the content hash the
	// pod last got, to flag outdated skills.
	// +optional
	AppliedCustomSkills map[string]string `json:"appliedCustomSkills,omitempty"`

	// RenderedWith is the fingerprint of the chart and global settings
	// that were used to render this instance's last successful apply.
	// Written by the controller after a successful Helm upgrade,
	// alongside AppliedCustomSkills. Agents that predate this field are
	// reported as outdated — rendered by an older AgentHive (#240).
	// +optional
	RenderedWith *RenderedWithStatus `json:"renderedWith,omitempty"`

	// BuildkitCertExpires is the NotAfter time of the buildkitd server
	// TLS certificate, set at apply time when buildkit is enabled. Used
	// to flag instances whose buildkit cert is about to expire (#281).
	// +optional
	BuildkitCertExpires *metav1.Time `json:"buildkitCertExpires,omitempty"`

	// BuildkitIsolation is the buildkit isolation mode (rootless, kata,
	// privileged) the instance's buildkitd was last applied with; empty
	// when buildkit is off or the instance was last applied by an
	// AgentHive from before #281.
	// +optional
	BuildkitIsolation string `json:"buildkitIsolation,omitempty"`

	// Capabilities is the per-capability observed state keyed by
	// capability id (#324). Only capabilities with a chart or namespace
	// of their own (e.g. k8s-sandbox, registry) have a status entry.
	// +optional
	Capabilities map[string]InstanceCapabilityStatus `json:"capabilities,omitempty"`

	// CreatedAt is when the instance was first created. Kept separately
	// from metadata.creationTimestamp so records migrated from ConfigMaps
	// keep their original time.
	// +optional
	CreatedAt *metav1.Time `json:"createdAt,omitempty"`
	// UpdatedAt is the last successful edit.
	// +optional
	UpdatedAt *metav1.Time `json:"updatedAt,omitempty"`

	// TaskStatus is a task-mode instance's result: Running, Succeeded or
	// Failed. Its captured output is kept outside this object.
	// +optional
	// +kubebuilder:validation:Enum="";Running;Succeeded;Failed
	TaskStatus string `json:"taskStatus,omitempty"`
	// +optional
	TaskStartedAt *metav1.Time `json:"taskStartedAt,omitempty"`
	// +optional
	TaskCompletedAt *metav1.Time `json:"taskCompletedAt,omitempty"`
	// TaskEndedBy is "handoff" when the handoff watcher ended a task-mode
	// agent (valid handoff + idle/near-deadline), or empty for normal exit.
	// +optional
	TaskEndedBy string `json:"taskEndedBy,omitempty"`
	// ObservedTaskRun is the taskRun the controller last applied. The
	// controller uses this to detect a rerun and tear down the old Job
	// before recreating it (issue #194).
	// +optional
	ObservedTaskRun int `json:"observedTaskRun,omitempty"`

	// HostConflicts lists every hostname from this instance's spec that
	// collides with another Ingress or HTTPRoute on the cluster (issue
	// #106). Populated by the controller during observe. The HostConflict
	// condition (True/False) summarises whether there is at least one
	// entry here.
	// +optional
	// +listType=atomic
	HostConflicts []HostConflictEntry `json:"hostConflicts,omitempty"`
}

// LastRestart describes the last unplanned end of a persistent agent's
// container or pod.
type LastRestart struct {
	// Reason is evicted, oomKilled or exited.
	Reason  string `json:"reason"`
	Message string `json:"message"`
	// ExitCode is the agent container's exit code; absent for an eviction.
	// +optional
	ExitCode *int32      `json:"exitCode,omitempty"`
	At       metav1.Time `json:"at"`
}

// TaskPodStatus is the current task pod's init progress.
type TaskPodStatus struct {
	CreatedAt            metav1.Time  `json:"createdAt"`
	InitContainersDone   int          `json:"initContainersDone"`
	InitContainersTotal  int          `json:"initContainersTotal"`
	CurrentInitContainer string       `json:"currentInitContainer,omitempty"`
	CurrentInitStartedAt *metav1.Time `json:"currentInitStartedAt,omitempty"`
	CurrentInitReason    string       `json:"currentInitReason,omitempty"`
}

// AgentTaskRecord is bounded metadata for a task run. Prompts and logs are
// stored separately and are never copied into status.
type AgentTaskRecord struct {
	ID string `json:"id"`
	// Kind identifies non-task work such as a chat run.
	// +optional
	Kind           string                   `json:"kind,omitempty"`
	Status         string                   `json:"status"`
	CreatedAt      *metav1.Time             `json:"createdAt,omitempty"`
	StartedAt      *metav1.Time             `json:"startedAt,omitempty"`
	CompletedAt    *metav1.Time             `json:"completedAt,omitempty"`
	RequestedBy    string                   `json:"requestedBy,omitempty"`
	Preview        string                   `json:"preview,omitempty"`
	Workdir        string                   `json:"workdir,omitempty"`
	TimeoutSeconds int                      `json:"timeoutSeconds,omitempty"`
	ExitCode       *int                     `json:"exitCode,omitempty"`
	EndedBy        string                   `json:"endedBy,omitempty"`
	PodUID         string                   `json:"podUid,omitempty"`
	Reason         string                   `json:"reason,omitempty"`
	QueuedCount    int                      `json:"queuedCount,omitempty"`
	SessionID      string                   `json:"sessionId,omitempty"`
	ContinuedFrom  string                   `json:"continuedFrom,omitempty"`
	Handoff        *AgentTaskHandoffSummary `json:"handoff,omitempty"`
	// AutoContinue reports the requested round limit and runner progress.
	// +optional
	AutoContinue *AgentTaskAutoContinueStatus `json:"autoContinue,omitempty"`
}

// AgentTaskAutoContinueStatus records the bounded progress of an auto-continue task.
type AgentTaskAutoContinueStatus struct {
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=20
	MaxRounds int `json:"maxRounds"`
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=20
	Round int `json:"round"`
	// +optional
	// +kubebuilder:validation:Enum=handoff;failed;cancelled;max-rounds;no-changes;no-session
	StopReason string `json:"stopReason,omitempty"`
}

type AgentTaskHandoffSummary struct {
	// +kubebuilder:validation:Enum=pending;submitted;missing;invalid;disabled
	State string `json:"state"`
	// +kubebuilder:validation:Enum=unspecified;completed;partial;blocked;failed
	Outcome string `json:"outcome"`
}

// AgentActiveTask is the summary included in list responses.
type AgentActiveTask struct {
	ID string `json:"id"`
	// Kind identifies non-task work such as a chat run.
	// +optional
	Kind        string       `json:"kind,omitempty"`
	Status      string       `json:"status"`
	StartedAt   *metav1.Time `json:"startedAt,omitempty"`
	Preview     string       `json:"preview,omitempty"`
	QueuedCount int          `json:"queuedCount,omitempty"`
}

// HostConflictEntry describes one hostname collision detected by the
// controller (issue #106).
type HostConflictEntry struct {
	// Field is the StoredSpec field that uses this host
	// (e.g. "browserHost", "codeServerHost", "ingressHost",
	// "opencodeTerminalHost").
	Field string `json:"field"`
	// Host is the conflicting hostname.
	Host string `json:"host"`
	// ConflictsWith identifies the cluster object that already claims
	// this hostname.
	ConflictsWith HostConflictResourceRef `json:"conflictsWith"`
}

// HostConflictResourceRef identifies a cluster object that claims a
// hostname.
type HostConflictResourceRef struct {
	// Kind is "Ingress" or "HTTPRoute".
	Kind string `json:"kind"`
	// Namespace is the namespace the resource lives in.
	Namespace string `json:"namespace"`
	// Name is the resource name.
	Name string `json:"name"`
	// Instance is the AgentHive instance name when the conflicting
	// resource belongs to another AgentHive instance (empty for
	// foreign objects).
	// +optional
	Instance string `json:"instance,omitempty"`
}

// ReplacedPod is one agent pod a change replaced, and why it counted as
// stuck.
type ReplacedPod struct {
	Pod    string `json:"pod"`
	Reason string `json:"reason"`
}

// StepState is where one apply step is.
// +kubebuilder:validation:Enum=Pending;Running;Done;Failed;Skipped
type StepState string

const (
	StepPending StepState = "Pending"
	StepRunning StepState = "Running"
	StepDone    StepState = "Done"
	StepFailed  StepState = "Failed"
	StepSkipped StepState = "Skipped"
)

// Step is one step of applying an instance's spec, e.g. "Namespace" or
// "Helm release".
type Step struct {
	Name  string    `json:"name"`
	State StepState `json:"state"`
	// +optional
	StartedAt *metav1.Time `json:"startedAt,omitempty"`
	// +optional
	FinishedAt *metav1.Time `json:"finishedAt,omitempty"`
	// Error is why the step failed.
	// +optional
	Error string `json:"error,omitempty"`
	// Items break a step down further: the repositories the "Helm
	// release" step's clone Job cloned, in order (#42).
	// +optional
	// +listType=atomic
	Items []StepItem `json:"items,omitempty"`
}

// StepItem is one part of a step, e.g. one repository of the clone.
type StepItem struct {
	// Name identifies the item, e.g. the repository URL.
	Name  string    `json:"name"`
	State StepState `json:"state"`
	// Error is why the item failed, e.g. git's own error output, with
	// any credentials in URLs removed.
	// +optional
	Error string `json:"error,omitempty"`
}

// RenderedWithStatus is the fingerprint of the chart and global settings
// that were used to render this instance's last successful apply (#240).
type RenderedWithStatus struct {
	// AgentHiveVersion is the AgentHive version that rendered the instance.
	// +optional
	AgentHiveVersion string `json:"agentHiveVersion,omitempty"`
	// ChartHash is the normalized content hash of the embedded
	// agenthive-instance chart (Chart.yaml version/appVersion stripped).
	// +optional
	ChartHash string `json:"chartHash,omitempty"`
	// HarnessHashes is per-category hashes of global settings that feed
	// rendering: capability images/resources, runtime image, routing,
	// built-in skills. Keyed by stable category name (e.g.
	// "capability.browser.image", "runtimeImage", "routing",
	// "skills.builtin"). Only categories that affect this agent's
	// rendered objects are included.
	// +optional
	HarnessHashes map[string]string `json:"harnessHashes,omitempty"`
}

// InstanceCapabilityStatus is the observed state of one capability on an
// instance (#324). Only written by the controller for capabilities with
// a chart or namespace of their own.
type InstanceCapabilityStatus struct {
	// Phase is Ready, Installing, Failed, Removing, Unknown.
	// +optional
	Phase string `json:"phase,omitempty"`
	// Message explains Phase, when there's something to say.
	// +optional
	Message string `json:"message,omitempty"`
	// Namespace is the capability's own namespace (e.g.
	// hive-<id>-sandbox, hive-<id>-pg) when it has one.
	// +optional
	Namespace string `json:"namespace,omitempty"`
}
