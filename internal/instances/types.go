// Package instances implements AgentHive's actual domain logic: turning
// an admin's form submission into a namespace + Secrets + a Helm release of
// charts/agenthive-instance, and reporting back what's running.
//
// Each instance is an AgentInstance custom resource (api/v1alpha1, issue
// #139). The API validates a change and writes it to the CR's spec; the
// AgentInstance controller (reconcile.go, #140) applies it and records the
// outcome, the apply's steps and the workload's phase in status (observe.go,
// #141). It acts only on new work -- a request, a spec generation, a
// failure to retry, an unfinished create, a deletion -- and on changes to
// the agents' StatefulSets and task Jobs, which it watches to keep the phase
// current and to capture finished tasks. It doesn't correct drift: nothing
// re-renders an instance unless it's edited. See docs/design/operator.md.
package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/actor"
)

// StoredSpec is the durable record AgentHive keeps for one instance --
// everything EXCEPT secret material itself. SSH keys and env-var values
// live in the credentials library (see internal/credentials) as named,
// reusable bundles; an instance only ever stores *which* bundles it's
// attached (SSHCredentialName/EnvCredentialNames below), never a copy of
// the values -- consistent with AgentHive's own storage never holding
// secret material, now just one hop further removed (the values live in
// the library's Secret, not even transiently in a request this package
// handles).
type StoredSpec struct {
	// EgressProxyApplied is observed state from AgentInstance status: whether
	// the currently running workload was rendered with the egress proxy.
	EgressProxyApplied bool     `json:"-"`
	EgressPresets      []string `json:"egressPresets,omitempty"`
	// EgressProxy is the owner's requested proxy preference. Fleet modes
	// determine its effective value through EffectiveEgressProxy.
	EgressProxy *bool    `json:"egressProxy,omitempty"`
	NoProxy     []string `json:"noProxy,omitempty"`
	// Tags are user-assigned labels stored on AgentInstance metadata.
	Tags []string `json:"tags,omitempty"`
	// ParentID links child instances to the orchestrator that created them.
	ParentID string `json:"parentId,omitempty"`
	// WebhookID associates one-shot task agents with their creating webhook.
	WebhookID string `json:"-"`
	// TaskTimeoutSeconds bounds a task Job from Job creation; zero means no deadline.
	TaskTimeoutSeconds int32 `json:"-"`
	// WebhookDeleteAfter is the completion-relative cleanup interval for webhook agents.
	WebhookDeleteAfter string `json:"-"`
	// Template is the display name of the template used at creation time.
	// It is informational only and never consulted for behavior.
	Template string `json:"template,omitempty"`
	// VolumeClaimNames preserve the Kubernetes PVC names across chart changes.
	// Empty entries resolve to <release>-<role> for newly created agents.
	VolumeClaimNames   map[string]string `json:"-"`
	Env                []EnvVar          `json:"env,omitempty"`
	TaskRecords        []TaskRecord      `json:"-"`
	DeletionProtection bool              `json:"deletionProtection"`
	// Name is the instance's display and lookup name (the {name} in
	// /api/instances/{name}, and the Store key). It is NOT a cluster object
	// name any more (issue #110) -- see ID/Namespace. Must still be a valid
	// DNS-1123 label (see ValidateName) since it appears in URLs and labels.
	Name string `json:"name"`

	// ID is a random identifier assigned once at Create (see identity.go)
	// and never changed. Namespace is always hive-<ID>: the namespace every
	// cluster object of this instance lives in, and its Helm release name
	// (releaseName). Every cluster-facing call uses Namespace, never Name.
	ID        string `json:"id"`
	Namespace string `json:"namespace"`

	// Owner is the subject that owns this instance (e.g. "local:alice",
	// "proxy:uuid", "none:"). Set at create time from the caller's
	// identity. Empty means unowned (treated as "none:").
	Owner string `json:"owner,omitempty"`

	// Provisioning is true from the moment Create reserves the name (by
	// writing this record, before touching the cluster) until the Helm
	// install finishes. A record stuck at true means Create was
	// interrupted (e.g. AgentHive restarted mid-create); Delete cleans it
	// up. Update/Restart/etc. refuse while it's set.
	Provisioning bool `json:"provisioning,omitempty"`
	Stopped      bool `json:"stopped,omitempty"`

	// AgentType selects which coding agent this instance runs (see
	// agents.go) -- create-only, deliberately absent from UpdateRequest.
	// Changing it in place would mean swapping the main container's
	// image, launch mechanism, and mount layout entirely (opencode's
	// `/home/opencode/...` paths vs Claude's `/home/claude/...`) under an
	// existing StatefulSet -- not something to support as an in-place
	// edit; recreate the instance instead.
	AgentType AgentType `json:"agentType"`

	// WorkloadName is the base name of this instance's agent workload --
	// StatefulSet, pod (<name>-0), Service, server-auth Secret, `app`
	// label -- resolved once at Create via agentWorkloadName (e.g.
	// "claude-01") and never changed after: a StatefulSet's name and its
	// PVC names are immutable. Empty means the instance predates issue
	// #38 and still runs under the old fixed "opencode" name -- see
	// workloadName(), which every lookup goes through instead of reading
	// this field directly.
	WorkloadName string `json:"workloadName,omitempty"`

	// RuntimeClassName optionally names a Kubernetes RuntimeClass (e.g.
	// "gvisor", "kata-qemu") to run this instance's pod under, instead of
	// the cluster's default container runtime (normally runc) -- see
	// AgentSettingsStore.ListRuntimeClasses, which the create/edit form
	// uses to show only what the cluster actually has configured, rather
	// than making an admin type a name from memory. Empty means omit
	// `runtimeClassName` from the pod spec entirely, i.e. the cluster's
	// own default. Unlike AgentType/StorageClassName, this is a plain pod
	// spec field, not baked into any StatefulSet volumeClaimTemplate, so
	// it's safe to change on an existing instance -- Update just rolls
	// the pod. AgentHive does no validation of its own beyond passing
	// this through: naming a RuntimeClass the target node doesn't
	// actually support fails at pod admission/scheduling, the same way a
	// typo'd StorageClassName would.
	RuntimeClassName       string `json:"runtimeClassName,omitempty"`
	ReadOnlyRootFilesystem bool   `json:"readOnlyRootFilesystem,omitempty"`
	// Labels are custom labels for agent pods (issue #1099).
	Labels map[string]string `json:"labels,omitempty"`

	// NodeSelector and Tolerations control pod scheduling (issue #793).
	// Only rendered when the admin setting allowNodeScheduling is true.
	// Non-empty values are rejected by the API when the setting is off,
	// and existing values are cleared on any edit when it's off.
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`
	Tolerations  []Toleration      `json:"tolerations,omitempty"`

	ImageRepository string `json:"imageRepository"`
	ImageTag        string `json:"imageTag"`

	// ToolsImageRepository/ToolsImageTag override the fleet-wide
	// agent-tools default (Settings panel / AgentSettingsStore.GetToolsImage)
	// for this instance specifically -- the toolbox image (see
	// agents/agent-tools/Dockerfile) delivered into the pod one of two
	// ways, see ToolsDeliveryMode below. Empty means "use the fleet-wide
	// default".
	ToolsImageRepository string `json:"toolsImageRepository"`
	ToolsImageTag        string `json:"toolsImageTag"`
	// FollowedToolboxImageID is empty for pinned and pre-follow agents.
	FollowedToolboxImageID string `json:"followedToolboxImageId,omitempty"`
	// FollowedToolboxImageName is populated on API responses from the current catalog.
	FollowedToolboxImageName string `json:"followedToolboxImageName,omitempty"`

	// ToolsDeliveryMode picks how the agent-tools image's contents reach
	// the main agent container: "" / "copy" (the default, and the only
	// option until this field existed) runs an agent-tools-copy
	// initContainer that `cp -a`s the image's filesystem into a plain
	// emptyDir; "image-volume" instead mounts the image directly via
	// Kubernetes' native Image Volume feature (spec.volumes[].image,
	// stable since 1.33) -- no init container, no copy step, the kubelet
	// mounts the OCI image's layers read-only in place. Image Volume is
	// NOT available on every cluster (needs kubelet/API-server support
	// for the feature -- confirmed empirically to differ between this
	// repo's own clusters), which is why this is a per-instance choice
	// rather than always preferring the newer mechanism: naming
	// "image-volume" on a cluster without it fails at pod admission the
	// same way an unsupported RuntimeClassName would. Safe to change on
	// an existing instance either direction -- a plain pod spec/volume
	// shape, not an immutable StatefulSet volumeClaimTemplate.
	ToolsDeliveryMode string `json:"-"`

	// ToolboxDisabled leaves the agent-tools toolbox out of this
	// instance's pod entirely (issue #102). The agent then has only the
	// always-mounted agent-runtime image (AgentSettingsStore.
	// GetRuntimeImage, agents/agent-runtime/Dockerfile) -- what the pod
	// needs to boot and serve its terminal, with no git, ssh, compilers,
	// package managers or kubectl/buildctl. Agent CLIs come from definitions. Stored inverted
	// (false = toolbox on) so every instance created before this field
	// existed keeps the toolbox without a migration. Capabilities that
	// call toolbox binaries (Capability.RequiresToolbox), repo clones and
	// an SSH credential are rejected while this is set -- see
	// validateToolbox. Safe to flip on an existing instance: it only adds
	// or removes a volume/initContainer, not anything immutable.
	ToolboxDisabled bool `json:"-"`

	StorageConfigSize    string `json:"storageConfigSize"`
	StorageDataSize      string `json:"storageDataSize"`
	StorageWorkspaceSize string `json:"storageWorkspaceSize"`
	// StorageHomeSize limits the temporary home folder (an emptyDir, #1396).
	// Empty means the fleet default, resolved at every render, so a changed
	// default reaches existing agents with their next Update.
	StorageHomeSize string `json:"storageHomeSize,omitempty"`
	// KeepHomeFolders are folders under home that survive a restart, relative
	// to home (".config"). They live on the data volume (#1092). Persistent
	// agents only; empty by default.
	KeepHomeFolders []string `json:"keepHomeFolders,omitempty"`
	// WorkspaceVolume is "persistent" (the default, a PVC-backed workspace)
	// or "ephemeral" (an emptyDir with a sizeLimit). Only valid with
	// mode == "task". Create-only: snapshotted at Create and cannot change
	// on Update or Re-run. Webhook-triggered tasks default to "ephemeral"
	// unless the target template sets it explicitly.
	WorkspaceVolume string `json:"workspaceVolume,omitempty"`

	// StorageClassName is a snapshot of the fleet-wide Settings-panel
	// default (AgentSettingsStore.GetStorageClassName) taken at Create
	// time -- create-only, like AgentType above, and for the same kind of
	// reason: it ends up on the StatefulSet's volumeClaimTemplates, which
	// Kubernetes treats as immutable after creation, so Update must carry
	// this forward unchanged rather than re-resolve today's global
	// setting. Empty means "cluster default" (the chart omits
	// storageClassName entirely in that case).
	StorageClassName string `json:"storageClassName"`

	// VolumeRetentionPolicy is "" / "delete" (the default, today's behavior)
	// or "retain" — when the instance is deleted, set
	// spec.persistentVolumeReclaimPolicy: Retain on the PVs backing its
	// config, data, workspace and code-server-data PVCs so they survive
	// namespace deletion as Released. Changeable via Update: it only
	// takes effect at delete time, not on the pod template. See
	// retainPersistentVolumes in provisioner.go.
	VolumeRetentionPolicy string `json:"volumeRetentionPolicy,omitempty"`

	// OpencodeConfigJSON stores the opencode.json seed. Create merges the
	// admin's JSON with any configured OpenCode gateway values once, then
	// the adapter renders this value verbatim. An empty value and no LLM
	// gateway means no seed file; an existing saved file on the config PVC
	// can still supply the agent's opencode.json.
	OpencodeConfigJSON string `json:"opencodeConfigJson"`

	// LLMBaseURL/LLMModels describe an LLM gateway (LiteLLM, or any OpenAI-/
	// Anthropic-API-compatible) proxy, available to every agent type (see
	// the "every service should work for all agent types" principle this
	// repo follows elsewhere -- buildkitd/registry/k8s-sandbox):
	// OpenCode's create path generates a provider.llm block from these
	// (see seedOpencodeConfig, `@ai-sdk/openai-compatible` per
	// opencode's own docs); Claude's branch reads buildValues' "llm"
	// block directly, as ANTHROPIC_BASE_URL (and ANTHROPIC_MODEL, from
	// LLMModels[0] -- Claude Code has no multi-model provider list).
	// A non-empty LLMBaseURL is both necessary and sufficient to
	// enable this for either agent type -- deliberately no separate
	// enabled flag (see seedOpencodeConfig's doc comment for why one
	// existed briefly and was removed: it was a pure footgun, confirmed
	// against a real instance where BaseURL/Models were filled in but
	// the separate checkbox wasn't, producing no opencode.json at all
	// with no obvious reason why).
	//
	// These two fields are typically filled in by the agent form copying
	// a Settings-panel LLMEndpoint the admin
	// pre-configured (see AgentSettingsStore.GetLLMEndpoints), but can
	// also be typed by hand. For OpenCode they seed opencode.json at
	// creation and later Update requests must leave them unchanged. For
	// Claude Code and Codex they continue to configure their provider
	// settings through Update. Once copied here, these fields are
	// the complete, standalone source of truth; editing or deleting the
	// saved endpoint afterward never retroactively changes an instance
	// that already copied its values.
	//
	// The API key itself is NOT one of these fields: it's supplied the
	// same way any other secret env var reaches the container, via an
	// attached env credential (see SSHCredentialName/EnvCredentialNames
	// below and internal/credentials) named exactly LLM_API_KEY for
	// opencode (the generated config references it as
	// `{env:LLM_API_KEY}`, opencode's own documented env-var-
	// substitution syntax) or ANTHROPIC_API_KEY for Claude (the same env
	// var Claude already uses to call the real Anthropic API directly --
	// now just pointed at the proxy's own virtual key instead). LLMModels
	// are the model names the gateway actually exposes (model_name in a LiteLLM config.yaml) --
	// opencode's own provider.models keys have to match those exactly,
	// there's no discovery/validation of this done here.
	LLMBaseURL string   `json:"llmBaseUrl,omitempty"`
	LLMModels  []string `json:"llmModels,omitempty"`

	// LLMSetDefault, when true, makes seedOpencodeConfig also set
	// opencode.json's top-level "model" key to "llm/<first
	// LLMModels entry>" -- opencode's own mechanism for which
	// provider/model a session starts with, distinct from merely making
	// the provider available (confirmed the hard way: configuring
	// provider.llm alone leaves a brand-new session on whatever
	// opencode's own default is, requiring the admin to pick the gateway's
	// model by hand in the UI/TUI at least once before it's used).
	//
	// Create-only by deliberate product decision, not a technical
	// constraint the way StorageClassName/AgentType are -- there's no
	// UpdateRequest field for this at all, so once an instance exists
	// this can't be flipped through the API; an opencodeConfigJson that
	// sets "model" itself always wins over it (seedOpencodeConfig
	// only fills "model" in when absent); after creation, edit the live
	// file in the agent's TTY to change it. Only meaningful alongside a
	// non-empty LLMBaseURL and at least one LLMModels entry;
	// otherwise it's simply a no-op. When it's false, seedOpencodeConfig
	// still names a configured model, the user's own providers first (see
	// configuredOpencodeModel).
	LLMSetDefault bool `json:"llmSetDefault,omitempty"`

	// IngressHost is the public hostname for opencode's own UI. Drives the
	// chart's httpRoute values (see buildValues) -- named "Ingress" for
	// historical/API-stability reasons, not because it's tied to the
	// classic Ingress resource specifically.
	IngressHost string `json:"ingressHost"`
	// IngressAuth is the auth mode for opencode's public web UI. Empty means Password.
	IngressAuth string `json:"ingressAuth,omitempty"`

	// CodeServerEnabled/CodeServerHost control the code-server (VS Code in
	// the browser) sidecar -- see charts/agenthive-instance/values.yaml's
	// codeServer block. CodeServerHost is the public hostname for IT
	// specifically, separate from IngressHost above.
	CodeServerEnabled bool   `json:"-"`
	CodeServerHost    string `json:"-"`

	// BrowserEnabled/BrowserHost control the in-pod Chromium browser
	// sidecar with a noVNC web UI (see charts/agenthive-instance/values.yaml's
	// browser block and capabilities.go's browserCapability) -- BrowserHost
	// is the public hostname for its web-VNC UI specifically; the CDP side
	// needs no host at all (the agent reaches it over localhost within the
	// pod). Mutually exclusive with BrowserHeadlessEnabled.
	BrowserEnabled bool   `json:"-"`
	BrowserHost    string `json:"-"`

	// BrowserHeadlessEnabled controls the headless Chromium browser
	// sidecar (CDP only, no noVNC web UI). Mutually exclusive with
	// BrowserEnabled. The agent drives it over CDP at localhost:9222.
	BrowserHeadlessEnabled bool `json:"-"`

	// OpencodeTerminalEnabled/OpencodeTerminalHost control the optional
	// ttyd+tmux terminal that runs alongside opencode's own native web UI
	// in the SAME container (see charts/agenthive-instance/values.yaml's
	// opencodeTerminal block) -- unlike CodeServerEnabled, this has no own
	// password: it reuses ServerPassword/TTYD_CREDENTIAL, the same one
	// already attached to this instance. Only meaningful for
	// AgentType == AgentOpenCode; the chart itself fails to render if
	// this is set true for AgentClaude, which already runs its terminal
	// unconditionally as the pod's only UI.
	OpencodeTerminalEnabled bool   `json:"-"`
	OpencodeTerminalHost    string `json:"-"`

	// BuildkitEnabled controls the bundled buildkitd Deployment+Service
	// (see charts/agenthive-instance/values.yaml's buildkit block, and the
	// skills/buildkitd skill it also gates -- see buildValues) -- lets
	// opencode build/push container images via `buildctl` despite having
	// no docker/podman itself. Unlike CodeServerEnabled, this is safe to
	// flip on an existing instance: buildkitd's own PVC is a plain
	// standalone PersistentVolumeClaim, not a StatefulSet
	// volumeClaimTemplate, so it isn't subject to that immutability
	// restriction.
	BuildkitEnabled bool `json:"-"`

	// RegistryEnabled controls the bundled registry:2 Deployment+Service
	// (see charts/agenthive-instance/values.yaml's registry block, and the
	// skills/registry skill it also gates) -- a default `buildctl` push
	// target when no other registry is configured, available to every
	// agent type the same way buildkitd is. Same immutability situation
	// as BuildkitEnabled: its PVC is a standalone PersistentVolumeClaim,
	// safe to flip either direction on an existing instance.
	RegistryEnabled bool `json:"-"`

	// K8sSandboxEnabled/K8sSandboxNamespace grant this instance's own
	// agent-sa ServiceAccount (see charts/agenthive-instance/templates/
	// agent-serviceaccount.yaml) `admin` ClusterRole access to a SEPARATE
	// namespace, always <Namespace>-sandbox (see sandboxNamespace) -- never
	// user-chosen since issue #110. See namespace.go's
	// ensureK8sSandbox. Unlike every other field here, this isn't just a
	// chart value: creating/tearing down K8sSandboxNamespace and its
	// RBAC is AgentHive's own job (ensureK8sSandbox/
	// teardownK8sSandbox), done directly against the Kubernetes API, not
	// through this instance's Helm release.
	//
	// K8sSandboxNamespace is read-only: set to sandboxNamespace() when the
	// sandbox is enabled, cleared back to "" when it's disabled.
	K8sSandboxEnabled   bool   `json:"-"`
	K8sSandboxNamespace string `json:"-"`

	// K8sAwarenessEnabled gates the skills/k8s-awareness skill (see
	// charts/agenthive-instance/values.yaml) -- purely informational,
	// unlike every other *Enabled field here: it has no Deployment,
	// container, or RBAC of its own at all, just a SKILL.md telling the
	// agent what its own hosting actually is (a pod, not Compose/a VM).
	// Safe to flip either direction on an existing instance.
	K8sAwarenessEnabled bool `json:"-"`

	// Capabilities is the per-capability settings map keyed by capability
	// id (e.g. "browser", "toolbox", "buildkit"). Each value is raw JSON
	// that may contain capability-specific settings. Nil means the flat
	// fields are the source of truth (legacy instances). Non-nil means the
	// map is authoritative and flat fields are derived aliases (#324).
	Capabilities map[string]json.RawMessage `json:"capabilities,omitempty"`

	// RepoURL/RepoRef record what (if anything) was git-cloned into
	// `workspace` at creation time -- see charts/agenthive-instance/
	// values.yaml's cloneRepo block and CreateRequest's own doc comment
	// on why this is create-only, with no Update equivalent at all.
	// Stored here purely as a historical record for display (e.g. "cloned
	// from: ...") -- editing these fields through the API does nothing;
	// buildValues still sends them on every Update so the chart keeps
	// rendering `workspace` the same way (standalone PVC vs.
	// volumeClaimTemplate) release-over-release, not because changing
	// them here would re-trigger anything.
	//
	// Legacy (pre-issue-#22) single-repo record: new instances store
	// Repos/CloneIntoSubdir below instead and leave these empty. Kept so
	// instances created before the multi-repo change keep displaying
	// (and keep rendering cloneRepo.enabled) correctly -- see
	// StoredSpec.cloneRepos.
	RepoURL string `json:"repoUrl,omitempty"`
	RepoRef string `json:"repoRef,omitempty"`

	// Repos/CloneIntoSubdir record the repositories cloned into
	// `workspace` at creation time (issue #22). Same create-only,
	// display-only shape as RepoURL/RepoRef above. CloneIntoSubdir only
	// matters for exactly one repo (two or more always get their own
	// /workspace/<name> subdirectory).
	Repos           []RepoSpec `json:"repos,omitempty"`
	CloneIntoSubdir bool       `json:"cloneIntoSubdir,omitempty"`

	// RestoredConfigFrom records which saved config (if any -- see
	// savedconfigs.go and CreateRequest.RestoreConfigFrom's own doc
	// comment) this instance's `config` PVC was restored from at create
	// time. Same "create-only, no Update equivalent, but buildValues
	// keeps sending it anyway" shape as RepoURL/RepoRef above and for the
	// identical reason: it drives restoreConfig.enabled, which picks
	// between a standalone PVC and the usual volumeClaimTemplate --
	// immutable on an existing StatefulSet either way.
	RestoredConfigFrom   string `json:"restoredConfigFrom,omitempty"`
	RestoredConfigFromID string `json:"restoredConfigFromId,omitempty"`

	ResourceRequestsCPU    string `json:"resourceRequestsCpu"`
	ResourceRequestsMemory string `json:"resourceRequestsMemory"`
	ResourceLimitsMemory   string `json:"resourceLimitsMemory"`
	ResourceLimitsCPU      string `json:"resourceLimitsCpu"`

	// Credential IDs are stable references; names are retained for display
	// and compatibility with existing clients. Empty means "none attached".
	SSHCredentialName   string   `json:"sshCredentialName,omitempty"`
	SSHCredentialID     string   `json:"sshCredentialId,omitempty"`
	EnvCredentialNames  []string `json:"envCredentialNames,omitempty"`
	EnvCredentialIDs    []string `json:"envCredentialIds,omitempty"`
	FileCredentialNames []string `json:"fileCredentialNames,omitempty"`
	FileCredentialIDs   []string `json:"fileCredentialIds,omitempty"`

	// DockerConfigCredentialNames retains the display names for one or more saved
	// registry credentials (credentials.KindRegistry) -- their
	// dockerconfigjson `auths` entries are merged into this instance's
	// own docker-config Secret (see Provisioner.applyCredentials/
	// credentials.Manager.MergedDockerConfigJSON), and buildValues points
	// the chart's dockerConfigSecretName at it, so buildctl (the
	// buildkitd sidecar; see BuildkitEnabled above) can push to an
	// authenticated registry like ghcr.io -- or pull from one registry
	// and push to another -- instead of only the unauthenticated
	// in-cluster one. Empty means "none attached" -- same convention as
	// EnvCredentialNames, including being safe to attach/detach/change on
	// an existing instance (plain Secret references, not anything
	// immutable).
	DockerConfigCredentialNames []string `json:"dockerConfigCredentialNames,omitempty"`
	// DockerConfigCredentialIDs is the handler-resolved internal bridge from
	// dockerConfigCredentialNames to capabilities.buildkit.registryCredentialIds.
	DockerConfigCredentialIDs []string `json:"-"`

	// CustomSkills lists the names of custom skills attached to this instance.
	// Unlike the capability booleans, this is a list of user-defined skill names
	// from the custom skill library (one SKILL.md each, managed via Harness).
	// Nil/empty means no custom skills attached.
	CustomSkills []string `json:"customSkills,omitempty"`

	// AppliedCustomSkills records the contentHash of each attached custom skill
	// at the time it was last applied (create or update). Used to detect when
	// a library skill has been edited and the instance needs an update to pick
	// up the change. Keyed by skill name.
	AppliedCustomSkills map[string]string `json:"appliedCustomSkills,omitempty"`

	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	UpdatedBy string    `json:"updatedBy,omitempty"`

	// Mode is "" / "persistent" (an always-on StatefulSet behind an
	// Ingress -- everything above this field) or "task" (a one-shot Job
	// that runs TaskInstructions through the agent's own non-interactive
	// CLI form and exits -- see charts/agenthive-instance/templates/
	// task-job.yaml). Create-only, like AgentType: switching a running
	// StatefulSet into a Job in place isn't something to support as an
	// in-place edit either.
	Mode string `json:"mode,omitempty"`

	// TaskInstructions is the prompt handed to the agent's one-shot CLI
	// invocation (opencode's `run [message..] --auto`, Claude's `-p
	// ... --dangerously-skip-permissions`) -- create-only, same reasoning
	// as RepoURL/RepoRef: there's no later request that could make a
	// Job's already-fixed args retroactively change. Only meaningful
	// when Mode == "task".
	TaskInstructions   string                  `json:"taskInstructions,omitempty"`
	TaskHandoff        *TaskHandoffRequest     `json:"taskHandoff,omitempty"`
	TaskHandoffSummary *TaskModeHandoffSummary `json:"-"`

	// TaskRun is the monotonically increasing run counter for task-mode
	// instances (issue #194). Absent (zero) is treated as run 1 for
	// backwards compatibility. The controller uses this to distinguish a new Job from the previous one.
	TaskRun int `json:"taskRun,omitempty"`

	// TaskStatus/TaskOutput/TaskCompletedAt are the one deliberate
	// exception to this struct otherwise being pure admin-set desired
	// state: a Job's logs are an ephemeral resource (gone once its pod/
	// namespace is cleaned up), so the controller (taskresult.go) -- not
	// Create/Update's request-merge path -- writes these once the Job
	// reaches a terminal state. TaskStatus is "Running" (set at Create
	// time, when Mode == "task"), "Succeeded", or "Failed". TaskOutput is
	// the task's captured pod log, truncated to a size cap (see
	// taskwatcher.go) so it's always safe to inline in the normal
	// Instance JSON response with no pagination/streaming needed. All
	// three are empty/nil for a persistent (Mode != "task") instance.
	// TaskStartedAt is the agent container's startedAt (not the Job's
	// startTime), set by the observe loop as soon as the container is
	// running or terminated.
	TaskStatus      string         `json:"taskStatus,omitempty"`
	TaskOutput      string         `json:"taskOutput,omitempty"`
	TaskStartedAt   *time.Time     `json:"taskStartedAt,omitempty"`
	TaskPod         *TaskPodStatus `json:"-"` // surfaced at Instance.taskPod, never part of spec
	LastRestart     *LastRestart   `json:"-"` // surfaced at Instance.lastRestart, never part of spec
	TaskCompletedAt *time.Time     `json:"taskCompletedAt,omitempty"`
	// TaskEndedBy is "handoff" when the handoff watcher ended a task-mode
	// agent (valid handoff + idle/near-deadline), or empty for normal exit.
	TaskEndedBy string `json:"taskEndedBy,omitempty"`

	// ReconcileError and Deleting are read from the AgentInstance's
	// status and metadata (issue #140), for the instance's phase. Never
	// part of the record or the API's spec view.
	ReconcileError string `json:"-"`
	Deleting       bool   `json:"-"`
	// Backup is set while a backup of the agent runs (agenthive.io/backup).
	Backup *BackupState `json:"-"`
	// Restored is the hold of a record restored from a backup (#994):
	// "pending" until the controller connects it, "not-deployed" when its
	// namespace was gone. Empty for every other record.
	Restored string `json:"-"`
	// BackupFill is set while a restore fills a new agent's volumes from
	// a backup file (#1077): the fill's token, then "done".
	BackupFill string `json:"-"`
	// RequestID is the latest change asked for (the request annotation),
	// ObservedRequest the latest the controller handled, and
	// ReplacedStuckPods what that one replaced (issue #147).
	RequestID         string                `json:"-"`
	ObservedRequest   string                `json:"-"`
	ReplacedStuckPods []StuckPodReplacement `json:"-"`
	// WorkloadPhase/Message, Steps and Conditions are the controller's
	// view (status), for the API's instance view (issue #141).
	WorkloadPhase       string                       `json:"-"`
	StatusPhase         string                       `json:"-"`
	WorkloadMessage     string                       `json:"-"`
	LastRunAgentImageCR string                       `json:"-"`
	Steps               []v1alpha1.Step              `json:"-"`
	StepsRequest        string                       `json:"-"`
	Conditions          []metav1.Condition           `json:"-"`
	HostConflicts       []v1alpha1.HostConflictEntry `json:"-"`
	// RenderedWithCR is the fingerprint from the CR status, populated
	// by crToSpec, used for update-available detection (#240).
	RenderedWithCR *v1alpha1.RenderedWithStatus `json:"-"`
	// BuildkitCertExpiresCR is the server cert NotAfter from the CR
	// status, populated by crToSpec, used for cert expiry detection (#281).
	BuildkitCertExpiresCR *metav1.Time `json:"-"`
	// BuildkitIsolationCR is the isolation mode buildkitd was last
	// applied with (status.buildkitIsolation), populated by crToSpec.
	BuildkitIsolationCR string `json:"-"`
	// ObservedTaskRun is the taskRun the controller last applied,
	// populated by crToSpec (issue #194).
	ObservedTaskRun int `json:"-"`
	// CapabilitiesStatus is the per-capability observed state from the
	// CR status, populated by crToSpec (#324).
	CapabilitiesStatus map[string]v1alpha1.InstanceCapabilityStatus `json:"-"`
}

func volumeClaimName(spec StoredSpec, role string) string {
	if name := spec.VolumeClaimNames[role]; name != "" {
		return name
	}
	return spec.releaseName() + "-" + role
}

// EnvVar is a visible, non-secret environment variable supplied by the user.
type EnvVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

var envNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func validateCustomEnv(vars []EnvVar) error {
	if len(vars) > 10 {
		return fmt.Errorf("at most 10 custom environment variables are allowed")
	}
	seen := map[string]bool{}
	for _, v := range vars {
		if !envNamePattern.MatchString(v.Name) {
			return fmt.Errorf("invalid environment variable name %q", v.Name)
		}
		if seen[v.Name] {
			return fmt.Errorf("duplicate environment variable name %q", v.Name)
		}
		seen[v.Name] = true
		if strings.HasPrefix(v.Name, "AGENTHIVE_") {
			return fmt.Errorf("environment variable %q is managed by AgentHive", v.Name)
		}
		if len([]byte(v.Value)) > 4096 {
			return fmt.Errorf("environment variable %q exceeds 4096 bytes", v.Name)
		}
	}
	return nil
}

// TaskRecord is bounded metadata for a persistent agent task. Prompt and
// output contents are stored separately from AgentInstance status.
type TaskRecord struct {
	ID             string                  `json:"id"`
	Kind           string                  `json:"kind,omitempty"`
	Status         string                  `json:"status"`
	CreatedAt      *time.Time              `json:"createdAt,omitempty"`
	StartedAt      *time.Time              `json:"startedAt,omitempty"`
	CompletedAt    *time.Time              `json:"completedAt,omitempty"`
	RequestedBy    string                  `json:"requestedBy,omitempty"`
	Preview        string                  `json:"preview,omitempty"`
	Workdir        string                  `json:"workdir,omitempty"`
	TimeoutSeconds int                     `json:"timeoutSeconds,omitempty"`
	ExitCode       *int                    `json:"exitCode,omitempty"`
	EndedBy        string                  `json:"endedBy,omitempty"`
	PodUID         string                  `json:"podUid,omitempty"`
	Reason         string                  `json:"reason,omitempty"`
	QueuedCount    int                     `json:"queuedCount,omitempty"`
	SessionID      string                  `json:"sessionId,omitempty"`
	Continuable    bool                    `json:"continuable,omitempty"`
	ContinuedFrom  string                  `json:"continuedFrom,omitempty"`
	Handoff        *TaskHandoffSummary     `json:"handoff,omitempty"`
	AutoContinue   *TaskAutoContinueStatus `json:"autoContinue,omitempty"`
	HandoffBody    string                  `json:"-"`
	HandoffDetail  *TaskHandoff            `json:"-"`
}

type TaskRequest struct {
	Instructions    string                   `json:"instructions"`
	Repos           []RepoSpec               `json:"repos,omitempty"`
	Workdir         string                   `json:"workdir,omitempty"`
	TimeoutSeconds  int                      `json:"timeoutSeconds,omitempty"`
	ContinueTask    string                   `json:"continueTask,omitempty"`
	Handoff         *TaskHandoffRequest      `json:"handoff,omitempty"`
	AutoContinue    *TaskAutoContinueRequest `json:"autoContinue,omitempty"`
	sessionID       string
	continuedFrom   string
	handoffMaxBytes int
	OpenCodeTitle   string `json:"-"`
	Kind            string `json:"-"`
	ContinueSession bool   `json:"-"`
}

// TaskAutoContinueRequest asks the task runner to start further rounds when
// a round ends without writing a handoff.
type TaskAutoContinueRequest struct {
	MaxRounds int `json:"maxRounds"`
}

// TaskAutoContinueStatus reports the progress and terminal reason of a task's
// auto-continue chain.
type TaskAutoContinueStatus struct {
	MaxRounds  int    `json:"maxRounds"`
	Round      int    `json:"round"`
	StopReason string `json:"stopReason,omitempty"`
}

type TaskSummary struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind,omitempty"`
	Status      string     `json:"status"`
	StartedAt   *time.Time `json:"startedAt,omitempty"`
	Preview     string     `json:"preview,omitempty"`
	QueuedCount int        `json:"queuedCount,omitempty"`
}

// Toleration mirrors corev1.Toleration fields used for pod scheduling
// (issue #793). Only the fields relevant to user configuration are exposed.
type Toleration struct {
	Key               string `json:"key,omitempty"`
	Operator          string `json:"operator,omitempty"`
	Value             string `json:"value,omitempty"`
	Effect            string `json:"effect,omitempty"`
	TolerationSeconds *int64 `json:"tolerationSeconds,omitempty"`
}

// CreateRequest is the full payload the "new instance" form submits,
// StoredSpec plus the secret material that only ever flows through to a
// Kubernetes Secret, never into AgentHive's own store.
type CreateRequest struct {
	// Webhook lifecycle fields are set only by the webhook receiver, never by API clients.
	WebhookID          string `json:"-"`
	TaskTimeoutSeconds int32  `json:"-"`
	WebhookDeleteAfter string `json:"-"`
	// backupFill is set by RestoreNewAgent only (#1077).
	backupFill    string
	EgressPresets *[]string `json:"egressPresets,omitempty"`
	EgressProxy   *bool     `json:"egressProxy,omitempty"`
	NoProxy       *[]string `json:"noProxy,omitempty"`
	// EgressProxyInherited is set only by the API for child creates through
	// an instance key. It preserves the parent's effective/applied state.
	EgressProxyInherited bool `json:"-"`
	// SkipEgressProxyPreferenceValidation is set only when the preference came
	// from a saved template, a backup or the parent agent rather than the
	// current create request.
	SkipEgressProxyPreferenceValidation bool `json:"-"`
	// TemplateOpenSSH and TemplateOpenEnvKeys are set only by template save validation.
	// They are excluded from JSON so API callers cannot bypass setup checks.
	TemplateOpenSSH     bool     `json:"-"`
	TemplateOpenEnvKeys []string `json:"-"`
	ParentID            string   `json:"-"`
	Template            string   `json:"-"`
	TemplateID          string   `json:"-"`
	Tags                []string `json:"tags,omitempty"`
	Env                 []EnvVar `json:"env,omitempty"`
	DeletionProtection  bool     `json:"deletionProtection,omitempty"`
	Name                string   `json:"name"`

	// AgentType: empty defaults to "opencode" (see resolveAgentType) --
	// unlike most other *Enabled-style fields, there's no UpdateRequest
	// counterpart at all. See StoredSpec.AgentType for why.
	AgentType string `json:"agentType,omitempty"`

	// RuntimeClassName: empty means the cluster's default container
	// runtime. See StoredSpec.RuntimeClassName's doc comment -- also
	// settable on UpdateRequest below, unlike AgentType, since this
	// doesn't touch anything immutable.
	RuntimeClassName       string `json:"runtimeClassName,omitempty"`
	ReadOnlyRootFilesystem bool   `json:"readOnlyRootFilesystem,omitempty"`
	// Labels are custom labels for agent pods (issue #1099).
	Labels map[string]string `json:"labels,omitempty"`

	// NodeSelector and Tolerations control pod scheduling (issue #793).
	// Rejected by the API when allowNodeScheduling is false.
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`
	Tolerations  []Toleration      `json:"tolerations,omitempty"`

	ImageRepository string `json:"imageRepository"`
	ImageTag        string `json:"imageTag"`

	// ToolsImageRepository/ToolsImageTag override the fleet-wide
	// agent-tools default (Settings panel / AgentSettingsStore.GetToolsImage)
	// for this instance specifically -- the init-container-copied toolbox
	// (see agents/agent-tools/Dockerfile), not the main agent image above.
	// Empty means "use the fleet-wide default".
	ToolsImageRepository     string `json:"toolsImageRepository"`
	ToolsImageTag            string `json:"toolsImageTag"`
	FollowedToolboxImageID   string `json:"-"`
	FollowedToolboxImageName string `json:"-"`

	StorageConfigSize    string `json:"storageConfigSize"`
	StorageDataSize      string `json:"storageDataSize"`
	StorageWorkspaceSize string `json:"storageWorkspaceSize"`
	// StorageHomeSize limits the temporary home folder (an emptyDir, #1396).
	// Empty means the fleet default, resolved at every render, so a changed
	// default reaches existing agents with their next Update.
	StorageHomeSize string `json:"storageHomeSize,omitempty"`
	// KeepHomeFolders are folders under home that survive a restart, relative
	// to home (".config"). They live on the data volume (#1092). Persistent
	// agents only; empty by default.
	KeepHomeFolders []string `json:"keepHomeFolders,omitempty"`

	// WorkspaceVolume: "persistent" (default, PVC-backed) or "ephemeral"
	// (emptyDir with sizeLimit). Only valid with mode == "task".
	WorkspaceVolume string `json:"workspaceVolume,omitempty"`

	// VolumeRetentionPolicy: "" / "delete" (default, volumes deleted with
	// the instance) or "retain" (PVs survive namespace deletion). See
	// StoredSpec.VolumeRetentionPolicy.
	VolumeRetentionPolicy string `json:"volumeRetentionPolicy,omitempty"`

	OpencodeConfigJSON string `json:"opencodeConfigJson"`

	// See StoredSpec's doc comment on these same two field names for the
	// generated config shape, why a non-empty LLMBaseURL alone is
	// what enables this, and why there's no LLMAPIKey field here --
	// attach an env credential named LLM_API_KEY (EnvCredentialNames
	// below) instead.
	LLMBaseURL string   `json:"llmBaseUrl,omitempty"`
	LLMModels  []string `json:"llmModels,omitempty"`

	// LLMSetDefault: nil defaults to false, same reasoning as
	// CodeServerEnabled/BuildkitEnabled above -- an opt-in extra. See
	// StoredSpec.LLMSetDefault's doc comment for what it actually
	// does and why it's deliberately absent from UpdateRequest below:
	// this is a create-time-only decision, by design.
	LLMSetDefault *bool `json:"llmSetDefault,omitempty"`

	// IngressHost and the three capability hosts below are tri-state
	// (issue #110): omitted/null means "use the default"
	// (hive-<id>-<suffix>.<domain>, when a default domain is configured --
	// see applyDefaultHosts), "" means "no public hostname", anything else
	// is used as-is.
	IngressHost *string `json:"ingressHost,omitempty"`
	IngressAuth *string `json:"ingressAuth,omitempty"`

	// DefaultHosts lists surface names ("ingress", "opencodeTerminal",
	// "codeServer", "browser") for which the server should generate the
	// default hostname (hive-<id>-<suffix>.<domain>) when the host field
	// is omitted. The create dialog uses this because it can't build the
	// hostname itself (the instance ID doesn't exist yet). If no domain is
	// configured the request is rejected with 400. An unknown value is 400.
	// Listing a surface whose capability is disabled is silently ignored.
	DefaultHosts []string `json:"defaultHosts,omitempty"`

	// RepoURL optionally git-clones a repo into `workspace` at creation
	// time, via a Helm pre-install hook Job -- see
	// charts/agenthive-instance/values.yaml's cloneRepo block. Deliberately
	// has no counterpart on UpdateRequest: this is create-only, by
	// design, not an oversight -- a Helm pre-install hook only ever runs
	// once, on the initial install, so there's nothing a later "change
	// this field" call could actually make happen. Leave empty to skip
	// cloning entirely (the workspace PVC just starts empty, as before
	// this field existed). RepoRef is the branch/tag to check out
	// (`git clone --branch`); empty means the remote's default branch.
	// For a private repo, attach an SSH credential (SSHCredentialName
	// below) and use an SSH clone URL -- there's no HTTPS-token auth path
	// here yet.
	//
	// Legacy single-repo form: still accepted (folded into Repos when
	// Repos is empty), but Repos/CloneIntoSubdir below is the real API.
	RepoURL string `json:"repoUrl,omitempty"`
	RepoRef string `json:"repoRef,omitempty"`

	// Repos lists every SSH repository to clone into `workspace` at
	// creation time (issue #22) -- create-only, same as RepoURL above.
	// Only SSH URLs are accepted, and an SSH credential
	// (SSHCredentialName) is required whenever Repos is non-empty; that
	// one key is used for every repo. With exactly one repo, it lands in
	// /workspace itself unless CloneIntoSubdir is set
	// (/workspace/<repo-name>); with two or more, each always gets its
	// own /workspace/<repo-name>, and two repos producing the same
	// directory name are rejected.
	Repos           []RepoSpec `json:"repos,omitempty"`
	CloneIntoSubdir bool       `json:"cloneIntoSubdir,omitempty"`

	// RestoreConfigFrom optionally names a saved config (see
	// savedconfigs.go's SavedConfig, saved via SaveConfig/the "Save
	// config" instance action) to restore into this brand-new instance's
	// `config` PVC instead of starting it empty -- login + session
	// history (Claude/Codex) or config files (opencode) carried forward
	// across a delete/create, see issue #3. Only valid for a
	// persistent-mode instance with a ConfigHomePath (Create rejects any
	// other combination), and the saved config's own AgentType must match
	// -- a Claude tarball can't restore into a Codex instance, the home
	// paths and file shapes differ entirely. Create-only, like RepoURL/
	// RepoRef above and for the same reason (it's resolved into a
	// standalone PVC before the chart's own immutable volumeClaimTemplate
	// shape is ever decided) -- leave empty for a normal, empty config
	// PVC.
	RestoreConfigFrom   string `json:"restoreConfigFrom,omitempty"`
	RestoreConfigFromID string `json:"restoreConfigFromId,omitempty"`

	ResourceRequestsCPU    string `json:"resourceRequestsCpu"`
	ResourceRequestsMemory string `json:"resourceRequestsMemory"`
	ResourceLimitsMemory   string `json:"resourceLimitsMemory"`
	ResourceLimitsCPU      string `json:"resourceLimitsCpu"`

	// ServerPassword is opencode's own HTTP basic-auth password (thin
	// guard, see charts/agenthive-instance/values.yaml). Left empty, the
	// provisioner generates a random one. Not part of the credentials
	// library -- it's intrinsic to this one instance, not something
	// meant to be reused across several.
	ServerPassword string `json:"serverPassword,omitempty"`

	// SSHCredentialName optionally names a saved SSH credential (see
	// internal/credentials) to attach -- its current value is copied into
	// this instance's own ssh Secret at create time. Leave empty to skip
	// SSH entirely.
	SSHCredentialName string `json:"sshCredentialName,omitempty"`
	SSHCredentialID   string `json:"sshCredentialId,omitempty"`

	// EnvCredentialNames optionally names one or more saved env-var
	// bundles to attach; their values are merged (later names in the list
	// win on a key collision) into this instance's own env Secret.
	EnvCredentialNames  []string `json:"envCredentialNames,omitempty"`
	EnvCredentialIDs    []string `json:"envCredentialIds,omitempty"`
	FileCredentialNames []string `json:"fileCredentialNames,omitempty"`
	FileCredentialIDs   []string `json:"fileCredentialIds,omitempty"`

	// DockerConfigCredentialNames retains the display names for one or more saved
	// registry credentials (see StoredSpec's own doc comment) to attach
	// -- their merged dockerconfigjson is copied into this instance's own
	// docker-config Secret at create time. Leave empty to skip entirely
	// (buildctl pushes only work against an unauthenticated registry,
	// e.g. this instance's own RegistryEnabled one, until this is set).
	DockerConfigCredentialNames []string `json:"dockerConfigCredentialNames,omitempty"`
	// DockerConfigCredentialIDs is the handler-resolved internal bridge from
	// dockerConfigCredentialNames to capabilities.buildkit.registryCredentialIds.
	DockerConfigCredentialIDs []string `json:"-"`

	// CustomSkills lists the names of custom skills to attach.
	// These must exist in the custom skill library (400 if any name doesn't exist).
	CustomSkills []string `json:"customSkills,omitempty"`

	// Capabilities is the per-capability settings map keyed by capability
	// id (e.g. "browser", "toolbox", "buildkit"). Each value is a JSON object
	// with capability-specific settings. Presence = enabled, {} = defaults,
	// absent = off.
	Capabilities map[string]json.RawMessage `json:"capabilities,omitempty"`

	// Mode: empty/"persistent" (the default) is today's always-on
	// StatefulSet; "task" is a one-shot Job -- see StoredSpec.Mode.
	// Create-only, like AgentType -- no UpdateRequest counterpart.
	Mode string `json:"mode,omitempty"`

	// TaskInstructions is required when Mode == "task" (Create rejects
	// task mode without it) and ignored otherwise. See
	// StoredSpec.TaskInstructions. Create-only -- no UpdateRequest
	// counterpart, for the same reason RepoURL/RepoRef have none.
	TaskInstructions string              `json:"taskInstructions,omitempty"`
	TaskHandoff      *TaskHandoffRequest `json:"taskHandoff,omitempty"`
}

// UpdateRequest mirrors CreateRequest for an existing instance. Most fields
// follow "set/replace if non-empty, leave the existing value alone
// otherwise". The two credential-reference fields use an explicit
// present/absent distinction instead (see their own comments) so a
// multi-select UI can unambiguously detach everything, not just add.
type UpdateRequest struct {
	EgressPresets *[]string           `json:"egressPresets,omitempty"`
	EgressProxy   *bool               `json:"egressProxy,omitempty"`
	NoProxy       *[]string           `json:"noProxy,omitempty"`
	TaskHandoff   *TaskHandoffRequest `json:"taskHandoff,omitempty"`
	// nil keeps existing tags; an empty list clears them.
	Tags []string `json:"tags"`
	// nil keeps existing values; non-nil replaces them, including an empty list.
	Env                []EnvVar `json:"env"`
	DeletionProtection *bool    `json:"deletionProtection,omitempty"`
	// RuntimeClassName: empty means "leave as-is" (same firstNonEmpty
	// convention as IngressHost -- same limitation too: no way to
	// explicitly clear it back to the cluster default through Update,
	// only change it to a different named RuntimeClass). See
	// StoredSpec.RuntimeClassName's doc comment.
	RuntimeClassName       string `json:"runtimeClassName"`
	ReadOnlyRootFilesystem *bool  `json:"readOnlyRootFilesystem,omitempty"`
	// nil keeps existing labels; non-nil replaces them, including an empty map.
	Labels *map[string]string `json:"labels,omitempty"`

	// NodeSelector: nil means "leave as-is"; non-nil replaces (nil map
	// keeps, empty map clears). Tolerations: nil means "leave as-is";
	// non-nil replaces (empty slice clears). Both are rejected with
	// non-empty values when allowNodeScheduling is false.
	NodeSelector *map[string]string `json:"nodeSelector,omitempty"`
	Tolerations  []Toleration       `json:"tolerations"`

	ImageRepository string `json:"imageRepository"`
	ImageTag        string `json:"imageTag"`

	// ToolsImageRepository/ToolsImageTag override the fleet-wide
	// agent-tools default (Settings panel / AgentSettingsStore.GetToolsImage)
	// for this instance specifically -- the toolbox image delivered into
	// the pod one of two ways, see ToolsDeliveryMode below. Empty means
	// "use the fleet-wide default".
	ToolsImageRepository string `json:"toolsImageRepository"`
	ToolsImageTag        string `json:"toolsImageTag"`
	// PinToolsImage explicitly pins the currently rendered version.
	PinToolsImage bool `json:"pinToolsImage,omitempty"`

	StorageConfigSize    string `json:"storageConfigSize"`
	StorageDataSize      string `json:"storageDataSize"`
	StorageWorkspaceSize string `json:"storageWorkspaceSize"`

	// StorageHomeSize: nil means "leave as-is"; "" goes back to the fleet
	// default (#1396).
	StorageHomeSize *string `json:"storageHomeSize,omitempty"`
	// KeepHomeFolders: nil means "leave as-is"; a non-nil slice, including an
	// empty one, replaces the list (#1092).
	KeepHomeFolders []string `json:"keepHomeFolders"`

	// WorkspaceVolume: non-empty attempts to change it (always rejected
	// with 400 since it's create-only).
	WorkspaceVolume string `json:"workspaceVolume,omitempty"`

	// VolumeRetentionPolicy: nil means "leave as-is"; a non-nil pointer
	// sets it ("" or "delete" for deletion, "retain" to keep PVs). See
	// StoredSpec.VolumeRetentionPolicy.
	VolumeRetentionPolicy *string `json:"volumeRetentionPolicy,omitempty"`

	// OpencodeConfigJSON: nil means "leave as-is"; a non-nil empty
	// string clears the custom config (issue #65 -- with a plain string
	// there was no way to remove it once set). The UI sends it only when
	// the admin actually changed the editor's content.
	OpencodeConfigJSON *string `json:"opencodeConfigJson,omitempty"`

	// LLMBaseURL: empty means "leave as-is" (same firstNonEmpty
	// convention as IngressHost -- same limitation too: there's no way
	// to explicitly clear it back to disabled through Update, only
	// change it to a different non-empty URL). LLMModels: nil means
	// "leave as-is", a non-nil slice (including empty) replaces the full
	// set -- same present/absent convention as EnvCredentialNames, for
	// the same reason (a multi-value UI field needs to be able to
	// express "none" explicitly, not just "add").
	LLMBaseURL string   `json:"llmBaseUrl,omitempty"`
	LLMModels  []string `json:"llmModels"`

	// IngressHost: nil (field omitted) means "leave as-is"; a non-nil
	// pointer sets it ("" removes the hostname, non-empty replaces it).
	// This pointer semantics allows clearing a host, which was impossible
	// with the previous plain string (where "" meant "keep current").
	IngressHost *string `json:"ingressHost,omitempty"`
	IngressAuth *string `json:"ingressAuth,omitempty"`

	ResourceRequestsCPU           string `json:"resourceRequestsCpu"`
	ResourceRequestsMemory        string `json:"resourceRequestsMemory"`
	ResourceLimitsMemory          string `json:"resourceLimitsMemory"`
	ResourceLimitsCPU             string `json:"resourceLimitsCpu"`
	resourceRequestsCPUPresent    bool
	resourceRequestsMemoryPresent bool
	resourceLimitsCPUPresent      bool
	resourceLimitsMemoryPresent   bool

	ServerPassword string `json:"serverPassword,omitempty"`

	// SSHCredentialName: nil (key omitted from the JSON body) means "leave
	// whatever's currently attached alone"; a non-nil pointer -- including
	// one pointing at "" -- replaces it (an empty string detaches SSH
	// entirely). Using a pointer here, unlike StoredSpec's plain string,
	// is exactly what makes "explicitly detach" expressible at all.
	SSHCredentialName *string `json:"sshCredentialName,omitempty"`
	SSHCredentialID   *string `json:"sshCredentialId,omitempty"`

	// EnvCredentialNames: nil (field omitted) means "leave the current set
	// alone"; a non-nil slice -- including an empty one -- REPLACES the
	// full attached set (not merged/appended). The UI always sends the
	// complete desired set on every save, since that's the natural shape
	// of a multi-select.
	EnvCredentialNames  []string `json:"envCredentialNames"`
	EnvCredentialIDs    []string `json:"envCredentialIds"`
	FileCredentialNames []string `json:"fileCredentialNames"`
	FileCredentialIDs   []string `json:"fileCredentialIds"`

	// DockerConfigCredentialNames: nil (field omitted) means "leave the
	// current set alone"; a non-nil slice -- including an empty one --
	// REPLACES the full attached set (not merged/appended). Same
	// present/absent convention as EnvCredentialNames above, for the
	// same reason.
	DockerConfigCredentialNames []string `json:"dockerConfigCredentialNames"`
	DockerConfigCredentialIDs   []string `json:"-"`

	// CustomSkills: nil (field omitted) means "leave the current set alone";
	// a non-nil slice -- including an empty one -- REPLACES the full attached
	// set (not merged/appended). Same present/absent convention as
	// EnvCredentialNames above.
	CustomSkills []string `json:"customSkills"`

	// Capabilities is the per-capability settings map keyed by capability
	// id. On update, a key with an object merges that capability's settings;
	// a key with `null` removes the capability entirely.
	Capabilities map[string]json.RawMessage `json:"capabilities,omitempty"`
}

func updateResourceField(value, current string, present bool) string {
	if present {
		return value
	}
	return firstNonEmpty(value, current)
}

// Phase is the coarse lifecycle state reported to the UI. Always computed
// live from the cluster (see status.go) -- never stored, so it can't go
// stale the way a cached status field would the moment anything changes
// the StatefulSet/namespace out from under AgentHive.
type Phase string

const (
	PhaseProvisioning Phase = "Provisioning"
	PhaseRunning      Phase = "Running"
	PhaseDegraded     Phase = "Degraded"
	PhaseDeleting     Phase = "Deleting"
	// PhaseUpdating: an accepted change the controller hasn't finished
	// applying yet (issue #147).
	PhaseUpdating Phase = "Updating"
	// PhaseStopping/PhaseStopped/PhaseStarting are the lifecycle
	// transitions for shut-down agents (issue #220).
	PhaseStopping Phase = "Stopping"
	PhaseStopped  Phase = "Stopped"
	PhaseStarting Phase = "Starting"
	// PhaseBackingUp: the agent is stopped for a backup (issue #1076).
	PhaseBackingUp Phase = "BackingUp"
	// PhaseRestoring: restored from a backup, waiting to be connected to
	// the agent in its namespace (#994).
	PhaseRestoring Phase = "Restoring"
	// PhaseNotDeployed: restored from a backup without its namespace; it
	// has a record and a name, and nothing in the cluster until started.
	PhaseNotDeployed Phase = "NotDeployed"
	PhaseUnknown     Phase = "Unknown"
	// PhaseSucceeded/PhaseFailed are task-mode-only terminal phases (see
	// status.go's computeTaskStatus) -- a persistent instance never
	// reports either.
	PhaseSucceeded Phase = "Succeeded"
	PhaseFailed    Phase = "Failed"
)

// Instance is what the API returns: the stored desired config plus live
// status.
type Instance struct {
	AgentImageChange       *AgentImageChange         `json:"agentImageChange,omitempty"`
	WebhookID              string                    `json:"webhookId,omitempty"`
	EffectiveEgressPresets []string                  `json:"effectiveEgressPresets,omitempty"`
	TaskHandoff            *TaskModeHandoffSummary   `json:"taskHandoff,omitempty"`
	Spec                   StoredSpec                `json:"spec"`
	ToolsDeliveryMode      string                    `json:"toolsDeliveryMode"`
	SystemTags             []string                  `json:"systemTags"`
	ChildCount             int                       `json:"childCount"`
	Volumes                map[string]InstanceVolume `json:"volumes,omitempty"`
	CredentialRefs         []CredentialReference     `json:"credentialRefs,omitempty"`
	ActiveTask             *TaskSummary              `json:"activeTask,omitempty"`
	Phase                  Phase                     `json:"phase"`
	AgentReady             bool                      `json:"agentReady"`
	Message                string                    `json:"message,omitempty"`
	URL                    string                    `json:"url,omitempty"`
	CodeServerURL          string                    `json:"codeServerUrl,omitempty"`
	BrowserURL             string                    `json:"browserUrl,omitempty"`
	OpencodeTerminalURL    string                    `json:"opencodeTerminalUrl,omitempty"`
	// SurfaceURLs lists the exposed surfaces of extension capabilities
	// (code-server, web-share, ...), generically; see SurfaceURL.
	SurfaceURLs           []SurfaceURL       `json:"surfaceUrls,omitempty"`
	SurfaceAuthIssues     []SurfaceAuthIssue `json:"surfaceAuthIssues,omitempty"`
	SurfaceAuthAvailable  bool               `json:"surfaceAuthAvailable"`
	SurfaceAuthReasonCode string             `json:"surfaceAuthReasonCode,omitempty"`
	SurfaceAuthReason     string             `json:"surfaceAuthReason,omitempty"`

	// TerminalEnabled says whether this instance has a ttyd+tmux
	// terminal at all: always for agent types whose profile sets
	// TerminalAlwaysOn (Claude Code, Codex CLI), otherwise only when
	// Spec.OpencodeTerminalEnabled is set. Display-only -- the Hive map's
	// terminal hex reads it instead of hardcoding agent type names.
	TerminalEnabled bool `json:"-"`

	// ToolboxEnabled is !Spec.ToolboxDisabled -- display-only, so the
	// Hive map's toolbox hex and the edit dialog don't each have to know
	// the stored field is inverted.
	ToolboxEnabled bool `json:"-"`

	// CloneTargets is the resolved clone plan (what was cloned where),
	// derived from Spec.Repos (or the legacy Spec.RepoURL) for display.
	CloneTargets []CloneTarget `json:"cloneTargets,omitempty"`

	// TaskStatus/TaskOutput/TaskCompletedAt mirror StoredSpec's own
	// fields of the same name verbatim -- surfaced here too (not just
	// inside Spec) purely so the frontend can read them the same way it
	// already reads Phase/Message/URL, without reaching into Spec for
	// task-specific fields and everything else from the top level.
	TaskStatus      string         `json:"taskStatus,omitempty"`
	TaskOutput      string         `json:"taskOutput,omitempty"`
	TaskStartedAt   *time.Time     `json:"taskStartedAt,omitempty"`
	TaskPod         *TaskPodStatus `json:"taskPod,omitempty"`
	TaskCompletedAt *time.Time     `json:"taskCompletedAt,omitempty"`
	TaskEndedBy     string         `json:"taskEndedBy,omitempty"`

	// LastRestart is why the agent's container or pod last ended without
	// anyone asking for it (#1396). Persistent agents only; absent when that
	// never happened.
	LastRestart *LastRestart `json:"lastRestart,omitempty"`

	// SkillsOutdated lists custom skill names whose current library content hash
	// differs from the hash recorded in AppliedCustomSkills. Empty means all
	// attached skills are up to date. Only meaningful for persistent instances
	// (task mode is one-shot, never reports outdated).
	SkillsOutdated []string `json:"skillsOutdated,omitempty"`

	// ReplacedStuckPods is only set on an Update response: agent pods
	// that were stuck in a failure state on the old template and were
	// deleted so the StatefulSet recreates them from the new one (issue
	// #37, stuckpod.go). Empty on every other response.
	ReplacedStuckPods []StuckPodReplacement `json:"replacedStuckPods,omitempty"`

	// RequestID is the latest change accepted for this instance (every
	// POST/PUT/DELETE returns it), ObservedRequestID the latest one the
	// controller finished, and ApplyError why that attempt failed (the
	// controller keeps retrying). A change is done once
	// observedRequestId == requestId; ReplacedStuckPods then lists the
	// pods it replaced (issue #147).
	RequestID         string `json:"requestId,omitempty"`
	ObservedRequestID string `json:"observedRequestId,omitempty"`
	ApplyError        string `json:"applyError,omitempty"`

	// Steps are the latest apply's progress, and Conditions the detailed
	// state (Applied, Ready), from the controller (issue #141).
	Steps          []v1alpha1.Step    `json:"steps,omitempty"`
	StepsRequestID string             `json:"stepsRequestId,omitempty"`
	Conditions     []metav1.Condition `json:"conditions,omitempty"`

	// HostConflicts lists hostname collisions detected at runtime
	// (issue #106). Populated by the controller and served on GET.
	HostConflicts []v1alpha1.HostConflictEntry `json:"hostConflicts,omitempty"`

	// Embedded so restartPending/pendingReasons/restarting sit at the top
	// level of the JSON, next to phase -- see restart.go (issue #48).
	RestartState

	// UpdateAvailable is set when the current chart or Harness settings
	// differ from what the instance was last rendered with (#240). Absent
	// when the instance is up to date or in task mode.
	UpdateAvailable *UpdateAvailable `json:"updateAvailable,omitempty"`

	// PodSecurityLevel is the Pod Security Standard enforcement level for
	// this instance's namespace: "restricted", "baseline", or "privileged".
	// Computed from the spec by podSecurityFor (shared with the namespace
	// label logic so the two can never drift).
	PodSecurityLevel string `json:"podSecurityLevel"`

	// PodSecurityReasons explains why the level is not "restricted"
	// (e.g. "browser: runs as root with added capabilities"). Empty for
	// "restricted" instances.
	PodSecurityReasons []string `json:"podSecurityReasons,omitempty"`

	// BuildkitIsolation is the effective buildkit isolation mode
	// ("rootless", "kata", or "privileged") when buildkit is enabled.
	// Empty string when buildkit is disabled.
	BuildkitIsolation string `json:"buildkitIsolation,omitempty"`

	// CapabilitiesStatus is the per-capability observed state for
	// capabilities with a chart or namespace of their own (#324).
	// Populated from the CR status by crToSpec.
	CapabilitiesStatus map[string]v1alpha1.InstanceCapabilityStatus `json:"capabilitiesStatus,omitempty"`

	// Capabilities is the per-capability settings map for display and editing
	// (#324). Populated from the spec's Capabilities map after normalization.
	Capabilities map[string]json.RawMessage `json:"capabilities,omitempty"`

	// EffectiveMaxChildren is the resolved child limit for agenthive-access:
	// the agent's own maxChildren if set, otherwise the fleet
	// defaultMaxChildren (default 3). Only present when the capability is
	// enabled. Computed by the same logic as checkChildLimit so the API,
	// the UI, and the server enforcement can never drift.
	EffectiveMaxChildren *int `json:"effectiveMaxChildren,omitempty"`
}

type SurfaceAuthIssue struct {
	Capability string `json:"capability"`
	Key        string `json:"key"`
	Code       string `json:"code"`
	Reason     string `json:"reason"`
}

// InstanceVolume is the observed state of one persistent volume claim.
type InstanceVolume struct {
	ClaimName        string `json:"claimName"`
	RequestedSize    string `json:"requestedSize,omitempty"`
	Capacity         string `json:"capacity,omitempty"`
	StorageClassName string `json:"storageClassName,omitempty"`
	ResizePending    bool   `json:"resizePending"`
}

// CredentialReference reports the caller's access to a credential attached
// to an instance. It contains metadata only; credential material is never
// included in an instance response.
type CredentialReference struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	State   string   `json:"state"`
	EnvKeys []string `json:"envKeys,omitempty"`
}

// ---- Field gating (issue #228) ----

// FieldGatedError is returned when a non-admin attempts to set a field
// that is admin-only or not allowed by the current user-field-gating settings.
type FieldGatedError struct {
	Fields []string // JSON field names, e.g. ["ingressHost", "buildkitEnabled"]
	Detail string   // human-readable detail (allowed values, etc.)
}

func (e *FieldGatedError) Error() string {
	s := fmt.Sprintf("not allowed for your role: %s", strings.Join(e.Fields, ", "))
	if e.Detail != "" {
		s += "; " + e.Detail
	}
	return s
}

// UpdateAvailable describes what update is available for an instance
// that was rendered with outdated chart or global settings (#240).
type UpdateAvailable struct {
	// RenderedBy is the AgentHive version that last rendered this instance.
	RenderedBy string `json:"renderedBy"`
	// Current is the current AgentHive version.
	Current string `json:"current"`
	// Reasons lists human-readable reasons, e.g. "instance chart changed",
	// "browser resources", "runtime image", "routing", "built-in skills",
	// "rendered by an older AgentHive".
	Reasons []string `json:"reasons"`
}

// ---- Actor context key (issue #223) ----

// WithActor returns a context carrying the actor string.
func WithActor(ctx context.Context, a string) context.Context {
	return actor.With(ctx, a)
}

// ActorFrom returns the actor string from ctx, or "" if not set.
func ActorFrom(ctx context.Context) string {
	return actor.From(ctx)
}

// Reasons for LastRestart.
const (
	RestartReasonEvicted   = "evicted"
	RestartReasonOOMKilled = "oomKilled"
	RestartReasonExited    = "exited"
)

// LastRestart describes the last unplanned end of a persistent agent's
// container or pod (#1396).
type LastRestart struct {
	Reason string `json:"reason"`
	// Message is a sentence for people, for example "the home folder exceeded
	// its 10Gi limit".
	Message string `json:"message"`
	// ExitCode is the agent container's exit code; absent for an eviction.
	ExitCode *int      `json:"exitCode,omitempty"`
	At       time.Time `json:"at"`
}
