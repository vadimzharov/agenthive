package instances

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/version"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/agenthivetls"
	"github.com/vadimzharov/agenthive/internal/apikeys"
	"github.com/vadimzharov/agenthive/internal/helmutil"
	"github.com/vadimzharov/agenthive/internal/platformenv"
	"github.com/vadimzharov/agenthive/internal/podadditions"
	"github.com/vadimzharov/agenthive/internal/role"
	ahversion "github.com/vadimzharov/agenthive/internal/version"
	"golang.org/x/sync/singleflight"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Provisioner is AgentHive's whole domain layer: given a request from
// the API handlers, it talks to the Kubernetes API directly (namespaces,
// quotas, network policies, the ssh/env Secrets, the desired-state Store)
// and to Helm (via helmutil.Installer) for the opencode-instance release
// itself. creds resolves credential-library references (SSHCredentialName/
// EnvCredentialNames) to actual secret values at apply time -- see
// applyCredentials in secrets.go. restConfig is only needed for Exec
// (shell.go): remotecommand.NewSPDYExecutor takes the raw *rest.Config
// directly, not the typed clientset k8s already is.
type Provisioner struct {
	chatRunOnce              sync.Once
	chatRunCh                chan struct{}
	k8s                      kubernetes.Interface
	liveStateReader          LiveStateReader
	dyn                      dynamic.Interface
	helm                     *helmutil.Installer
	store                    *Store
	creds                    CredentialReader
	agentSettings            *AgentSettingsStore
	savedConfigs             *SavedConfigStore
	cfg                      ProvisionerConfig
	networkPolicyMu          sync.Mutex
	networkPolicySetting     atomic.Pointer[NetworkPolicySetting]
	networkPolicyInitialized atomic.Bool
	restConfig               *rest.Config
	configEditors            configEditors
	workspaceSessions        workspaceSessions
	workspaceLifecycleMu     sync.Mutex
	customSkills             *CustomSkillManager
	instanceKeys             *apikeys.Store
	instanceKeyAudit         func(context.Context, string, StoredSpec, string, string, error)
	childCreateLocks         sync.Map
	taskLocksMu              sync.Mutex
	taskLocks                map[string]*agentTaskLock
	taskStateLocksMu         sync.Mutex
	taskStateLocks           map[string]*agentTaskStateLock
	proxySwitchLocksMu       sync.Mutex
	proxySwitchLocks         map[string]*agentTaskStateLock
	taskReadTimeoutsMu       sync.Mutex
	taskReadTimeouts         map[string]time.Time
	ownerQuotaLocks          sync.Map
	parentDeletes            sync.Map
	// extensionRenderer builds podadditions for extension capabilities
	// from AgentCapability CRs (issue #325). Nil if not set.
	extensionRenderer *ExtensionRenderer
	workloadClient    client.Client
	definitionClient  client.Client
	definitionNS      string
	capabilityCharts  capabilityChartInstaller
	internalTLS       *agenthivetls.Controller
	taskExecutor      TaskExec
	// backups tracks this process's backup streams; backupOps replaces
	// the cluster operations in tests.
	backups   backupRuns
	fills     backupFills
	backupOps backupOps
	// backupConnectWait overrides backupConnectWait in tests.
	backupConnectWait time.Duration
	// Cached server version for feature-gate checks (e.g. native
	// sidecars require >= 1.29). Populated lazily; only successful
	// results are cached so a transient discovery error at startup
	// does not permanently disable the feature gate.
	serverVersionMu sync.Mutex
	serverVersion   *version.Version
	// hostCache is a shared, lazily-refreshed index of all Ingress and
	// HTTPRoute hostnames cluster-wide (issue #106).
	hostCache *hostnameCache
	// ciliumCRDExists is set once at startup by CheckCiliumCRD, which runs
	// concurrently with the controller's applyCreate/applyUpdate, hence atomic.
	ciliumCRDExists        atomic.Bool
	ciliumDiscoveryKnown   atomic.Bool
	instanceListMu         sync.Mutex
	renderHookMu           sync.RWMutex
	beforeRender           func(context.Context, StoredSpec) error
	afterRender            func(context.Context, StoredSpec) error
	instanceListCache      []*Instance
	instanceListCacheUntil time.Time
	instanceListCacheRole  string
	instanceListGeneration uint64
	instanceListFlight     singleflight.Group
	buildCacheResets       sync.Map
}

type agentTaskLock struct {
	mu   sync.Mutex
	refs int
}

type agentTaskStateLock struct {
	sem  chan struct{}
	refs int
}

// SetBeforeRenderHook installs a control-plane callback before an agent Helm
// release is installed or upgraded. It is used to prepare cross-namespace
// routes before the agent's own route settings are re-rendered.
func (p *Provisioner) SetBeforeRenderHook(fn func(context.Context, StoredSpec) error) {
	p.renderHookMu.Lock()
	p.beforeRender = fn
	p.renderHookMu.Unlock()
}

func (p *Provisioner) runBeforeRenderHook(ctx context.Context, spec StoredSpec) error {
	p.renderHookMu.RLock()
	fn := p.beforeRender
	p.renderHookMu.RUnlock()
	if fn != nil {
		return fn(ctx, spec)
	}
	return nil
}

// SetAfterRenderHook installs a control-plane callback after a successful
// agent Helm install or upgrade.
func (p *Provisioner) SetAfterRenderHook(fn func(context.Context, StoredSpec) error) {
	p.renderHookMu.Lock()
	p.afterRender = fn
	p.renderHookMu.Unlock()
}

func (p *Provisioner) runAfterRenderHook(ctx context.Context, spec StoredSpec) error {
	p.renderHookMu.RLock()
	fn := p.afterRender
	p.renderHookMu.RUnlock()
	if fn != nil {
		return fn(ctx, spec)
	}
	return nil
}

// SetInstanceChangeNotifier installs a callback invoked after an instance
// status write. Notifications are hints; readers must re-fetch the instance.
func (p *Provisioner) SetInstanceChangeNotifier(fn func(string)) {
	p.store.SetChangeNotifier(fn)
}

const instanceListCacheTTL = 2 * time.Second

func (p *Provisioner) invalidateInstanceList() {
	p.instanceListMu.Lock()
	p.instanceListGeneration++
	p.instanceListCache = nil
	p.instanceListCacheUntil = time.Time{}
	p.instanceListCacheRole = ""
	p.instanceListMu.Unlock()
}

var ErrChildLimit = errors.New("concurrent child limit reached")
var ErrOwnerQuotaLimit = errors.New("owner agent quota reached")

type OwnerQuotaLimitError struct{ Used, Limit int }

func (e *OwnerQuotaLimitError) Error() string {
	return fmt.Sprintf("agent quota reached: %d of %d agents in use", e.Used, e.Limit)
}

func (e *OwnerQuotaLimitError) Unwrap() error { return ErrOwnerQuotaLimit }

func (p *Provisioner) SetInstanceKeyStore(store *apikeys.Store) { p.instanceKeys = store }

func (p *Provisioner) effectiveAgentResourceDefaults(ctx context.Context, id AgentType) (AgentDefinitionResources, error) {
	if p.agentSettings == nil {
		return AgentDefinitionResources{RequestsCPU: defaultAgentRequestsCPU, RequestsMemory: defaultAgentRequestsMemory, LimitsMemory: defaultAgentLimitsMemory}, nil
	}
	return p.agentSettings.GetEffectiveDefinitionResources(ctx, string(id))
}

func (p *Provisioner) SetInstanceKeyAudit(fn func(context.Context, string, StoredSpec, string, string, error)) {
	p.instanceKeyAudit = fn
}

func (p *Provisioner) revokeInstanceKey(ctx context.Context, spec StoredSpec) error {
	if p.instanceKeys == nil {
		return nil
	}
	id, err := p.instanceKeys.InstanceKeyID(ctx, spec.ID)
	if err != nil {
		return err
	}
	err = p.instanceKeys.RevokeInstanceKey(ctx, spec.ID, spec.Namespace)
	if p.instanceKeyAudit != nil && id != "" {
		p.instanceKeyAudit(ctx, "revoke", spec, id, ActorFrom(ctx), err)
	}
	return err
}

// SyncInstanceKeys removes the registered keys of agents that are gone or no
// longer use ah, and registers the key an agent still has when its
// registration is missing. Up to v0.10.8, every start removed the keys of
// agents that have Chat without AgentHive access.
func (p *Provisioner) SyncInstanceKeys(ctx context.Context) error {
	if p.instanceKeys == nil {
		return nil
	}
	if err := p.instanceKeys.SweepInstanceKeys(ctx, func(ctx context.Context, id string) (bool, error) {
		spec, err := p.GetStoredSpecByID(ctx, id)
		if errors.Is(err, ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return agentGetsAH(*spec), nil
	}); err != nil {
		return err
	}
	specs, err := p.store.ListSpecs(ctx)
	if err != nil {
		return err
	}
	for _, spec := range specs {
		if !agentGetsAH(spec) || spec.Restored != "" || spec.Namespace == "" {
			continue
		}
		id, err := p.instanceKeys.InstanceKeyID(ctx, spec.ID)
		if err != nil {
			return err
		}
		if id != "" {
			continue
		}
		switch id, err = p.instanceKeys.RegisterInstanceKey(ctx, spec.ID, spec.Namespace, "agenthive-access: orchestrator"); {
		case errors.Is(err, apikeys.ErrNoInstanceKey):
			// The agent is still being created, or its next edit issues a key.
		case err != nil:
			log.Printf("instance %q (%s): registering its API key: %v", spec.Name, spec.ID, err)
		default:
			log.Printf("instance %q (%s): registered its API key %s again", spec.Name, spec.ID, id)
		}
	}
	return nil
}

func (p *Provisioner) issueInstanceKey(ctx context.Context, spec StoredSpec) error {
	if p.instanceKeys == nil {
		return nil
	}
	id, err := p.instanceKeys.IssueInstanceKey(ctx, spec.ID, spec.Namespace, "agenthive-access: orchestrator")
	if p.instanceKeyAudit != nil && id != "" {
		p.instanceKeyAudit(ctx, "issue", spec, id, ActorFrom(ctx), err)
	}
	return err
}

func (p *Provisioner) AuditInstanceKey(ctx context.Context, action string, spec StoredSpec, keyID string, err error) {
	if p.instanceKeyAudit != nil && keyID != "" {
		p.instanceKeyAudit(ctx, action, spec, keyID, ActorFrom(ctx), err)
	}
}

func NewProvisioner(k8s kubernetes.Interface, dyn dynamic.Interface, restConfig *rest.Config, helm *helmutil.Installer, store *Store, creds CredentialReader, agentSettings *AgentSettingsStore, savedConfigs *SavedConfigStore, cfg ProvisionerConfig, customSkills *CustomSkillManager) *Provisioner {
	p := &Provisioner{k8s: k8s, liveStateReader: directLiveStateReader{client: k8s}, dyn: dyn, restConfig: restConfig, helm: helm, store: store, creds: creds, agentSettings: agentSettings, savedConfigs: savedConfigs, cfg: cfg, customSkills: customSkills}
	if store != nil {
		store.setOnChange(func(string) { p.invalidateInstanceList() })
	}
	mode := cfg.NetworkPolicyMode
	if mode == "" {
		mode = "open"
	}
	p.networkPolicySetting.Store(&NetworkPolicySetting{Mode: mode, IngressFrom: append([]NetworkPolicyPeer(nil), cfg.IngressFrom...)})
	p.workspaceSessions.started = time.Now()
	// Assign only a non-nil installer: a nil *helmutil.Installer stored in
	// the interface would be a typed nil, pass the "== nil" checks, and
	// panic on the first chart call.
	if helm != nil {
		p.capabilityCharts = helm
	}
	p.hostCache = newHostnameCache(p.buildHostIndex)
	return p
}

// SetLiveStateReader changes only the read path used by list response
// assembly. Reconciliation and mutation paths continue to use p.k8s.
func (p *Provisioner) SetLiveStateReader(reader LiveStateReader) {
	if reader != nil {
		p.liveStateReader = reader
	}
}

// KubernetesClient returns the direct client for wiring read overlays. Callers
// must not use it for list-response reads after installing a LiveStateReader.
func (p *Provisioner) KubernetesClient() kubernetes.Interface { return p.k8s }

// DynamicClient and RESTConfig expose the direct clients used by control-plane
// maintenance operations such as encrypted backups.
func (p *Provisioner) DynamicClient() (dynamic.Interface, error) {
	if p.dyn != nil {
		return p.dyn, nil
	}
	return nil, errors.New("dynamic Kubernetes client is unavailable")
}
func (p *Provisioner) DefaultToolsDeliveryMode() string {
	return firstNonEmpty(p.cfg.DefaultToolsDeliveryMode, "copy")
}

func (p *Provisioner) RESTConfig() (*rest.Config, error) {
	if p.restConfig == nil {
		return nil, errors.New("Kubernetes REST config is unavailable")
	}
	return rest.CopyConfig(p.restConfig), nil
}

// SetCapabilityClient sets the controller-runtime client used to read
// AgentCapability CRs for extension rendering. Only needed for extension
// capabilities from AgentCapability objects (#325).
func (p *Provisioner) SetCapabilityClient(c client.Client, namespace string) {
	p.extensionRenderer = NewExtensionRenderer(c, namespace)
}

// SetWorkloadClient sets the controller-runtime cached client used to list
// Deployments and StatefulSets for workload readiness checks (#395).
func (p *Provisioner) SetWorkloadClient(c client.Client) {
	p.workloadClient = c
}

// SetDefinitionClient injects the single source used for built-in definition lookups.
func (p *Provisioner) SetDefinitionClient(c client.Client, namespace string) {
	p.definitionClient, p.definitionNS = c, namespace
	installDefinitionLookup(p)
}

// AgentDefinitionSpec returns the validated runtime definition for an agent.
func (p *Provisioner) AgentDefinitionSpec(ctx context.Context, agentType AgentType) (*v1alpha1.AgentDefinitionSpec, error) {
	if p.definitionClient != nil {
		definition, ok := p.validAgentDefinition(ctx, agentType)
		if !ok {
			return nil, fmt.Errorf("agent definition %q is unavailable or invalid", agentType)
		}
		return definition.Spec.DeepCopy(), nil
	}
	if seed := builtInSeedSpec(agentType); seed != nil {
		return seed.DeepCopy(), nil
	}
	return nil, fmt.Errorf("agent definition %q is unavailable", agentType)
}

func (p *Provisioner) validateAgentDefinition(ctx context.Context, agentType AgentType) error {
	if p.definitionClient == nil {
		return nil
	}
	var d v1alpha1.AgentDefinition
	if err := p.definitionClient.Get(ctx, types.NamespacedName{Namespace: p.definitionNS, Name: string(agentType)}, &d); err != nil {
		return fmt.Errorf("agent definition %q is unavailable: %w", agentType, err)
	}
	c := apiMeta.FindStatusCondition(d.Status.Conditions, "Valid")
	if c == nil || c.Status != metav1.ConditionTrue {
		reason := "definition has not been validated"
		if c != nil {
			reason = c.Reason + ": " + c.Message
		}
		return fmt.Errorf("agent definition %q is invalid: %s", d.Name, reason)
	}
	return nil
}

// validateAgentDefinitionMode rejects a mode the agent's definition doesn't
// list in spec.modes (#865). Returns nil when the definition isn't found or
// has no modes (backward compatible: missing modes means both are supported).
func (p *Provisioner) validateAgentDefinitionMode(ctx context.Context, agentType AgentType, mode string) error {
	def, ok := p.validAgentDefinition(ctx, agentType)
	if !ok {
		return nil
	}
	if len(def.Spec.Modes) == 0 {
		return nil
	}
	for _, m := range def.Spec.Modes {
		if m == mode {
			return nil
		}
	}
	return fmt.Errorf("agent %q does not support %s mode (supported: %s)", def.Spec.DisplayName, mode, strings.Join(def.Spec.Modes, ", "))
}

// agentProfile reads the validated definition at the runtime boundary. The
// legacy registry fallback is only for isolated unit fixtures without an
// injected definition client; production instances use validated definitions.
func (p *Provisioner) agentProfile(ctx context.Context, agentType AgentType) AgentProfile {
	if p.definitionClient == nil {
		return agentProfiles[agentType]
	}
	var d v1alpha1.AgentDefinition
	if err := p.definitionClient.Get(ctx, types.NamespacedName{Namespace: p.definitionNS, Name: string(agentType)}, &d); err != nil {
		return AgentProfile{}
	}
	c := apiMeta.FindStatusCondition(d.Status.Conditions, "Valid")
	if c == nil || c.Status != metav1.ConditionTrue {
		return AgentProfile{}
	}
	profile := AgentProfile{DisplayName: d.Spec.DisplayName, ConfigHomePath: d.Spec.Paths.Config, ConfigOwner: d.Spec.User.Name, ConfigSaveExcludes: append([]string(nil), d.Spec.SaveConfig.Excludes...), TerminalAlwaysOn: d.Spec.Interactive != nil && d.Spec.Interactive.Terminal != nil}
	if d.Spec.Adapter == "opencode" {
		profile.SupportsOpencodeConfig = true
	}
	for _, f := range d.Spec.Files {
		if f.Path == "/etc/codex/config.toml" {
			profile.SupportsCodexConfig = true
		}
	}
	return profile
}

// SetInternalTLSController enables CA publication before an agent release is installed.
func (p *Provisioner) SetInternalTLSController(c *agenthivetls.Controller) { p.internalTLS = c }

// SetSavedConfigStore sets the saved config store on an existing Provisioner.
func (p *Provisioner) SetSavedConfigStore(s *SavedConfigStore) {
	p.savedConfigs = s
}

func resolveCreateStorageSizes(req CreateRequest, defaults StorageDefaults, cfg ProvisionerConfig) StorageDefaults {
	return StorageDefaults{
		StorageConfigSize:      firstNonEmpty(req.StorageConfigSize, defaults.StorageConfigSize, cfg.DefaultStorageConfigSize),
		StorageDataSize:        firstNonEmpty(req.StorageDataSize, defaults.StorageDataSize, cfg.DefaultStorageDataSize),
		StorageWorkspaceSize:   firstNonEmpty(req.StorageWorkspaceSize, defaults.StorageWorkspaceSize, cfg.DefaultStorageWorkspaceSize),
		TemporaryWorkspaceSize: firstNonEmpty(defaults.TemporaryWorkspaceSize, cfg.DefaultTemporaryWorkspaceSize),
	}
}

// CreateTemplateDefaults returns values that Create would fill when the
// corresponding request fields are omitted. Save-as-template uses this to
// avoid pinning values that were only materialized while creating an agent.
func (p *Provisioner) CreateTemplateDefaults(ctx context.Context, agentType AgentType) (map[string]string, error) {
	storage, err := p.agentSettings.GetStorageDefaults(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving default storage sizes: %w", err)
	}
	toolsRepository, toolsTag, err := p.agentSettings.GetToolsImage(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving default tools image: %w", err)
	}
	requestsCPU, requestsMemory, limitsMemory, err := p.agentSettings.GetResourceDefaults(ctx, agentType)
	if err != nil {
		return nil, fmt.Errorf("resolving default resources for agentType %q: %w", agentType, err)
	}
	sizes := resolveCreateStorageSizes(CreateRequest{}, storage, p.cfg)
	return map[string]string{
		"toolsImageRepository":   toolsRepository,
		"toolsImageTag":          toolsTag,
		"resourceRequestsCpu":    requestsCPU,
		"resourceRequestsMemory": requestsMemory,
		"resourceLimitsMemory":   limitsMemory,
		"storageConfigSize":      sizes.StorageConfigSize,
		"storageDataSize":        sizes.StorageDataSize,
		"storageWorkspaceSize":   sizes.StorageWorkspaceSize,
		"volumeRetentionPolicy":  normalizeRetention(""),
	}, nil
}

// SetAgentSettings sets the agent settings store on an existing Provisioner.
func (p *Provisioner) SetAgentSettings(s *AgentSettingsStore) {
	p.agentSettings = s
}

// loadExtensionEntries returns the list of valid AgentCapability CRs as
// CapabilityInfo entries, for use in capability validation and lookup.
func (p *Provisioner) loadExtensionEntries(ctx context.Context) []CapabilityInfo {
	if p.extensionRenderer == nil {
		return nil
	}
	entries, _ := ExtensionCatalogEntries(ctx, p.extensionRenderer.capClient, p.extensionRenderer.capNamespace, true, UserFieldGatingSettings{}, HarnessCapabilityLabels{}, nil)
	return entries
}

var ErrAlreadyExists = fmt.Errorf("instance already exists")
var ErrNotFound = fmt.Errorf("instance not found")
var ErrDeletionProtected = fmt.Errorf("deletion protection is on; turn it off first")
var ErrProtectedChildren = errors.New("one or more child instances have deletion protection enabled")
var ErrDeleting = fmt.Errorf("instance is being deleted")

// ErrProvisioning means the instance's Create is still running (the
// controller finishes an interrupted one). Only Delete is allowed; a
// create that failed can be edited, to fix it.
var ErrProvisioning = fmt.Errorf("this instance is still being created -- wait for it to finish (if creating it fails, you can edit it to fix it)")

// ErrFollowedToolboxImageRequirements means an updated followed toolbox image
// no longer provides tools required by the instance's enabled capabilities.
var ErrFollowedToolboxImageRequirements = errors.New("followed toolbox image cannot be applied")

// Create validates a brand new instance, reserves its name and record,
// and waits for the controller to provision it (issue #140):
//
//  1. Every validation that needs no cluster writes -- these come back as
//     a 4xx before anything exists.
//  2. Pick a random ID whose namespace (and sandbox namespace) is free.
//  3. Reserve the name and write the record (Provisioning), with a
//     create-only write: of two concurrent Creates for one name, only one
//     Reserve succeeds.
//  4. The controller creates the namespace, sandbox, quotas, policies,
//     secrets, restored config and the Helm release, and clears
//     Provisioning. Create waits for that and returns the result.
//
// If AgentHive dies at any point after 3, the controller finishes the
// create when it's back. A cluster-side failure leaves the instance
// listed as Failed (no rollback); the controller keeps retrying.
func (p *Provisioner) Create(ctx context.Context, req CreateRequest, wait bool) (*Instance, error) {
	defer p.invalidateInstanceList()
	var err error
	var selectedToolboxImageID string
	req.Capabilities, req.ToolsImageRepository, req.ToolsImageTag, selectedToolboxImageID, err = p.agentSettings.resolveToolboxCatalogName(ctx, req.Capabilities, req.ToolsImageRepository, req.ToolsImageTag)
	if err != nil {
		return nil, err
	}
	if selectedToolboxImageID != "" {
		req.FollowedToolboxImageID = selectedToolboxImageID
	}
	if _, toolboxEnabled := req.Capabilities["toolbox"]; toolboxEnabled && req.FollowedToolboxImageID == "" && req.ToolsImageRepository == "" && req.ToolsImageTag == "" {
		images, _, catalogErr := p.agentSettings.GetHarnessToolImages(ctx)
		if catalogErr != nil {
			return nil, fmt.Errorf("reading toolbox catalog: %w", catalogErr)
		}
		for _, image := range images {
			if image.IsDefault {
				req.FollowedToolboxImageID = image.ID
				req.FollowedToolboxImageName = image.Name
				req.ToolsImageRepository, req.ToolsImageTag = image.Repository, image.Tag
				break
			}
		}
	}
	if req.FollowedToolboxImageID != "" && req.FollowedToolboxImageName == "" {
		images, _, catalogErr := p.agentSettings.GetHarnessToolImages(ctx)
		if catalogErr != nil {
			return nil, fmt.Errorf("reading toolbox catalog: %w", catalogErr)
		}
		for _, image := range images {
			if image.ID == req.FollowedToolboxImageID {
				req.FollowedToolboxImageName = image.Name
				break
			}
		}
	}
	owner := EffectiveOwner(ActorFrom(ctx))
	quotaRelease := func() {}
	if actor.RoleFrom(ctx) != "admin" {
		// Always acquire the owner quota lock before the parent child lock.
		// This is the global lock order for create paths.
		release := p.lockOwnerQuota(owner)
		var releaseOnce sync.Once
		quotaRelease = func() { releaseOnce.Do(release) }
		defer quotaRelease()
		if err := p.checkOwnerQuota(ctx, owner); err != nil {
			return nil, err
		}
	}
	if err := p.validateCreateNodeScheduling(ctx, req); err != nil {
		return nil, err
	}
	if req.backupFill != "" {
		// A restore preserves the labels from its validated backup even when
		// the setting is off. They remain stored and are omitted from renders.
		if err := validateCustomPodLabels(req.Labels); err != nil {
			return nil, err
		}
	} else if err := p.validateCreateCustomPodLabels(ctx, req.Labels); err != nil {
		return nil, err
	}
	tags, err := ValidateTags(req.Tags)
	if err != nil {
		return nil, err
	}
	req.Tags = tags
	if req.ParentID != "" {
		release, err := p.lockChildCreate(ctx, req.ParentID)
		if err != nil {
			return nil, err
		}
		defer release()
		if err := validateInstanceChildRequest(req); err != nil {
			return nil, err
		}
	}
	if err := validateCustomEnv(req.Env); err != nil {
		return nil, err
	}
	registryIDsFromCapabilities, hasRegistryIDs, err := registryCredentialIDsFromCapabilities(req.Capabilities)
	if err != nil {
		return nil, err
	}
	if hasRegistryIDs {
		req.DockerConfigCredentialIDs = registryIDsFromCapabilities
	}
	sshID, envIDs, envNames, registryIDs, err := p.resolveCredentialReferences(ctx, ActorFrom(ctx), req.SSHCredentialName, req.SSHCredentialID, req.EnvCredentialNames, req.EnvCredentialIDs, req.DockerConfigCredentialNames, req.DockerConfigCredentialIDs, nil)
	if err != nil {
		return nil, err
	}
	req.SSHCredentialID, req.EnvCredentialIDs, req.EnvCredentialNames, req.DockerConfigCredentialIDs = sshID, envIDs, envNames, registryIDs
	if len(registryIDs) > 0 {
		if req.Capabilities == nil {
			req.Capabilities = map[string]json.RawMessage{}
		}
		if err := setRegistryCredentialIDs(req.Capabilities, registryIDs); err != nil {
			return nil, err
		}
	}
	fileIDs, fileNames, err := p.resolveFileCredentialReferences(ctx, ActorFrom(ctx), req.FileCredentialNames, req.FileCredentialIDs, nil)
	if err != nil {
		return nil, err
	}
	req.FileCredentialIDs, req.FileCredentialNames = fileIDs, fileNames
	if err := p.validateFileCredentials(ctx, fileIDs, envIDs, req.Env); err != nil {
		return nil, err
	}
	if err := p.validateCustomEnvCredentialCollisions(ctx, req.Env, envIDs, req.EnvCredentialNames); err != nil {
		return nil, err
	}
	storageDefaults, err := p.agentSettings.GetStorageDefaults(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving default storage sizes: %w", err)
	}
	storageSizes := resolveCreateStorageSizes(req, storageDefaults, p.cfg)
	if err := p.authorizeCredentialAttachments(ctx, nil, sshID, envIDs, registryIDs); err != nil {
		return nil, err
	}
	// Resolve saved config reference (point 6).
	restoreID, restoreName, restoreOwner, err := p.resolveSavedConfigForCreate(ctx, req.RestoreConfigFrom, req.RestoreConfigFromID)
	if err != nil {
		return nil, err
	}
	req.RestoreConfigFrom = restoreName
	req.RestoreConfigFromID = restoreID
	// Audit: admin restoring another user's config.
	if restoreID != "" && restoreOwner != "" {
		callerOwner := effectiveOwner(ActorFrom(ctx))
		if actor.RoleFrom(ctx) == "admin" && effectiveOwner(restoreOwner) != callerOwner {
			log.Printf("saved-config: admin %s restored %q (id %s, owner %s) into instance %s", ActorFrom(ctx), restoreName, restoreID, restoreOwner, req.Name)
		}
	}
	resolvedSkills, err := p.resolveCustomSkills(ctx, req.CustomSkills)
	if err != nil {
		return nil, err
	}
	if err := p.validateReferences(ctx, firstNonEmpty(req.SSHCredentialID, req.SSHCredentialName), credentialRefs(req.EnvCredentialIDs, req.EnvCredentialNames), credentialRefs(req.DockerConfigCredentialIDs, req.DockerConfigCredentialNames), nil); err != nil {
		return nil, err
	}
	if err := p.checkNameAvailable(ctx, req.Name); err != nil {
		return nil, err
	}
	if err := p.validateCreateDefaultHosts(ctx, req.DefaultHosts); err != nil {
		return nil, err
	}

	agentType, err := resolveAgentType(req.AgentType)
	if err != nil {
		return nil, err
	}
	if err := p.validateAgentDefinition(ctx, agentType); err != nil {
		return nil, err
	}
	if _, err := syncTerminalTTYIngressHost(agentType, nil, req.Capabilities, req.IngressHost); err != nil {
		return nil, err
	}
	wantDefaultTerminal, err := syncTerminalTTYIngressHost(agentType, &req.IngressHost, req.Capabilities, req.IngressHost)
	if err != nil {
		return nil, err
	}
	if wantDefaultTerminal {
		req.DefaultHosts = append(req.DefaultHosts, "ingress")
	}
	mode := firstNonEmpty(req.Mode, "persistent")
	if mode != "persistent" && mode != "task" {
		return nil, fmt.Errorf(`mode must be "persistent" or "task" (or omitted), got %q`, mode)
	}
	if err := p.validateKeepHomeFoldersForAgent(ctx, req.KeepHomeFolders, mode, agentType); err != nil {
		return nil, err
	}
	if err := p.validateAgentDefinitionMode(ctx, agentType, mode); err != nil {
		return nil, err
	}
	toolsDeliveryMode := firstNonEmpty(capabilityToolboxDelivery(req.Capabilities), p.cfg.DefaultToolsDeliveryMode, "copy")
	if toolsDeliveryMode != "copy" && toolsDeliveryMode != "image-volume" {
		return nil, fmt.Errorf(`toolsDeliveryMode must be "copy" or "image-volume" (or omitted), got %q`, toolsDeliveryMode)
	}
	if err := ValidateVolumeRetentionPolicy(req.VolumeRetentionPolicy); err != nil {
		return nil, err
	}
	if err := ValidateWorkspaceVolume(req.WorkspaceVolume); err != nil {
		return nil, err
	}
	if err := ValidateWorkspaceVolumeTaskMode(req.WorkspaceVolume, req.Mode); err != nil {
		return nil, err
	}
	if err := ValidateWorkspaceVolumeRetain(req.WorkspaceVolume, req.VolumeRetentionPolicy); err != nil {
		return nil, err
	}
	if err := validateQuantities(createQuantityFields(req)); err != nil {
		return nil, err
	}
	if mode == "task" {
		if req.TaskHandoff != nil {
			if err := ValidateTaskHandoffRequest(req.TaskHandoff.Request); err != nil {
				return nil, err
			}
		}
		if req.TaskInstructions == "" {
			return nil, fmt.Errorf("taskInstructions is required when mode is \"task\"")
		}
		// None of these have meaning with no human ever looking at the
		// instance -- same "reject, don't silently ignore" precedent as
		// opencodeTerminal+Claude.
		if req.IngressHost != nil && *req.IngressHost != "" {
			return nil, fmt.Errorf(`ingressHost is not supported for mode "task" -- a one-shot Job has no persistent UI to expose`)
		}
		if CapabilityMapEnables(req.Capabilities, "code-server") {
			return nil, fmt.Errorf(`codeServerEnabled is not supported for mode "task" -- a one-shot Job has no persistent UI to expose`)
		}
		if capabilitySurfaceHost(req.Capabilities, "browser", "web") != "" {
			return nil, fmt.Errorf(`browserHost is not supported for mode "task" -- the browser is CDP-only for tasks, with no web UI to expose`)
		}
		// Task-mode browser uses native sidecars (initContainer with
		// restartPolicy: Always) which require Kubernetes >= 1.29. On
		// older clusters the field is silently dropped, so the Job would
		// hang in Init:0/N forever — exactly the failure this issue
		// exists to avoid. Check here so the dialog gets a fast rejection.
		if CapabilityMapEnables(req.Capabilities, "browser") {
			supported, err := p.nativeSidecarsSupported(ctx)
			if err != nil {
				return nil, fmt.Errorf("checking Kubernetes version for task-mode browser: %w", err)
			}
			if !supported {
				v, _ := p.k8sVersion(ctx)
				return nil, fmt.Errorf(`browserEnabled requires Kubernetes >= 1.29 for task mode (native sidecars); your cluster runs %s`, v.String())
			}
		}
		if CapabilityMapEnables(req.Capabilities, "terminal") {
			return nil, fmt.Errorf(`opencodeTerminalEnabled is not supported for mode "task" -- a one-shot Job has no persistent UI to expose`)
		}

	}
	if (req.RestoreConfigFrom != "" || req.RestoreConfigFromID != "") && p.agentProfile(ctx, agentType).ConfigHomePath == "" {
		return nil, fmt.Errorf("restoreConfigFrom is not supported for %q instances", agentType)
	}
	// Snapshotted now, not re-resolved on every Update -- see
	// StoredSpec.StorageClassName's doc comment.
	storageClassName, err := p.agentSettings.GetStorageClassName(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving default storage class: %w", err)
	}
	defaultToolsRepository, defaultToolsTag, err := p.agentSettings.GetToolsImage(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving default tools image: %w", err)
	}
	// Every pod boots from the agent-runtime image; the toolbox image is
	// only needed when the toolbox is on (issue #102).
	toolboxDisabled := !CapabilityMapEnables(req.Capabilities, "toolbox")
	if !toolboxDisabled {
		if err := requireToolsImage(firstNonEmpty(req.ToolsImageRepository, defaultToolsRepository), firstNonEmpty(req.ToolsImageTag, defaultToolsTag)); err != nil {
			return nil, err
		}
	}
	if err := p.checkRuntimeImage(ctx); err != nil {
		return nil, err
	}
	defaultResources, err := p.agentSettings.GetEffectiveDefinitionResources(ctx, string(agentType))
	if err != nil {
		return nil, fmt.Errorf("resolving default resources for agentType %q: %w", agentType, err)
	}
	if err := validateMemoryRequestLimit(firstNonEmpty(req.ResourceRequestsMemory, defaultResources.RequestsMemory), firstNonEmpty(req.ResourceLimitsMemory, defaultResources.LimitsMemory)); err != nil {
		return nil, err
	}
	if err := validateMemoryRequestLimit(firstNonEmpty(req.ResourceRequestsCPU, defaultResources.RequestsCPU), firstNonEmpty(req.ResourceLimitsCPU, defaultResources.LimitsCPU)); err != nil {
		return nil, fmt.Errorf("CPU request/limit: %w", err)
	}
	domain, err := p.agentSettings.GetDomain(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving default domain: %w", err)
	}
	exposeByDefault, err := p.agentSettings.GetDomainExposeByDefault(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving domain exposeByDefault: %w", err)
	}

	// User-field-gating settings (issue #228) — needed for the runtime-class
	// default on create, and for the gating validation below.
	gatingSettings := UserFieldGatingSettings{}
	if p.agentSettings != nil {
		gs, err := p.agentSettings.GetUserFieldGatingSettings(ctx)
		if err != nil {
			return nil, fmt.Errorf("reading user-field-gating settings: %w", err)
		}
		gatingSettings = gs
	}

	// Validated before anything is created -- same checks
	// CheckCreateAvailable runs for the dialog's pre-flight.
	if err := p.validateCreateGating(ctx, req); err != nil {
		return nil, err
	}
	repos := normalizeRepos(req.Repos, req.RepoURL, req.RepoRef)
	if err := validateOpencodeConfigJSON(req.OpencodeConfigJSON); err != nil {
		return nil, err
	}
	if err := validateClonePlan(repos, req.CloneIntoSubdir, firstNonEmpty(req.SSHCredentialID, req.SSHCredentialName)); err != nil {
		return nil, err
	}

	id, err := p.allocateInstanceID(ctx)
	if err != nil {
		return nil, err
	}

	spec := StoredSpec{
		Tags:                   req.Tags,
		ParentID:               req.ParentID,
		WebhookID:              req.WebhookID,
		TaskTimeoutSeconds:     req.TaskTimeoutSeconds,
		WebhookDeleteAfter:     req.WebhookDeleteAfter,
		BackupFill:             req.backupFill,
		Template:               req.Template,
		DeletionProtection:     req.DeletionProtection,
		Name:                   req.Name,
		ID:                     id,
		Namespace:              instanceNamespace(id),
		Provisioning:           true,
		AgentType:              agentType,
		Owner:                  ActorFrom(ctx),
		WorkloadName:           agentWorkloadName(agentType, firstAgentIndex),
		RuntimeClassName:       firstNonEmpty(req.RuntimeClassName, gatingSettings.DefaultRuntimeClass),
		ReadOnlyRootFilesystem: req.ReadOnlyRootFilesystem,
		Labels:                 cloneStringMap(req.Labels),
		NodeSelector:           cloneStringMap(req.NodeSelector),
		Tolerations:            append([]Toleration(nil), req.Tolerations...),
		// Only an explicitly requested image is stored (an override);
		// otherwise the agent follows its definition's image (#640), resolved
		// at render time by effectiveAgentImage.
		ImageRepository:             req.ImageRepository,
		ImageTag:                    req.ImageTag,
		ToolsImageRepository:        firstNonEmpty(req.ToolsImageRepository, defaultToolsRepository),
		ToolsImageTag:               firstNonEmpty(req.ToolsImageTag, defaultToolsTag),
		FollowedToolboxImageID:      req.FollowedToolboxImageID,
		FollowedToolboxImageName:    req.FollowedToolboxImageName,
		ToolsDeliveryMode:           toolsDeliveryMode,
		OpencodeTerminalEnabled:     defaultOpencodeTerminalEnabled(agentType, mode, nil),
		StorageConfigSize:           storageSizes.StorageConfigSize,
		StorageDataSize:             storageSizes.StorageDataSize,
		StorageWorkspaceSize:        storageSizes.StorageWorkspaceSize,
		StorageHomeSize:             req.StorageHomeSize,
		KeepHomeFolders:             append([]string(nil), req.KeepHomeFolders...),
		WorkspaceVolume:             req.WorkspaceVolume,
		StorageClassName:            storageClassName,
		VolumeRetentionPolicy:       normalizeRetention(req.VolumeRetentionPolicy),
		OpencodeConfigJSON:          req.OpencodeConfigJSON,
		LLMBaseURL:                  req.LLMBaseURL,
		LLMModels:                   req.LLMModels,
		LLMSetDefault:               req.LLMSetDefault != nil && *req.LLMSetDefault,
		Repos:                       repos,
		CloneIntoSubdir:             req.CloneIntoSubdir && len(repos) > 0,
		Mode:                        mode,
		TaskHandoff:                 req.TaskHandoff,
		ResourceRequestsCPU:         req.ResourceRequestsCPU,
		ResourceRequestsMemory:      req.ResourceRequestsMemory,
		ResourceLimitsMemory:        req.ResourceLimitsMemory,
		ResourceLimitsCPU:           req.ResourceLimitsCPU,
		SSHCredentialName:           req.SSHCredentialName,
		SSHCredentialID:             req.SSHCredentialID,
		EnvCredentialNames:          req.EnvCredentialNames,
		EnvCredentialIDs:            req.EnvCredentialIDs,
		FileCredentialIDs:           req.FileCredentialIDs,
		FileCredentialNames:         req.FileCredentialNames,
		Env:                         append([]EnvVar(nil), req.Env...),
		DockerConfigCredentialNames: req.DockerConfigCredentialNames,
		DockerConfigCredentialIDs:   req.DockerConfigCredentialIDs,
		CustomSkills:                req.CustomSkills,
		AppliedCustomSkills:         customSkillContentHashes(resolvedSkills),
		RestoredConfigFrom:          req.RestoreConfigFrom,
		RestoredConfigFromID:        req.RestoreConfigFromID,
		CreatedAt:                   time.Now(),
	}
	if req.EgressPresets != nil {
		spec.EgressPresets = append([]string(nil), (*req.EgressPresets)...)
	}
	if req.Template == "" {
		setting := p.networkPolicySetting.Load()
		if setting == nil {
			current, _, settingErr := p.NetworkPolicySettings(ctx)
			if settingErr != nil {
				return nil, settingErr
			}
			setting = &current
		}
		if !req.EgressProxyInherited && !req.SkipEgressProxyPreferenceValidation {
			if err := validateEgressProxyPreference(setting.EgressProxyMode, req.EgressProxy); err != nil {
				return nil, err
			}
		}
	}
	spec.EgressProxy = cloneBoolPointer(req.EgressProxy)
	if req.NoProxy != nil {
		if err := ValidateNoProxyEntries(*req.NoProxy); err != nil {
			return nil, err
		}
		spec.NoProxy = append([]string(nil), (*req.NoProxy)...)
	}
	if err := p.validateEgressPresetSelection(ctx, spec.EgressPresets); err != nil {
		return nil, err
	}
	proxyMode, err := p.currentEgressProxyMode(ctx)
	if err != nil {
		return nil, err
	}
	if req.EgressPresets != nil {
		if err := p.validateProxyPresetSelection(ctx, spec.EgressPresets, proxyMode); err != nil {
			return nil, err
		}
	}
	if setting := p.networkPolicySetting.Load(); setting != nil && req.EgressPresets == nil && (setting.AgentEgress == "restricted" || EffectiveEgressProxy(setting.EgressProxyMode, spec.EgressProxy) || req.EgressProxyInherited) {
		defaults, err := p.defaultEgressPresetNamesForAgent(ctx, spec, nil, setting.EgressProxyMode)
		if err != nil {
			return nil, err
		}
		spec.EgressPresets = defaults
	}
	spec.EgressPresets = p.optionalEgressPresetNames(ctx, spec.EgressPresets)
	proxyOn, err := p.effectiveEgressProxy(ctx, spec)
	if err != nil {
		return nil, fmt.Errorf("resolving egress proxy setting: %w", err)
	}
	spec.EgressProxyApplied = proxyOn || req.EgressProxyInherited
	if spec.EgressProxyApplied {
		if names := p.proxyEnvOverrideNames(ctx, spec); len(names) > 0 {
			return nil, ProxyEnvironmentConflictError{Names: names}
		}
	}
	if req.IngressHost != nil {
		spec.IngressHost = *req.IngressHost
	}
	if req.IngressAuth != nil {
		spec.IngressAuth = *req.IngressAuth
	}
	if mode == "task" {
		spec.TaskInstructions = req.TaskInstructions
		spec.TaskStatus = "Running"
		state := TaskHandoffPending
		if !taskHandoffEnabled(spec.TaskHandoff) {
			state = TaskHandoffDisabled
		}
		spec.TaskHandoffSummary = &TaskModeHandoffSummary{Run: 1, State: state, Outcome: TaskHandoffUnspecified}
		// For ephemeral workspace, the size falls back to the temporary
		// workspace default (not the 40Gi persistent default) when the
		// per-agent field isn't explicitly set. The per-agent
		// StorageWorkspaceSize always wins when provided.
		if spec.WorkspaceVolume == "ephemeral" && req.StorageWorkspaceSize == "" {
			spec.StorageWorkspaceSize = firstNonEmpty(storageSizes.TemporaryWorkspaceSize, p.cfg.DefaultTemporaryWorkspaceSize)
		}
	}

	// Translate flat capability fields into the capabilities map and
	// validate the map against the catalog (#324).
	extensions := p.loadExtensionEntries(ctx)
	_, extPasswords, err := translateCreateFlatToCapabilities(&req, &spec, extensions)
	if err != nil {
		return nil, err
	}
	if raw, enabled := spec.Capabilities["buildkit"]; enabled {
		var config map[string]json.RawMessage
		if len(raw) > 0 && string(raw) != "null" {
			_ = json.Unmarshal(raw, &config)
		}
		if _, specified := config["buildEgressPresets"]; !specified {
			if p.agentSettings != nil && p.definitionClient != nil {
				defaults, _, settingsErr := p.agentSettings.BuildEgressFleetSettings(ctx)
				if settingsErr != nil {
					return nil, settingsErr
				}
				encoded, _ := json.Marshal(defaults)
				config["buildEgressPresets"] = encoded
			}
		}
		var selected []string
		if value := config["buildEgressPresets"]; len(value) > 0 {
			_ = json.Unmarshal(value, &selected)
		}
		if err := p.validateBuildEgressPresetSelection(ctx, selected); err != nil {
			return nil, err
		}
		encoded, _ := json.Marshal(config)
		spec.Capabilities["buildkit"] = encoded
	}
	defaultChildEgressPresets(&spec)
	if _, err := syncTerminalTTYIngressHost(agentType, &req.IngressHost, req.Capabilities, nil); err != nil {
		return nil, err
	}
	if req.IngressHost != nil {
		spec.IngressHost = *req.IngressHost
	}
	if err := fillExtensionSurfaceDefaultHosts(&spec, nil, extensions, domain); err != nil {
		return nil, err
	}
	normalizeCapabilities(&spec)
	applyCreateHosts(&spec, req, domain, exposeByDefault)
	if wantDefaultTerminal {
		spec.IngressHost = spec.defaultHost(hostSuffixTerminal, domain)
		if raw := spec.Capabilities["terminal"]; len(raw) > 0 {
			var terminal map[string]json.RawMessage
			var tty map[string]json.RawMessage
			_ = json.Unmarshal(raw, &terminal)
			_ = json.Unmarshal(terminal["tty"], &tty)
			host, _ := json.Marshal(spec.IngressHost)
			tty["host"] = host
			updatedTTY, _ := json.Marshal(tty)
			terminal["tty"] = updatedTTY
			updated, _ := json.Marshal(terminal)
			spec.Capabilities["terminal"] = updated
		}
	}
	normalizeCapabilities(&spec)
	if err := p.validateCapabilityContainerPorts(ctx, &spec); err != nil {
		return nil, err
	}
	if err := p.validateAgentEnvNames(ctx, spec); err != nil {
		return nil, err
	}
	if err := validateCapabilitiesMap(&spec, agentType, mode, extensions); err != nil {
		return nil, err
	}
	if err := p.validateSurfaceAuthAvailability(ctx, spec, nil); err != nil {
		return nil, err
	}
	if err := p.validateCapabilityRequirements(ctx, &spec, extensions); err != nil {
		return nil, err
	}

	// One pass over every registered capability's validation rule. Safe
	// to run this late -- nothing above has touched the cluster yet.
	if err := validateCapabilities(spec, agentType); err != nil {
		return nil, err
	}
	if err := p.validateAgentHiveAccessSettings(ctx, spec.Capabilities); err != nil {
		return nil, err
	}
	if capability := instanceCapabilityNeedsSignIn(spec); capability != "" && p.cfg.AuthMode != "local" && p.cfg.AuthMode != "proxy" && p.cfg.AuthMode != "oidc" {
		return nil, fmt.Errorf("%s requires authentication (auth.mode local, proxy or oidc)", capability)
	}
	definition, err := p.agentDefinition(ctx, agentType)
	if err != nil {
		return nil, err
	}
	if definition != nil && definition.Spec.Adapter == "opencode" {
		seed, err := seedOpencodeConfig(spec)
		if err != nil {
			return nil, fmt.Errorf("building initial opencode.json: %w", err)
		}
		spec.OpencodeConfigJSON = seed
	}

	reqID, err := newRequestID()
	if err != nil {
		return nil, err
	}
	// Passwords go to a pending Secret, never into the record. It's
	// written before the record so the controller never starts without
	// them, and linked to the record (for GC) once that exists.
	pw := pendingPasswords{Server: req.ServerPassword}
	if err := p.store.WritePendingCredentials(ctx, spec.ID, pw, nil); err != nil {
		return nil, fmt.Errorf("saving passwords: %w", err)
	}
	if err := p.store.WritePendingSurfacePasswords(ctx, spec.ID, extPasswords); err != nil {
		return nil, fmt.Errorf("saving extension surface passwords: %w", err)
	}
	if err := p.store.Reserve(ctx, spec, reqID); err != nil {
		_ = p.store.DeletePendingCredentials(context.WithoutCancel(ctx), spec.ID)
		return nil, err
	}
	quotaRelease()
	if !pw.empty() {
		if cr, err := p.store.GetCR(ctx, spec.ID); err == nil {
			if err := p.store.OwnPendingCredentials(ctx, cr); err != nil {
				log.Printf("Create %q: pending credentials not linked to the record: %v", spec.Name, err)
			}
		}
	}
	// From here on the controller provisions the instance (issue #140). A
	// failure leaves it listed as Failed with the reason, to fix or delete
	// -- no rollback.
	return p.finishRequest(ctx, spec, reqID, wait)
}

// Child create coordination is process-local; it relies on a single AgentHive API replica.
func (p *Provisioner) lockChildCreate(ctx context.Context, parentID string) (func(), error) {
	unlock := p.lockChildMutations(parentID)
	lock := func() { unlock() }
	if err := p.checkChildLimit(ctx, parentID); err != nil {
		lock()
		return nil, err
	}
	return lock, nil
}

// Create lock order is owner quota first, then parent child. Prechecks take
// neither lock; no create path may acquire these in the reverse order.
func (p *Provisioner) lockOwnerQuota(owner string) func() {
	value, _ := p.ownerQuotaLocks.LoadOrStore(owner, &sync.Mutex{})
	lock := value.(*sync.Mutex)
	lock.Lock()
	return lock.Unlock
}

func (p *Provisioner) OwnerAgentUsage(ctx context.Context, owner string) (int, error) {
	usage, err := p.OwnerAgentUsageByOwner(ctx)
	if err != nil {
		return 0, err
	}
	return usage[EffectiveOwner(owner)], nil
}

func (p *Provisioner) OwnerAgentUsageByOwner(ctx context.Context) (map[string]int, error) {
	specs, err := p.store.ListSpecs(ctx)
	if err != nil {
		return nil, fmt.Errorf("counting owner agents: %w", err)
	}
	usage := map[string]int{}
	for _, spec := range specs {
		if !countsAgainstAgentQuota(spec) {
			continue
		}
		usage[EffectiveOwner(spec.Owner)]++
	}
	return usage, nil
}

func countsAgainstAgentQuota(spec StoredSpec) bool {
	if spec.Deleting {
		return false
	}
	return spec.Mode != "task" || (spec.TaskStatus != "Succeeded" && spec.TaskStatus != "Failed")
}

func (p *Provisioner) checkOwnerQuota(ctx context.Context, owner string) error {
	if p.agentSettings == nil {
		return nil
	}
	limit, err := p.agentSettings.EffectiveAgentQuota(ctx, owner)
	if err != nil {
		return fmt.Errorf("%w: reading agent quota settings: %w", ErrAgentQuotaRead, err)
	}
	if limit == nil {
		return nil
	}
	used, err := p.OwnerAgentUsage(ctx, owner)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrAgentQuotaRead, err)
	}
	if used >= *limit {
		return &OwnerQuotaLimitError{Used: used, Limit: *limit}
	}
	return nil
}

func (p *Provisioner) lockChildMutations(parentID string) func() {
	lockValue, _ := p.childCreateLocks.LoadOrStore(parentID, &sync.Mutex{})
	lock := lockValue.(*sync.Mutex)
	lock.Lock()
	return lock.Unlock
}

// maxIDAttempts bounds allocateInstanceID's retries. With 27^12 IDs a
// single retry is already vanishingly rare; this only guards a loop.
const maxIDAttempts = 5

// allocateInstanceID picks a random ID whose namespace and sandbox
// namespace don't exist yet. createNamespace still refuses an existing
// namespace, so a race between this check and the create fails safely.
func (p *Provisioner) allocateInstanceID(ctx context.Context) (string, error) {
	for i := 0; i < maxIDAttempts; i++ {
		id, err := newInstanceID()
		if err != nil {
			return "", err
		}
		candidate := StoredSpec{ID: id, Namespace: instanceNamespace(id)}
		free := true
		for _, ns := range []string{candidate.Namespace, candidate.sandboxNamespace()} {
			_, getErr := p.k8s.CoreV1().Namespaces().Get(ctx, ns, metav1.GetOptions{})
			if getErr == nil {
				free = false
				break
			}
			if !apierrors.IsNotFound(getErr) {
				return "", fmt.Errorf("checking namespace %q: %w", ns, getErr)
			}
		}
		if free {
			return id, nil
		}
	}
	return "", fmt.Errorf("could not find a free instance namespace after %d attempts", maxIDAttempts)
}

// applyCreateHosts resolves the four public hostnames on Create from the
// request's tri-state fields (see CreateRequest.IngressHost): omitted
// means hive-<id>-<suffix>.<domain> when exposeByDefault is true and a
// domain is set, "" means none, anything else is used as-is.
// When exposeByDefault is false (the default), omitted host fields produce
// no hostname unless the surface is listed in req.DefaultHosts.
// A capability's default host is only filled in when that capability is
// enabled. Task-mode instances get no defaults -- they have no UI to expose.
func validateDefaultHosts(hosts []string) error {
	valid := map[string]bool{"ingress": true, "opencodeTerminal": true, "codeServer": true, "browser": true}
	seen := make(map[string]bool, len(hosts))
	for _, host := range hosts {
		if !valid[host] {
			return fmt.Errorf("defaultHosts contains unknown surface %q", host)
		}
		if seen[host] {
			return fmt.Errorf("defaultHosts contains duplicate surface %q", host)
		}
		seen[host] = true
	}
	return nil
}

func (p *Provisioner) validateCreateDefaultHosts(ctx context.Context, hosts []string) error {
	if err := validateDefaultHosts(hosts); err != nil {
		return err
	}
	if len(hosts) == 0 {
		return nil
	}
	if p.agentSettings == nil {
		return fmt.Errorf("defaultHosts requires a configured domain")
	}
	domain, err := p.agentSettings.GetDomain(ctx)
	if err != nil {
		return fmt.Errorf("resolving default domain: %w", err)
	}
	if domain == "" {
		return fmt.Errorf("defaultHosts requires a configured domain")
	}
	return nil
}

func defaultOpencodeTerminalEnabled(agentType AgentType, mode string, requested *bool) bool {
	if requested != nil {
		return *requested
	}
	return agentHasOptionalTerminal(agentType) && mode != "task"
}

func applyCreateHosts(spec *StoredSpec, req CreateRequest, domain string, exposeByDefault bool) {
	// Resolve defaultHosts set (surfaces that want the generated hostname).
	defaultHosts := make(map[string]bool, len(req.DefaultHosts))
	for _, h := range req.DefaultHosts {
		defaultHosts[h] = true
	}
	resolve := func(requested *string, enabled bool, suffix string, defaultHostKey string) string {
		if requested != nil {
			return *requested
		}
		if !enabled || spec.Mode == "task" {
			return ""
		}
		if exposeByDefault {
			// Legacy behavior: omitted → auto-default
			return spec.defaultHost(suffix, domain)
		}
		if defaultHosts[defaultHostKey] {
			return spec.defaultHost(suffix, domain)
		}
		return ""
	}
	spec.IngressHost = resolve(req.IngressHost, true, mainHostSuffix(spec.AgentType), "ingress")
	spec.CodeServerHost = resolve(optionalHost(capabilitySurfaceHost(req.Capabilities, "code-server", "ide")), spec.CodeServerEnabled, hostSuffixCodeServer, "codeServer")
	spec.BrowserHost = resolve(optionalHost(capabilitySurfaceHost(req.Capabilities, "browser", "web")), spec.BrowserEnabled, hostSuffixBrowser, "browser")
	spec.OpencodeTerminalHost = resolve(optionalHost(capabilitySurfaceHost(req.Capabilities, "terminal", "tty")), spec.OpencodeTerminalEnabled, hostSuffixTerminal, "opencodeTerminal")
}

func optionalHost(host string) *string {
	if host == "" {
		return nil
	}
	return &host
}

// applyUpdateDefaultHosts fills in the default hostname of a capability
// that this Update turns on, when no host was given for it and
// exposeByDefault is true. When exposeByDefault is false, turning on a
// capability does NOT get a default hostname.
func (p *Provisioner) applyUpdateDefaultHosts(ctx context.Context, before *StoredSpec, spec *StoredSpec) error {
	exposeByDefault, err := p.agentSettings.GetDomainExposeByDefault(ctx)
	if err != nil {
		return fmt.Errorf("resolving domain exposeByDefault: %w", err)
	}
	if !exposeByDefault {
		return nil
	}
	type capHost struct {
		wasOn, isOn bool
		host        *string
		suffix      string
	}
	caps := []capHost{
		{before.CodeServerEnabled, spec.CodeServerEnabled, &spec.CodeServerHost, hostSuffixCodeServer},
		{before.BrowserEnabled, spec.BrowserEnabled, &spec.BrowserHost, hostSuffixBrowser},
		{before.OpencodeTerminalEnabled, spec.OpencodeTerminalEnabled, &spec.OpencodeTerminalHost, hostSuffixTerminal},
	}
	var domain string
	var domainLoaded bool
	for _, c := range caps {
		if c.wasOn || !c.isOn || *c.host != "" {
			continue
		}
		if !domainLoaded {
			d, err := p.agentSettings.GetDomain(ctx)
			if err != nil {
				return fmt.Errorf("resolving default domain: %w", err)
			}
			domain, domainLoaded = d, true
		}
		*c.host = spec.defaultHost(c.suffix, domain)
	}
	return nil
}

// volumeRoles is the allowlist of PVC roles AgentHive retains on delete.
// PVC names that don't match one of these are left alone (not retained).
// Ordered longest-first so "code-server-data" matches before "data".
// Covers both naming shapes:
//   - volumeClaimTemplates: <role>-<sts>-0 (e.g. "config-opencode-01-0")
//   - standalone PVCs: <release>-<role> (e.g. "release-workspace")
var volumeRoles = []string{"code-server-data", "workspace", "config", "data"}

// pvcRole returns the volume role (config, data, workspace, code-server-data)
// for a PVC name, or "" if it doesn't match any known role. Handles both
// volumeClaimTemplate names (<role>-<sts>-0) and standalone PVC names
// (<release>-<role>). Always skips buildkitd-cache and registry-data
// standalone PVCs, which are cheap to lose.
func pvcRole(pvcName string) string {
	// Explicitly skip non-retained standalone PVCs.
	if strings.HasSuffix(pvcName, "-buildkitd-cache") || strings.HasSuffix(pvcName, "-registry-data") {
		return ""
	}
	for _, role := range volumeRoles {
		// Standalone PVC: <release>-<role>
		if strings.HasSuffix(pvcName, "-"+role) {
			return role
		}
		// volumeClaimTemplate: <role>-<sts>-<ordinal>
		if strings.HasPrefix(pvcName, role+"-") {
			// Must match: role then "-" then more (like the workload name), then "-" then ordinal
			rest := pvcName[len(role)+1:]
			if strings.Contains(rest, "-") {
				return role
			}
		}
	}
	return ""
}

// retainPersistentVolumes patches the PVs backing an instance's PVCs to
// persistentVolumeReclaimPolicy: Retain, so they survive namespace deletion
// as Released. Only PVCs matching known volume roles (config, data,
// workspace, code-server-data) are retained; others are skipped. Must run
// before helm.Uninstall and namespace deletion (in finalize). Idempotent:
// safe to retry on failure. Skips PVCs not in Bound phase.
func (p *Provisioner) retainPersistentVolumes(ctx context.Context, spec StoredSpec) error {
	pvcList, err := p.k8s.CoreV1().PersistentVolumeClaims(spec.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("listing PVCs in namespace %s: %w", spec.Namespace, err)
	}
	for _, pvc := range pvcList.Items {
		if pvc.Status.Phase != corev1.ClaimBound {
			continue
		}
		role := pvcRole(pvc.Name)
		if role == "" {
			continue
		}
		pvName := pvc.Spec.VolumeName
		if pvName == "" {
			continue
		}
		pv, err := p.k8s.CoreV1().PersistentVolumes().Get(ctx, pvName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("getting PV %s: %w", pvName, err)
		}
		// Always label and annotate for discoverability, even if already
		// retained (e.g. StorageClass default is Retain).
		if pv.Labels == nil {
			pv.Labels = map[string]string{}
		}
		pv.Labels[instanceIDLabel] = spec.ID
		pv.Labels[instanceNameLabel] = spec.Name
		pv.Labels["agenthive.io/volume-role"] = role
		pv.Labels["agenthive.io/agent-type"] = string(spec.AgentType)
		if pv.Annotations == nil {
			pv.Annotations = map[string]string{}
		}
		pv.Annotations["agenthive.io/retained-at"] = time.Now().UTC().Format(time.RFC3339)
		// Patch reclaimPolicy to Retain and ensure labels/annotations are set.
		patch, err := json.Marshal(map[string]any{
			"spec": map[string]any{
				"persistentVolumeReclaimPolicy": string(corev1.PersistentVolumeReclaimRetain),
			},
			"metadata": map[string]any{
				"labels":      pv.Labels,
				"annotations": pv.Annotations,
			},
		})
		if err != nil {
			return fmt.Errorf("encoding PV patch for %s: %w", pvName, err)
		}
		if _, err := p.k8s.CoreV1().PersistentVolumes().Patch(ctx, pvName, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
			return fmt.Errorf("patching PV %s to Retain: %w", pvName, err)
		}
		log.Printf("retainPersistentVolumes %s: retained PV %s (role: %s)", spec.Name, pvName, role)
	}
	return nil
}

// teardownInstance removes everything spec owns in the cluster: the Helm
// release, its namespace and, if enabled, its sandbox. The sandbox
// namespace itself is deleted when the fleet-wide auto-delete setting says
// so, or always when forceSandboxDelete is set (a Create that never
// finished has nothing in its sandbox worth keeping). NotFound is never an
// error -- this is also how Delete recovers an interrupted Create.
// Returns the list of namespaces it deleted (not retained), so the caller
// can wait for them to disappear before finalizing the record.
func (p *Provisioner) teardownInstance(ctx context.Context, spec StoredSpec, forceSandboxDelete bool) ([]string, error) {
	if err := p.helm.Uninstall(ctx, spec.Namespace, spec.releaseName()); err != nil {
		return nil, fmt.Errorf("uninstalling release: %w", err)
	}
	if err := p.k8s.CoreV1().Namespaces().Delete(ctx, spec.Namespace, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("deleting namespace: %w", err)
	}
	// Collect namespaces to wait for: the instance namespace always.
	var deleted []string
	deleted = append(deleted, spec.Namespace)
	// Tear down build namespace when buildkit is enabled (always delete on
	// instance delete).
	if spec.BuildkitEnabled {
		if err := p.teardownBuildNamespace(ctx, spec.buildNamespace()); err != nil {
			return nil, err
		}
		deleted = append(deleted, spec.buildNamespace())
	}
	// Tear down capability namespaces (includes sandbox via generic path, #326).
	capDeleted, err := p.teardownCapabilityNamespaces(ctx, spec)
	if err != nil {
		return nil, err
	}
	return append(deleted, capDeleted...), nil
}

// checkNameAvailable is Create's own first checks (name shape, duplicate
// instance for the same owner), factored out so CheckCreateAvailable below
// can run exactly the same checks without duplicating them. Store.Reserve
// re-checks the duplicate atomically at the point of no return.
func (p *Provisioner) checkNameAvailable(ctx context.Context, name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	owner := ActorFrom(ctx)
	if owner == "" {
		owner = "none:"
	}
	specs, err := p.store.List(ctx)
	if err != nil {
		return fmt.Errorf("checking for existing instance: %w", err)
	}
	for _, s := range specs {
		if s.Name == name && effectiveOwner(s.Owner) == effectiveOwner(owner) {
			return ErrAlreadyExists
		}
	}
	return nil
}

// validateCreateSandboxNamespace rejects a client-chosen sandbox namespace
// on Create: it's always derived from the instance ID now (issue #110),
// which doesn't exist yet when the request is made.
func validateCreateSandboxNamespace(requested string) error {
	if requested != "" {
		return fmt.Errorf("k8sSandboxNamespace can no longer be chosen -- it's assigned automatically (hive-<id>-sandbox); omit it")
	}
	return nil
}

// CheckCreateAvailable runs only Create's read-only, side-effect-free
// pre-flight checks without performing any of Create's mutating steps. It
// exists so the create-instance dialog can surface a fast rejection (a
// name already taken, an invalid clone plan) while the dialog is still
// open and the typed fields are still intact, instead of only finding out
// once the backgrounded real Create fails and the dialog has closed.
//
// Returns (checkCreateWarnings, error) -- warnings first, like
// CheckUpdateAvailable (item 6). Warnings (e.g. hostname conflicts)
// don't block creation but should be shown to the admin (issue #106).
//
// This is a convenience, not a replacement for Create's own authoritative
// checks -- a name taken between this call and the real one still fails
// there (Store.Reserve), just later than the user would like. Namespace
// collisions no longer need a pre-flight: namespaces are random.
func (p *Provisioner) CheckCreateAvailable(ctx context.Context, req CreateRequest) (checkCreateWarnings, error) {
	return p.checkCreateAvailable(ctx, req, true)
}

// CheckCreateAvailableForTemplate validates a saved template's create
// settings without requiring the owner to have an available agent slot.
// Saving a template does not create an agent; its eventual deployment still
// goes through CheckCreateAvailable and Create with quota enforcement.
func (p *Provisioner) CheckCreateAvailableForTemplate(ctx context.Context, req CreateRequest) (checkCreateWarnings, error) {
	return p.checkCreateAvailable(ctx, req, false)
}

func (p *Provisioner) checkCreateAvailable(ctx context.Context, req CreateRequest, checkQuota bool) (checkCreateWarnings, error) {
	if checkQuota && actor.RoleFrom(ctx) != "admin" {
		if err := p.checkOwnerQuota(ctx, EffectiveOwner(ActorFrom(ctx))); err != nil {
			return checkCreateWarnings{}, err
		}
	}
	var err error
	req.Capabilities, req.ToolsImageRepository, req.ToolsImageTag, _, err = p.agentSettings.resolveToolboxCatalogName(ctx, req.Capabilities, req.ToolsImageRepository, req.ToolsImageTag)
	if err != nil {
		return checkCreateWarnings{}, err
	}
	if req.TaskHandoff != nil {
		if err := ValidateTaskHandoffRequest(req.TaskHandoff.Request); err != nil {
			return checkCreateWarnings{}, err
		}
		if firstNonEmpty(req.Mode, "persistent") != "task" {
			return checkCreateWarnings{}, fmt.Errorf("taskHandoff is only supported for task-mode instances")
		}
	}
	if _, err := ValidateTags(req.Tags); err != nil {
		return checkCreateWarnings{}, err
	}
	if req.ParentID != "" {
		if err := p.checkChildLimit(ctx, req.ParentID); err != nil {
			return checkCreateWarnings{}, err
		}
		if err := validateInstanceChildRequest(req); err != nil {
			return checkCreateWarnings{}, err
		}
	}
	if err := validateCustomEnv(req.Env); err != nil {
		return checkCreateWarnings{}, err
	}
	registryIDsFromCapabilities, hasRegistryIDs, err := registryCredentialIDsFromCapabilities(req.Capabilities)
	if err != nil {
		return checkCreateWarnings{}, err
	}
	if hasRegistryIDs {
		req.DockerConfigCredentialIDs = registryIDsFromCapabilities
	}
	sshID, envIDs, envNames, registryIDs, err := p.resolveCredentialReferences(ctx, ActorFrom(ctx), req.SSHCredentialName, req.SSHCredentialID, req.EnvCredentialNames, req.EnvCredentialIDs, req.DockerConfigCredentialNames, req.DockerConfigCredentialIDs, nil)
	if err != nil {
		return checkCreateWarnings{}, err
	}
	req.SSHCredentialID, req.EnvCredentialIDs, req.EnvCredentialNames, req.DockerConfigCredentialIDs = sshID, envIDs, envNames, registryIDs
	if len(registryIDs) > 0 {
		if req.Capabilities == nil {
			req.Capabilities = map[string]json.RawMessage{}
		}
		if err := setRegistryCredentialIDs(req.Capabilities, registryIDs); err != nil {
			return checkCreateWarnings{}, err
		}
	}
	fileIDs, fileNames, err := p.resolveFileCredentialReferences(ctx, ActorFrom(ctx), req.FileCredentialNames, req.FileCredentialIDs, nil)
	if err != nil {
		return checkCreateWarnings{}, err
	}
	req.FileCredentialIDs, req.FileCredentialNames = fileIDs, fileNames
	if err := p.validateFileCredentials(ctx, fileIDs, envIDs, req.Env); err != nil {
		return checkCreateWarnings{}, err
	}
	if err := p.validateCustomEnvCredentialCollisions(ctx, req.Env, envIDs, req.EnvCredentialNames); err != nil {
		return checkCreateWarnings{}, err
	}
	proxySpec := StoredSpec{Template: req.Template, EgressProxy: cloneBoolPointer(req.EgressProxy), Env: req.Env, EnvCredentialIDs: envIDs, EnvCredentialNames: envNames}
	proxyOn, err := p.effectiveEgressProxy(ctx, proxySpec)
	if err != nil {
		return checkCreateWarnings{}, err
	}
	proxyOn = proxyOn || req.EgressProxyInherited
	proxyMode, err := p.currentEgressProxyMode(ctx)
	if err != nil {
		return checkCreateWarnings{}, err
	}
	if req.EgressPresets != nil {
		if err := p.validateProxyPresetSelection(ctx, *req.EgressPresets, proxyMode); err != nil {
			return checkCreateWarnings{}, err
		}
	}
	if proxyOn {
		if names := p.proxyEnvOverrideNames(ctx, proxySpec); len(names) > 0 {
			return checkCreateWarnings{}, ProxyEnvironmentConflictError{Names: names}
		}
	}
	if err := p.authorizeCredentialAttachments(ctx, nil, sshID, envIDs, registryIDs); err != nil {
		return checkCreateWarnings{}, err
	}
	if err := p.checkNameAvailable(ctx, req.Name); err != nil {
		return checkCreateWarnings{}, err
	}
	// Same saved-config resolution as Create, so the dialog learns about an
	// unknown or foreign restoreConfigFromId before it closes (AGENTS.md:
	// fast, knowable failures belong in this precheck).
	if _, _, _, err := p.resolveSavedConfigForCreate(ctx, req.RestoreConfigFrom, req.RestoreConfigFromID); err != nil {
		return checkCreateWarnings{}, err
	}
	if err := p.validateCreateGating(ctx, req); err != nil {
		return checkCreateWarnings{}, err
	}

	// Node scheduling validation (issue #793).
	if err := p.validateCreateNodeScheduling(ctx, req); err != nil {
		return checkCreateWarnings{}, err
	}
	if err := p.validateCreateCustomPodLabels(ctx, req.Labels); err != nil {
		return checkCreateWarnings{}, err
	}

	// Validate capabilities map against catalog (#324).
	if err := p.validateCreateCapabilities(ctx, req); err != nil {
		return checkCreateWarnings{}, err
	}
	if err := p.validateAgentHiveAccessSettings(ctx, req.Capabilities); err != nil {
		return checkCreateWarnings{}, err
	}
	if _, enabled := req.Capabilities["agenthive-access"]; enabled && p.cfg.AuthMode != "local" && p.cfg.AuthMode != "proxy" && p.cfg.AuthMode != "oidc" {
		return checkCreateWarnings{}, fmt.Errorf("agenthive-access requires authentication (auth.mode local, proxy or oidc)")
	}
	if _, enabled := req.Capabilities["chat"]; enabled && p.cfg.AuthMode != "local" && p.cfg.AuthMode != "proxy" && p.cfg.AuthMode != "oidc" {
		return checkCreateWarnings{}, fmt.Errorf("chat requires authentication (auth.mode local, proxy or oidc)")
	}
	checkAgentType, err := resolveAgentType(req.AgentType)
	if err != nil {
		return checkCreateWarnings{}, err
	}
	if err := p.validateAgentDefinition(ctx, checkAgentType); err != nil {
		return checkCreateWarnings{}, err
	}
	if err := p.validateAgentDefinitionMode(ctx, checkAgentType, firstNonEmpty(req.Mode, "persistent")); err != nil {
		return checkCreateWarnings{}, err
	}
	if err := p.validateKeepHomeFoldersForAgent(ctx, req.KeepHomeFolders, firstNonEmpty(req.Mode, "persistent"), checkAgentType); err != nil {
		return checkCreateWarnings{}, err
	}
	defaultResources, err := p.agentSettings.GetEffectiveDefinitionResources(ctx, string(checkAgentType))
	if err != nil {
		return checkCreateWarnings{}, fmt.Errorf("resolving default resources for agentType %q: %w", checkAgentType, err)
	}
	envCheckSpec := StoredSpec{
		AgentType: checkAgentType, Mode: firstNonEmpty(req.Mode, "persistent"),
		LLMBaseURL: req.LLMBaseURL, LLMModels: req.LLMModels,
		Env: req.Env, EnvCredentialIDs: envIDs, EnvCredentialNames: req.EnvCredentialNames,
		FileCredentialIDs: fileIDs, FileCredentialNames: fileNames,
		Capabilities:           req.Capabilities,
		ResourceRequestsCPU:    req.ResourceRequestsCPU,
		ResourceRequestsMemory: req.ResourceRequestsMemory,
		ResourceLimitsMemory:   req.ResourceLimitsMemory,
		ResourceLimitsCPU:      req.ResourceLimitsCPU,
	}
	envCheckSpec.BrowserEnabled = CapabilityMapEnables(req.Capabilities, "browser")
	envCheckSpec.BrowserHeadlessEnabled = CapabilityMapEnables(req.Capabilities, "browser-headless")
	envCheckSpec.BuildkitEnabled = CapabilityMapEnables(req.Capabilities, "buildkit")
	if err := p.validateAgentEnvNames(ctx, envCheckSpec); err != nil {
		return checkCreateWarnings{}, err
	}

	if err := p.validateCreateDefaultHosts(ctx, req.DefaultHosts); err != nil {
		return checkCreateWarnings{}, err
	}

	sshCredential := firstNonEmpty(req.SSHCredentialID, req.SSHCredentialName)
	if req.TemplateOpenSSH && sshCredential == "" {
		sshCredential = "template-open-ssh"
	}
	if err := validateClonePlan(normalizeRepos(req.Repos, req.RepoURL, req.RepoRef), req.CloneIntoSubdir, sshCredential); err != nil {
		return checkCreateWarnings{}, err
	}
	if err := validateOpencodeConfigJSON(req.OpencodeConfigJSON); err != nil {
		return checkCreateWarnings{}, err
	}
	if err := ValidateVolumeRetentionPolicy(req.VolumeRetentionPolicy); err != nil {
		return checkCreateWarnings{}, err
	}
	if err := ValidateWorkspaceVolume(req.WorkspaceVolume); err != nil {
		return checkCreateWarnings{}, err
	}
	if err := ValidateWorkspaceVolumeTaskMode(req.WorkspaceVolume, req.Mode); err != nil {
		return checkCreateWarnings{}, err
	}
	if err := ValidateWorkspaceVolumeRetain(req.WorkspaceVolume, req.VolumeRetentionPolicy); err != nil {
		return checkCreateWarnings{}, err
	}
	if err := validateQuantities(createQuantityFields(req)); err != nil {
		return checkCreateWarnings{}, err
	}
	if err := validateMemoryRequestLimit(firstNonEmpty(req.ResourceRequestsMemory, defaultResources.RequestsMemory), firstNonEmpty(req.ResourceLimitsMemory, defaultResources.LimitsMemory)); err != nil {
		return checkCreateWarnings{}, err
	}
	if err := validateMemoryRequestLimit(firstNonEmpty(req.ResourceRequestsCPU, defaultResources.RequestsCPU), firstNonEmpty(req.ResourceLimitsCPU, defaultResources.LimitsCPU)); err != nil {
		return checkCreateWarnings{}, fmt.Errorf("CPU request/limit: %w", err)
	}
	toolsRepository, toolsTag, err := p.agentSettings.GetToolsImage(ctx)
	if err != nil {
		return checkCreateWarnings{}, fmt.Errorf("resolving default tools image: %w", err)
	}
	// Toolbox rules (issue #102): fast and knowable, so they belong in
	// this pre-flight rather than only failing the real Create after the
	// dialog has closed (see AGENTS.md).
	checkSpec := toolboxCheckSpec(req)
	if !checkSpec.ToolboxDisabled {
		if err := requireToolsImage(firstNonEmpty(req.ToolsImageRepository, toolsRepository), firstNonEmpty(req.ToolsImageTag, toolsTag)); err != nil {
			return checkCreateWarnings{}, err
		}
	}
	if err := p.checkRuntimeImage(ctx); err != nil {
		return checkCreateWarnings{}, err
	}
	if err := validateToolbox(checkSpec); err != nil {
		return checkCreateWarnings{}, err
	}
	if err := p.validateReferences(ctx, firstNonEmpty(req.SSHCredentialID, req.SSHCredentialName), credentialRefs(req.EnvCredentialIDs, req.EnvCredentialNames), credentialRefs(req.DockerConfigCredentialIDs, req.DockerConfigCredentialNames), req.CustomSkills); err != nil {
		return checkCreateWarnings{}, err
	}
	// Task-mode browser precheck: same native-sidecar version gate as
	// Create, so the dialog gets a fast rejection before closing.
	mode := firstNonEmpty(req.Mode, "persistent")
	if mode == "task" && CapabilityMapEnables(req.Capabilities, "browser") {
		supported, err := p.nativeSidecarsSupported(ctx)
		if err != nil {
			return checkCreateWarnings{}, fmt.Errorf("checking Kubernetes version for task-mode browser: %w", err)
		}
		if !supported {
			v, _ := p.k8sVersion(ctx)
			return checkCreateWarnings{}, fmt.Errorf(`browserEnabled requires Kubernetes >= 1.29 for task mode (native sidecars); your cluster runs %s`, v.String())
		}
	}

	// Hostname conflict check (issue #106): only explicitly given hosts
	// can conflict at precheck (defaults contain the not-yet-assigned id).
	warnings := newCheckCreateWarnings()
	if proxyOn {
		warnings.ProxyVariables = p.proxyEnvOverrideNames(ctx, proxySpec)
		if req.EgressPresets != nil {
			proxySpec.EgressPresets = append([]string(nil), (*req.EgressPresets)...)
		} else {
			proxySpec.EgressPresets, err = p.defaultEgressPresetNamesForAgent(ctx, proxySpec, nil, proxyMode)
			if err != nil {
				return checkCreateWarnings{}, err
			}
		}
		warnings.ProxyPresetWarnings, err = p.proxyPresetWarnings(ctx, proxySpec)
		if err != nil {
			return checkCreateWarnings{}, err
		}
	}

	// Intra-request duplicates.
	explicitHosts := make(map[string]string)
	if req.IngressHost != nil && *req.IngressHost != "" {
		explicitHosts["ingressHost"] = *req.IngressHost
	}
	if h := capabilitySurfaceHost(req.Capabilities, "code-server", "ide"); h != "" {
		explicitHosts["codeServerHost"] = h
	}
	if h := capabilitySurfaceHost(req.Capabilities, "browser", "web"); h != "" {
		explicitHosts["browserHost"] = h
	}
	if h := capabilitySurfaceHost(req.Capabilities, "terminal", "tty"); h != "" {
		explicitHosts["opencodeTerminalHost"] = h
	}
	for _, c := range checkIntraInstanceDuplicates(explicitHosts) {
		warnings.Warnings = append(warnings.Warnings, hostConflictWarning{
			Type:          "DuplicateHost",
			Host:          c.Host,
			Field:         c.Field,
			ConflictsWith: resourceRefAPI(c.ConflictsWith),
		})
	}

	// Cluster-wide conflicts for explicit hosts.
	for field, host := range explicitHosts {
		for _, c := range p.checkExplicitHostConflicts(ctx, host, field, "") {
			warnings.Warnings = append(warnings.Warnings, hostConflictWarning{
				Type:          "HostConflict",
				Host:          c.Host,
				Field:         c.Field,
				ConflictsWith: resourceRefAPI(c.ConflictsWith),
			})
		}
	}

	return warnings, nil
}

func (p *Provisioner) effectiveDefaultMemoryLimit(ctx context.Context, agentType AgentType) (string, error) {
	if p.agentSettings != nil {
		_, _, limit, err := p.agentSettings.GetResourceDefaults(ctx, agentType)
		if err != nil {
			return "", fmt.Errorf("resolving default resources for agentType %q: %w", agentType, err)
		}
		return limit, nil
	}
	if p.cfg.DefaultResourceLimitsMemory != "" {
		return p.cfg.DefaultResourceLimitsMemory, nil
	}
	return defaultAgentLimitsMemory, nil
}

func applyUpdateHosts(spec *StoredSpec, req UpdateRequest) {
	if req.IngressAuth != nil {
		spec.IngressAuth = *req.IngressAuth
	}
	if req.IngressHost != nil {
		spec.IngressHost = *req.IngressHost
		if isTerminalAgent(spec.AgentType) {
			if raw := spec.Capabilities["terminal"]; len(raw) > 0 {
				var terminal map[string]json.RawMessage
				var tty map[string]json.RawMessage
				if json.Unmarshal(raw, &terminal) == nil && json.Unmarshal(terminal["tty"], &tty) == nil {
					var external bool
					_ = json.Unmarshal(tty["external"], &external)
					if external {
						host, _ := json.Marshal(spec.IngressHost)
						tty["host"] = host
						terminal["tty"], _ = json.Marshal(tty)
						if updated, err := json.Marshal(terminal); err == nil {
							spec.Capabilities["terminal"] = updated
						}
					}
				}
			}
		}
	}
}

// CheckUpdateAvailable runs Update's read-only pre-flight checks (only
// hostname conflicts, issue #106). Returns warnings (hostname conflicts)
// or an error (instance not found, validation failure).
func (p *Provisioner) CheckUpdateAvailable(ctx context.Context, id string, req UpdateRequest) (checkCreateWarnings, error) {
	if err := rejectPerAgentPullCredentials(req.Capabilities); err != nil {
		return checkCreateWarnings{}, err
	}
	if req.Tags != nil {
		if _, err := ValidateTags(req.Tags); err != nil {
			return checkCreateWarnings{}, err
		}
	}
	if req.Env != nil {
		if err := validateCustomEnv(req.Env); err != nil {
			return checkCreateWarnings{}, err
		}
	}
	registryIDsFromCapabilities, hasRegistryIDs, err := registryCredentialIDsFromCapabilities(req.Capabilities)
	if err != nil {
		return checkCreateWarnings{}, err
	}
	if hasRegistryIDs {
		req.DockerConfigCredentialIDs = registryIDsFromCapabilities
	}
	existing, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) {
		return checkCreateWarnings{}, ErrNotFound
	}
	if err != nil {
		return checkCreateWarnings{}, fmt.Errorf("loading instance: %w", err)
	}
	if req.KeepHomeFolders != nil {
		if err := p.validateKeepHomeFoldersForAgent(ctx, req.KeepHomeFolders, existing.Mode, existing.AgentType); err != nil {
			return checkCreateWarnings{}, err
		}
	}
	if req.TaskHandoff != nil {
		if existing.Mode != "task" {
			return checkCreateWarnings{}, fmt.Errorf("taskHandoff is only supported for task-mode instances")
		}
		if err := ValidateTaskHandoffRequest(req.TaskHandoff.Request); err != nil {
			return checkCreateWarnings{}, err
		}
	}
	if err := p.checkPersistentVolumeUpdate(ctx, *existing, req); err != nil {
		return checkCreateWarnings{}, err
	}
	if err := validateQuantities(updateQuantityFields(req, existing)); err != nil {
		return checkCreateWarnings{}, err
	}
	if existing.Mode == "task" {
		if err := validateStorageSizeUpdate(req, existing); err != nil {
			return checkCreateWarnings{}, err
		}
	}
	defaultResources, err := p.effectiveAgentResourceDefaults(ctx, existing.AgentType)
	if err != nil {
		return checkCreateWarnings{}, err
	}
	if err := validateMemoryRequestLimit(firstNonEmpty(updateResourceField(req.ResourceRequestsMemory, existing.ResourceRequestsMemory, req.resourceRequestsMemoryPresent), defaultResources.RequestsMemory), firstNonEmpty(updateResourceField(req.ResourceLimitsMemory, existing.ResourceLimitsMemory, req.resourceLimitsMemoryPresent), defaultResources.LimitsMemory)); err != nil {
		return checkCreateWarnings{}, err
	}
	if err := validateMemoryRequestLimit(firstNonEmpty(updateResourceField(req.ResourceRequestsCPU, existing.ResourceRequestsCPU, req.resourceRequestsCPUPresent), defaultResources.RequestsCPU), firstNonEmpty(updateResourceField(req.ResourceLimitsCPU, existing.ResourceLimitsCPU, req.resourceLimitsCPUPresent), defaultResources.LimitsCPU)); err != nil {
		return checkCreateWarnings{}, fmt.Errorf("CPU request/limit: %w", err)
	}
	if err := p.validateUpdateGating(ctx, req, existing); err != nil {
		return checkCreateWarnings{}, err
	}

	// Validate capabilities map against catalog (#324).
	if err := p.validateUpdateCapabilities(ctx, existing, req); err != nil {
		return checkCreateWarnings{}, err
	}

	// Build the proposed spec by merging req over existing. The request's
	// capabilities are changes ({"id": null} removes one), so merge them the
	// way Update does instead of taking them as the whole map.
	proposed := *existing
	proposed.Capabilities = maps.Clone(existing.Capabilities)
	if req.Capabilities != nil {
		merge := req
		merge.Capabilities = maps.Clone(req.Capabilities)
		if _, _, _, err := translateUpdateFlatToCapabilities(&merge, &proposed, p.loadExtensionEntries(ctx)); err != nil {
			return checkCreateWarnings{}, err
		}
		normalizeCapabilities(&proposed)
	}
	if req.EgressPresets != nil {
		selected := append([]string(nil), (*req.EgressPresets)...)
		if err := p.validateEgressPresetSelection(ctx, selected); err != nil {
			return checkCreateWarnings{}, err
		}
		proxyMode, modeErr := p.currentEgressProxyMode(ctx)
		if modeErr != nil {
			return checkCreateWarnings{}, modeErr
		}
		if err := p.validateProxyPresetSelection(ctx, selected, proxyMode); err != nil {
			return checkCreateWarnings{}, err
		}
		proposed.EgressPresets = p.optionalEgressPresetNames(ctx, selected)
	}
	defaultChildEgressPresets(&proposed)
	if raw := proposed.Capabilities["buildkit"]; len(raw) > 0 && string(raw) != "null" {
		var buildkit struct {
			BuildEgressPresets []string `json:"buildEgressPresets"`
		}
		if err := json.Unmarshal(raw, &buildkit); err != nil {
			return checkCreateWarnings{}, fmt.Errorf("decoding buildkit egress presets: %w", err)
		}
		if err := p.validateBuildEgressPresetSelection(ctx, buildkit.BuildEgressPresets); err != nil {
			return checkCreateWarnings{}, err
		}
	}
	if err := p.validateAgentHiveAccessSettings(ctx, proposed.Capabilities); err != nil {
		return checkCreateWarnings{}, err
	}
	applyUpdateHosts(&proposed, req)
	if req.Env != nil {
		proposed.Env = append([]EnvVar(nil), req.Env...)
	}
	if req.EnvCredentialIDs != nil {
		proposed.EnvCredentialIDs = req.EnvCredentialIDs
	}
	if req.EnvCredentialNames != nil {
		proposed.EnvCredentialNames = req.EnvCredentialNames
	}
	proxyOn, err := p.effectiveEgressProxy(ctx, proposed)
	if err != nil {
		return checkCreateWarnings{}, err
	}
	if proxyOn {
		if err := p.validateProxyEnvChanges(ctx, *existing, proposed, req); err != nil {
			return checkCreateWarnings{}, err
		}
	}
	if req.LLMBaseURL != "" {
		proposed.LLMBaseURL = req.LLMBaseURL
	}
	if err := validateCapabilities(proposed, proposed.AgentType); err != nil {
		return checkCreateWarnings{}, err
	}
	if capability := instanceCapabilityNeedsSignIn(proposed); capability != "" && p.cfg.AuthMode != "local" && p.cfg.AuthMode != "proxy" && p.cfg.AuthMode != "oidc" {
		return checkCreateWarnings{}, fmt.Errorf("%s requires authentication (auth.mode local, proxy or oidc)", capability)
	}
	if err := p.validateAgentEnvNames(ctx, proposed); err != nil {
		return checkCreateWarnings{}, err
	}

	// Check for conflicts.
	warnings := newCheckCreateWarnings()
	if proxyOn {
		warnings.ProxyVariables = p.proxyEnvOverrideNames(ctx, proposed)
		warnings.ProxyPresetWarnings, err = p.proxyPresetWarnings(ctx, proposed)
		if err != nil {
			return checkCreateWarnings{}, err
		}
	}
	conflicts := p.checkHostConflicts(ctx, proposed)
	for _, c := range conflicts {
		wType := "HostConflict"
		if c.ConflictsWith.Kind == "SameInstance" {
			wType = "DuplicateHost"
		}
		warnings.Warnings = append(warnings.Warnings, hostConflictWarning{
			Type:          wType,
			Host:          c.Host,
			Field:         c.Field,
			ConflictsWith: resourceRefAPI(c.ConflictsWith),
		})
	}

	return warnings, nil
}

// checkPersistentVolumeUpdate validates growth against the live claims. Helm
// remains the sole writer of PVC requests; this is only a read-only precheck.
func (p *Provisioner) checkPersistentVolumeUpdate(ctx context.Context, spec StoredSpec, req UpdateRequest) error {
	if firstNonEmpty(spec.Mode, "persistent") != "persistent" {
		return nil
	}
	sts, err := p.k8s.AppsV1().StatefulSets(spec.Namespace).Get(ctx, spec.workloadName(), metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("checking persistent volumes: %w", err)
	}
	claims := spec.VolumeClaimNames
	if len(sts.Spec.VolumeClaimTemplates) > 0 {
		// Validate requested growth against the existing claim names while the
		// update path still migrates the StatefulSet before rendering.
		claims = migratedClaimNames(spec, sts)
	}
	requested := map[string]string{"config": req.StorageConfigSize, "data": req.StorageDataSize, "workspace": req.StorageWorkspaceSize}
	current := map[string]string{"config": spec.StorageConfigSize, "data": spec.StorageDataSize, "workspace": spec.StorageWorkspaceSize}
	for role, next := range requested {
		if next == "" || next == current[role] {
			continue
		}
		if _, e := resource.ParseQuantity(next); e != nil {
			continue
		}
		claim := claims[role]
		if claim == "" {
			claim = volumeClaimName(spec, role)
		}
		if err := p.checkClaimResize(ctx, spec.Namespace, claim, role+" volume", next); err != nil {
			return err
		}
	}
	if raw := req.Capabilities["code-server"]; len(raw) > 0 {
		var settings map[string]json.RawMessage
		if err := json.Unmarshal(raw, &settings); err != nil {
			return fmt.Errorf("capabilities.code-server: invalid JSON")
		}
		if value, ok := settings["volumeSize"]; ok {
			var next string
			if err := json.Unmarshal(value, &next); err != nil {
				return fmt.Errorf("capabilities.code-server.volumeSize: must be a Kubernetes quantity like 5Gi")
			}
			// Empty keeps the existing claim's size: nothing to check.
			if _, err := resource.ParseQuantity(next); next != "" && err == nil {
				if err := p.checkClaimResize(ctx, spec.Namespace, volumeClaimName(spec, "code-server-data"), "IDE volume", next); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// checkClaimResize validates a requested PVC resize against the live claim
// and its StorageClass. It is shared by built-in and capability volumes.
func (p *Provisioner) checkClaimResize(ctx context.Context, namespace, claim, role, wanted string) error {
	want, err := resource.ParseQuantity(wanted)
	if err != nil {
		return nil // request validation reports malformed quantities
	}
	pvc, err := p.k8s.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, claim, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("checking %s PVC %q: %w", role, claim, err)
	}
	old, ok := pvc.Spec.Resources.Requests[corev1.ResourceStorage]
	if !ok {
		old = pvc.Status.Capacity[corev1.ResourceStorage]
	}
	if want.Cmp(old) < 0 {
		return fmt.Errorf("%s cannot be shrunk (currently %s)", role, old.String())
	}
	if want.Cmp(old) == 0 {
		return nil
	}
	if pvc.Spec.StorageClassName == nil || *pvc.Spec.StorageClassName == "" {
		return fmt.Errorf("%s has no StorageClass and cannot be expanded", role)
	}
	sc, err := p.k8s.StorageV1().StorageClasses().Get(ctx, *pvc.Spec.StorageClassName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("checking %s StorageClass %q: %w", role, *pvc.Spec.StorageClassName, err)
	}
	if sc.AllowVolumeExpansion == nil || !*sc.AllowVolumeExpansion {
		return fmt.Errorf("%s: StorageClass `%s` doesn't allow volume expansion", role, sc.Name)
	}
	return nil
}

func (p *Provisioner) waitForVolumeResize(ctx context.Context, spec StoredSpec) error {
	if spec.Mode == "task" {
		return nil
	}
	deadline := time.NewTimer(5 * time.Minute)
	defer deadline.Stop()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		pending := false
		var details []string
		for role, size := range map[string]string{"config": spec.StorageConfigSize, "data": spec.StorageDataSize, "workspace": spec.StorageWorkspaceSize} {
			if size == "" {
				continue
			}
			want, err := resource.ParseQuantity(size)
			if err != nil {
				return err
			}
			pvc, err := p.k8s.CoreV1().PersistentVolumeClaims(spec.Namespace).Get(ctx, volumeClaimName(spec, role), metav1.GetOptions{})
			if err != nil {
				return fmt.Errorf("reading %s volume after resize: %w", role, err)
			}
			capacity, ok := pvc.Status.Capacity[corev1.ResourceStorage]
			if ok && capacity.Cmp(want) >= 0 {
				continue
			}
			fsPending := false
			for _, condition := range pvc.Status.Conditions {
				if condition.Type == corev1.PersistentVolumeClaimFileSystemResizePending {
					fsPending = true
				} else if condition.Message != "" {
					details = append(details, role+" volume: "+condition.Message)
				}
			}
			if fsPending {
				continue
			}
			pending = true
		}
		if !pending {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			if len(details) > 0 {
				return fmt.Errorf("timed out waiting for PVC capacity to reach the requested size: %s", strings.Join(details, "; "))
			}
			return fmt.Errorf("timed out waiting for PVC capacity to reach the requested size")
		case <-ticker.C:
		}
	}
}

// Update applies changed fields to an existing instance: merges non-empty
// fields from req over the stored spec, re-applies secrets that were
// resupplied, and re-runs Helm (an upgrade in place). Changes that alter
// the pod template (image tag, capabilities, resources) roll the pod
// right away. Changes that only rewrite a Secret/ConfigMap's contents
// (credentials, passwords, skills) do NOT -- the running pod keeps its
// old values, and the returned Instance reports RestartPending until the
// admin calls Restart (see restart.go, issue #48). The opencode.json seed
// is also stored in a ConfigMap but is the agent's own writable file on
// the config volume (since #812); the agent edits it directly and
// restarts itself to pick up changes.
func storedSpecsEqual(left, right StoredSpec) bool {
	normalizeEmptyCollections := func(spec *StoredSpec) {
		value := reflect.ValueOf(spec).Elem()
		for i := 0; i < value.NumField(); i++ {
			field := value.Field(i)
			if field.CanSet() && (field.Kind() == reflect.Slice || field.Kind() == reflect.Map) && field.Len() == 0 {
				field.SetZero()
			}
		}
	}
	normalizeEmptyCollections(&left)
	normalizeEmptyCollections(&right)
	return reflect.DeepEqual(left, right)
}

func (p *Provisioner) Update(ctx context.Context, id string, req UpdateRequest, wait bool) (*Instance, error) {
	defer p.invalidateInstanceList()
	if err := rejectPerAgentPullCredentials(req.Capabilities); err != nil {
		return nil, err
	}
	if req.Tags != nil {
		tags, err := ValidateTags(req.Tags)
		if err != nil {
			return nil, err
		}
		req.Tags = tags
	}
	if req.Env != nil {
		if err := validateCustomEnv(req.Env); err != nil {
			return nil, err
		}
	}
	registryIDsFromCapabilities, hasRegistryIDs, err := registryCredentialIDsFromCapabilities(req.Capabilities)
	if err != nil {
		return nil, err
	}
	if hasRegistryIDs {
		req.DockerConfigCredentialIDs = registryIDsFromCapabilities
	}
	existing, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, fmt.Errorf("loading instance: %w", err)
	}
	if req.KeepHomeFolders != nil {
		if err := p.validateKeepHomeFoldersForAgent(ctx, req.KeepHomeFolders, existing.Mode, existing.AgentType); err != nil {
			return nil, err
		}
	}
	var selectedToolboxImageID string
	req.Capabilities, req.ToolsImageRepository, req.ToolsImageTag, selectedToolboxImageID, err = p.agentSettings.resolveToolboxCatalogName(ctx, req.Capabilities, req.ToolsImageRepository, req.ToolsImageTag)
	if err != nil {
		return nil, err
	}
	// A create still running can't be edited; a failed one can, to fix it.
	if existing.Provisioning && existing.ReconcileError == "" {
		return nil, ErrProvisioning
	}
	if existing.Deleting {
		return nil, ErrNotFound
	}
	if existing.Backup != nil {
		// A backup or a rollback stops, starts and re-points the agent
		// itself; an edit now would race its volume switch.
		return nil, ErrBackupInProgress
	}
	if existing.onHold() {
		return nil, ErrRestoreHold
	}
	if req.TaskHandoff != nil {
		if existing.Mode != "task" {
			return nil, fmt.Errorf("taskHandoff is only supported for task-mode instances")
		}
		if err := ValidateTaskHandoffRequest(req.TaskHandoff.Request); err != nil {
			return nil, err
		}
	}
	definition, err := p.agentDefinition(ctx, AgentType(existing.AgentType))
	if err != nil {
		return nil, err
	}
	if definition != nil && definition.Spec.Adapter == "opencode" {
		if err := validateOpencodeSeedUpdate(*existing, req); err != nil {
			return nil, err
		}
	}
	if err := p.validateAgentDefinition(ctx, existing.AgentType); err != nil {
		return nil, err
	}
	if err := p.validateUpdateGating(ctx, req, existing); err != nil {
		return nil, err
	}
	// Node scheduling validation (issue #793).
	if err := p.validateUpdateNodeScheduling(ctx, req); err != nil {
		return nil, err
	}
	if err := p.validateUpdateCustomPodLabels(ctx, req.Labels); err != nil {
		return nil, err
	}
	allowedNodeScheduling, err := p.agentSettings.GetAllowNodeScheduling(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving node scheduling setting: %w", err)
	}
	metadataOnly := req
	metadataOnly.Tags = nil
	metadataOnly.DeletionProtection = nil
	if reflect.ValueOf(metadataOnly).IsZero() && (req.Tags != nil || req.DeletionProtection != nil) {
		tags, tagsErr := ValidateTags(existing.Tags)
		if tagsErr != nil {
			return nil, tagsErr
		}
		tagsChanged := req.Tags != nil && !slicesEqualStrings(req.Tags, tags)
		protectionChanged := req.DeletionProtection != nil && *req.DeletionProtection != existing.DeletionProtection
		if tagsChanged || protectionChanged {
			if tagsChanged {
				if err := p.store.SetTags(ctx, id, req.Tags); err != nil {
					return nil, fmt.Errorf("updating tags: %w", err)
				}
			}
			if protectionChanged {
				if err := p.store.SetDeletionProtection(ctx, id, *req.DeletionProtection, ActorFrom(ctx)); err != nil {
					return nil, err
				}
			}
			latest, err := p.store.GetByID(ctx, id)
			if err != nil {
				return nil, err
			}
			latest.RequestID = ""
			return p.toInstance(ctx, *latest), nil
		}
	}

	// Resolved even though most Updates won't need it, specifically for
	// instances created before ToolsImageRepository/Tag existed as a
	// concept at all: their stored spec has them as genuinely empty
	// strings (not "deliberately blank"), and the firstNonEmpty chain
	// below needs a third fallback to backfill that -- without it, an
	// empty spec value stays empty forever (nothing before this ever
	// re-resolves it), which renders the chart's agent-tools-copy
	// initContainer as image ":" and crashes with InvalidImageName.
	// Confirmed the hard way against a real pre-existing instance whose
	// first edit since this field shipped was otherwise unrelated
	// (toggling opencodeTerminal).
	defaultToolsRepository, defaultToolsTag, err := p.agentSettings.GetToolsImage(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving default tools image: %w", err)
	}

	if req.OpencodeConfigJSON != nil {
		if err := validateOpencodeConfigJSON(*req.OpencodeConfigJSON); err != nil {
			return nil, err
		}
	}
	if err := validateQuantities(updateQuantityFields(req, existing)); err != nil {
		return nil, err
	}
	if existing.Mode == "task" {
		if err := validateStorageSizeUpdate(req, existing); err != nil {
			return nil, err
		}
	}
	defaultResources, err := p.effectiveAgentResourceDefaults(ctx, existing.AgentType)
	if err != nil {
		return nil, err
	}
	if err := validateMemoryRequestLimit(firstNonEmpty(updateResourceField(req.ResourceRequestsMemory, existing.ResourceRequestsMemory, req.resourceRequestsMemoryPresent), defaultResources.RequestsMemory), firstNonEmpty(updateResourceField(req.ResourceLimitsMemory, existing.ResourceLimitsMemory, req.resourceLimitsMemoryPresent), defaultResources.LimitsMemory)); err != nil {
		return nil, err
	}
	if err := validateMemoryRequestLimit(firstNonEmpty(updateResourceField(req.ResourceRequestsCPU, existing.ResourceRequestsCPU, req.resourceRequestsCPUPresent), defaultResources.RequestsCPU), firstNonEmpty(updateResourceField(req.ResourceLimitsCPU, existing.ResourceLimitsCPU, req.resourceLimitsCPUPresent), defaultResources.LimitsCPU)); err != nil {
		return nil, fmt.Errorf("CPU request/limit: %w", err)
	}

	spec := *existing
	if req.EgressProxy != nil {
		setting := p.networkPolicySetting.Load()
		if setting == nil {
			current, _, settingErr := p.NetworkPolicySettings(ctx)
			if settingErr != nil {
				return nil, settingErr
			}
			setting = &current
		}
		if err := validateEgressProxyPreference(setting.EgressProxyMode, req.EgressProxy); err != nil {
			return nil, err
		}
	}
	if req.EgressPresets != nil {
		selected := append([]string(nil), (*req.EgressPresets)...)
		if err := p.validateEgressPresetSelection(ctx, selected); err != nil {
			return nil, err
		}
		proxyMode, modeErr := p.currentEgressProxyMode(ctx)
		if modeErr != nil {
			return nil, modeErr
		}
		if err := p.validateProxyPresetSelection(ctx, selected, proxyMode); err != nil {
			return nil, err
		}
		spec.EgressPresets = p.optionalEgressPresetNames(ctx, selected)
	}
	if req.EgressProxy != nil {
		spec.EgressProxy = cloneBoolPointer(req.EgressProxy)
	}
	if req.NoProxy != nil {
		if err := ValidateNoProxyEntries(*req.NoProxy); err != nil {
			return nil, err
		}
		spec.NoProxy = append([]string(nil), (*req.NoProxy)...)
	}
	if req.TaskHandoff != nil {
		spec.TaskHandoff = req.TaskHandoff
	}
	if req.Tags != nil {
		spec.Tags = req.Tags
	}
	// Keep the stored map to compare after capability updates.
	storedCapabilities := maps.Clone(existing.Capabilities)
	if req.DeletionProtection != nil {
		spec.DeletionProtection = *req.DeletionProtection
	}
	customSkills := spec.CustomSkills
	if req.CustomSkills != nil {
		if spec.Mode == "task" && !slicesEqualStrings(req.CustomSkills, spec.CustomSkills) {
			return nil, fmt.Errorf("custom skills can only be set when a task is created")
		}
		customSkills = req.CustomSkills
	}
	spec.RuntimeClassName = firstNonEmpty(req.RuntimeClassName, spec.RuntimeClassName)
	if req.ReadOnlyRootFilesystem != nil {
		spec.ReadOnlyRootFilesystem = *req.ReadOnlyRootFilesystem
	}
	if req.Labels != nil {
		spec.Labels = cloneStringMap(*req.Labels)
	}
	// Node scheduling (issue #793): clear stored values when setting is off,
	// apply request values when setting is on.
	if !allowedNodeScheduling {
		spec.NodeSelector = nil
		spec.Tolerations = nil
	} else {
		if req.NodeSelector != nil {
			spec.NodeSelector = *req.NodeSelector
		}
		if req.Tolerations != nil {
			spec.Tolerations = req.Tolerations
		}
	}
	spec.ImageRepository = firstNonEmpty(req.ImageRepository, spec.ImageRepository)
	spec.ImageTag = firstNonEmpty(req.ImageTag, spec.ImageTag)
	spec.ToolsImageRepository = firstNonEmpty(req.ToolsImageRepository, spec.ToolsImageRepository, defaultToolsRepository)
	spec.ToolsImageTag = firstNonEmpty(req.ToolsImageTag, spec.ToolsImageTag, defaultToolsTag)
	spec.FollowedToolboxImageID = updateFollowedToolboxImageID(existing, req, selectedToolboxImageID)
	spec.FollowedToolboxImageName = ""
	if spec.FollowedToolboxImageID != "" {
		spec.FollowedToolboxImageName = existing.FollowedToolboxImageName
		if selectedToolboxImageID != "" {
			images, _, catalogErr := p.agentSettings.GetHarnessToolImages(ctx)
			if catalogErr != nil {
				return nil, fmt.Errorf("resolving followed toolbox image name: %w", catalogErr)
			}
			for _, image := range images {
				if image.ID == selectedToolboxImageID {
					spec.FollowedToolboxImageName = image.Name
					break
				}
			}
		}
	}
	// firstNonEmpty's third fallback backfills instances created before
	// this field existed, same reasoning as ToolsImageRepository/Tag
	// above -- their stored spec has "" (not "deliberately copy"), and
	// without a fallback that would stay empty forever.
	// Every pod boots from the agent-runtime image -- including instances
	// created before it existed, which pick it up on this re-render. The
	// toolbox image is only needed while the toolbox is on (issue #102).
	if !spec.ToolboxDisabled {
		if err := requireToolsImage(spec.ToolsImageRepository, spec.ToolsImageTag); err != nil {
			return nil, err
		}
	}
	if err := p.checkRuntimeImage(ctx); err != nil {
		return nil, err
	}
	spec.StorageConfigSize = firstNonEmpty(req.StorageConfigSize, spec.StorageConfigSize)
	spec.StorageDataSize = firstNonEmpty(req.StorageDataSize, spec.StorageDataSize)
	spec.StorageWorkspaceSize = firstNonEmpty(req.StorageWorkspaceSize, spec.StorageWorkspaceSize)
	if req.StorageHomeSize != nil {
		spec.StorageHomeSize = *req.StorageHomeSize
	}
	if req.KeepHomeFolders != nil {
		spec.KeepHomeFolders = append([]string(nil), req.KeepHomeFolders...)
	}
	// WorkspaceVolume is create-only: reject any attempt to change it.
	if req.WorkspaceVolume != "" && req.WorkspaceVolume != spec.WorkspaceVolume {
		return nil, fmt.Errorf("workspaceVolume cannot be changed on an existing instance")
	}
	if err := p.preserveLiveVolumeRequests(ctx, &spec); err != nil {
		return nil, err
	}
	if req.VolumeRetentionPolicy != nil {
		if err := ValidateVolumeRetentionPolicy(*req.VolumeRetentionPolicy); err != nil {
			return nil, err
		}
		spec.VolumeRetentionPolicy = normalizeRetention(*req.VolumeRetentionPolicy)
	}
	if req.OpencodeConfigJSON != nil {
		spec.OpencodeConfigJSON = *req.OpencodeConfigJSON
	}
	spec.LLMBaseURL = firstNonEmpty(req.LLMBaseURL, spec.LLMBaseURL)
	if req.LLMModels != nil {
		spec.LLMModels = req.LLMModels
	}
	applyUpdateHosts(&spec, req)
	if err := p.applyUpdateDefaultHosts(ctx, existing, &spec); err != nil {
		return nil, err
	}
	spec.ResourceRequestsCPU = updateResourceField(req.ResourceRequestsCPU, spec.ResourceRequestsCPU, req.resourceRequestsCPUPresent)
	spec.ResourceRequestsMemory = updateResourceField(req.ResourceRequestsMemory, spec.ResourceRequestsMemory, req.resourceRequestsMemoryPresent)
	spec.ResourceLimitsMemory = updateResourceField(req.ResourceLimitsMemory, spec.ResourceLimitsMemory, req.resourceLimitsMemoryPresent)
	spec.ResourceLimitsCPU = updateResourceField(req.ResourceLimitsCPU, spec.ResourceLimitsCPU, req.resourceLimitsCPUPresent)
	existingIDs := map[string]bool{}
	if existing.SSHCredentialID != "" {
		existingIDs[existing.SSHCredentialID] = true
	}
	for _, id := range existing.EnvCredentialIDs {
		existingIDs[id] = true
	}
	for _, id := range existing.FileCredentialIDs {
		existingIDs[id] = true
	}
	for _, id := range existing.DockerConfigCredentialIDs {
		existingIDs[id] = true
	}
	if req.SSHCredentialID != nil || req.SSHCredentialName != nil {
		name := ""
		if req.SSHCredentialName != nil {
			name = *req.SSHCredentialName
		}
		id := ""
		if req.SSHCredentialID != nil {
			id = *req.SSHCredentialID
		}
		resolved, _, _, _, err := p.resolveCredentialReferences(ctx, ActorFrom(ctx), name, id, nil, nil, nil, nil, existingIDs)
		if err != nil {
			return nil, err
		}
		spec.SSHCredentialID = resolved
		spec.SSHCredentialName = ""
		if resolved != "" {
			if id == "" {
				spec.SSHCredentialName = name
			} else if reader, ok := p.creds.(CredentialMetadataReader); ok {
				if meta, found, err := reader.CredentialByID(ctx, resolved); err != nil {
					return nil, err
				} else if found {
					spec.SSHCredentialName = meta.Name
				}
			}
		}
	}
	if req.Env != nil {
		spec.Env = append([]EnvVar(nil), req.Env...)
	}
	if req.EnvCredentialIDs != nil || req.EnvCredentialNames != nil {
		names, ids := req.EnvCredentialNames, req.EnvCredentialIDs
		_, resolved, resolvedNames, _, err := p.resolveCredentialReferences(ctx, ActorFrom(ctx), "", "", names, ids, nil, nil, existingIDs)
		if err != nil {
			return nil, err
		}
		spec.EnvCredentialIDs = resolved
		spec.EnvCredentialNames = resolvedNames
	}
	proxyOn, err := p.effectiveEgressProxy(ctx, spec)
	if err != nil {
		return nil, fmt.Errorf("resolving egress proxy setting: %w", err)
	}
	if proxyOn {
		if err := p.validateProxyEnvChanges(ctx, *existing, spec, req); err != nil {
			return nil, err
		}
	}
	if req.DockerConfigCredentialIDs != nil || req.DockerConfigCredentialNames != nil {
		names, ids := req.DockerConfigCredentialNames, req.DockerConfigCredentialIDs
		_, _, _, resolved, err := p.resolveCredentialReferences(ctx, ActorFrom(ctx), "", "", nil, nil, names, ids, existingIDs)
		if err != nil {
			return nil, err
		}
		spec.DockerConfigCredentialIDs = resolved
		if len(resolved) > 0 || spec.Capabilities["buildkit"] != nil {
			if spec.Capabilities == nil {
				spec.Capabilities = map[string]json.RawMessage{}
			}
			if err := setRegistryCredentialIDs(spec.Capabilities, resolved); err != nil {
				return nil, err
			}
		}
		if ids != nil {
			spec.DockerConfigCredentialNames = make([]string, len(ids))
			for i, id := range ids {
				if reader, ok := p.creds.(CredentialMetadataReader); ok {
					if meta, found, err := reader.CredentialByID(ctx, id); err == nil && found {
						spec.DockerConfigCredentialNames[i] = meta.Name
					}
				}
			}
		} else {
			spec.DockerConfigCredentialNames = names
		}
	}
	if req.FileCredentialIDs != nil || req.FileCredentialNames != nil {
		ids, names, err := p.resolveFileCredentialReferences(ctx, ActorFrom(ctx), req.FileCredentialNames, req.FileCredentialIDs, existingIDs)
		if err != nil {
			return nil, err
		}
		spec.FileCredentialIDs, spec.FileCredentialNames = ids, names
	}
	if req.CustomSkills != nil {
		spec.CustomSkills = customSkills
	}

	// Translate flat capability fields into the capabilities map and
	// validate the map against the catalog (#324).
	extensions := p.loadExtensionEntries(ctx)
	_, wantDefaultTTY, extUpdatePasswords, err := translateUpdateFlatToCapabilities(&req, &spec, extensions)
	if err != nil {
		return nil, err
	}
	if raw := spec.Capabilities["buildkit"]; len(raw) > 0 && string(raw) != "null" {
		var buildkit struct {
			BuildEgressPresets []string `json:"buildEgressPresets"`
		}
		if err := json.Unmarshal(raw, &buildkit); err != nil {
			return nil, fmt.Errorf("decoding buildkit egress presets: %w", err)
		}
		if err := p.validateBuildEgressPresetSelection(ctx, buildkit.BuildEgressPresets); err != nil {
			return nil, err
		}
	}
	defaultChildEgressPresets(&spec)
	// Apply default host for claude/codex TTY when the user requested
	// external:true without an explicit host — same pattern as opencode's
	// terminal in applyUpdateDefaultHosts.
	if wantDefaultTTY && isTerminalAgent(spec.AgentType) {
		domain, err := p.agentSettings.GetDomain(ctx)
		if err != nil {
			return nil, fmt.Errorf("resolving default domain: %w", err)
		}
		if domain == "" {
			return nil, fmt.Errorf("capabilities.terminal.tty.external requires a configured domain")
		}
		host := spec.defaultHost(hostSuffixTerminal, domain)
		spec.IngressHost = host
		if spec.Capabilities == nil {
			spec.Capabilities = make(map[string]json.RawMessage)
		}
		spec.Capabilities["terminal"] = marshalSurfaceCapability("tty", host, spec.Capabilities["terminal"])
	}
	if isTerminalAgent(spec.AgentType) {
		if req.IngressHost != nil {
			if spec.Capabilities == nil {
				spec.Capabilities = make(map[string]json.RawMessage)
			}
			spec.Capabilities["terminal"] = marshalSurfaceCapability("tty", spec.IngressHost, spec.Capabilities["terminal"])
		} else if req.Capabilities != nil {
			if _, hasTerminal := req.Capabilities["terminal"]; hasTerminal {
				if spec.Capabilities == nil {
					spec.Capabilities = make(map[string]json.RawMessage)
				}
				spec.Capabilities["terminal"] = req.Capabilities["terminal"]
			}
		}
	}
	if err := p.fillSurfaceDefaultHosts(ctx, &spec, storedCapabilities, extensions); err != nil {
		return nil, err
	}
	normalizeCapabilities(&spec)
	if err := p.validateCapabilityContainerPorts(ctx, &spec); err != nil {
		return nil, err
	}
	if err := p.validateAgentEnvNames(ctx, spec); err != nil {
		return nil, err
	}
	if err := validateCapabilitiesMapWithPrevious(&spec, spec.AgentType, spec.Mode, extensions, storedCapabilities); err != nil {
		return nil, err
	}
	before := *existing
	before.Capabilities = storedCapabilities
	if err := p.validateSurfaceAuthAvailability(ctx, spec, &before); err != nil {
		return nil, err
	}
	if selectedToolboxImageID == "" && spec.FollowedToolboxImageID != "" && !spec.ToolboxDisabled && CapabilityMapEnables(spec.Capabilities, "toolbox") {
		images, _, catalogErr := p.agentSettings.GetHarnessToolImages(ctx)
		if catalogErr != nil {
			return nil, fmt.Errorf("resolving followed toolbox image: %w", catalogErr)
		}
		for _, image := range images {
			if image.ID != spec.FollowedToolboxImageID || (image.Repository == spec.ToolsImageRepository && image.Tag == spec.ToolsImageTag) {
				continue
			}
			previousRepo, previousTag := spec.ToolsImageRepository, spec.ToolsImageTag
			spec.ToolsImageRepository, spec.ToolsImageTag = image.Repository, image.Tag
			if requirementErr := p.validateToolRequirements(ctx, &spec, extensions); requirementErr != nil {
				spec.ToolsImageRepository, spec.ToolsImageTag = previousRepo, previousTag
			}
			break
		}
	}
	if selectedToolboxImageID != "" && !spec.ToolboxDisabled && CapabilityMapEnables(spec.Capabilities, "toolbox") {
		if requirementErr := p.validateToolRequirements(ctx, &spec, extensions); requirementErr != nil {
			return nil, requirementErr
		}
	}
	if err := p.validateChangedCapabilityRequirements(ctx, &before, &spec, extensions); err != nil {
		return nil, err
	}

	if err := p.authorizeCredentialAttachments(ctx, existing, spec.SSHCredentialID, spec.EnvCredentialIDs, spec.DockerConfigCredentialIDs); err != nil {
		return nil, err
	}
	// Every attached credential and skill must exist, checked against
	// the merged spec so an Update that detaches a missing item passes
	// (issue #101). Only checked here; the controller copies their
	// content when it applies the change.
	if err := p.validateCustomEnvCredentialCollisions(ctx, spec.Env, spec.EnvCredentialIDs, spec.EnvCredentialNames); err != nil {
		return nil, err
	}
	if err := p.validateFileCredentials(ctx, spec.FileCredentialIDs, spec.EnvCredentialIDs, spec.Env); err != nil {
		return nil, err
	}
	if err := p.validateReferences(ctx, firstNonEmpty(spec.SSHCredentialID, spec.SSHCredentialName), credentialRefs(spec.EnvCredentialIDs, spec.EnvCredentialNames), credentialRefs(spec.DockerConfigCredentialIDs, spec.DockerConfigCredentialNames), spec.CustomSkills); err != nil {
		return nil, err
	}
	// One pass over every registered capability's validation rule --
	// same helper Create uses, run once here after all the per-field
	// merges above instead of inline inside the opencodeTerminal merge
	// specifically.
	if err := validateCapabilities(spec, spec.AgentType); err != nil {
		return nil, err
	}
	if err := p.validateAgentHiveAccessSettings(ctx, spec.Capabilities); err != nil {
		return nil, err
	}
	if capability := instanceCapabilityNeedsSignIn(spec); capability != "" && p.cfg.AuthMode != "local" && p.cfg.AuthMode != "proxy" && p.cfg.AuthMode != "oidc" {
		return nil, fmt.Errorf("%s requires authentication (auth.mode local, proxy or oidc)", capability)
	}
	tagsChanged := !slicesEqualStrings(spec.Tags, existing.Tags)
	protectionChanged := spec.DeletionProtection != existing.DeletionProtection
	if tagsChanged || protectionChanged {
		comparison := spec
		comparison.Tags = existing.Tags
		comparison.DeletionProtection = existing.DeletionProtection
		if storedSpecsEqual(comparison, *existing) {
			if tagsChanged {
				if err := p.store.SetTags(ctx, id, spec.Tags); err != nil {
					return nil, fmt.Errorf("updating tags: %w", err)
				}
			}
			if protectionChanged {
				if err := p.store.SetDeletionProtection(ctx, id, spec.DeletionProtection, ActorFrom(ctx)); err != nil {
					return nil, err
				}
			}
			latest, err := p.store.GetByID(ctx, id)
			if err != nil {
				return nil, err
			}
			return p.toInstance(ctx, *latest), nil
		}
	}

	reqID, err := newRequestID()
	if err != nil {
		return nil, err
	}
	cr, err := p.store.GetCR(ctx, spec.ID)
	if err != nil {
		return nil, fmt.Errorf("loading instance: %w", err)
	}
	if err := p.checkPersistentVolumeUpdate(ctx, *existing, req); err != nil {
		return nil, err
	}
	// An agent that isn't deployed only saves its settings (#994); any
	// other edit copies the credentials into the agent again.
	if !existing.notDeployed() {
		if err := p.checkCredentialsHaveValues(ctx, spec); err != nil {
			return nil, err
		}
	}
	pw := pendingPasswords{Server: req.ServerPassword}
	if err := p.store.WritePendingCredentials(ctx, spec.ID, pw, cr); err != nil {
		return nil, fmt.Errorf("saving passwords: %w", err)
	}
	if err := p.store.WritePendingSurfacePasswords(ctx, spec.ID, extUpdatePasswords); err != nil {
		return nil, fmt.Errorf("saving extension surface passwords: %w", err)
	}
	if err := p.store.SaveSpec(ctx, spec, reqID); err != nil {
		return nil, fmt.Errorf("saving instance record: %w", err)
	}
	if req.DeletionProtection != nil && spec.DeletionProtection != existing.DeletionProtection {
		if err := p.store.SetDeletionProtection(ctx, spec.ID, spec.DeletionProtection, ActorFrom(ctx)); err != nil {
			return nil, fmt.Errorf("setting deletion protection: %w", err)
		}
	}
	inst, err := p.finishRequest(ctx, spec, reqID, wait)
	return inst, err
}

func updateFollowedToolboxImageID(existing *StoredSpec, req UpdateRequest, selectedID string) string {
	if req.PinToolsImage {
		return ""
	}
	if selectedID != "" {
		return selectedID
	}
	if (req.ToolsImageRepository != "" && req.ToolsImageRepository != existing.ToolsImageRepository) || (req.ToolsImageTag != "" && req.ToolsImageTag != existing.ToolsImageTag) {
		return ""
	}
	return existing.FollowedToolboxImageID
}

// preserveLiveVolumeRequests prevents a chart re-render from asking Kubernetes
// to shrink a claim that an operator previously expanded by hand.
func (p *Provisioner) preserveLiveVolumeRequests(ctx context.Context, spec *StoredSpec) error {
	if p.k8s == nil || firstNonEmpty(spec.Mode, "persistent") != "persistent" {
		return nil
	}
	sizes := map[string]*string{"config": &spec.StorageConfigSize, "data": &spec.StorageDataSize, "workspace": &spec.StorageWorkspaceSize}
	for role, size := range sizes {
		pvc, err := p.k8s.CoreV1().PersistentVolumeClaims(spec.Namespace).Get(ctx, volumeClaimName(*spec, role), metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("checking %s volume size: %w", role, err)
		}
		live, ok := pvc.Spec.Resources.Requests[corev1.ResourceStorage]
		if !ok {
			live = pvc.Status.Capacity[corev1.ResourceStorage]
		}
		stored, err := resource.ParseQuantity(*size)
		if *size == "" || err == nil && live.Cmp(stored) > 0 {
			*size = live.String()
		}
	}
	return nil
}

// UpdateInstance re-renders the instance with current chart/settings
// without changing the stored spec (#240). It creates a fresh request
// annotation to trigger the controller's apply path, which will use the
// stored spec with the current chart and global settings. If restart is
// true, it also runs the normal Restart after a successful apply.
func (p *Provisioner) UpdateInstance(ctx context.Context, id string, restart bool) (*Instance, error) {
	defer p.invalidateInstanceList()
	spec, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, fmt.Errorf("loading instance: %w", err)
	}
	if spec.Provisioning && spec.ReconcileError == "" {
		return nil, ErrProvisioning
	}
	if spec.Mode == "task" {
		return nil, fmt.Errorf("task-mode instances cannot be updated")
	}
	if spec.notDeployed() {
		return nil, ErrNotDeployed
	}
	if err := p.checkRestoredChange(ctx, *spec); err != nil {
		return nil, err
	}
	followedToolboxChanged := false
	if spec.FollowedToolboxImageID != "" && CapabilityMapEnables(spec.Capabilities, "toolbox") && !spec.ToolboxDisabled {
		images, _, err := p.agentSettings.GetHarnessToolImages(ctx)
		if err != nil {
			return nil, fmt.Errorf("resolving followed toolbox image: %w", err)
		}
		for _, image := range images {
			if image.ID != spec.FollowedToolboxImageID {
				continue
			}
			previousRepo, previousTag := spec.ToolsImageRepository, spec.ToolsImageTag
			spec.ToolsImageRepository, spec.ToolsImageTag = image.Repository, image.Tag
			if err := p.validateToolRequirements(ctx, spec, p.loadExtensionEntries(ctx)); err != nil {
				spec.ToolsImageRepository, spec.ToolsImageTag = previousRepo, previousTag
				return nil, fmt.Errorf("%w: %w", ErrFollowedToolboxImageRequirements, err)
			}
			if previousRepo != image.Repository || previousTag != image.Tag {
				followedToolboxChanged = true
			}
			break
		}
	}

	var releaseTaskLock func()
	if restart {
		releaseTaskLock, err = p.lockAgentTaskState(ctx, id)
		if err != nil {
			return nil, err
		}
		defer func() {
			if releaseTaskLock != nil {
				releaseTaskLock()
			}
		}()
		if err := p.cancelActiveTaskUnlocked(ctx, id, "cancelled: agent updated by "+firstNonEmpty(ActorFrom(ctx), "user")); err != nil {
			return nil, err
		}
	}

	// Node scheduling (issue #793): clear stored values when setting is off.
	allowed, err := p.agentSettings.GetAllowNodeScheduling(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving node scheduling setting: %w", err)
	}
	nodeSchedulingChanged := !allowed && (len(spec.NodeSelector) > 0 || len(spec.Tolerations) > 0)
	if nodeSchedulingChanged {
		spec.NodeSelector = nil
		spec.Tolerations = nil
	}

	// Trigger a fresh apply with a new request annotation. The controller
	// will re-render using the stored spec and current chart/settings.
	reqID, err := newRequestID()
	if err != nil {
		return nil, err
	}
	requestWritten := false
	if followedToolboxChanged || nodeSchedulingChanged {
		if err := p.store.SaveSpec(ctx, *spec, reqID); err != nil {
			return nil, fmt.Errorf("saving update settings: %w", err)
		}
		requestWritten = true
	}
	if !requestWritten {
		if err := p.store.RequestUpdate(ctx, spec.ID, reqID); err != nil {
			return nil, fmt.Errorf("requesting update: %w", err)
		}
	}
	if releaseTaskLock != nil {
		releaseTaskLock()
		releaseTaskLock = nil
	}

	inst, err := p.finishRequest(ctx, *spec, reqID, true)
	if err != nil {
		return nil, err
	}

	if restart {
		return p.Restart(ctx, id)
	}
	return inst, nil
}

// finishRequest returns the instance once its change is accepted. With
// wait, it first waits for the controller to handle requestID: a failed
// attempt comes back as the error, while the spec stays saved and the
// controller keeps retrying it (issue #140). Without wait it returns
// right away; the caller follows requestId on the instance (issue #147).
func (p *Provisioner) finishRequest(ctx context.Context, spec StoredSpec, requestID string, wait bool) (*Instance, error) {
	// The controller leaves an agent that isn't deployed alone (#994): its
	// edits are saved, not applied, so there's nothing to wait for.
	if wait && !spec.notDeployed() {
		if _, err := p.store.WaitForRequest(ctx, spec.ID, requestID); err != nil {
			latest, getErr := p.store.GetByID(context.WithoutCancel(ctx), spec.ID)
			if getErr == nil {
				inst := p.toInstance(context.WithoutCancel(ctx), *latest)
				return inst, &CreatePendingError{Instance: inst, Cause: err, Stuck: p.cloneHookStatus(context.WithoutCancel(ctx), spec), Timeout: errors.Is(err, errStillApplying) || errors.Is(err, context.DeadlineExceeded) || strings.Contains(strings.ToLower(err.Error()), "timed out")}
			}
			return nil, err
		}
	}
	latest, err := p.store.GetByID(ctx, spec.ID)
	if err != nil {
		return nil, err
	}
	return p.toInstance(ctx, *latest), nil
}

// CreatePendingError means Create persisted an instance, but its first
// reconciliation failed while the controller continues retrying.
type CreatePendingError struct {
	Instance *Instance
	Cause    error
	Stuck    string
	Timeout  bool
}

func (e *CreatePendingError) Error() string { return e.Cause.Error() }
func (e *CreatePendingError) Unwrap() error { return e.Cause }

// Delete uninstalls the Helm release and deletes the whole namespace --
// which takes every Secret/ConfigMap/PVC in it down too. PVC deletion
// typically also deletes the underlying volume (most StorageClasses default
// to reclaimPolicy: Delete), so this is NOT recoverable: the session
// history, auth.json, and workspace repos for this instance are gone. The
// API handler is expected to make the caller confirm that explicitly --
// this method does not ask twice.
//
// Works the same on an instance whose Create failed or was interrupted
// (Provisioning still set): Create writes the record before touching the
// cluster, so there's always a record to find the namespace from -- the
// name alone no longer identifies a namespace (issue #110).
func (p *Provisioner) Delete(ctx context.Context, spec StoredSpec, wait bool) (*Instance, error) {
	defer p.invalidateInstanceList()
	if spec.restoreHeld() && !spec.Deleting {
		return nil, p.deleteRestored(ctx, spec, wait)
	}
	cr, err := p.store.GetCR(ctx, spec.ID)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("loading instance: %w", err)
	}
	if cr.Annotations[deletionProtectionAnnotation] == "true" && cr.DeletionTimestamp == nil {
		return nil, ErrDeletionProtected
	}
	var releaseTaskLock func()
	if cr.DeletionTimestamp == nil {
		releaseTaskLock, err = p.lockAgentTaskState(ctx, spec.ID)
		if err != nil {
			return nil, err
		}
		defer func() {
			if releaseTaskLock != nil {
				releaseTaskLock()
			}
		}()
	}
	// Revoke only once the delete will go ahead: a refused (protected)
	// delete must leave the agent's key working.
	if p.instanceKeys != nil {
		if err := p.revokeInstanceKey(ctx, spec); err != nil {
			return nil, fmt.Errorf("revoking instance access key: %w", err)
		}
	}
	if err := p.CloseWorkspace(ctx, spec.ID); err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	if cr.DeletionTimestamp == nil {
		if err := p.cancelActiveTaskUnlocked(ctx, spec.ID, "cancelled: agent deleted by "+firstNonEmpty(ActorFrom(ctx), "user")); err != nil {
			return nil, err
		}
		if err := p.cancelQueuedTasksUnlocked(ctx, spec.ID, "cancelled: agent deleted by "+firstNonEmpty(ActorFrom(ctx), "user")); err != nil {
			return nil, err
		}
	}
	reqID := cr.Annotations[requestAnnotation]
	if cr.DeletionTimestamp == nil {
		// The controller's finalizer does the teardown (issue #140), so a
		// delete interrupted by an AgentHive restart still finishes.
		if reqID, err = newRequestID(); err != nil {
			return nil, err
		}
		if err := p.store.RequestDelete(ctx, cr, reqID); err != nil {
			return nil, fmt.Errorf("deleting instance record: %w", err)
		}
		releaseTaskLock()
		releaseTaskLock = nil
	}
	if wait {
		return nil, p.store.WaitForDeletion(ctx, spec.ID, reqID)
	}
	// Accepted: the instance shows as Deleting until it's gone.
	latest, err := p.store.GetByID(ctx, spec.ID)
	if apierrors.IsNotFound(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return p.toInstance(ctx, *latest), nil
}

// DeleteParentCascade preflights every child before changing anything, then
// revokes the parent's key and removes children before requesting parent
// deletion. The shared parent lock prevents an authenticated child create
// from crossing the preflight/revoke boundary.
func (p *Provisioner) DeleteParentCascade(ctx context.Context, parent StoredSpec, wait bool, auditChildDelete func(StoredSpec, error)) (*Instance, error) {
	unlock := p.lockChildMutations(parent.ID)
	defer unlock()
	// The handler's spec may predate a deletion-protection toggle. Read the
	// CR after acquiring the same lock used by child creates.
	cr, err := p.store.GetCR(ctx, parent.ID)
	if err != nil {
		return nil, fmt.Errorf("loading parent instance: %w", err)
	}
	parent.DeletionProtection = cr.Annotations[deletionProtectionAnnotation] == "true"
	p.parentDeletes.Store(parent.ID, struct{}{})
	defer p.parentDeletes.Delete(parent.ID)
	return cascadeParentDelete(parent,
		func() ([]StoredSpec, error) { return p.store.List(ctx) },
		func() error {
			if p.instanceKeys == nil {
				return nil
			}
			return p.revokeInstanceKey(ctx, parent)
		},
		func(child StoredSpec) error {
			_, err := p.Delete(ctx, child, false)
			if auditChildDelete != nil {
				auditChildDelete(child, err)
			}
			return err
		},
		func() (*Instance, error) { return p.Delete(ctx, parent, wait) })
}

func cascadeParentDelete(parent StoredSpec, listChildren func() ([]StoredSpec, error), revokeParentKey func() error, deleteChild func(StoredSpec) error, deleteParent func() (*Instance, error)) (*Instance, error) {
	if parent.DeletionProtection {
		return nil, ErrDeletionProtected
	}
	children, err := listChildren()
	if err != nil {
		return nil, fmt.Errorf("listing child instances: %w", err)
	}
	protected := make([]string, 0)
	for _, child := range children {
		if child.ParentID == parent.ID && child.DeletionProtection {
			protected = append(protected, fmt.Sprintf("%s (%s)", child.Name, child.ID))
		}
	}
	if len(protected) > 0 {
		sort.Strings(protected)
		return nil, fmt.Errorf("%w: %s", ErrProtectedChildren, strings.Join(protected, ", "))
	}
	if err := revokeParentKey(); err != nil {
		return nil, fmt.Errorf("revoking parent instance access key: %w", err)
	}
	children, err = listChildren()
	if err != nil {
		return nil, fmt.Errorf("relisting child instances: %w", err)
	}
	for _, child := range children {
		if child.ParentID != parent.ID {
			continue
		}
		if err := deleteChild(child); err != nil {
			return nil, fmt.Errorf("deleting child %s (%s): %w", child.Name, child.ID, err)
		}
	}
	return deleteParent()
}

func (p *Provisioner) SetDeletionProtection(ctx context.Context, id string, enabled bool, actor string) error {
	defer p.invalidateInstanceList()
	return p.store.SetDeletionProtection(ctx, id, enabled, actor)
}

// TransferOwner changes the owner of an instance to a new subject.
// Admin-only. Creates a new per-owner claim first (409 if taken),
// then updates spec.owner and the record's owner label, then deletes the
// previous owner's claim. Rolls back the new claim if the CR update fails.
func (p *Provisioner) TransferOwner(ctx context.Context, id, newOwner string) (*Instance, error) {
	defer p.invalidateInstanceList()
	spec, err := p.GetStoredSpecByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if spec.ParentID != "" {
		return nil, fmt.Errorf("child instances cannot be transferred separately")
	}
	specs, err := p.store.List(ctx)
	if err != nil {
		return nil, err
	}
	children := make([]StoredSpec, 0)
	for _, child := range specs {
		if child.ParentID == id {
			children = append(children, child)
		}
	}
	parent, err := p.transferOwnerSingle(ctx, id, newOwner)
	if err != nil {
		return nil, err
	}
	moved := make([]string, 0, len(children))
	for _, child := range children {
		if _, err := p.transferOwnerSingle(ctx, child.ID, newOwner); err != nil {
			for i := len(moved) - 1; i >= 0; i-- {
				_, _ = p.transferOwnerSingle(context.WithoutCancel(ctx), moved[i], spec.Owner)
			}
			_, _ = p.transferOwnerSingle(context.WithoutCancel(ctx), id, spec.Owner)
			return nil, fmt.Errorf("transferring child %q failed; ownership changes rolled back: %w", child.Name, err)
		}
		moved = append(moved, child.ID)
	}
	return parent, nil
}

func (p *Provisioner) transferOwnerSingle(ctx context.Context, id, newOwner string) (*Instance, error) {
	spec, err := p.GetStoredSpecByID(ctx, id)
	if err != nil {
		return nil, err
	}
	oldOwner := effectiveOwner(spec.Owner)
	newOwnerEff := effectiveOwner(newOwner)
	if oldOwner == newOwnerEff {
		return p.toInstance(ctx, *spec), nil
	}

	// Check new owner doesn't already have an instance with this name.
	newOwnerKey := ownerKey(newOwnerEff)
	newClaimName := ownerNameClaimName(newOwnerKey, spec.Name)
	moved := *spec
	moved.Owner = newOwnerEff
	claimLabels := recordLabels(moved) // the new owner's key, not the old one
	claimLabels[nameClaimLabel] = "true"
	newClaim := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: newClaimName, Namespace: p.store.namespace, Labels: claimLabels},
		Data:       map[string]string{nameClaimIDKey: spec.ID},
	}
	_, err = p.store.client.CoreV1().ConfigMaps(p.store.namespace).Create(ctx, newClaim, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		return nil, ErrAlreadyExists
	}
	if err != nil {
		return nil, fmt.Errorf("creating new owner claim: %w", err)
	}

	// Update CR spec.owner.
	spec.Owner = newOwner
	reqID, _ := newRequestID()
	if err := p.store.SaveSpec(ctx, *spec, reqID); err != nil {
		// Roll back new claim.
		_ = p.store.client.CoreV1().ConfigMaps(p.store.namespace).Delete(context.WithoutCancel(ctx), newClaimName, metav1.DeleteOptions{})
		return nil, fmt.Errorf("updating instance owner: %w", err)
	}

	// SaveSpec patches only the spec: move the owner label on the record
	// (and its task output, if any) too, so a label selector on
	// agenthive.io/owner finds the instance under its new owner.
	p.store.relabelOwner(ctx, spec.ID, newOwnerKey)

	// Delete old owner's claim.
	oldOwnerKey := ownerKey(oldOwner)
	oldClaimName := ownerNameClaimName(oldOwnerKey, spec.Name)
	_ = p.store.client.CoreV1().ConfigMaps(p.store.namespace).Delete(context.WithoutCancel(ctx), oldClaimName, metav1.DeleteOptions{})

	// Re-create with updated spec for labels.
	latest, err := p.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return latest, nil
}

// RekeyOwner moves every instance owned by from to to (issue #275), one
// TransferOwner each (spec.owner, the per-owner name claim and the
// record's owner label; pods aren't restarted). It returns
// the names of the instances that move (or would, with dryRun) and the
// names to already uses; on any clash nothing is moved.
func (p *Provisioner) RekeyOwner(ctx context.Context, from, to string, dryRun bool) ([]string, []string, error) {
	from, to = effectiveOwner(from), effectiveOwner(to)
	specs, err := p.store.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	taken := map[string]bool{}
	for _, sp := range specs {
		if effectiveOwner(sp.Owner) == to {
			taken[sp.Name] = true
		}
	}
	var moving []StoredSpec
	var conflicts []string
	for _, sp := range specs {
		if effectiveOwner(sp.Owner) != from {
			continue
		}
		if taken[sp.Name] {
			conflicts = append(conflicts, sp.Name)
			continue
		}
		moving = append(moving, sp)
	}
	names := make([]string, 0, len(moving))
	for _, sp := range moving {
		names = append(names, sp.Name)
	}
	if dryRun || len(conflicts) > 0 {
		return names, conflicts, nil
	}
	moved := make([]string, 0, len(moving))
	for _, sp := range moving {
		if _, err := p.TransferOwner(ctx, sp.ID, to); err != nil {
			return moved, nil, fmt.Errorf("moving instance %q: %w", sp.Name, err)
		}
		moved = append(moved, sp.Name)
	}
	return moved, nil, nil
}

// Specs returns every stored instance spec (no live status), for the
// admin owners overview.
func (p *Provisioner) Specs(ctx context.Context) ([]StoredSpec, error) {
	return p.store.List(ctx)
}

// RekeySavedConfigOwner moves every saved config owned by from to to.
func (p *Provisioner) RekeySavedConfigOwner(ctx context.Context, from, to string, dryRun bool) ([]SavedConfig, []string, error) {
	if p.savedConfigs == nil {
		return nil, nil, nil
	}
	return p.savedConfigs.RekeyOwner(ctx, from, to, dryRun)
}

func (p *Provisioner) Get(ctx context.Context, id string) (*Instance, error) {
	spec, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	library, err := p.customSkillLibrary(ctx)
	if err != nil {
		log.Printf("warning: could not load custom skill library for %s: %v", id, err)
	}
	return p.toInstanceWithLibrary(ctx, *spec, library), nil
}

// GetByID returns the instance with the given ID.
func (p *Provisioner) GetByID(ctx context.Context, id string) (*Instance, error) {
	cr, err := p.store.GetCR(ctx, id)
	if err != nil {
		return nil, err
	}
	spec := crToSpec(cr)
	if spec.Mode == "task" {
		out, err := p.store.GetByID(ctx, spec.ID)
		if err == nil {
			spec.TaskOutput = out.TaskOutput
		}
	}
	library, libErr := p.customSkillLibrary(ctx)
	if libErr != nil {
		log.Printf("warning: could not load custom skill library for %s: %v", id, libErr)
	}
	return p.toInstanceWithLibrary(ctx, spec, library), nil
}

// GetStoredSpecByID returns the StoredSpec for the given ID.
func (p *Provisioner) GetStoredSpecByID(ctx context.Context, id string) (*StoredSpec, error) {
	cr, err := p.store.GetCR(ctx, id)
	if err != nil {
		return nil, err
	}
	spec := crToSpec(cr)
	return &spec, nil
}

// GetByOwnerAndName returns the instance with the given name owned by the
// given subject. Returns ErrNotFound if no matching instance exists.
func (p *Provisioner) GetByOwnerAndName(ctx context.Context, owner, name string) (*StoredSpec, error) {
	specs, err := p.store.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range specs {
		if s.Name == name && effectiveOwner(s.Owner) == effectiveOwner(owner) {
			return &s, nil
		}
	}
	return nil, ErrNotFound
}

func (p *Provisioner) List(ctx context.Context) ([]*Instance, error) {
	return p.listCached(ctx, p.listUncached)
}

func (p *Provisioner) listCached(ctx context.Context, compute func(context.Context) ([]*Instance, error)) ([]*Instance, error) {
	requestRole := "user"
	if role.IsAdmin(ctx) {
		requestRole = "admin"
	}
	p.instanceListMu.Lock()
	if p.instanceListCacheRole == requestRole && time.Now().Before(p.instanceListCacheUntil) {
		cached := p.instanceListCache
		p.instanceListMu.Unlock()
		return cloneInstances(cached), nil
	}
	generation := p.instanceListGeneration
	p.instanceListMu.Unlock()

	key := strconv.FormatUint(generation, 10) + ":" + requestRole
	resultCh := p.instanceListFlight.DoChan(key, func() (any, error) {
		p.instanceListMu.Lock()
		if p.instanceListCacheRole == requestRole && time.Now().Before(p.instanceListCacheUntil) {
			cached := cloneInstances(p.instanceListCache)
			p.instanceListMu.Unlock()
			return cached, nil
		}
		p.instanceListMu.Unlock()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		list, err := compute(ctx)
		if err != nil {
			return nil, err
		}
		p.instanceListMu.Lock()
		if p.instanceListGeneration == generation {
			p.instanceListCache = cloneInstances(list)
			p.instanceListCacheUntil = time.Now().Add(instanceListCacheTTL)
			p.instanceListCacheRole = requestRole
		}
		p.instanceListMu.Unlock()
		return list, nil
	})
	var result singleflight.Result
	select {
	case result = <-resultCh:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if result.Err != nil {
		return nil, result.Err
	}
	return cloneInstances(result.Val.([]*Instance)), nil
}

func cloneInstances(in []*Instance) []*Instance {
	out := make([]*Instance, len(in))
	for i, inst := range in {
		if inst != nil {
			clone := *inst
			// Callers may replace entries for their own response. A shallow
			// copy is enough: the raw values are never edited in place.
			clone.Spec.Capabilities = maps.Clone(inst.Spec.Capabilities)
			out[i] = &clone
		}
	}
	return out
}

func (p *Provisioner) listUncached(ctx context.Context) ([]*Instance, error) {
	ctx = withEgressPresetListCache(ctx)
	specs, err := p.store.List(ctx)
	if err != nil {
		return nil, err
	}
	library, err := p.customSkillLibrary(ctx)
	if err != nil {
		log.Printf("warning: could not load custom skill library for instance list: %v", err)
	}
	inputs, settingsErr := p.loadRenderInputs(ctx)
	if settingsErr != nil {
		log.Printf("warning: could not compare instance fingerprints for list: %v", settingsErr)
	}
	currentChartHash := ChartHash()
	credentialMetadata := p.credentialMetadata(ctx)
	return formatInstances(ctx, specs, func(ctx context.Context, spec StoredSpec) *Instance {
		return p.toInstanceWithLibraryAndFingerprint(ctx, spec, library, p.specRenderInputs(ctx, spec, inputs, credentialMetadata), settingsErr, currentChartHash)
	}), nil
}

const instanceListFormatConcurrency = 8

// formatInstances keeps each formatted instance at its source index while
// bounding the live Kubernetes reads performed by the formatter. Cancellation
// stops scheduling additional specs; in-flight formatters receive the request
// context and the partial list matches the existing best-effort behavior.
func formatInstances(ctx context.Context, specs []StoredSpec, format func(context.Context, StoredSpec) *Instance) []*Instance {
	out := make([]*Instance, len(specs))
	sem := make(chan struct{}, instanceListFormatConcurrency)
	var wg sync.WaitGroup
	for i, spec := range specs {
		select {
		case <-ctx.Done():
			wg.Wait()
			return out[:i]
		case sem <- struct{}{}:
		}
		if ctx.Err() != nil {
			<-sem
			wg.Wait()
			return out[:i]
		}
		wg.Add(1)
		go func(index int, item StoredSpec) {
			defer wg.Done()
			defer func() { <-sem }()
			out[index] = format(ctx, item)
		}(i, spec)
	}
	wg.Wait()
	return out
}

// ListStoredSpecs returns the desired-state records without rendering agents
// or reading task outputs. It is for metadata-only callers such as Used by.
func (p *Provisioner) ListStoredSpecs(ctx context.Context) ([]StoredSpec, error) {
	return p.store.ListSpecs(ctx)
}

func (p *Provisioner) toInstance(ctx context.Context, spec StoredSpec) *Instance {
	library, err := p.customSkillLibrary(ctx)
	if err != nil {
		library = nil
	}
	return p.toInstanceWithLibrary(ctx, spec, library)
}

func (p *Provisioner) validateAgentHiveAccessSettings(ctx context.Context, capabilities map[string]json.RawMessage) error {
	raw, enabled := capabilities["agenthive-access"]
	if !enabled {
		return nil
	}
	fleet, err := p.agentSettings.GetExtensionFleetSettings(ctx, "agenthive-access")
	if err != nil {
		return err
	}
	defaultCount, limit := 3, 10
	if n, err := strconv.Atoi(fleet["defaultMaxChildren"]); err == nil {
		defaultCount = n
	}
	if n, err := strconv.Atoi(fleet["maxChildrenLimit"]); err == nil {
		limit = n
	}
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(raw, &settings); err != nil {
		return fmt.Errorf("agenthive-access settings: %w", err)
	}
	for key := range settings {
		if key != "maxChildren" {
			if key == "childEgressPresets" {
				var names []string
				if string(settings[key]) == "null" {
					return fmt.Errorf("agenthive-access childEgressPresets must be an array of names")
				}
				if err := json.Unmarshal(settings[key], &names); err != nil {
					return fmt.Errorf("agenthive-access childEgressPresets must be an array of names")
				}
				if err := p.validateEgressPresetSelection(ctx, names); err != nil {
					return err
				}
				continue
			}
			if key == "children" {
				var children struct {
					Source    string   `json:"source"`
					Templates []string `json:"templates"`
				}
				if err := json.Unmarshal(settings[key], &children); err != nil {
					return fmt.Errorf("agenthive-access children must be an object")
				}
				if children.Source != "" && children.Source != "any" && children.Source != "templates" {
					return fmt.Errorf("agenthive-access children.source must be any or templates")
				}
				if children.Source == "templates" && len(children.Templates) == 0 {
					return fmt.Errorf("agenthive-access children.templates must not be empty")
				}
				for _, id := range children.Templates {
					if id == "" {
						return fmt.Errorf("agenthive-access children.templates must contain non-empty IDs")
					}
				}
				continue
			}
			return fmt.Errorf("agenthive-access setting %q is unknown", key)
		}
	}
	count := defaultCount
	if value, ok := settings["maxChildren"]; ok {
		if err := json.Unmarshal(value, &count); err != nil {
			return fmt.Errorf("agenthive-access maxChildren must be an integer")
		}
	}
	if count < 1 || count > limit {
		return fmt.Errorf("agenthive-access maxChildren must be between 1 and %d", limit)
	}
	apiURL := fleet["apiURL"]
	if apiURL != "" {
		u, err := url.Parse(apiURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
			return fmt.Errorf("agenthive-access apiURL must be an https:// URL with a host and no credentials")
		}
	}
	return nil
}

func validateInstanceChildRequest(req CreateRequest) error {
	if req.DeletionProtection {
		return fmt.Errorf("instance-key children cannot use deletionProtection")
	}
	if req.VolumeRetentionPolicy == "retain" {
		return fmt.Errorf("instance-key children cannot use volumeRetentionPolicy retain")
	}
	if _, enabled := req.Capabilities["agenthive-access"]; enabled {
		return fmt.Errorf("instance-key children cannot enable agenthive-access")
	}
	return nil
}

// fleetDefaultMaxChildren reads the fleet setting
// capability.agenthive-access.defaultMaxChildren (3 when unset or invalid).
func (p *Provisioner) fleetDefaultMaxChildren(ctx context.Context) (int, error) {
	if p.agentSettings == nil {
		return 3, nil
	}
	fleet, err := p.agentSettings.GetExtensionFleetSettings(ctx, "agenthive-access")
	if err != nil {
		return 0, fmt.Errorf("reading agenthive-access child limit: %w", err)
	}
	if configured, err := strconv.Atoi(fleet["defaultMaxChildren"]); err == nil && configured > 0 {
		return configured, nil
	}
	return 3, nil
}

// effectiveMaxChildren resolves an agenthive-access agent's child limit:
// the agent's own maxChildren if set, else fleetDefault. checkChildLimit
// and the API's effectiveMaxChildren field both use it (#1151).
func effectiveMaxChildren(spec StoredSpec, fleetDefault int) int {
	if raw := spec.Capabilities["agenthive-access"]; len(raw) > 0 {
		var settings struct {
			MaxChildren int `json:"maxChildren"`
		}
		if json.Unmarshal(raw, &settings) == nil && settings.MaxChildren > 0 {
			return settings.MaxChildren
		}
	}
	return fleetDefault
}

func (p *Provisioner) checkChildLimit(ctx context.Context, parentID string) error {
	if _, deleting := p.parentDeletes.Load(parentID); deleting {
		return fmt.Errorf("%w: parent instance is being deleted", ErrDeleting)
	}
	parent, err := p.GetStoredSpecByID(ctx, parentID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return fmt.Errorf("%w: parent instance no longer exists", ErrDeleting)
		}
		return fmt.Errorf("resolving parent instance: %w", err)
	}
	parentCR, err := p.store.GetCR(ctx, parentID)
	if errors.Is(err, ErrNotFound) || (err == nil && parentCR.DeletionTimestamp != nil) {
		return fmt.Errorf("%w: parent instance is being deleted", ErrDeleting)
	}
	if err != nil {
		return fmt.Errorf("checking parent deletion state: %w", err)
	}
	fleetDefault, err := p.fleetDefaultMaxChildren(ctx)
	if err != nil {
		return err
	}
	max := effectiveMaxChildren(*parent, fleetDefault)
	specs, err := p.store.List(ctx)
	if err != nil {
		return fmt.Errorf("counting child instances: %w", err)
	}
	count := 0
	for _, child := range specs {
		if child.ParentID != parentID {
			continue
		}
		if child.Mode != "task" || (child.TaskStatus != "Succeeded" && child.TaskStatus != "Failed") {
			count++
		}
	}
	if count >= max {
		return fmt.Errorf("%w: parent has %d of %d concurrent children", ErrChildLimit, count, max)
	}
	return nil
}

// ensureAgentHiveInstanceKey repairs an absent pod Secret without inspecting
// its data. A metadata-presence check is sufficient: existing values remain
// write-only and are assumed to be the current key.
func (p *Provisioner) ensureAgentHiveInstanceKey(ctx context.Context, spec StoredSpec) error {
	if p.instanceKeys == nil {
		return nil
	}
	_, err := p.k8s.CoreV1().Secrets(spec.Namespace).Get(ctx, "agenthive-access", metav1.GetOptions{})
	if err == nil {
		return nil
	}
	if !apierrors.IsNotFound(err) {
		return fmt.Errorf("checking AgentHive access Secret metadata: %w", err)
	}
	if err := p.issueInstanceKey(ctx, spec); err != nil {
		return fmt.Errorf("issuing AgentHive access key: %w", err)
	}
	pods, err := p.k8s.CoreV1().Pods(spec.Namespace).List(ctx, metav1.ListOptions{LabelSelector: instanceIDLabel + "=" + spec.ID})
	if err != nil {
		return fmt.Errorf("finding pods to refresh after key repair: %w", err)
	}
	for i := range pods.Items {
		if err := p.k8s.CoreV1().Pods(spec.Namespace).Delete(ctx, pods.Items[i].Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("restarting pod %q after key repair: %w", pods.Items[i].Name, err)
		}
	}
	return nil
}

// validateCreateCapabilities validates the capabilities map in a CreateRequest
// against the catalog. It builds a test spec from the request's flat fields
// and capabilities, translates flat fields into the map, normalizes, and
// validates.
func (p *Provisioner) validateCreateCapabilities(ctx context.Context, req CreateRequest) error {
	if err := rejectPerAgentPullCredentials(req.Capabilities); err != nil {
		return err
	}
	if req.Capabilities == nil {
		return nil
	}
	agentType, _ := resolveAgentType(req.AgentType)
	mode := firstNonEmpty(req.Mode, "persistent")
	spec := StoredSpec{
		AgentType:            agentType,
		Mode:                 mode,
		ToolsImageRepository: req.ToolsImageRepository,
		ToolsImageTag:        req.ToolsImageTag,
		EnvCredentialIDs:     req.EnvCredentialIDs,
		EnvCredentialNames:   req.EnvCredentialNames,
	}
	toolboxDisabled := !CapabilityMapEnables(req.Capabilities, "toolbox")
	spec.ToolboxDisabled = toolboxDisabled
	// Report conflicts and type errors here too, so the dialog's precheck
	// (POST /api/instances/check) catches them before it closes.
	extensions := p.loadExtensionEntries(ctx)
	if _, _, err := translateCreateFlatToCapabilities(&req, &spec, extensions); err != nil {
		return err
	}
	if err := p.fillSurfaceDefaultHosts(ctx, &spec, nil, extensions); err != nil {
		return err
	}
	normalizeCapabilities(&spec)
	if err := p.validateCapabilityContainerPorts(ctx, &spec); err != nil {
		return err
	}
	if err := validateCapabilitiesMap(&spec, agentType, mode, extensions); err != nil {
		return err
	}
	if err := p.validateSurfaceAuthAvailability(ctx, spec, nil); err != nil {
		return err
	}
	return p.validateCapabilityRequirements(ctx, &spec, extensions, req.TemplateOpenEnvKeys...)
}

// validateUpdateCapabilities validates the capabilities map in an UpdateRequest
// against the catalog. It merges the request over the existing spec and
// validates the result.
func (p *Provisioner) validateUpdateCapabilities(ctx context.Context, existing *StoredSpec, req UpdateRequest) error {
	if req.Capabilities == nil {
		proposed := *existing
		if req.IngressAuth != nil {
			proposed.IngressAuth = *req.IngressAuth
		}
		if req.IngressHost != nil && isTerminalAgent(proposed.AgentType) {
			proposed.Capabilities = maps.Clone(existing.Capabilities)
			if proposed.Capabilities == nil {
				proposed.Capabilities = make(map[string]json.RawMessage)
			}
			proposed.Capabilities["terminal"] = marshalSurfaceCapability("tty", *req.IngressHost, proposed.Capabilities["terminal"])
		}
		proposed.ToolsImageRepository = firstNonEmpty(req.ToolsImageRepository, existing.ToolsImageRepository)
		proposed.ToolsImageTag = firstNonEmpty(req.ToolsImageTag, existing.ToolsImageTag)
		if req.EnvCredentialIDs != nil || req.EnvCredentialNames != nil {
			proposed.EnvCredentialIDs = req.EnvCredentialIDs
			proposed.EnvCredentialNames = req.EnvCredentialNames
		}
		if err := p.validateChatCapabilityChange(existing.Capabilities, proposed.Capabilities); err != nil {
			return err
		}
		if err := p.validateCapabilityContainerPorts(ctx, &proposed); err != nil {
			return err
		}
		if err := p.validateSurfaceAuthAvailability(ctx, proposed, existing); err != nil {
			return err
		}
		return p.validateChangedCapabilityRequirements(ctx, existing, &proposed, p.loadExtensionEntries(ctx))
	}
	var err error
	req.Capabilities, req.ToolsImageRepository, req.ToolsImageTag, _, err = p.agentSettings.resolveToolboxCatalogName(ctx, req.Capabilities, req.ToolsImageRepository, req.ToolsImageTag)
	if err != nil {
		return err
	}
	proposed := *existing
	if req.IngressAuth != nil {
		proposed.IngressAuth = *req.IngressAuth
	}
	proposed.Capabilities = maps.Clone(existing.Capabilities)
	proposed.ToolsImageRepository = firstNonEmpty(req.ToolsImageRepository, existing.ToolsImageRepository)
	proposed.ToolsImageTag = firstNonEmpty(req.ToolsImageTag, existing.ToolsImageTag)
	if req.EnvCredentialIDs != nil || req.EnvCredentialNames != nil {
		proposed.EnvCredentialIDs = req.EnvCredentialIDs
		proposed.EnvCredentialNames = req.EnvCredentialNames
	}
	req.Capabilities = maps.Clone(req.Capabilities)
	extensions := p.loadExtensionEntries(ctx)
	if _, _, _, err := translateUpdateFlatToCapabilities(&req, &proposed, extensions); err != nil {
		return err
	}
	if err := p.fillSurfaceDefaultHosts(ctx, &proposed, existing.Capabilities, extensions); err != nil {
		return err
	}
	normalizeCapabilities(&proposed)
	if err := p.validateChatCapabilityChange(existing.Capabilities, proposed.Capabilities); err != nil {
		return err
	}
	if err := p.validateCapabilityContainerPorts(ctx, &proposed); err != nil {
		return err
	}
	if err := validateCapabilitiesMapWithPrevious(&proposed, existing.AgentType, existing.Mode, extensions, existing.Capabilities); err != nil {
		return err
	}
	if err := p.validateSurfaceAuthAvailability(ctx, proposed, existing); err != nil {
		return err
	}
	return p.validateChangedCapabilityRequirements(ctx, existing, &proposed, extensions)
}

func (p *Provisioner) SetSurfacePublicHosts(public, webhook string) {
	p.cfg.SurfacePublicHost = public
	p.cfg.WebhookPublicHost = webhook
}

// SetChatEnabled records the chart's Chat feature gate for create/update validation.
func (p *Provisioner) SetChatEnabled(enabled bool) { p.cfg.ChatEnabled = enabled }

func (p *Provisioner) validateSurfaceAuthAvailability(ctx context.Context, next StoredSpec, previous *StoredSpec) error {
	if next.IngressAuth != "" && next.IngressAuth != "password" && next.IngressAuth != "agenthive" {
		return fmt.Errorf("ingressAuth must be password or agenthive")
	}
	ingressAuthUnchanged := previous != nil && previous.IngressAuth == next.IngressAuth && previous.IngressHost == next.IngressHost && previous.AgentType == next.AgentType && previous.Mode == next.Mode
	adapter, adapterErr := "", error(nil)
	if next.IngressAuth == "agenthive" && !ingressAuthUnchanged {
		adapter, adapterErr = p.AgentAdapter(ctx, next.AgentType)
	}
	if next.IngressAuth == "agenthive" && !ingressAuthUnchanged && (adapterErr != nil || adapter != "opencode" || next.Mode == "task") {
		if isTerminalAgent(next.AgentType) {
			return fmt.Errorf("ingressAuth is not supported for terminal agents; use capabilities.terminal.tty.auth")
		}
		return fmt.Errorf("ingressAuth is supported only for persistent agents using the opencode adapter")
	}
	if next.IngressAuth == "agenthive" && !ingressAuthUnchanged {
		if p.cfg.AuthMode == "none" {
			return fmt.Errorf("ingressAuth: AgentHive sign-in requires an authentication mode other than none")
		}
		if p.cfg.SurfacePublicHost == "" {
			return fmt.Errorf("ingressAuth: AgentHive's public URL is not configured")
		}
	}
	var old map[string]SurfaceAuthPart
	if previous != nil {
		old = map[string]SurfaceAuthPart{}
		for _, part := range AgentHiveProtectedSurfaces(*previous) {
			old[part.Capability+"."+part.Key] = part
		}
	}
	for _, part := range AgentHiveProtectedSurfaces(next) {
		field := protectedSurfaceAuthField(part)
		oldPart, existed := old[part.Capability+"."+part.Key]
		if existed && oldPart.External == part.External && oldPart.Host == part.Host {
			continue
		}
		if !part.External {
			continue
		}
		if p.cfg.AuthMode == "none" {
			return fmt.Errorf("%s: AgentHive sign-in requires an authentication mode other than none", field)
		}
		if p.cfg.SurfacePublicHost == "" {
			return fmt.Errorf("%s: AgentHive's public URL is not configured", field)
		}
		if part.Capability == "code-server" {
			image, err := p.agentSettings.ResolvedCodeServerImage(ctx)
			if err != nil {
				return fmt.Errorf("checking code-server image: %w", err)
			}
			if !CodeServerImageSupportsSignIn(image) {
				return errors.New("This IDE image does not support AgentHive sign-in. Update the image on the Harness page or choose Password.")
			}
		}
		if part.Host == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSuffix(part.Host, "."), strings.TrimSuffix(p.cfg.SurfacePublicHost, ".")) || strings.EqualFold(strings.TrimSuffix(part.Host, "."), strings.TrimSuffix(p.cfg.WebhookPublicHost, ".")) {
			return fmt.Errorf("%s: the host is reserved for AgentHive", field)
		}
		if p.store == nil {
			continue
		}
		specs, err := p.store.List(ctx)
		if err != nil {
			return fmt.Errorf("checking protected URL host conflicts: %w", err)
		}
		for _, other := range specs {
			if previous != nil && other.ID == previous.ID {
				continue
			}
			for _, host := range ExposedHostNames(other) {
				if strings.EqualFold(strings.TrimSuffix(host, "."), strings.TrimSuffix(part.Host, ".")) {
					return fmt.Errorf("%s: host %q is already used by another agent", field, part.Host)
				}
			}
		}
	}
	return nil
}

func protectedSurfaceAuthField(part SurfaceAuthPart) string {
	if part.Capability == "agent" && part.Key == "web-ui" {
		return "ingressAuth"
	}
	return fmt.Sprintf("capabilities.%s.%s.auth", part.Capability, part.Key)
}

// validateCapabilityRequirements checks what the enabled capabilities declare
// under requires, beyond the toolbox itself: commands in the toolbox image
// and keys in the attached env credentials. Create, Update and both
// pre-checks use it, so an API client that skips the pre-check gets the same
// answer as the dialog.
func (p *Provisioner) validateCapabilityRequirements(ctx context.Context, spec *StoredSpec, extensions []CapabilityInfo, templateOpenKeys ...string) error {
	if err := p.validateToolRequirements(ctx, spec, extensions); err != nil {
		return err
	}
	return p.validateRequiredEnvCredentials(ctx, spec, extensions, templateOpenKeys...)
}

// validateChangedCapabilityRequirements is the same check for an update. It
// runs only for what the update touches, so an unrelated edit stays possible
// when a toolbox entry or a credential changed after the agent was created.
func (p *Provisioner) validateChangedCapabilityRequirements(ctx context.Context, old, next *StoredSpec, extensions []CapabilityInfo) error {
	added := false
	for id := range next.Capabilities {
		if CapabilityMapEnables(next.Capabilities, id) && !CapabilityMapEnables(old.Capabilities, id) {
			added = true
			break
		}
	}
	if added || old.ToolsImageRepository != next.ToolsImageRepository || old.ToolsImageTag != next.ToolsImageTag {
		if err := p.validateToolRequirements(ctx, next, extensions); err != nil {
			return err
		}
	}
	oldRefs := slices.Sorted(slices.Values(credentialRefs(old.EnvCredentialIDs, old.EnvCredentialNames)))
	nextRefs := slices.Sorted(slices.Values(credentialRefs(next.EnvCredentialIDs, next.EnvCredentialNames)))
	if added || !slices.Equal(oldRefs, nextRefs) {
		return p.validateRequiredEnvCredentials(ctx, next, extensions)
	}
	return nil
}

// validateToolRequirements checks requires.tools against the commands that the
// selected toolbox catalog entry declares. An image outside the catalog, or an
// entry without a declared list, isn't checked.
func (p *Provisioner) validateToolRequirements(ctx context.Context, spec *StoredSpec, extensions []CapabilityInfo) error {
	if p.agentSettings == nil {
		return nil
	}
	repo, tag := spec.ToolsImageRepository, spec.ToolsImageTag
	if repo == "" || tag == "" {
		repo, tag, _ = p.agentSettings.GetToolsImage(ctx)
	}
	images, _, err := p.agentSettings.GetHarnessToolImages(ctx)
	if err != nil {
		return fmt.Errorf("reading toolbox catalog: %w", err)
	}
	var selected *HarnessToolImage
	for i := range images {
		if images[i].Repository == repo && images[i].Tag == tag {
			selected = &images[i]
			break
		}
	}
	if selected == nil || len(selected.Tools) == 0 {
		return nil
	}
	provided := make(map[string]bool, len(selected.Tools))
	for _, tool := range selected.Tools {
		provided[tool] = true
	}
	for _, id := range slices.Sorted(maps.Keys(spec.Capabilities)) {
		info := findCapabilityInfo(id, extensions)
		if info == nil || info.Requires == nil || !CapabilityMapEnables(spec.Capabilities, id) {
			continue
		}
		var missing []string
		for _, tool := range info.Requires.Tools {
			if !provided[tool] {
				missing = append(missing, tool)
			}
		}
		if len(missing) > 0 {
			return fmt.Errorf("capabilities.%s: needs %s, which the toolbox image %q doesn't include: choose another toolbox image, or turn %s off", id, strings.Join(missing, ", "), selected.Name, id)
		}
	}
	return nil
}

// validateRequiredEnvCredentials checks: the attached env credentials or the
// set of enabled capabilities. An unrelated edit stays possible when a
// credential lost a key after it was attached.
func requiredEnvCredentialsChanged(old, next *StoredSpec) bool {
	oldRefs := slices.Sorted(slices.Values(credentialRefs(old.EnvCredentialIDs, old.EnvCredentialNames)))
	nextRefs := slices.Sorted(slices.Values(credentialRefs(next.EnvCredentialIDs, next.EnvCredentialNames)))
	if !slices.Equal(oldRefs, nextRefs) {
		return true
	}
	for id := range next.Capabilities {
		if CapabilityMapEnables(next.Capabilities, id) && !CapabilityMapEnables(old.Capabilities, id) {
			return true
		}
	}
	return false
}

// validateRequiredEnvCredentials checks requires.envCredentialKeys: the
// attached env credentials together must have every key that an enabled
// capability declares. Custom environment variables don't count, because they
// aren't stored as secrets. Errors name keys, never values.
func (p *Provisioner) validateRequiredEnvCredentials(ctx context.Context, spec *StoredSpec, extensions []CapabilityInfo, templateOpenKeys ...string) error {
	required := map[string][]string{}
	for id := range spec.Capabilities {
		if !CapabilityMapEnables(spec.Capabilities, id) {
			continue
		}
		if info := findCapabilityInfo(id, extensions); info != nil && info.Requires != nil && len(info.Requires.EnvCredentialKeys) > 0 {
			required[id] = info.Requires.EnvCredentialKeys
		}
	}
	if len(required) == 0 {
		return nil
	}

	provided := map[string]bool{}
	for _, key := range templateOpenKeys {
		provided[key] = true
	}
	if reader, ok := p.creds.(CredentialMetadataLister); ok {
		refs := credentialRefs(spec.EnvCredentialIDs, spec.EnvCredentialNames)
		items, err := reader.CredentialMetadataList(ctx)
		if err != nil {
			return fmt.Errorf("reading env credential metadata: %w", err)
		}
		for _, item := range items {
			if item.Kind != "env" || !slices.Contains(refs, item.ID) && !slices.Contains(refs, item.Name) {
				continue
			}
			for _, key := range item.EnvKeys {
				provided[key] = true
			}
		}
	}

	for _, id := range slices.Sorted(maps.Keys(required)) {
		var missing []string
		for _, key := range required[id] {
			if !provided[key] {
				missing = append(missing, key)
			}
		}
		if len(missing) > 0 {
			return fmt.Errorf("capabilities.%s: needs an env credential with the key %s: attach one, or turn %s off", id, strings.Join(missing, ", "), id)
		}
	}
	return nil
}

func (p *Provisioner) toInstanceWithLibrary(ctx context.Context, spec StoredSpec, library map[string]string) *Instance {
	inputs, err := p.loadRenderInputs(ctx)
	if err != nil {
		log.Printf("warning: could not compare instance fingerprint for %q: %v", spec.Name, err)
	}
	return p.toInstanceWithLibraryAndFingerprint(ctx, spec, library, p.specRenderInputs(ctx, spec, inputs, p.credentialMetadata(ctx)), err, ChartHash())
}

// specRenderInputs adds one spec's capability definition hashes (only the
// capabilities it has) to the fleet-wide render inputs, as the render path
// does. List and Get must both use it: without the hashes every agent with
// an extension capability looks outdated ("capability <id> changed").
func (p *Provisioner) specRenderInputs(ctx context.Context, spec StoredSpec, shared renderInputs, credentials map[string]CredentialMetadata) renderInputs {
	in := shared
	in.capabilityHashes = p.computeCapabilityHashes(ctx, spec)
	if definition, err := p.agentDefinition(ctx, spec.AgentType); err == nil && definition != nil {
		in.agentPullCredential = definition.Spec.Install.PullCredential
		if setting, ok := shared.agentDefinitionSettings[string(spec.AgentType)]; ok && setting.Image != nil && setting.Image.CredentialID != "" {
			in.agentPullCredential = setting.Image.CredentialID
		}
	}
	in.extensionPullCredentials = p.extensionPullCredentials(ctx, spec)
	if _, ok := p.creds.(CredentialMetadataReader); ok {
		in.credentialStamps = maps.Clone(shared.credentialStamps)
		ids := append([]string{}, credentialRefs(spec.EnvCredentialIDs, spec.EnvCredentialNames)...)
		if in.agentPullCredential != "" {
			ids = append(ids, in.agentPullCredential)
		}
		ids = append(ids, credentialRefs(spec.DockerConfigCredentialIDs, spec.DockerConfigCredentialNames)...)
		if id := firstNonEmpty(spec.SSHCredentialID, spec.SSHCredentialName); id != "" {
			ids = append(ids, id)
		}
		for _, id := range ids {
			meta, found := credentials[id]
			if !found {
				continue
			}
			if !meta.UpdatedAt.IsZero() {
				if in.credentialStamps == nil {
					in.credentialStamps = map[string]string{}
				}
				in.credentialStamps[id+"."+meta.Name] = meta.UpdatedAt.UTC().Format(time.RFC3339Nano)
			}
		}
	}
	return in
}

func (p *Provisioner) extensionPullCredentials(ctx context.Context, spec StoredSpec) map[string][]string {
	out := map[string][]string{}
	if p.extensionRenderer == nil {
		return out
	}
	for id, raw := range spec.Capabilities {
		if raw == nil || string(raw) == "null" || isHardcodedCatalogID(id) {
			continue
		}
		cap, err := p.extensionRenderer.GetCapabilityCR(ctx, id)
		if err != nil || !isCapabilityValid(cap) {
			continue
		}
		fleet := p.capabilityFleetValues(ctx, id, cap)
		idValue := nestedString(fleet, "image", "pullCredential")
		if idValue != "" {
			// OCI chart capabilities pull in their own namespace. Agent-block
			// pod additions pull in the instance namespace.
			namespace := spec.Namespace
			if cap.Spec.Chart != nil && cap.Spec.Chart.Oci != "" {
				namespace = capabilityNamespaceName(spec.Namespace, cap.Spec.ShortName)
			}
			out[namespace] = append(out[namespace], idValue)
		}
	}
	for namespace, ids := range out {
		sort.Strings(ids)
		unique := ids[:0]
		for _, id := range ids {
			if len(unique) == 0 || unique[len(unique)-1] != id {
				unique = append(unique, id)
			}
		}
		out[namespace] = unique
	}
	return out
}

func nestedString(values map[string]interface{}, path ...string) string {
	var current interface{} = values
	for _, key := range path {
		m, ok := current.(map[string]interface{})
		if !ok {
			return ""
		}
		current = m[key]
	}
	value, _ := current.(string)
	return strings.TrimSpace(value)
}

func (p *Provisioner) credentialMetadata(ctx context.Context) map[string]CredentialMetadata {
	reader, ok := p.creds.(CredentialMetadataLister)
	if !ok {
		return nil
	}
	items, err := reader.CredentialMetadataList(ctx)
	if err != nil {
		log.Printf("warning: could not load credential metadata: %v", err)
		return nil
	}
	out := make(map[string]CredentialMetadata, len(items)*2)
	for _, item := range items {
		out[item.ID] = item
		if _, exists := out[item.Name]; !exists {
			out[item.Name] = item
		}
	}
	return out
}

func (p *Provisioner) toInstanceWithLibraryAndFingerprint(ctx context.Context, spec StoredSpec, library map[string]string, inputs renderInputs, settingsErr error, chartHash string) *Instance {
	for _, image := range inputs.toolboxImages {
		if image.ID == spec.FollowedToolboxImageID {
			spec.FollowedToolboxImageName = image.Name
			break
		}
	}
	reader := p.liveStateReader
	if reader == nil {
		reader = directLiveStateReader{client: p.k8s}
	}
	readClient := reader.Client()
	phase, msg := computeStatus(ctx, readClient, spec)
	inst := &Instance{WebhookID: spec.WebhookID, Spec: spec, ToolsDeliveryMode: firstNonEmpty(spec.ToolsDeliveryMode, "copy"), SystemTags: systemTags(spec, ctx), Phase: phase, Message: msg, AgentReady: computeAgentReady(ctx, readClient, spec), TaskPod: spec.TaskPod}
	inst.EffectiveEgressPresets = p.effectiveEgressPresetNames(ctx, spec)
	var instancePVCs *corev1.PersistentVolumeClaimList
	if firstNonEmpty(spec.Mode, "persistent") == "persistent" && p.k8s != nil {
		inst.Volumes = map[string]InstanceVolume{}
		instancePVCs, _ = readClient.CoreV1().PersistentVolumeClaims(spec.Namespace).List(ctx, metav1.ListOptions{})
		pvcByName := map[string]*corev1.PersistentVolumeClaim{}
		if instancePVCs != nil {
			for i := range instancePVCs.Items {
				pvcByName[instancePVCs.Items[i].Name] = &instancePVCs.Items[i]
			}
		}
		for _, role := range []string{"config", "data", "workspace"} {
			claim := volumeClaimName(spec, role)
			pvc := pvcByName[claim]
			if pvc == nil {
				continue
			}
			v := InstanceVolume{ClaimName: claim, ResizePending: false}
			if q, ok := pvc.Spec.Resources.Requests[corev1.ResourceStorage]; ok {
				v.RequestedSize = q.String()
			}
			if q, ok := pvc.Status.Capacity[corev1.ResourceStorage]; ok {
				v.Capacity = q.String()
			}
			if pvc.Spec.StorageClassName != nil {
				v.StorageClassName = *pvc.Spec.StorageClassName
			}
			for _, condition := range pvc.Status.Conditions {
				if condition.Type == corev1.PersistentVolumeClaimFileSystemResizePending {
					v.ResizePending = true
				}
			}
			inst.Volumes[role] = v
		}
		claim := volumeClaimName(spec, "code-server-data")
		if pvc := pvcByName[claim]; pvc != nil {
			v := InstanceVolume{ClaimName: claim}
			if q, ok := pvc.Spec.Resources.Requests[corev1.ResourceStorage]; ok {
				v.RequestedSize = q.String()
			}
			if q, ok := pvc.Status.Capacity[corev1.ResourceStorage]; ok {
				v.Capacity = q.String()
			}
			if pvc.Spec.StorageClassName != nil {
				v.StorageClassName = *pvc.Spec.StorageClassName
			}
			for _, condition := range pvc.Status.Conditions {
				if condition.Type == corev1.PersistentVolumeClaimFileSystemResizePending {
					v.ResizePending = true
				}
			}
			inst.Volumes["code-server-data"] = v
		}
	}
	if active := activeTask(spec.TaskRecords); active != nil {
		inst.ActiveTask = &TaskSummary{ID: active.ID, Kind: active.Kind, Status: active.Status, StartedAt: active.StartedAt, Preview: active.Preview, QueuedCount: active.QueuedCount}
	}
	if spec.IngressHost != "" {
		inst.URL = "https://" + spec.IngressHost
	}
	if spec.CodeServerHost != "" {
		inst.CodeServerURL = "https://" + spec.CodeServerHost
	}
	if spec.BrowserHost != "" {
		inst.BrowserURL = "https://" + spec.BrowserHost
	}
	if spec.OpencodeTerminalHost != "" {
		inst.OpencodeTerminalURL = "https://" + spec.OpencodeTerminalHost
	}
	inst.SurfaceURLs = p.extensionSurfaceURLs(ctx, spec)
	profile := p.agentProfile(ctx, spec.AgentType)
	inst.TerminalEnabled = profile.TerminalAlwaysOn || spec.OpencodeTerminalEnabled
	inst.ToolboxEnabled = !spec.ToolboxDisabled
	inst.CloneTargets = planClone(spec.cloneRepos(), spec.CloneIntoSubdir)
	inst.TaskStatus = spec.TaskStatus
	inst.TaskOutput = spec.TaskOutput
	inst.TaskStartedAt = spec.TaskStartedAt
	inst.TaskCompletedAt = spec.TaskCompletedAt
	inst.TaskEndedBy = spec.TaskEndedBy
	inst.LastRestart = spec.LastRestart
	inst.TaskHandoff = spec.TaskHandoffSummary
	if firstNonEmpty(spec.Mode, "persistent") == "persistent" && p.k8s != nil {
		inst.RestartState = p.computeRestartStateWithPVCsUsing(ctx, spec, instancePVCs, readClient)
	} else {
		inst.RestartState = p.computeRestartStateUsing(ctx, spec, readClient)
	}
	if !spec.restoreHeld() {
		// Update all skips agents restored from a backup and not
		// connected or not deployed (#994).
		inst.SkillsOutdated = computeSkillsOutdated(spec, library)
	}
	inst.RequestID = spec.RequestID
	inst.ObservedRequestID = spec.ObservedRequest
	inst.ApplyError = spec.ReconcileError
	if inst.ApplyError == "" {
		if definitionErr := p.validateAgentDefinition(ctx, spec.AgentType); definitionErr != nil {
			inst.ApplyError = definitionErr.Error()
		}
	}
	inst.Steps = spec.Steps
	inst.StepsRequestID = spec.StepsRequest
	inst.Conditions = spec.Conditions
	if spec.RequestID == spec.ObservedRequest && spec.ReconcileError == "" {
		inst.ReplacedStuckPods = spec.ReplacedStuckPods
	}
	// Hostname conflicts from the CR status (set by the controller).
	if len(spec.HostConflicts) > 0 {
		inst.HostConflicts = spec.HostConflicts
	}
	// Update available (#240): compare stored fingerprint with current.
	if ua := computeUpdateAvailable(spec, inputs, settingsErr, chartHash); ua != nil && !spec.restoreHeld() {
		inst.UpdateAvailable = ua
	}
	if spec.AgentType == AgentOpenCode && firstNonEmpty(spec.Mode, "persistent") == "persistent" {
		toRepo, toTag, toDigest, imageErr := p.effectiveAgentImage(ctx, spec, inputs.agentDefinitionSettings)
		fromRepo, fromTag := spec.ImageRepository, spec.ImageTag
		fromDigest := ""
		currentAgentImage := spec.LastRunAgentImageCR
		if currentAgentImage == "" {
			currentAgentImage = inst.RestartState.currentAgentImage
		}
		if currentAgentImage != "" {
			fromRepo, fromTag, fromDigest = splitDigestImageReference(currentAgentImage)
		}
		if imageErr == nil && fromRepo != "" && (fromTag != "" || fromDigest != "") {
			toImage := toRepo + ":" + toTag
			if toDigest != "" {
				toImage = toRepo + "@" + toDigest
			}
			fromImage := fromRepo + ":" + fromTag
			if fromDigest != "" {
				fromImage = fromRepo + "@" + fromDigest
			}
			inst.AgentImageChange = ComputeAgentImageChange(spec.AgentType, spec.Mode, fromImage, toImage)
		}
	}
	if spec.Mode != "task" && p.k8s != nil && !spec.restoreHeld() {
		if sts, err := readClient.AppsV1().StatefulSets(spec.Namespace).Get(ctx, spec.workloadName(), metav1.GetOptions{}); err == nil && len(sts.Spec.VolumeClaimTemplates) > 0 {
			if inst.UpdateAvailable == nil {
				renderedBy := "unknown"
				if spec.RenderedWithCR != nil {
					renderedBy = spec.RenderedWithCR.AgentHiveVersion
				}
				inst.UpdateAvailable = &UpdateAvailable{RenderedBy: renderedBy, Current: ahversion.Version}
			}
			inst.UpdateAvailable.Reasons = append(inst.UpdateAvailable.Reasons, "Volumes need migrating to v0.7.0")
		}
	}
	// Buildkit isolation: the mode buildkitd is actually running with, not
	// the fleet setting (which only takes effect on Update/Save).
	if spec.BuildkitEnabled {
		inst.BuildkitIsolation = p.runningBuildkitIsolation(ctx, spec)
	}
	inst.PodSecurityLevel, inst.PodSecurityReasons = podSecurityFor(spec)
	inst.CapabilitiesStatus = spec.CapabilitiesStatus
	inst.Capabilities = spec.Capabilities
	// EffectiveMaxChildren: resolve the child limit for agenthive-access
	// using the same logic as checkChildLimit (#1151).
	if _, enabled := spec.Capabilities["agenthive-access"]; enabled {
		if inputs.defaultMaxChildren > 0 {
			effMax := effectiveMaxChildren(spec, inputs.defaultMaxChildren)
			inst.EffectiveMaxChildren = &effMax
		}
	}
	return inst
}

func systemTags(spec StoredSpec, ctx context.Context) []string {
	tags := []string{"type:" + firstNonEmpty(string(spec.AgentType), string(AgentOpenCode)), "mode:" + firstNonEmpty(spec.Mode, "persistent")}
	if spec.ParentID != "" {
		tags = append(tags, "parent:"+spec.ParentID)
	}
	for id := range spec.Capabilities {
		tags = append(tags, "cap:"+id)
	}
	if role.IsAdmin(ctx) {
		tags = append(tags, "owner:"+effectiveOwner(spec.Owner))
	}
	sort.Strings(tags)
	return tags
}

func (p *Provisioner) resolveCustomSkills(ctx context.Context, names []string) (map[string]string, error) {
	resolved := make(map[string]string, len(names))
	for _, name := range names {
		if _, exists := resolved[name]; exists {
			return nil, fmt.Errorf("custom skill %q is listed more than once", name)
		}
		if p.customSkills == nil {
			return nil, fmt.Errorf("custom skill library is not configured")
		}
		skill, err := p.customSkills.Get(ctx, name)
		if errors.Is(err, ErrCustomSkillNotFound) {
			return nil, fmt.Errorf("custom skill %q does not exist -- detach it or recreate it", name)
		}
		if err != nil {
			return nil, err
		}
		resolved[name] = BuildSkillMarkdown(skill.Name, skill.Description, skill.Body)
	}
	return resolved, nil
}

func customSkillContentHashes(content map[string]string) map[string]string {
	hashes := make(map[string]string, len(content))
	for name, skillContent := range content {
		sum := sha256.Sum256([]byte(skillContent))
		hashes[name] = hex.EncodeToString(sum[:])
	}
	return hashes
}

func (p *Provisioner) customSkillLibrary(ctx context.Context) (map[string]string, error) {
	if p.customSkills == nil {
		return map[string]string{}, nil
	}
	skills, err := p.customSkills.List(ctx)
	if err != nil {
		return nil, err
	}
	library := make(map[string]string, len(skills))
	for _, skill := range skills {
		library[skill.Name] = skill.ContentHash
	}
	return library, nil
}

func computeSkillsOutdated(spec StoredSpec, library map[string]string) []string {
	if spec.Mode == "task" || library == nil {
		return nil
	}
	outdated := make([]string, 0)
	for _, name := range spec.CustomSkills {
		// A skill missing from the library isn't "updated" -- it's a
		// dangling reference, which the Edit dialog reports itself
		// (issue #101).
		current, exists := library[name]
		if exists && current != spec.AppliedCustomSkills[name] {
			outdated = append(outdated, name)
		}
	}
	return outdated
}

func computeUpdateAvailable(spec StoredSpec, inputs renderInputs, settingsErr error, chartHash string) *UpdateAvailable {
	if spec.Mode == "task" {
		return nil
	}
	if spec.Stopped {
		return nil
	}
	renderedWith := spec.RenderedWithCR
	// A create that hasn't finished yet has no fingerprint because nothing
	// was applied yet, not because an older AgentHive rendered it.
	if renderedWith == nil && spec.Provisioning {
		return nil
	}
	if renderedWith == nil {
		return &UpdateAvailable{
			RenderedBy: "unknown",
			Current:    ahversion.Version,
			Reasons:    []string{"rendered by an older AgentHive"},
		}
	}
	if settingsErr != nil {
		return &UpdateAvailable{
			RenderedBy: renderedWith.AgentHiveVersion,
			Current:    ahversion.Version,
			Reasons:    []string{"could not compare (settings unavailable)"},
		}
	}
	currentHarnessHashes := renderHashes(spec, inputs)
	reasons := computeUpdateReasonsFromCR(renderedWith, chartHash, currentHarnessHashes)
	if reason := followedToolboxImageUpdateReason(spec, inputs.toolboxImages, inputs.capabilityEntries); reason != "" {
		reasons = append(reasons, reason)
	}
	// Buildkit cert expiry check (stored in status, no Secret reads).
	if spec.BuildkitEnabled && spec.BuildkitCertExpiresCR != nil {
		if time.Until(spec.BuildkitCertExpiresCR.Time) < 30*24*time.Hour {
			reasons = append(reasons, "buildkit certificate expires soon")
		}
	}
	if len(reasons) == 0 {
		return nil
	}
	return &UpdateAvailable{
		RenderedBy: renderedWith.AgentHiveVersion,
		Current:    ahversion.Version,
		Reasons:    reasons,
	}
}

func followedToolboxImageUpdateReason(spec StoredSpec, images []HarnessToolImage, capabilities []CapabilityInfo) string {
	if spec.FollowedToolboxImageID == "" || spec.ToolboxDisabled || !CapabilityMapEnables(spec.Capabilities, "toolbox") {
		return ""
	}
	for _, image := range images {
		if image.ID == spec.FollowedToolboxImageID && (image.Repository != spec.ToolsImageRepository || image.Tag != spec.ToolsImageTag) {
			reason := fmt.Sprintf("toolbox image changed: %s:%s to %s:%s", spec.ToolsImageRepository, spec.ToolsImageTag, image.Repository, image.Tag)
			if len(image.Tools) == 0 {
				return reason
			}
			provided := make(map[string]bool, len(image.Tools))
			for _, tool := range image.Tools {
				provided[tool] = true
			}
			var missingRequirements []string
			for _, id := range slices.Sorted(maps.Keys(spec.Capabilities)) {
				info := findCapabilityInfo(id, capabilities)
				if info == nil || info.Requires == nil || !CapabilityMapEnables(spec.Capabilities, id) {
					continue
				}
				for _, tool := range info.Requires.Tools {
					if !provided[tool] {
						missingRequirements = append(missingRequirements, fmt.Sprintf("%s required by %s", tool, id))
					}
				}
			}
			if len(missingRequirements) > 0 {
				return fmt.Sprintf("%s (missing %s)", reason, strings.Join(missingRequirements, ", "))
			}
			return reason
		}
	}
	return ""
}

func isSkillOutdated(spec StoredSpec, library map[string]string, skillName string) bool {
	if spec.Mode == "task" || library == nil {
		return false
	}
	return library[skillName] != spec.AppliedCustomSkills[skillName]
}

func slicesEqualStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// SkillUsage returns which instances use a given custom skill and which
// have an outdated version, using only the lightweight Store + library
// lookup (no Kubernetes API calls per instance).
func (p *Provisioner) SkillUsage(ctx context.Context, skillName string) (usedBy, outdatedIn []string, err error) {
	usedBy, outdatedIn = []string{}, []string{}
	specs, err := p.store.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	library, libErr := p.customSkillLibrary(ctx)
	if libErr != nil {
		log.Printf("warning: could not load custom skill library for usage lookup: %v", libErr)
	}
	for _, spec := range specs {
		for _, name := range spec.CustomSkills {
			if name == skillName {
				usedBy = append(usedBy, spec.Name)
				if isSkillOutdated(spec, library, skillName) {
					outdatedIn = append(outdatedIn, spec.Name)
				}
				break
			}
		}
	}
	return usedBy, outdatedIn, nil
}

func (p *Provisioner) SkillUsageAll(ctx context.Context) (map[string][]string, map[string][]string, error) {
	specs, err := p.store.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	library, libErr := p.customSkillLibrary(ctx)
	if libErr != nil {
		log.Printf("warning: could not load custom skill library for usage lookup: %v", libErr)
	}
	usedByMap := make(map[string][]string)
	outdatedMap := make(map[string][]string)
	for _, spec := range specs {
		for _, name := range spec.CustomSkills {
			usedByMap[name] = append(usedByMap[name], spec.Name)
			if isSkillOutdated(spec, library, name) {
				outdatedMap[name] = append(outdatedMap[name], spec.Name)
			}
		}
	}
	return usedByMap, outdatedMap, nil
}

// SkillOutdatedEntry is one entry in the GET /api/instances/{id}/skills/outdated response.
type SkillOutdatedEntry struct {
	Name           string  `json:"name"`
	AppliedContent *string `json:"appliedContent,omitempty"`
	LibraryContent *string `json:"libraryContent,omitempty"`
}

// GetSkillsOutdated returns the applied (instance ConfigMap) and library
// content for each outdated custom skill on the given instance. Only
// returns skills listed in spec.CustomSkills whose library hash differs
// from spec.AppliedCustomSkills. Also includes skills removed from the
// library (libraryContent will be nil). Returns [] (not nil) when nothing
// is outdated. AppliedContent is nil when the instance ConfigMap is missing;
// LibraryContent is nil when the skill was removed from the library.
func (p *Provisioner) GetSkillsOutdated(ctx context.Context, spec StoredSpec) []SkillOutdatedEntry {
	library, err := p.customSkillLibrary(ctx)
	if err != nil {
		log.Printf("warning: could not load custom skill library for skills-outdated: %v", err)
	}
	outdated := computeSkillsOutdated(spec, library)
	// Also include skills that have been removed from the library so
	// the UI can show libraryContent: null.
	for _, name := range spec.CustomSkills {
		if library != nil {
			if _, exists := library[name]; exists {
				continue
			}
		}
		// Check not already in outdated list.
		already := false
		for _, o := range outdated {
			if o == name {
				already = true
				break
			}
		}
		if !already {
			outdated = append(outdated, name)
		}
	}
	if len(outdated) == 0 {
		return []SkillOutdatedEntry{}
	}
	release := spec.releaseName()
	entries := make([]SkillOutdatedEntry, 0, len(outdated))
	for _, name := range outdated {
		entry := SkillOutdatedEntry{Name: name}
		// Read applied content from instance namespace ConfigMap.
		cm, err := p.k8s.CoreV1().ConfigMaps(spec.Namespace).Get(ctx, release+"-skill-"+name, metav1.GetOptions{})
		if err == nil {
			content := cm.Data["SKILL.md"]
			entry.AppliedContent = &content
		}
		// Read library content from custom skill library.
		if p.customSkills != nil {
			skill, err := p.customSkills.Get(ctx, name)
			if err == nil {
				content := BuildSkillMarkdown(skill.Name, skill.Description, skill.Body)
				entry.LibraryContent = &content
			}
		}
		entries = append(entries, entry)
	}
	return entries
}

func (p *Provisioner) DeleteCustomSkill(ctx context.Context, skillName string) ([]string, error) {
	usedBy, _, err := p.SkillUsage(ctx, skillName)
	if err != nil {
		return nil, err
	}
	if len(usedBy) > 0 {
		return usedBy, nil
	}
	if p.customSkills == nil {
		return nil, fmt.Errorf("custom skill library is not configured")
	}
	return nil, p.customSkills.Delete(ctx, skillName)
}

// resolvePassword implements the "explicit value wins; otherwise carry
// forward whatever's already set; otherwise generate a fresh one" rule
// shared by ServerPassword and CodeServerPassword on Update.
func (p *Provisioner) resolvePassword(ctx context.Context, requested string, lookup func(ctx context.Context, namespace string) (string, bool), namespace string) (string, error) {
	if requested != "" {
		return requested, nil
	}
	if pw, ok := lookup(ctx, namespace); ok {
		return pw, nil
	}
	return randomPassword()
}

// firstNonEmptyOrRandom is resolvePassword's Create-time counterpart --
// there's no existing Secret to carry a value forward from yet.
func firstNonEmptyOrRandom(requested string) (string, error) {
	if requested != "" {
		return requested, nil
	}
	return randomPassword()
}

func (p *Provisioner) validateFileCredentials(ctx context.Context, fileIDs, envIDs []string, vars []EnvVar) error {
	if len(fileIDs) > 5 {
		return fmt.Errorf("at most five file credentials may be attached")
	}
	reader, ok := p.creds.(CredentialMetadataReader)
	if !ok {
		return nil
	}
	files := map[string]bool{}
	envs := map[string]bool{}
	for _, id := range envIDs {
		m, found, err := reader.CredentialByID(ctx, id)
		if err != nil {
			return err
		}
		if found {
			for _, key := range m.EnvKeys {
				envs[key] = true
			}
		}
	}
	for _, v := range vars {
		envs[v.Name] = true
	}
	for _, id := range fileIDs {
		m, found, err := reader.CredentialByID(ctx, id)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("file credential %q not found", id)
		}
		if files[m.FileName] {
			return fmt.Errorf("duplicate fileName %q", m.FileName)
		}
		files[m.FileName] = true
		if m.EnvVar != "" {
			if envs[m.EnvVar] {
				return fmt.Errorf("file credential %q envVar %q conflicts with another environment variable", m.Name, m.EnvVar)
			}
			if files["env:"+m.EnvVar] {
				return fmt.Errorf("duplicate file envVar %q", m.EnvVar)
			}
			files["env:"+m.EnvVar] = true
		}
	}
	return nil
}

func (p *Provisioner) validateCustomEnvCredentialCollisions(ctx context.Context, vars []EnvVar, ids, names []string) error {
	reader, ok := p.creds.(CredentialMetadataReader)
	if !ok {
		return nil
	}
	lookup := func(id, name string) (CredentialMetadata, bool, error) {
		var meta CredentialMetadata
		var found bool
		var err error
		if id != "" {
			meta, found, err = reader.CredentialByID(ctx, id)
		} else {
			meta, found, err = reader.CredentialByName(ctx, name)
		}
		return meta, found, err
	}
	refs := make([]struct{ id, name string }, 0, len(ids)+len(names))
	for _, id := range ids {
		refs = append(refs, struct{ id, name string }{id: id})
	}
	if len(ids) == 0 {
		for _, name := range names {
			refs = append(refs, struct{ id, name string }{name: name})
		}
	}
	for _, ref := range refs {
		meta, found, err := lookup(ref.id, ref.name)
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		for _, key := range meta.EnvKeys {
			for _, v := range vars {
				if key == v.Name {
					return fmt.Errorf("custom environment variable %q conflicts with attached env credential %q", key, meta.Name)
				}
			}
		}
	}
	return nil
}

func escapedEnvValues(in []EnvVar) []map[string]string {
	out := make([]map[string]string, len(in))
	for i, e := range in {
		out[i] = map[string]string{"name": e.Name, "value": strings.ReplaceAll(e.Value, "$(", "$$(")}
	}
	return out
}

// buildValues produces the Helm values map for one install/upgrade. Only
// fields with a meaningful override are set -- everything else falls back
// to charts/agenthive-instance/values.yaml's own defaults, which Helm merges
// underneath whatever's returned here.
func (p *Provisioner) buildValues(ctx context.Context, spec StoredSpec, inputs renderInputs, serverPassword, browserPassword string, resolvedCustomSkills map[string]string) (map[string]interface{}, error) {
	harness := inputs.harness
	capResources := inputs.capResources
	runtimeImage := inputs.runtimeImage
	var nodeSelector map[string]string
	var tolerations []Toleration
	var customPodLabels map[string]interface{}
	homeSize := effectiveHomeSize(spec.StorageHomeSize, defaultStorageDefaults.StorageHomeSize)
	if spec.StorageHomeSize == "" && p.agentSettings != nil {
		defaults := defaultStorageDefaults
		var err error
		defaults, err = p.agentSettings.GetStorageDefaults(ctx)
		if err != nil {
			return nil, fmt.Errorf("resolving default home size: %w", err)
		}
		homeSize = effectiveHomeSize(spec.StorageHomeSize, defaults.StorageHomeSize)
	}
	ephemeralStorageLimit := ""
	if spec.Mode == "task" && spec.WorkspaceVolume == "ephemeral" {
		var err error
		ephemeralStorageLimit, err = addStorageQuantities(spec.StorageWorkspaceSize, homeSize)
		if err != nil {
			return nil, fmt.Errorf("resolving temporary task storage limit: %w", err)
		}
	}
	if inputs.allowNodeScheduling {
		nodeSelector, tolerations = spec.NodeSelector, spec.Tolerations
	}
	if inputs.allowCustomPodLabels {
		customPodLabels = make(map[string]interface{}, len(spec.Labels))
		for key, value := range spec.Labels {
			customPodLabels[key] = value
		}
	}

	// opencode.json / LLM gateway provider generation is opencode-specific --
	// see agents.go's SupportsOpencodeConfig. Claude Code's only
	// configured input today is whatever env credential supplies
	// ANTHROPIC_API_KEY; skip the whole mechanism for agent types that
	// don't support it rather than mount a ConfigMap nothing reads.
	var opencodeConfigJSON string
	profile := p.agentProfile(ctx, spec.AgentType)
	fleetResources := AgentDefinitionResources{}
	if inputs.agentDefinitionSettings != nil {
		fleetResources = inputs.agentDefinitionSettings[string(spec.AgentType)].Resources
	}
	agentValues, agentValuesErr := p.buildAgentValuesWithResources(ctx, spec, fleetResources)
	if agentValuesErr != nil {
		return nil, agentValuesErr
	}
	definition, definitionErr := p.agentDefinition(ctx, spec.AgentType)
	if definitionErr != nil {
		return nil, definitionErr
	}
	if (definition != nil && definition.Spec.Adapter == "opencode") || (definition == nil && spec.AgentType == AgentOpenCode) {
		opencodeConfigJSON = spec.OpencodeConfigJSON
	}
	imageRepository, imageTag, imageDigest, err := p.effectiveAgentImage(ctx, spec, inputs.agentDefinitionSettings)
	if err != nil {
		return nil, err
	}
	customEnv := escapedEnvValues(spec.Env)
	metadata := p.credentialMetadata(ctx)
	for _, id := range credentialRefs(spec.FileCredentialIDs, spec.FileCredentialNames) {
		if meta, ok := metadata[id]; ok && meta.EnvVar != "" {
			customEnv = append(customEnv, map[string]string{"name": meta.EnvVar, "value": "/etc/agenthive/files/" + meta.FileName})
		}
	}
	values := map[string]interface{}{
		"customEnv":   customEnv,
		"agentName":   spec.Name,
		"instanceId":  spec.ID,
		"agenthiveCA": map[string]interface{}{"enabled": p.internalTLS != nil},
		"agentType":   string(spec.AgentType),
		// The npm registry agent-cli-install uses (#640); "" = npm's default.
		"npmRegistry": inputs.npmRegistry,
		// Always the resolved name, never left to the chart's own
		// <agentType>-<NN> derivation -- see workload.go. Pre-#38
		// instances resolve to "opencode" here, which keeps their
		// immutable StatefulSet and its PVCs exactly as they were.
		"agentInstance": map[string]interface{}{
			"index": firstAgentIndex,
			"name":  spec.workloadName(),
		},
		// "persistent" (default, the StatefulSet below) or "task" (a
		// one-shot Job instead -- see templates/task-job.yaml and
		// templates/statefulset.yaml's own top-of-file guard).
		"mode":    firstNonEmpty(spec.Mode, "persistent"),
		"stopped": spec.Stopped,
		"image": map[string]interface{}{
			"repository": imageRepository,
			"tag":        imageTag,
			"digest":     imageDigest,
		},
		"toolsImage": map[string]interface{}{
			"repository": spec.ToolsImageRepository,
			"tag":        spec.ToolsImageTag,
		},
		// The always-mounted agent-runtime image, and whether the
		// optional toolbox (toolsImage above) is mounted on top of it
		// (issue #102, see toolbox.go). Always passed, so the chart default
		// never decides for an existing release.
		"toolbox": map[string]interface{}{"enabled": !spec.ToolboxDisabled},
		"runtimeImage": map[string]interface{}{
			"repository": runtimeImage.Repository,
			"tag":        runtimeImage.Tag,
		},
		"toolsDeliveryMode":      firstNonEmpty(spec.ToolsDeliveryMode, "copy"),
		"serverPassword":         serverPassword,
		"storageClassName":       spec.StorageClassName,
		"runtimeClassName":       spec.RuntimeClassName,
		"readOnlyRootFilesystem": spec.ReadOnlyRootFilesystem,
		// Node scheduling (issue #793): use effective values (empty when
		// the admin setting is off) so the render and fingerprint agree.
		"nodeSelector": nodeSelector,
		"tolerations":  tolerations,
		"customLabels": customPodLabels,
		"persistence": map[string]interface{}{
			"config":    map[string]interface{}{"size": spec.StorageConfigSize, "claimName": volumeClaimName(spec, "config")},
			"data":      map[string]interface{}{"size": spec.StorageDataSize, "claimName": volumeClaimName(spec, "data")},
			"workspace": map[string]interface{}{"size": spec.StorageWorkspaceSize, "claimName": volumeClaimName(spec, "workspace"), "ephemeralStorageLimit": ephemeralStorageLimit},
			"home":      map[string]interface{}{"size": homeSize},
		},
		"workspaceVolume": spec.WorkspaceVolume,
		"keepHomeFolders": stringsToInterfaces(spec.KeepHomeFolders),
		"resources":       agentValues["resources"],
		// Agent-type-agnostic, unlike buildOpencodeConfigJSON which only
		// opencode's branch consumes: the Claude branch reads this block
		// directly (ANTHROPIC_BASE_URL, and ANTHROPIC_MODEL from the
		// first configured model, since Claude Code has no multi-model
		// provider list the way opencode's config does) rather than going
		// through a generated config file. Same spec.LLMBaseURL/
		// LLMModels either way -- see those fields' own doc comment
		// for how a value gets here (typed by hand, or copied from a
		// Settings-panel LLMEndpoint by the create-instance form).
		"llm": map[string]interface{}{
			"enabled": spec.LLMBaseURL != "",
			"baseUrl": spec.LLMBaseURL,
			"model":   firstOrEmpty(spec.LLMModels),
		},
		// Set on every call, Update included, even though the pre-install
		// hook this drives only ever fires once (on the original Install):
		// the chart renders `workspace` differently (a standalone PVC vs.
		// a StatefulSet volumeClaimTemplate) depending on
		// cloneRepo.enabled, so every subsequent Upgrade needs to keep
		// passing the exact same value spec.RepoURL already implies, or
		// Helm would see that shape change and fail on the immutable
		// volumeClaimTemplates field -- see values.yaml's cloneRepo
		// comment.
		"cloneRepo": cloneRepoValues(spec),
		// Same "set on every call, Update included" reasoning as cloneRepo
		// above: Create's own restoreConfig step (see this method's
		// caller) already fully populated `<name>-config` by the time
		// this first reaches InstallOrUpgrade, but the StatefulSet's
		// config volume source (volumeClaimTemplate vs. this standalone
		// PVC reference) is immutable afterward either way, so every
		// later Update has to keep passing the exact same value or Helm
		// sees that shape change and fails.
		"restoreConfig": map[string]interface{}{
			"enabled": spec.RestoredConfigFrom != "",
		},
	}
	if ids := pullCredentialsFor(spec, inputs)[spec.Namespace]; len(ids) > 0 {
		values["imagePullSecrets"] = pullSecretNameValues(spec, ids)
	}
	if ids := pullCredentialsFor(spec, inputs)[spec.buildNamespace()]; len(ids) > 0 {
		values["buildkit"] = map[string]interface{}{"imagePullSecrets": pullSecretNameValues(spec, ids)}
	}
	if agentValues != nil {
		values["agent"] = agentValues
	}

	if spec.Mode == "task" {
		handoffLimit := DefaultTaskHandoffMaxBytes
		if p.agentSettings != nil {
			if configured, settingErr := p.agentSettings.GetTaskHandoffMaxBytes(ctx); settingErr == nil {
				handoffLimit = configured
			}
		}
		instructions := spec.TaskInstructions
		if taskHandoffEnabled(spec.TaskHandoff) {
			request := ""
			if spec.TaskHandoff != nil {
				request = spec.TaskHandoff.Request
			}
			instructions += TaskHandoffContract(request, handoffLimit, TaskModeHandoffPath)
		}
		values["task"] = map[string]interface{}{
			"instructions":    instructions,
			"handoffMaxBytes": handoffLimit,
			"jobName":         spec.taskJobName(),
			"run":             EffectiveTaskRun(spec.TaskRun),
			"timeoutSeconds":  spec.TaskTimeoutSeconds,
		}
	}

	if firstNonEmpty(spec.SSHCredentialID, spec.SSHCredentialName) != "" {
		values["sshSecretName"] = sshSecretName(spec.releaseName())
	}
	if len(credentialRefs(spec.EnvCredentialIDs, spec.EnvCredentialNames)) > 0 {
		values["envSecretName"] = envSecretName(spec.releaseName())
	}
	if len(credentialRefs(spec.DockerConfigCredentialIDs, spec.DockerConfigCredentialNames)) > 0 {
		values["dockerConfigSecretName"] = dockerConfigSecretName(spec.releaseName())
	}

	// One fleet-wide routing choice (Settings -> Routing, issue #19) for
	// every exposed host, main UI and capabilities alike -- see
	// routeValues.apply, which also always overrides the chart's own
	// `ingress.enabled: true` default explicitly, in both directions.
	routes := newRouteValues(inputs.routing)
	routes.apply(values, "ingress", "httpRoute", spec.IngressHost, agentMainHostRouteEnabled(spec))

	// Each registered capability contributes its own chart-values entries
	// (and, for the three that ship a SKILL.md, its own `skills.<name>`
	// toggle+content -- no point mounting instructions for a daemon/
	// service that isn't there) -- see capabilities.go. Adding a sixth
	// capability means adding one entry to capabilityRegistry, not
	// another hand-written block here.
	skillContent := inputs.builtinSkills
	bkitSettings, _ := p.agentSettings.GetBuildkitIsolationSettings(ctx)
	capCtx := capabilityContext{spec: spec, browserPassword: browserPassword, routes: routes, harness: harness, resources: capResources, buildkitIsolation: bkitSettings, agenthiveURL: "https://agenthive." + p.agentSettings.Namespace() + ".svc", cliImage: p.cfg.AgentHiveCLIImage}
	if accessFleet, err := p.agentSettings.GetExtensionFleetSettings(ctx, "agenthive-access"); err == nil {
		if accessFleet["apiURL"] != "" {
			capCtx.agenthiveURL = accessFleet["apiURL"]
		}
		if n, err := strconv.Atoi(accessFleet["defaultMaxChildren"]); err == nil {
			capCtx.defaultMaxChildren = n
		}
	}
	skills := map[string]interface{}{}
	for _, cap := range capabilityRegistry {
		cap.ApplyValues(capCtx, values)
		if _, ok := cap.(SkillProvider); ok {
			content := skillContent[cap.Name()].Content
			if cap.Name() == "k8s-awareness" {
				definition, err := p.AgentDefinitionSpec(ctx, spec.AgentType)
				if err == nil {
					content += keepHomeFoldersSkillNote(spec, definition.User.Home)
				}
			}
			skills[cap.Name()] = map[string]interface{}{
				"enabled": cap.Enabled(spec),
				"content": content,
			}
		}
	}
	if err := p.configureProxyValues(ctx, spec, values); err != nil {
		return nil, err
	}
	if proxied(spec) && !CapabilityMapEnables(spec.Capabilities, "agenthive-access") {
		delete(skills, "agenthive-access")
	}
	// Managed-config skills (issue #67): tell the agent its own config
	// file is a read-only mount and where it's edited instead. Set
	// explicitly either way so the chart default never decides.
	skills[opencodeConfigSkill] = map[string]interface{}{
		"enabled": opencodeConfigJSON != "",
		"content": skillContent[opencodeConfigSkill].Content,
	}
	skills[codexConfigSkill] = map[string]interface{}{
		"enabled": profile.SupportsCodexConfig,
		"content": skillContent[codexConfigSkill].Content,
	}
	skills[uploadsSkill] = map[string]interface{}{
		"enabled": spec.Mode != "task",
		"content": skillContent[uploadsSkill].Content,
	}
	// Merge custom skills into the skills map. Key = skill name (no
	// "custom-" prefix -- directory must match frontmatter name).
	for name, content := range resolvedCustomSkills {
		if isBuiltinSkillName(name) {
			return nil, fmt.Errorf("custom skill name %q collides with a built-in skill", name)
		}
		skills[name] = map[string]interface{}{
			"enabled": true,
			"content": content,
		}
	}
	values["skills"] = skills

	return values, nil
}

func addStorageQuantities(a, b string) (string, error) {
	left, err := resource.ParseQuantity(a)
	if err != nil {
		return "", fmt.Errorf("invalid workspace size %q: %w", a, err)
	}
	right, err := resource.ParseQuantity(b)
	if err != nil {
		return "", fmt.Errorf("invalid home size %q: %w", b, err)
	}
	left.Add(right)
	return left.String(), nil
}

func effectiveHomeSize(agentSize, fleetDefault string) string {
	if agentSize != "" {
		return agentSize
	}
	return fleetDefault
}

func pullSecretNameValues(spec StoredSpec, ids []string) []map[string]string {
	out := make([]map[string]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, map[string]string{"name": pullSecretName(spec.releaseName(), id)})
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// firstOrEmpty returns values[0], or "" for a nil/empty slice -- used to
// pick Claude's ANTHROPIC_MODEL out of LLMModels, which is otherwise
// an opencode-shaped list of every model name a provider block should
// register (meaningless for Claude Code, which has only one active
// model at a time).
func firstOrEmpty(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

// waitForStatefulSetGeneration polls the agent StatefulSet until
// observedGeneration >= generation (meaning the controller has processed
// the new template and advanced updateRevision). With upgrade.Wait=false
// the Helm upgrade returns before the controller has caught up, so
// computeRestartState would miss the pending state. See issue #56, step 3.
func (p *Provisioner) waitForStatefulSetGeneration(ctx context.Context, spec StoredSpec) {
	if spec.Mode == "task" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		sts, err := p.k8s.AppsV1().StatefulSets(spec.Namespace).Get(ctx, spec.workloadName(), metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return
		}
		if err == nil && sts.Status.ObservedGeneration >= sts.Generation {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// k8sVersion returns the cached server version, populating it on first
// successful call. Only a successful result is cached so a transient
// discovery error at startup does not permanently disable feature gates.
func (p *Provisioner) k8sVersion(ctx context.Context) (*version.Version, error) {
	p.serverVersionMu.Lock()
	defer p.serverVersionMu.Unlock()
	if p.serverVersion != nil {
		return p.serverVersion, nil
	}
	v, err := p.k8s.Discovery().ServerVersion()
	if err != nil {
		return nil, err
	}
	p.serverVersion, err = version.ParseGeneric(v.GitVersion)
	if err != nil {
		return nil, err
	}
	return p.serverVersion, nil
}

// nativeSidecarsSupported reports whether the cluster supports native
// sidecars (init containers with restartPolicy: Always), which requires
// Kubernetes >= 1.29 (beta, GA in 1.33). On older clusters the field is
// silently dropped, causing the sidecar to become an ordinary init
// container that never exits — the Job hangs in Init:0/N forever.
func (p *Provisioner) nativeSidecarsSupported(ctx context.Context) (bool, error) {
	v, err := p.k8sVersion(ctx)
	if err != nil {
		return false, err
	}
	threshold, _ := version.ParseGeneric("v1.29.0")
	return v.AtLeast(threshold), nil
}

func (p *Provisioner) getBuildkitIsolation(ctx context.Context) (string, error) {
	if p.agentSettings == nil {
		return "rootless", nil
	}
	settings, err := p.agentSettings.GetBuildkitIsolationSettings(ctx)
	if err != nil {
		return "rootless", err
	}
	return settings.Isolation, nil
}

// runningBuildkitIsolation reports the isolation mode an instance's buildkitd
// is running with: the mode recorded at its last successful apply; for a
// create that hasn't been applied yet, the current fleet setting (what the
// apply will use); and for an instance last applied by an AgentHive from
// before #281, "privileged" -- those still run the old privileged buildkitd
// in the agent's own namespace until Update.
func (p *Provisioner) runningBuildkitIsolation(ctx context.Context, spec StoredSpec) string {
	if spec.BuildkitIsolationCR != "" {
		return spec.BuildkitIsolationCR
	}
	if spec.Provisioning {
		isolation, _ := p.getBuildkitIsolation(ctx)
		return isolation
	}
	return "privileged"
}

// buildExtensionAdditions builds podadditions.Addition objects for all
// attached extension capabilities from AgentCapability CRs (#325).
// Returns the additions, extension skills map, fleet values map, and any
// validation errors.
func (p *Provisioner) capabilityFleetValues(ctx context.Context, id string, cap *v1alpha1.AgentCapability) map[string]interface{} {
	stored, _ := p.agentSettings.GetExtensionFleetSettings(ctx, id)
	fleet := make(map[string]interface{})
	for key, value := range stored {
		setNestedValue(fleet, key, value)
	}
	if cap != nil {
		for _, setting := range cap.Spec.FleetSettings {
			def := parseFleetDefault(setting.Default.Raw)
			if def != nil {
				fleet = deepMergeFleetKey(fleet, setting.Key, def)
			}
		}
	}

	return fleet
}

func (p *Provisioner) capabilityDeletePolicy(ctx context.Context, id string, cap *v1alpha1.AgentCapability, fallback string) string {
	if cap == nil || cap.Spec.Namespace == nil {
		return fallback
	}
	policy := resolveFleetTemplate(cap.Spec.Namespace.DeletePolicy, p.capabilityFleetValues(ctx, id, cap))
	if policy == "retain" || policy == "delete" {
		return policy
	}
	return fallback
}

func (p *Provisioner) sandboxDeletePolicy(ctx context.Context, cap *v1alpha1.AgentCapability) string {
	raw, _ := p.agentSettings.rawOverrides(ctx)
	if _, explicitlySet := raw["capability.k8s-sandbox.deletePolicy"]; !explicitlySet {
		settings, _ := p.agentSettings.GetK8sSandboxSettings(ctx)
		if !settings.AutoDeleteNamespace {
			return "retain"
		}
	}
	return p.capabilityDeletePolicy(ctx, "k8s-sandbox", cap, "delete")
}

func validPodSecurityLevel(level string) bool {
	return level == "privileged" || level == "baseline" || level == "restricted"
}

func (p *Provisioner) buildExtensionAdditions(ctx context.Context, spec StoredSpec) ([]podadditions.Addition, map[string]string, map[string]map[string]interface{}, []string) {
	if p.extensionRenderer == nil {
		return nil, nil, nil, nil
	}
	// Fleet values come from the settings ConfigMap under capability.<id>.<key>.
	fleetValues := make(map[string]map[string]interface{})
	for id := range spec.Capabilities {
		if spec.Capabilities[id] == nil || string(spec.Capabilities[id]) == "null" {
			continue
		}
		if isHardcodedCatalogID(id) {
			continue
		}
		cap, err := p.extensionRenderer.GetCapabilityCR(ctx, id)
		if err == nil {
			fleetValues[id] = p.capabilityFleetValues(ctx, id, cap)
		}
	}

	// Read pending surface passwords for extensions.
	surfacePasswords, _ := p.store.ReadPendingSurfacePasswords(ctx, spec.ID)

	secrets := make(map[string]map[string]string)
	for id := range spec.Capabilities {
		if spec.Capabilities[id] == nil || string(spec.Capabilities[id]) == "null" {
			continue
		}
		if isHardcodedCatalogID(id) {
			continue
		}
		cap, err := p.extensionRenderer.GetCapabilityCR(ctx, id)
		if err != nil {
			continue
		}

		// Build the list of secret specs: declared secrets + surface passwords.
		secretSpecs := make([]v1alpha1.SecretSpec, 0, len(cap.Spec.Secrets)+len(cap.Spec.Settings))
		secretSpecs = append(secretSpecs, cap.Spec.Secrets...)

		// Add surface password specs from capability definition for ALL
		// surface settings that have password: true. This ensures the
		// extension secret is always generated, even when upgrading an
		// existing agent with no pending password change.
		for _, s := range cap.Spec.Settings {
			if s.Type == "surface" && s.Password {
				secretSpecs = append(secretSpecs, v1alpha1.SecretSpec{
					Name:   "surface-" + s.Key + "-password",
					Length: 0, // provided by user or legacy fallback
				})
			}
		}

		if len(secretSpecs) == 0 {
			continue
		}

		secretMap, err := p.GenerateExtensionSecretsWithPasswords(ctx, spec.Namespace, id, secretSpecs, surfacePasswords)
		if err != nil {
			continue
		}
		if len(secretMap) > 0 {
			secrets[id] = secretMap
		}
	}
	routingSettings, _ := p.RoutingSettings(ctx)
	additions, skills, errors := p.extensionRenderer.BuildAdditions(ctx, spec, fleetValues, secrets, routingSettings)
	for _, addition := range additions {
		for _, env := range addition.PodAdditions.Env {
			if platformenv.IsManaged(env.Name) {
				errors = append(errors, fmt.Sprintf("capability %q environment variable %q is managed by AgentHive", addition.Name, env.Name))
			}
		}
	}
	return additions, skills, fleetValues, errors
}

// computeCapabilityHashes returns a map of capability ID to the hash of
// its definition spec plus fleet values, for update detection (#325).
// For capabilities with a namespace block and shortName, also includes
// namespace defaults (quota merge + LimitRange) in the hash, but only
// when they differ from the built-in defaults, so that upgrading an
// install whose admin never touched the setting doesn't flag every agent.
func (p *Provisioner) computeCapabilityHashes(ctx context.Context, spec StoredSpec) map[string]string {
	if p.extensionRenderer == nil || spec.Capabilities == nil {
		return nil
	}
	hashes := make(map[string]string)
	nsDefaults, _ := p.agentSettings.GetCapabilityNamespaceDefaults(ctx)
	for id := range spec.Capabilities {
		if spec.Capabilities[id] == nil || string(spec.Capabilities[id]) == "null" {
			continue
		}
		if isHardcodedCatalogID(id) {
			continue
		}
		cap, err := p.extensionRenderer.GetCapabilityCR(ctx, id)
		if err != nil {
			continue
		}
		// Hash the spec JSON plus fleet values.
		specData, err := json.Marshal(cap.Spec)
		if err != nil {
			continue
		}
		fleetSettings, _ := p.agentSettings.GetExtensionFleetSettings(ctx, id)
		hashInput := json.RawMessage(specData)
		if len(fleetSettings) > 0 {
			envelope := map[string]interface{}{
				"spec":        json.RawMessage(specData),
				"fleetValues": fleetSettings,
			}
			envelopeData, err := json.Marshal(envelope)
			if err == nil {
				hashInput = envelopeData
			}
		}
		// Include namespace defaults in the hash when they differ from built-in defaults.
		if cap.Spec.Namespace != nil && cap.Spec.ShortName != "" && id != "k8s-sandbox" {
			nsHash := namespaceHashForCapability(cap, nsDefaults, defaultCapabilityNamespaceDefaults, fleetSettings)
			if nsHash != nil {
				nsEnvelope := map[string]interface{}{
					"spec":        json.RawMessage(specData),
					"fleetValues": fleetSettings,
					"nsDefaults":  nsHash,
				}
				envelopeData, err := json.Marshal(nsEnvelope)
				if err == nil {
					hashInput = envelopeData
				}
			}
		}
		hash := harnessHashOf([]byte(hashInput))
		hashes[id] = hash
	}
	return hashes
}

// namespaceHashForCapability returns the effective namespace values of a
// capability (its ResourceQuota after merging the definition's
// namespace.quota over the Harness defaults, and the LimitRange defaults),
// but only when they differ from what the built-in defaults would give.
// Returns nil otherwise, so an install whose admin never changed the
// defaults keeps the hashes it had before this setting existed.
func namespaceHashForCapability(cap *v1alpha1.AgentCapability, defaults, builtinDefaults CapabilityNamespaceDefaults, fleetSettings map[string]string) map[string]interface{} {
	fleetValues := make(map[string]interface{}, len(fleetSettings))
	for k, v := range fleetSettings {
		fleetValues[k] = v
	}
	var defQuota map[string]string
	if cap.Spec.Namespace != nil {
		defQuota = cap.Spec.Namespace.Quota
	}
	quota := mergeQuota(defQuota, defaults, fleetValues)
	builtinQuota := mergeQuota(defQuota, builtinDefaults, fleetValues)
	limitRange := map[string]string{
		"defaultRequestCpu":    defaults.DefaultRequestCPU,
		"defaultRequestMemory": defaults.DefaultRequestMemory,
		"defaultLimitMemory":   defaults.DefaultLimitMemory,
	}
	builtinLimitRange := map[string]string{
		"defaultRequestCpu":    builtinDefaults.DefaultRequestCPU,
		"defaultRequestMemory": builtinDefaults.DefaultRequestMemory,
		"defaultLimitMemory":   builtinDefaults.DefaultLimitMemory,
	}
	if reflect.DeepEqual(quota, builtinQuota) && reflect.DeepEqual(limitRange, builtinLimitRange) {
		return nil
	}
	return map[string]interface{}{"quota": quota, "limitRange": limitRange}
}

// setNestedValue sets a value in a map using a dot-separated key path.
// e.g., setNestedValue(m, "image.repository", "codercom/code-server")
// produces m["image"] = map[string]interface{}{"repository": "codercom/code-server"}.
func setNestedValue(m map[string]interface{}, key, value string) {
	parts := strings.Split(key, ".")
	if len(parts) == 1 {
		m[key] = value
		return
	}
	current := m
	for _, part := range parts[:len(parts)-1] {
		if _, ok := current[part]; !ok {
			current[part] = make(map[string]interface{})
		}
		next, ok := current[part].(map[string]interface{})
		if !ok {
			break
		}
		current = next
	}
	current[parts[len(parts)-1]] = value
}

// deepMergeMaps merges src into dst at any depth. Values already present
// in dst take precedence (dst wins). Returns the (possibly new) dst map.
func deepMergeMaps(dst, src map[string]interface{}) map[string]interface{} {
	if dst == nil {
		dst = make(map[string]interface{})
	}
	for k, sv := range src {
		dv, exists := dst[k]
		if exists {
			// Both sides have the key: if both are maps, recurse;
			// otherwise dst wins (keep as-is).
			if sm, okS := sv.(map[string]interface{}); okS {
				if dm, okD := dv.(map[string]interface{}); okD {
					dst[k] = deepMergeMaps(dm, sm)
				}
			}
			continue
		}
		dst[k] = sv
	}
	return dst
}

// deepMergeFleetKey applies a fleet setting's default under key. A missing
// key gets the default as is (object or scalar); when both the stored value
// and the default are objects, the default is deep-merged under the stored
// value. A stored value always wins.
func deepMergeFleetKey(fleet map[string]interface{}, key string, def interface{}) map[string]interface{} {
	if fleet == nil {
		fleet = make(map[string]interface{})
	}
	stored, ok := fleet[key]
	if !ok {
		fleet[key] = def
		return fleet
	}
	storedMap, okS := stored.(map[string]interface{})
	defMap, okD := def.(map[string]interface{})
	if okS && okD {
		fleet[key] = deepMergeMaps(storedMap, defMap)
	}
	return fleet
}

// parseFleetDefault parses a FleetSetting default value: a JSON object, a
// scalar (e.g. "delete", "REG"), or a JSON-encoded string that holds an
// object (the seeds write image/resources defaults that way). Returns nil
// when there is no default or it doesn't parse.
func parseFleetDefault(raw json.RawMessage) interface{} {
	if len(raw) == 0 {
		return nil
	}
	var v interface{}
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil
	}
	if str, ok := v.(string); ok {
		var m map[string]interface{}
		if err := json.Unmarshal([]byte(str), &m); err == nil {
			return m
		}
	}
	return v
}

// teardownSpecCapabilityNamespaces removes the namespace, access policies, and
// RBAC for each extension capability in spec.Capabilities that has a shortName.
// Returns the list of namespaces it deleted (not retained).
func (p *Provisioner) teardownSpecCapabilityNamespaces(ctx context.Context, spec StoredSpec) ([]string, error) {
	var deleted []string
	// Handle the sandbox capability through the generic path (#326).
	if spec.K8sSandboxEnabled {
		cap, err := p.getSandboxCapability(ctx)
		if err == nil {
			capNS := spec.sandboxNamespace()
			// Uninstall whatever the definition says now: a release installed
			// under an earlier definition with a chart must not be left behind
			// (Uninstall ignores a missing release).
			if err := p.uninstallCapabilityChart(ctx, capNS); err != nil {
				return nil, fmt.Errorf("k8s-sandbox: uninstalling chart: %w", err)
			}
			_ = p.teardownCapabilityRBAC(ctx, capNS)
			p.cleanupCapabilityAccessPolicies(ctx, capNS, cap)
			deletePolicy := p.sandboxDeletePolicy(ctx, cap)
			if deletePolicy == "retain" {
				if err := ReconcileSandboxPermissionObjects(ctx, p.k8s, capNS, spec.Namespace, p.definitionNS, "", nil); err != nil {
					return nil, fmt.Errorf("k8s-sandbox permission cleanup: %w", err)
				}
			}
			if delErr := p.teardownCapabilityNamespace(ctx, capNS, deletePolicy); delErr != nil {
				return nil, fmt.Errorf("k8s-sandbox: %w", delErr)
			}
			if deletePolicy != "retain" {
				deleted = append(deleted, capNS)
			}
		}
	}

	if p.extensionRenderer == nil || spec.Capabilities == nil {
		return deleted, nil
	}

	ids := make([]string, 0, len(spec.Capabilities))
	for id := range spec.Capabilities {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	for _, id := range ids {
		capRaw := spec.Capabilities[id]
		if capRaw == nil || string(capRaw) == "null" {
			continue
		}
		if isHardcodedCatalogID(id) {
			continue
		}

		cap, err := p.extensionRenderer.GetCapabilityCR(ctx, id)
		if err != nil {
			continue
		}
		if cap.Spec.Namespace == nil || cap.Spec.ShortName == "" {
			continue
		}

		capNS := capabilityNamespaceName(spec.Namespace, cap.Spec.ShortName)
		deletePolicy := p.capabilityDeletePolicy(ctx, id, cap, "delete")
		if id == "k8s-sandbox" && deletePolicy == "retain" {
			if err := ReconcileSandboxPermissionObjects(ctx, p.k8s, capNS, spec.Namespace, p.definitionNS, "", nil); err != nil {
				return nil, fmt.Errorf("k8s-sandbox permission cleanup: %w", err)
			}
		}

		// Unconditional, as above: the chart may have been removed from the
		// definition after the release was installed.
		if err := p.uninstallCapabilityChart(ctx, capNS); err != nil {
			return nil, fmt.Errorf("capability %s: uninstalling chart: %w", id, err)
		}
		// Remove RBAC.
		_ = p.teardownCapabilityRBAC(ctx, capNS)
		// Remove access policies.
		p.cleanupCapabilityAccessPolicies(ctx, capNS, cap)
		// Remove namespace.
		if err := p.teardownCapabilityNamespace(ctx, capNS, deletePolicy); err != nil {
			return nil, fmt.Errorf("capability %s: %w", id, err)
		}
		if deletePolicy != "retain" {
			deleted = append(deleted, capNS)
		}
	}

	return deleted, nil
}

// applyCapabilityNamespaces creates or updates the namespace, access
// NetworkPolicies, and RoleBinding for each extension capability in
// spec.Capabilities that has a shortName (meaning it has its own namespace).
// Also handles the sandbox capability (k8s-sandbox) when enabled, using
// the same generic path as extension capabilities.
// requireAbsent is true during create (refuses if namespace belongs to
// another instance), false during update (updates in place).
func (p *Provisioner) ensureDesiredCapabilityNamespaces(ctx context.Context, spec StoredSpec, requireAbsent bool) error {
	sandboxSettings, _ := p.agentSettings.GetK8sSandboxSettings(ctx)
	capNSDefaults, _ := p.agentSettings.GetCapabilityNamespaceDefaults(ctx)

	// Handle the sandbox capability through the generic path (#326).
	if spec.K8sSandboxEnabled {
		cap, err := p.getSandboxCapability(ctx)
		if err != nil {
			return fmt.Errorf("resolving k8s-sandbox capability: %w", err)
		}
		capNS := spec.sandboxNamespace()
		sandboxFV := p.capabilityFleetValues(ctx, "k8s-sandbox", cap)
		if err := p.ensureCapabilityNamespace(ctx, spec, cap, cap.Spec.ShortName, capNS, sandboxSettings, sandboxFV, requireAbsent, CapabilityNamespaceDefaults{
			DefaultRequestCPU:    p.cfg.DefaultResourceRequestsCPU,
			DefaultRequestMemory: p.cfg.DefaultResourceRequestsMemory,
			DefaultLimitMemory:   p.cfg.DefaultResourceLimitsMemory,
		}); err != nil {
			return fmt.Errorf("k8s-sandbox: %w", err)
		}
		if err := p.ensureCapabilityAccessPolicies(ctx, spec.Namespace, cap, capNS); err != nil {
			return fmt.Errorf("k8s-sandbox: %w", err)
		}
		if err := p.ensureCapabilityRBAC(ctx, spec, cap, capNS); err != nil {
			return fmt.Errorf("k8s-sandbox: %w", err)
		}
		if err := p.reconcileSandboxPermissions(ctx, spec); err != nil {
			return fmt.Errorf("k8s-sandbox permissions: %w", err)
		}
	}

	if p.extensionRenderer == nil || spec.Capabilities == nil {
		return nil
	}

	// Sort capability IDs for deterministic output.
	ids := make([]string, 0, len(spec.Capabilities))
	for id := range spec.Capabilities {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	for _, id := range ids {
		capRaw := spec.Capabilities[id]
		if capRaw == nil || string(capRaw) == "null" {
			continue
		}
		// k8s-sandbox's namespace was handled above with the sandbox
		// settings; the extension defaults must not overwrite its quota.
		if isHardcodedCatalogID(id) || id == "k8s-sandbox" {
			continue
		}

		cap, err := p.extensionRenderer.GetCapabilityCR(ctx, id)
		if err != nil {
			continue
		}
		if !isCapabilityValid(cap) {
			continue
		}

		// Only definitions with a namespace block get a capability namespace
		// (code-server, a sidecar with a shortName for its host, has none).
		if cap.Spec.Namespace == nil || cap.Spec.ShortName == "" {
			continue
		}

		capNS := capabilityNamespaceName(spec.Namespace, cap.Spec.ShortName)

		// Create/update namespace.
		capFV := p.capabilityFleetValues(ctx, id, cap)
		if err := p.ensureCapabilityNamespace(ctx, spec, cap, cap.Spec.ShortName, capNS, K8sSandboxSettings{
			QuotaMaxPods:         capNSDefaults.QuotaMaxPods,
			QuotaCPURequests:     capNSDefaults.QuotaCPURequests,
			QuotaMemoryRequests:  capNSDefaults.QuotaMemoryRequests,
			QuotaMemoryLimits:    capNSDefaults.QuotaMemoryLimits,
			QuotaStorageRequests: capNSDefaults.QuotaStorageRequests,
			QuotaMaxPVCs:         capNSDefaults.QuotaMaxPVCs,
		}, capFV, requireAbsent, capNSDefaults); err != nil {
			return fmt.Errorf("capability %s: %w", id, err)
		}

		// Create access NetworkPolicies.
		if err := p.ensureCapabilityAccessPolicies(ctx, spec.Namespace, cap, capNS); err != nil {
			return fmt.Errorf("capability %s: %w", id, err)
		}

		// Create RoleBinding.
		if err := p.ensureCapabilityRBAC(ctx, spec, cap, capNS); err != nil {
			return fmt.Errorf("capability %s: %w", id, err)
		}
	}

	return nil
}

// getSandboxCapability returns the AgentCapability CR for k8s-sandbox.
// Falls back to a synthetic capability from the seed when the extension
// renderer is not available (e.g. tests).
func (p *Provisioner) getSandboxCapability(ctx context.Context) (*v1alpha1.AgentCapability, error) {
	if p.extensionRenderer != nil {
		cap, err := p.extensionRenderer.GetCapabilityCR(ctx, "k8s-sandbox")
		if err == nil {
			return cap, nil
		}
	}
	// Fallback: synthetic capability matching the seed.
	return &v1alpha1.AgentCapability{
		ObjectMeta: metav1.ObjectMeta{Name: "k8s-sandbox"},
		Spec: v1alpha1.AgentCapabilitySpec{
			ShortName: "sandbox",
			Namespace: &v1alpha1.CapabilityNamespaceSpec{
				PodSecurity:           "restricted",
				ReachAgent:            true,
				IngressFromFleetPeers: true,
				DeletePolicy:          "delete",
			},
			Agent: &v1alpha1.AgentSpec{
				Role: &v1alpha1.RoleSpec{
					ClusterRole: "agenthive-sandbox",
				},
				Access: []v1alpha1.AccessEntry{
					{From: []string{"agent"}},
				},
			},
			Skill: &v1alpha1.SkillSpec{
				Name: "k8s-sandbox",
			},
		},
	}, nil
}

// applyCapabilityNamespaces ensures the capability namespaces this agent
// should have, then tears down any other capability namespace labelled as
// this agent's: an extension removed from the agent no longer leaves its
// namespace (and whatever was deployed in it) behind.
func (p *Provisioner) applyCapabilityNamespaces(ctx context.Context, spec StoredSpec, requireAbsent bool) error {
	if err := p.ensureDesiredCapabilityNamespaces(ctx, spec, requireAbsent); err != nil {
		return err
	}
	_, err := p.teardownOrphanCapabilityNamespaces(ctx, spec, p.desiredCapabilityNamespaces(ctx, spec))
	return err
}

// teardownCapabilityNamespaces removes every capability namespace of the
// agent: those its spec still names, and any left from capabilities removed
// earlier (found by label, not by the current spec). Returns the list of
// namespaces it deleted (not retained), so the caller can wait for them.
func (p *Provisioner) teardownCapabilityNamespaces(ctx context.Context, spec StoredSpec) ([]string, error) {
	specDeleted, err := p.teardownSpecCapabilityNamespaces(ctx, spec)
	if err != nil {
		return nil, err
	}
	orphanDeleted, err := p.teardownOrphanCapabilityNamespaces(ctx, spec, nil)
	if err != nil {
		return nil, err
	}
	return append(specDeleted, orphanDeleted...), nil
}

// desiredCapabilityNamespaces is the set of capability namespaces the agent's
// current spec calls for.
func (p *Provisioner) desiredCapabilityNamespaces(ctx context.Context, spec StoredSpec) map[string]bool {
	desired := map[string]bool{}
	if spec.K8sSandboxEnabled {
		desired[spec.sandboxNamespace()] = true
	}
	if p.extensionRenderer == nil {
		return desired
	}
	for id, raw := range spec.Capabilities {
		if raw == nil || string(raw) == "null" || isHardcodedCatalogID(id) {
			continue
		}
		cap, err := p.extensionRenderer.GetCapabilityCR(ctx, id)
		if err != nil || cap.Spec.Namespace == nil || cap.Spec.ShortName == "" {
			continue
		}
		desired[capabilityNamespaceName(spec.Namespace, cap.Spec.ShortName)] = true
	}
	return desired
}

// teardownOrphanCapabilityNamespaces tears down the agent's capability
// namespaces (labelled with its instance ID and a capability) that aren't in
// keep, honouring the capability's delete policy. Returns the list of
// namespaces it deleted (not retained), so the caller can wait for them.
func (p *Provisioner) teardownOrphanCapabilityNamespaces(ctx context.Context, spec StoredSpec, keep map[string]bool) ([]string, error) {
	list, err := p.k8s.CoreV1().Namespaces().List(ctx, metav1.ListOptions{
		LabelSelector: instanceIDLabel + "=" + spec.ID + ",agenthive.io/capability",
	})
	if err != nil {
		return nil, fmt.Errorf("listing capability namespaces: %w", err)
	}
	var deleted []string
	for _, ns := range list.Items {
		if keep[ns.Name] {
			continue
		}
		if ns.DeletionTimestamp != nil {
			deleted = append(deleted, ns.Name)
			continue
		}
		capID := ns.Labels["agenthive.io/capability"]
		deletePolicy := "delete"
		var cap *v1alpha1.AgentCapability
		if p.extensionRenderer != nil {
			if c, err := p.extensionRenderer.GetCapabilityCR(ctx, capID); err == nil {
				cap = c
				if capID == "k8s-sandbox" {
					deletePolicy = p.sandboxDeletePolicy(ctx, c)
				} else {
					deletePolicy = p.capabilityDeletePolicy(ctx, capID, c, "delete")
				}
			}
		}
		// For k8s-sandbox without extensionRenderer, use the legacy fallback.
		if capID == "k8s-sandbox" && cap == nil {
			deletePolicy = p.sandboxDeletePolicy(ctx, nil)
		}
		// Unconditional: the definition may be gone or no longer have a chart.
		if capID == "k8s-sandbox" && deletePolicy == "retain" {
			if err := ReconcileSandboxPermissionObjects(ctx, p.k8s, ns.Name, "", p.definitionNS, "", nil); err != nil {
				return nil, fmt.Errorf("k8s-sandbox permission cleanup: %w", err)
			}
		}
		if err := p.uninstallCapabilityChart(ctx, ns.Name); err != nil {
			return nil, fmt.Errorf("capability %s: uninstalling chart: %w", capID, err)
		}
		_ = p.teardownCapabilityRBAC(ctx, ns.Name)
		if cap != nil {
			p.cleanupCapabilityAccessPolicies(ctx, ns.Name, cap)
		}
		if err := p.teardownCapabilityNamespace(ctx, ns.Name, deletePolicy); err != nil {
			return nil, fmt.Errorf("capability %s: %w", capID, err)
		}
		if deletePolicy != "retain" {
			deleted = append(deleted, ns.Name)
		}
	}
	return deleted, nil
}

// legacyDefaultImages are the built-in default images before #640. Agents
// created before then stored the default as if it were an override (the
// create path and the Create dialog both filled it in), so these values are
// treated as "no override" and follow the definition again.
var legacyDefaultImages = map[AgentType]string{
	AgentOpenCode: "ghcr.io/anomalyco/opencode:latest",
	AgentClaude:   "node:22-alpine",
	AgentCodex:    "node:22-alpine",
}

// effectiveAgentImage is the image the agent container runs: the instance's
// own override, else the definition's image (an npm definition's base image)
// with any admin default override (Settings, AgentSettingsStore.Get).
func (p *Provisioner) effectiveAgentImage(ctx context.Context, spec StoredSpec, definitionSettings map[string]AgentDefinitionSettings) (string, string, string, error) {
	repo, tag := spec.ImageRepository, spec.ImageTag
	if repo != "" && repo+":"+tag != legacyDefaultImages[spec.AgentType] {
		return repo, tag, "", nil
	}
	if image := definitionSettings[string(spec.AgentType)].Image; image != nil && image.Reference != "" {
		repo, tag, digest := splitDigestImageReference(image.Reference)
		return repo, tag, digest, nil
	}
	if p.agentSettings == nil {
		return repo, tag, "", nil
	}
	defaultRepo, defaultTag, err := p.agentSettings.Get(ctx, spec.AgentType)
	if err != nil {
		return "", "", "", fmt.Errorf("resolving default image for agentType %q: %w", spec.AgentType, err)
	}
	return defaultRepo, defaultTag, "", nil
}
