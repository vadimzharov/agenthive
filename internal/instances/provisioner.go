package instances

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/vadimzharov/agenthive/internal/helmutil"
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
	k8s           kubernetes.Interface
	helm          *helmutil.Installer
	store         *Store
	creds         CredentialReader
	agentSettings *AgentSettingsStore
	savedConfigs  *SavedConfigStore
	cfg           ProvisionerConfig
	restConfig    *rest.Config
	configEditors configEditors
	customSkills  *CustomSkillManager
}

func NewProvisioner(k8s kubernetes.Interface, restConfig *rest.Config, helm *helmutil.Installer, store *Store, creds CredentialReader, agentSettings *AgentSettingsStore, savedConfigs *SavedConfigStore, cfg ProvisionerConfig, customSkills *CustomSkillManager) *Provisioner {
	return &Provisioner{k8s: k8s, restConfig: restConfig, helm: helm, store: store, creds: creds, agentSettings: agentSettings, savedConfigs: savedConfigs, cfg: cfg, customSkills: customSkills}
}

var ErrAlreadyExists = fmt.Errorf("instance already exists")
var ErrNotFound = fmt.Errorf("instance not found")

// ErrProvisioning means the instance's Create is still running (or was
// interrupted -- see StoredSpec.Provisioning). Only Delete is allowed.
var ErrProvisioning = fmt.Errorf("this instance is still being created -- wait for it to finish, or delete it if its create was interrupted")

// rollbackTimeout bounds the Kubernetes calls in Create's rollback defer.
// helm.Uninstall ignores its ctx (it calls uninstall.Run(name) with no
// context), so rbCtx only bounds the Kubernetes API calls, not the Helm
// side. Must be long enough for namespace deletion and sandbox teardown to
// complete on a loaded cluster -- a rollback that times out leaves an
// orphan behind.
const rollbackTimeout = 2 * time.Minute

// Create provisions a brand new instance end to end. Order matters:
//
//  1. Every validation that needs no cluster writes.
//  2. Pick a random ID whose namespace (and sandbox namespace) is free.
//  3. Reserve the name by writing the Store record (Provisioning: true)
//     with a create-only write. This is what keeps names unique: two
//     concurrent Creates for the same name both pass checkNameAvailable,
//     but only one Reserve succeeds. Before issue #110 the shared
//     namespace name did that job implicitly; random namespaces don't.
//  4. Namespace, sandbox, quotas, policies, secrets, restored config, the
//     Helm release.
//  5. Clear Provisioning.
//
// Because the record exists before anything in the cluster does, a failed
// or interrupted Create never leaves an orphan AgentHive can't see: the
// rollback defer tears the cluster side down and only then drops the
// record, and if AgentHive dies mid-create the record stays (Provisioning)
// and Delete cleans up from it. Every namespace is also labeled with
// agenthive.io/instance-id for manual inventory.
func (p *Provisioner) Create(ctx context.Context, req CreateRequest) (inst *Instance, err error) {
	resolvedSkills, err := p.resolveCustomSkills(ctx, req.CustomSkills)
	if err != nil {
		return nil, err
	}
	if err := p.checkNameAvailable(ctx, req.Name); err != nil {
		return nil, err
	}

	agentType, err := resolveAgentType(req.AgentType)
	if err != nil {
		return nil, err
	}
	mode := firstNonEmpty(req.Mode, "persistent")
	if mode != "persistent" && mode != "task" {
		return nil, fmt.Errorf(`mode must be "persistent" or "task" (or omitted), got %q`, mode)
	}
	toolsDeliveryMode := firstNonEmpty(req.ToolsDeliveryMode, "copy")
	if toolsDeliveryMode != "copy" && toolsDeliveryMode != "image-volume" {
		return nil, fmt.Errorf(`toolsDeliveryMode must be "copy" or "image-volume" (or omitted), got %q`, toolsDeliveryMode)
	}
	if mode == "task" {
		if req.TaskInstructions == "" {
			return nil, fmt.Errorf("taskInstructions is required when mode is \"task\"")
		}
		// None of these have meaning with no human ever looking at the
		// instance -- same "reject, don't silently ignore" precedent as
		// opencodeTerminal+Claude.
		if req.IngressHost != nil && *req.IngressHost != "" {
			return nil, fmt.Errorf(`ingressHost is not supported for mode "task" -- a one-shot Job has no persistent UI to expose`)
		}
		if req.CodeServerEnabled != nil && *req.CodeServerEnabled {
			return nil, fmt.Errorf(`codeServerEnabled is not supported for mode "task" -- a one-shot Job has no persistent UI to expose`)
		}
		if req.BrowserEnabled != nil && *req.BrowserEnabled {
			return nil, fmt.Errorf(`browserEnabled is not supported for mode "task" -- a one-shot Job has no persistent UI to expose`)
		}
		if req.OpencodeTerminalEnabled != nil && *req.OpencodeTerminalEnabled {
			return nil, fmt.Errorf(`opencodeTerminalEnabled is not supported for mode "task" -- a one-shot Job has no persistent UI to expose`)
		}
		if req.RestoreConfigFrom != "" {
			return nil, fmt.Errorf(`restoreConfigFrom is not supported for mode "task" -- its config directory is a plain emptyDir, not the persisted PVC a saved config restores into`)
		}
	}
	if req.RestoreConfigFrom != "" && agentProfiles[agentType].ConfigHomePath == "" {
		return nil, fmt.Errorf("restoreConfigFrom is only supported for Claude and Codex instances, not %q", agentType)
	}
	// Admin-overridable (Settings panel / AgentSettingsStore), falling
	// back to agentProfiles' own hardcoded default -- not profile's
	// fields directly, so a saved override actually takes effect on
	// every new instance of that type, not just in what the UI shows.
	defaultRepository, defaultTag, err := p.agentSettings.Get(ctx, agentType)
	if err != nil {
		return nil, fmt.Errorf("resolving default image for agentType %q: %w", agentType, err)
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
	toolboxDisabled := req.ToolboxEnabled != nil && !*req.ToolboxEnabled
	if !toolboxDisabled {
		if err := requireToolsImage(firstNonEmpty(req.ToolsImageRepository, defaultToolsRepository), firstNonEmpty(req.ToolsImageTag, defaultToolsTag)); err != nil {
			return nil, err
		}
	}
	if err := p.checkRuntimeImage(ctx); err != nil {
		return nil, err
	}
	defaultResourceRequestsCPU, defaultResourceRequestsMemory, defaultResourceLimitsMemory, err := p.agentSettings.GetResourceDefaults(ctx, agentType)
	if err != nil {
		return nil, fmt.Errorf("resolving default resources for agentType %q: %w", agentType, err)
	}
	domain, err := p.agentSettings.GetDomain(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving default domain: %w", err)
	}

	// Validated before anything is created -- same checks
	// CheckCreateAvailable runs for the dialog's pre-flight.
	repos := normalizeRepos(req.Repos, req.RepoURL, req.RepoRef)
	if err := validateOpencodeConfigJSON(req.OpencodeConfigJSON); err != nil {
		return nil, err
	}
	if err := validateClonePlan(repos, req.CloneIntoSubdir, req.SSHCredentialName); err != nil {
		return nil, err
	}

	k8sSandboxEnabled := req.K8sSandboxEnabled != nil && *req.K8sSandboxEnabled
	if err := validateCreateSandboxNamespace(req.K8sSandboxNamespace); err != nil {
		return nil, err
	}
	var sandboxQuota K8sSandboxSettings
	if k8sSandboxEnabled {
		if sandboxQuota, err = p.agentSettings.GetK8sSandboxSettings(ctx); err != nil {
			return nil, fmt.Errorf("resolving k8s-sandbox settings: %w", err)
		}
	}

	id, err := p.allocateInstanceID(ctx)
	if err != nil {
		return nil, err
	}

	spec := StoredSpec{
		Name:                        req.Name,
		ID:                          id,
		Namespace:                   instanceNamespace(id),
		Provisioning:                true,
		AgentType:                   agentType,
		WorkloadName:                agentWorkloadName(agentType, firstAgentIndex),
		RuntimeClassName:            req.RuntimeClassName,
		ImageRepository:             firstNonEmpty(req.ImageRepository, defaultRepository),
		ImageTag:                    firstNonEmpty(req.ImageTag, defaultTag),
		ToolsImageRepository:        firstNonEmpty(req.ToolsImageRepository, defaultToolsRepository),
		ToolsImageTag:               firstNonEmpty(req.ToolsImageTag, defaultToolsTag),
		ToolsDeliveryMode:           toolsDeliveryMode,
		ToolboxDisabled:             toolboxDisabled,
		StorageConfigSize:           firstNonEmpty(req.StorageConfigSize, p.cfg.DefaultStorageConfigSize),
		StorageDataSize:             firstNonEmpty(req.StorageDataSize, p.cfg.DefaultStorageDataSize),
		StorageWorkspaceSize:        firstNonEmpty(req.StorageWorkspaceSize, p.cfg.DefaultStorageWorkspaceSize),
		StorageClassName:            storageClassName,
		OpencodeConfigJSON:          req.OpencodeConfigJSON,
		LLMBaseURL:                  req.LLMBaseURL,
		LLMModels:                   req.LLMModels,
		LLMSetDefault:               req.LLMSetDefault != nil && *req.LLMSetDefault,
		CodeServerEnabled:           req.CodeServerEnabled != nil && *req.CodeServerEnabled,
		BrowserEnabled:              req.BrowserEnabled != nil && *req.BrowserEnabled,
		OpencodeTerminalEnabled:     req.OpencodeTerminalEnabled != nil && *req.OpencodeTerminalEnabled,
		BuildkitEnabled:             req.BuildkitEnabled != nil && *req.BuildkitEnabled,
		RegistryEnabled:             req.RegistryEnabled != nil && *req.RegistryEnabled,
		K8sSandboxEnabled:           k8sSandboxEnabled,
		K8sAwarenessEnabled:         req.K8sAwarenessEnabled != nil && *req.K8sAwarenessEnabled,
		Repos:                       repos,
		CloneIntoSubdir:             req.CloneIntoSubdir && len(repos) > 0,
		Mode:                        mode,
		ResourceRequestsCPU:         firstNonEmpty(req.ResourceRequestsCPU, defaultResourceRequestsCPU),
		ResourceRequestsMemory:      firstNonEmpty(req.ResourceRequestsMemory, defaultResourceRequestsMemory),
		ResourceLimitsMemory:        firstNonEmpty(req.ResourceLimitsMemory, defaultResourceLimitsMemory),
		SSHCredentialName:           req.SSHCredentialName,
		EnvCredentialNames:          req.EnvCredentialNames,
		DockerConfigCredentialNames: req.DockerConfigCredentialNames,
		CustomSkills:                req.CustomSkills,
		AppliedCustomSkills:         customSkillContentHashes(resolvedSkills),
		RestoredConfigFrom:          req.RestoreConfigFrom,
		CreatedAt:                   time.Now(),
	}
	applyCreateHosts(&spec, req, domain)
	if mode == "task" {
		spec.TaskInstructions = req.TaskInstructions
		spec.TaskStatus = "Running"
	}
	if k8sSandboxEnabled {
		spec.K8sSandboxNamespace = spec.sandboxNamespace()
	}

	// One pass over every registered capability's validation rule. Safe
	// to run this late -- nothing above has touched the cluster yet.
	if err := validateCapabilities(spec, agentType); err != nil {
		return nil, err
	}

	if err := p.store.Reserve(ctx, spec); err != nil {
		return nil, err
	}
	// Rolls back everything below if Create fails from here on. Order:
	// Helm first (runs any pre-delete hook; its release Secret lives in
	// the namespace anyway), then the namespace, then the sandbox, and the
	// Store record last -- and only if the cluster side was actually
	// cleaned up, so a failed rollback leaves a visible Provisioning
	// record for Delete to retry from instead of an invisible orphan.
	// Every call in this function that can fail returns through the named
	// err (no `:=` of err in a nested block above this defer's use), so
	// the defer sees the real outcome -- see AGENTS.md's shadowing note.
	defer func() {
		if err == nil {
			return
		}
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		if cleanupErr := p.teardownInstance(rbCtx, spec, true); cleanupErr != nil {
			log.Printf("Create %q (%s): rollback incomplete, keeping its record so Delete can retry: %v", spec.Name, spec.Namespace, cleanupErr)
			return
		}
		if delErr := p.store.Delete(rbCtx, spec.Name); delErr != nil {
			log.Printf("Create %q (%s): failed to remove reserved record after rollback: %v", spec.Name, spec.Namespace, delErr)
		}
	}()

	if err = p.createNamespace(ctx, spec, capabilitiesRequirePrivilegedNamespace(spec)); err != nil {
		return nil, fmt.Errorf("creating namespace: %w", err)
	}
	if k8sSandboxEnabled {
		if err = p.ensureK8sSandbox(ctx, spec, sandboxQuota, true); err != nil {
			return nil, err
		}
	}
	if err = p.ensureQuota(ctx, spec.Namespace); err != nil {
		return nil, err
	}
	if err = p.ensureNetworkPolicies(ctx, spec.Namespace, spec.workloadName()); err != nil {
		return nil, err
	}
	if err = p.applyCredentials(ctx, spec); err != nil {
		return nil, err
	}

	// Must run before buildValues/InstallOrUpgrade below: restoreConfig
	// creates and fully populates the standalone `<release>-config` PVC the
	// chart's own restoreConfig.enabled branch (statefulset.yaml) just
	// references by name -- see values.yaml's restoreConfig comment for
	// why this can't be a Helm-templated/hook resource the way cloneRepo's
	// workspace PVC is.
	if req.RestoreConfigFrom != "" {
		if err = p.restoreConfig(ctx, spec, req.RestoreConfigFrom); err != nil {
			return nil, fmt.Errorf("restoring saved config %q: %w", req.RestoreConfigFrom, err)
		}
	}

	var serverPassword, codeServerPassword, browserPassword string
	if serverPassword, err = firstNonEmptyOrRandom(req.ServerPassword); err != nil {
		return nil, err
	}
	if codeServerPassword, err = firstNonEmptyOrRandom(req.CodeServerPassword); err != nil {
		return nil, err
	}
	if browserPassword, err = firstNonEmptyOrRandom(req.BrowserPassword); err != nil {
		return nil, err
	}

	var values map[string]interface{}
	if values, err = p.buildValues(ctx, spec, serverPassword, codeServerPassword, browserPassword, resolvedSkills); err != nil {
		return nil, err
	}
	if _, err = p.helm.InstallOrUpgrade(ctx, spec.Namespace, spec.releaseName(), values); err != nil {
		return nil, fmt.Errorf("installing agenthive-instance release: %w", err)
	}

	spec.Provisioning = false
	spec.UpdatedAt = spec.CreatedAt
	if err = p.store.Save(ctx, spec); err != nil {
		if errors.Is(err, ErrNotFound) {
			err = fmt.Errorf("instance was deleted while it was being created")
		}
		return nil, fmt.Errorf("saving instance record: %w", err)
	}

	return p.toInstance(ctx, spec), nil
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
// means hive-<id>-<suffix>.<domain> when a default domain is set, "" means
// none, anything else is used as-is. A capability's default host is only
// filled in when that capability is enabled. Task-mode instances get no
// defaults -- they have no UI to expose.
func applyCreateHosts(spec *StoredSpec, req CreateRequest, domain string) {
	resolve := func(requested *string, enabled bool, suffix string) string {
		if requested != nil {
			return *requested
		}
		if !enabled || spec.Mode == "task" {
			return ""
		}
		return spec.defaultHost(suffix, domain)
	}
	spec.IngressHost = resolve(req.IngressHost, true, mainHostSuffix(spec.AgentType))
	spec.CodeServerHost = resolve(req.CodeServerHost, spec.CodeServerEnabled, hostSuffixCodeServer)
	spec.BrowserHost = resolve(req.BrowserHost, spec.BrowserEnabled, hostSuffixBrowser)
	spec.OpencodeTerminalHost = resolve(req.OpencodeTerminalHost, spec.OpencodeTerminalEnabled, hostSuffixTerminal)
}

// applyUpdateDefaultHosts fills in the default hostname of a capability
// that this Update turns on, when no host was given for it. UpdateRequest's
// host fields can't express "explicitly none" (an empty string means
// "leave as-is"), so this only ever fires on the off-to-on transition.
func (p *Provisioner) applyUpdateDefaultHosts(ctx context.Context, before *StoredSpec, spec *StoredSpec) error {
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

// teardownInstance removes everything spec owns in the cluster: the Helm
// release, its namespace and, if enabled, its sandbox. The sandbox
// namespace itself is deleted when the fleet-wide auto-delete setting says
// so, or always when forceSandboxDelete is set (a Create that never
// finished has nothing in its sandbox worth keeping). NotFound is never an
// error -- this is also how Delete recovers an interrupted Create.
func (p *Provisioner) teardownInstance(ctx context.Context, spec StoredSpec, forceSandboxDelete bool) error {
	if err := p.helm.Uninstall(ctx, spec.Namespace, spec.releaseName()); err != nil {
		return fmt.Errorf("uninstalling release: %w", err)
	}
	if err := p.k8s.CoreV1().Namespaces().Delete(ctx, spec.Namespace, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("deleting namespace: %w", err)
	}
	if spec.K8sSandboxEnabled {
		deleteNamespace := forceSandboxDelete
		if !deleteNamespace {
			settings, err := p.agentSettings.GetK8sSandboxSettings(ctx)
			if err != nil {
				return fmt.Errorf("resolving k8s-sandbox settings: %w", err)
			}
			deleteNamespace = settings.AutoDeleteNamespace
		}
		if err := p.teardownK8sSandbox(ctx, spec.sandboxNamespace(), deleteNamespace); err != nil {
			return err
		}
	}
	return nil
}

// checkNameAvailable is Create's own first checks (name shape, duplicate
// instance), factored out so CheckCreateAvailable below can run exactly
// the same checks without duplicating them. Store.Reserve re-checks the
// duplicate atomically at the point of no return.
func (p *Provisioner) checkNameAvailable(ctx context.Context, name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	if _, err := p.store.Get(ctx, name); err == nil {
		return ErrAlreadyExists
	} else if errors.Is(err, ErrLegacyInstance) {
		return fmt.Errorf("%w: %w", ErrAlreadyExists, err)
	} else if !apierrors.IsNotFound(err) {
		return fmt.Errorf("checking for existing instance: %w", err)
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
// This is a convenience, not a replacement for Create's own authoritative
// checks -- a name taken between this call and the real one still fails
// there (Store.Reserve), just later than the user would like. Namespace
// collisions no longer need a pre-flight: namespaces are random.
func (p *Provisioner) CheckCreateAvailable(ctx context.Context, req CreateRequest) error {
	if err := p.checkNameAvailable(ctx, req.Name); err != nil {
		return err
	}

	if err := validateClonePlan(normalizeRepos(req.Repos, req.RepoURL, req.RepoRef), req.CloneIntoSubdir, req.SSHCredentialName); err != nil {
		return err
	}
	if err := validateOpencodeConfigJSON(req.OpencodeConfigJSON); err != nil {
		return err
	}
	if err := validateCreateSandboxNamespace(req.K8sSandboxNamespace); err != nil {
		return err
	}

	toolsRepository, toolsTag, err := p.agentSettings.GetToolsImage(ctx)
	if err != nil {
		return fmt.Errorf("resolving default tools image: %w", err)
	}
	// Toolbox rules (issue #102): fast and knowable, so they belong in
	// this pre-flight rather than only failing the real Create after the
	// dialog has closed (see AGENTS.md).
	checkSpec := toolboxCheckSpec(req)
	if !checkSpec.ToolboxDisabled {
		if err := requireToolsImage(firstNonEmpty(req.ToolsImageRepository, toolsRepository), firstNonEmpty(req.ToolsImageTag, toolsTag)); err != nil {
			return err
		}
	}
	if err := p.checkRuntimeImage(ctx); err != nil {
		return err
	}
	if err := validateToolbox(checkSpec); err != nil {
		return err
	}
	if len(req.CustomSkills) > 0 {
		if _, err := p.resolveCustomSkills(ctx, req.CustomSkills); err != nil {
			return err
		}
	}
	return nil
}

// Update applies changed fields to an existing instance: merges non-empty
// fields from req over the stored spec, re-applies secrets that were
// resupplied, and re-runs Helm (an upgrade in place). Changes that alter
// the pod template (image tag, capabilities, resources) roll the pod
// right away. Changes that only rewrite a Secret/ConfigMap's contents
// (credentials, passwords, opencode.json, skills) do NOT -- the running
// pod keeps its old values, and the returned Instance reports
// RestartPending until the admin calls Restart (see restart.go, issue
// #48).
func (p *Provisioner) Update(ctx context.Context, name string, req UpdateRequest) (*Instance, error) {
	existing, err := p.store.Get(ctx, name)
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, fmt.Errorf("loading instance: %w", err)
	}
	if existing.Provisioning {
		return nil, ErrProvisioning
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

	if req.ToolsDeliveryMode != "" && req.ToolsDeliveryMode != "copy" && req.ToolsDeliveryMode != "image-volume" {
		return nil, fmt.Errorf(`toolsDeliveryMode must be "copy" or "image-volume" (or omitted), got %q`, req.ToolsDeliveryMode)
	}
	if req.OpencodeConfigJSON != nil {
		if err := validateOpencodeConfigJSON(*req.OpencodeConfigJSON); err != nil {
			return nil, err
		}
	}

	spec := *existing
	customSkills := spec.CustomSkills
	if req.CustomSkills != nil {
		if spec.Mode == "task" && !slicesEqualStrings(req.CustomSkills, spec.CustomSkills) {
			return nil, fmt.Errorf("custom skills can only be set when a task is created")
		}
		customSkills = req.CustomSkills
	}
	resolvedSkills, err := p.resolveCustomSkills(ctx, customSkills)
	if err != nil {
		return nil, err
	}
	spec.RuntimeClassName = firstNonEmpty(req.RuntimeClassName, spec.RuntimeClassName)
	spec.ImageRepository = firstNonEmpty(req.ImageRepository, spec.ImageRepository)
	spec.ImageTag = firstNonEmpty(req.ImageTag, spec.ImageTag)
	spec.ToolsImageRepository = firstNonEmpty(req.ToolsImageRepository, spec.ToolsImageRepository, defaultToolsRepository)
	spec.ToolsImageTag = firstNonEmpty(req.ToolsImageTag, spec.ToolsImageTag, defaultToolsTag)
	// firstNonEmpty's third fallback backfills instances created before
	// this field existed, same reasoning as ToolsImageRepository/Tag
	// above -- their stored spec has "" (not "deliberately copy"), and
	// without a fallback that would stay empty forever.
	spec.ToolsDeliveryMode = firstNonEmpty(req.ToolsDeliveryMode, spec.ToolsDeliveryMode, "copy")
	if req.ToolboxEnabled != nil {
		spec.ToolboxDisabled = !*req.ToolboxEnabled
	}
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
	if req.OpencodeConfigJSON != nil {
		spec.OpencodeConfigJSON = *req.OpencodeConfigJSON
	}
	spec.LLMBaseURL = firstNonEmpty(req.LLMBaseURL, spec.LLMBaseURL)
	if req.LLMModels != nil {
		spec.LLMModels = req.LLMModels
	}
	spec.IngressHost = firstNonEmpty(req.IngressHost, spec.IngressHost)
	if req.CodeServerEnabled != nil {
		spec.CodeServerEnabled = *req.CodeServerEnabled
	}
	spec.CodeServerHost = firstNonEmpty(req.CodeServerHost, spec.CodeServerHost)
	if req.BrowserEnabled != nil {
		spec.BrowserEnabled = *req.BrowserEnabled
	}
	spec.BrowserHost = firstNonEmpty(req.BrowserHost, spec.BrowserHost)
	if req.OpencodeTerminalEnabled != nil {
		spec.OpencodeTerminalEnabled = *req.OpencodeTerminalEnabled
	}
	spec.OpencodeTerminalHost = firstNonEmpty(req.OpencodeTerminalHost, spec.OpencodeTerminalHost)
	if req.BuildkitEnabled != nil {
		spec.BuildkitEnabled = *req.BuildkitEnabled
	}
	if req.RegistryEnabled != nil {
		spec.RegistryEnabled = *req.RegistryEnabled
	}
	if req.K8sSandboxNamespace != "" && req.K8sSandboxNamespace != spec.sandboxNamespace() {
		return nil, fmt.Errorf("k8sSandboxNamespace can't be chosen -- it's always %q for this instance; omit it", spec.sandboxNamespace())
	}
	// Only the intent is merged here. The sandbox namespace and its admin
	// RoleBinding are created or removed further down, after every
	// validation has passed (issue #126): a rejected update must not leave
	// cluster objects that the unsaved spec doesn't know about.
	var sandbox sandboxChange
	if req.K8sSandboxEnabled != nil {
		switch {
		case *req.K8sSandboxEnabled && spec.K8sSandboxEnabled:
			// Idempotent re-apply, not skipped -- this is how a
			// fleet-wide quota change in Settings actually reaches an
			// already-enabled sandbox.
			sandbox = sandboxReapply
		case *req.K8sSandboxEnabled && !spec.K8sSandboxEnabled:
			sandbox = sandboxEnable
			spec.K8sSandboxEnabled = true
			spec.K8sSandboxNamespace = spec.sandboxNamespace()
		case !*req.K8sSandboxEnabled && spec.K8sSandboxEnabled:
			sandbox = sandboxDisable
			spec.K8sSandboxEnabled = false
			spec.K8sSandboxNamespace = ""
		}
	}
	if req.K8sAwarenessEnabled != nil {
		spec.K8sAwarenessEnabled = *req.K8sAwarenessEnabled
	}
	if err := p.applyUpdateDefaultHosts(ctx, existing, &spec); err != nil {
		return nil, err
	}
	spec.ResourceRequestsCPU = firstNonEmpty(req.ResourceRequestsCPU, spec.ResourceRequestsCPU)
	spec.ResourceRequestsMemory = firstNonEmpty(req.ResourceRequestsMemory, spec.ResourceRequestsMemory)
	spec.ResourceLimitsMemory = firstNonEmpty(req.ResourceLimitsMemory, spec.ResourceLimitsMemory)
	if req.SSHCredentialName != nil {
		spec.SSHCredentialName = *req.SSHCredentialName
	}
	if req.EnvCredentialNames != nil {
		spec.EnvCredentialNames = req.EnvCredentialNames
	}
	if req.DockerConfigCredentialNames != nil {
		spec.DockerConfigCredentialNames = req.DockerConfigCredentialNames
	}
	if req.CustomSkills != nil {
		spec.CustomSkills = req.CustomSkills
	}
	spec.AppliedCustomSkills = customSkillContentHashes(resolvedSkills)
	spec.UpdatedAt = time.Now()

	// One pass over every registered capability's validation rule --
	// same helper Create uses, run once here after all the per-field
	// merges above instead of inline inside the opencodeTerminal merge
	// specifically.
	if err := validateCapabilities(spec, spec.AgentType); err != nil {
		return nil, err
	}

	// Always re-applied, not just when the references above actually
	// changed this call: this is also how an instance picks up a
	// credential's value being rotated in the library since it last
	// attached it (see applyCredentials's doc comment).
	if err := p.applyCredentials(ctx, spec); err != nil {
		return nil, err
	}

	serverPassword, err := p.resolvePassword(ctx, req.ServerPassword, func(ctx context.Context, _ string) (string, bool) {
		return p.existingServerPassword(ctx, spec)
	}, spec.Namespace)
	if err != nil {
		return nil, err
	}
	codeServerPassword, err := p.resolvePassword(ctx, req.CodeServerPassword, p.existingCodeServerPassword, spec.Namespace)
	if err != nil {
		return nil, err
	}
	browserPassword, err := p.resolvePassword(ctx, req.BrowserPassword, p.existingBrowserPassword, spec.Namespace)
	if err != nil {
		return nil, err
	}

	// First cluster side effect of an Update that changes the sandbox:
	// everything above only reads (issue #126). Enabling grants the agent
	// admin in the sandbox, so if any later step fails -- the record that
	// would own the sandbox is then never saved -- the deferred rollback
	// puts the sandbox back the way it was. The guard is a plain bool set
	// right before the success return, not a check of err, so no `:=`
	// below can shadow it (see AGENTS.md).
	var sandboxSettings K8sSandboxSettings
	if sandbox != sandboxNone {
		if sandboxSettings, err = p.agentSettings.GetK8sSandboxSettings(ctx); err != nil {
			return nil, fmt.Errorf("resolving k8s-sandbox settings: %w", err)
		}
	}
	updateSucceeded := false
	switch sandbox {
	case sandboxReapply:
		if err := p.ensureK8sSandbox(ctx, spec, sandboxSettings, false); err != nil {
			return nil, err
		}
	case sandboxEnable:
		prior, err := p.sandboxStateBefore(ctx, spec)
		if err != nil {
			return nil, err
		}
		defer func() {
			if !updateSucceeded {
				p.rollbackSandboxEnable(ctx, spec, prior)
			}
		}()
		if err := p.ensureK8sSandbox(ctx, spec, sandboxSettings, true); err != nil {
			return nil, err
		}
	}

	// Re-applied every time, not just when something actually changed --
	// cheap and idempotent, and it's how a BuildkitEnabled flip (namespace
	// PSS level) or a ProvisionerConfig change (a AgentHive redeploy
	// with new quota defaults) actually takes effect on an existing
	// instance.
	if err := p.ensureNamespace(ctx, spec, capabilitiesRequirePrivilegedNamespace(spec)); err != nil {
		return nil, fmt.Errorf("updating namespace: %w", err)
	}
	if err := p.ensureQuota(ctx, spec.Namespace); err != nil {
		return nil, err
	}
	if err := p.ensureNetworkPolicies(ctx, spec.Namespace, spec.workloadName()); err != nil {
		return nil, err
	}

	values, err := p.buildValues(ctx, spec, serverPassword, codeServerPassword, browserPassword, resolvedSkills)
	if err != nil {
		return nil, err
	}
	if _, err := p.helm.InstallOrUpgrade(ctx, spec.Namespace, spec.releaseName(), values); err != nil {
		return nil, fmt.Errorf("upgrading agenthive-instance release: %w", err)
	}

	// Wait for the StatefulSet controller to process the new generation
	// so computeRestartState sees the updated updateRevision. Without
	// this, the save response can miss the pending state when the
	// controller is slow (issue #56, step 3).
	p.waitForStatefulSetGeneration(ctx, spec)

	// A pod that never came up on the old template won't be replaced by
	// the OnDelete StatefulSet on its own -- the save is likely its fix
	// (issue #37, see stuckpod.go).
	replaced := p.replaceStuckAgentPods(ctx, spec)

	// Disabling only revokes access once the release no longer renders
	// the sandbox. If this fails, or the save below does, the record still
	// says enabled, and the next update re-applies or retries it -- the
	// sandbox is never left unowned.
	if sandbox == sandboxDisable {
		if err := p.teardownK8sSandbox(ctx, spec.sandboxNamespace(), sandboxSettings.AutoDeleteNamespace); err != nil {
			return nil, err
		}
	}

	if err := p.store.Save(ctx, spec); err != nil {
		return nil, fmt.Errorf("saving instance record: %w", err)
	}
	updateSucceeded = true
	inst := p.toInstance(ctx, spec)
	inst.ReplacedStuckPods = replaced
	return inst, nil
}

// sandboxChange is what an Update does to the k8s sandbox. It's decided
// while merging the request, and applied only after validation (#126).
type sandboxChange int

const (
	sandboxNone    sandboxChange = iota
	sandboxReapply               // stays on: refresh labels, quota, RoleBinding
	sandboxEnable                // off → on
	sandboxDisable               // on → off
)

// sandboxPrior is the state of an instance's sandbox namespace before an
// Update enabled it, so a failed Update can restore exactly that.
type sandboxPrior int

const (
	// sandboxAbsent: no namespace (or one still terminating, which
	// ensureK8sSandbox waits out and then recreates) -- rollback deletes it.
	sandboxAbsent sandboxPrior = iota
	// sandboxKept: this instance's own namespace, kept after an earlier
	// disable with auto-delete off. It may hold the agent's workloads, so
	// rollback only revokes the RoleBinding again.
	sandboxKept
	// sandboxForeign: a namespace this instance doesn't own.
	// ensureK8sSandbox refuses it, and rollback must not touch it.
	sandboxForeign
)

func (p *Provisioner) sandboxStateBefore(ctx context.Context, spec StoredSpec) (sandboxPrior, error) {
	ns, err := p.k8s.CoreV1().Namespaces().Get(ctx, spec.sandboxNamespace(), metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		return sandboxAbsent, nil
	case err != nil:
		return 0, fmt.Errorf("checking for existing sandbox namespace: %w", err)
	case ns.Labels[instanceIDLabel] != spec.ID:
		return sandboxForeign, nil
	case ns.Status.Phase == "Terminating":
		return sandboxAbsent, nil
	default:
		return sandboxKept, nil
	}
}

// rollbackSandboxEnable undoes ensureK8sSandbox after an Update that
// enabled the sandbox failed. Best-effort: a failure is logged, since the
// Update already returns its own error.
func (p *Provisioner) rollbackSandboxEnable(ctx context.Context, spec StoredSpec, prior sandboxPrior) {
	if prior == sandboxForeign {
		return
	}
	rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
	defer cancel()
	if err := p.teardownK8sSandbox(rbCtx, spec.sandboxNamespace(), prior == sandboxAbsent); err != nil {
		log.Printf("Update %q (%s): failed to roll back the k8s sandbox it enabled: %v", spec.Name, spec.sandboxNamespace(), err)
	}
}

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
func (p *Provisioner) Delete(ctx context.Context, name string) error {
	spec, err := p.store.Get(ctx, name)
	if apierrors.IsNotFound(err) {
		return ErrNotFound
	} else if err != nil {
		return fmt.Errorf("loading instance: %w", err)
	}
	if err := p.teardownInstance(ctx, *spec, spec.Provisioning); err != nil {
		return err
	}
	if err := p.store.Delete(ctx, name); err != nil {
		return fmt.Errorf("removing instance record: %w", err)
	}
	return nil
}

func (p *Provisioner) Get(ctx context.Context, name string) (*Instance, error) {
	spec, err := p.store.Get(ctx, name)
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	library, err := p.customSkillLibrary(ctx)
	if err != nil {
		log.Printf("warning: could not load custom skill library for %s: %v", name, err)
	}
	return p.toInstanceWithLibrary(ctx, *spec, library), nil
}

func (p *Provisioner) List(ctx context.Context) ([]*Instance, error) {
	specs, err := p.store.List(ctx)
	if err != nil {
		return nil, err
	}
	library, err := p.customSkillLibrary(ctx)
	if err != nil {
		log.Printf("warning: could not load custom skill library for instance list: %v", err)
	}
	out := make([]*Instance, 0, len(specs))
	for _, spec := range specs {
		out = append(out, p.toInstanceWithLibrary(ctx, spec, library))
	}
	return out, nil
}

func (p *Provisioner) toInstance(ctx context.Context, spec StoredSpec) *Instance {
	library, err := p.customSkillLibrary(ctx)
	if err != nil {
		library = nil
	}
	return p.toInstanceWithLibrary(ctx, spec, library)
}

func (p *Provisioner) toInstanceWithLibrary(ctx context.Context, spec StoredSpec, library map[string]string) *Instance {
	phase, msg := computeStatus(ctx, p.k8s, spec)
	inst := &Instance{Spec: spec, Phase: phase, Message: msg}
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
	inst.TerminalEnabled = agentProfiles[spec.AgentType].TerminalAlwaysOn || spec.OpencodeTerminalEnabled
	inst.ToolboxEnabled = !spec.ToolboxDisabled
	inst.CloneTargets = planClone(spec.cloneRepos(), spec.CloneIntoSubdir)
	inst.TaskStatus = spec.TaskStatus
	inst.TaskOutput = spec.TaskOutput
	inst.TaskCompletedAt = spec.TaskCompletedAt
	inst.RestartState = p.computeRestartState(ctx, spec)
	inst.SkillsOutdated = computeSkillsOutdated(spec, library)
	if agentProfiles[spec.AgentType].SupportsOpencodeConfig {
		// Can only fail on invalid stored JSON, which Create/Update now
		// reject up front; an empty effective file is the safe fallback.
		inst.OpencodeConfigEffective, _ = buildOpencodeConfigJSON(spec)
	}
	return inst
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
			return nil, fmt.Errorf("custom skill %q does not exist", name)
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
		if library[name] != spec.AppliedCustomSkills[name] {
			outdated = append(outdated, name)
		}
	}
	return outdated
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

// buildValues produces the Helm values map for one install/upgrade. Only
// fields with a meaningful override are set -- everything else falls back
// to charts/agenthive-instance/values.yaml's own defaults, which Helm merges
// underneath whatever's returned here.
func (p *Provisioner) buildValues(ctx context.Context, spec StoredSpec, serverPassword, codeServerPassword, browserPassword string, resolvedCustomSkills map[string]string) (map[string]interface{}, error) {
	harness, err := p.agentSettings.GetHarnessCapabilityImages(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving harness capability images: %w", err)
	}
	capResources, err := p.agentSettings.GetHarnessCapabilityResources(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving harness capability resources: %w", err)
	}
	runtimeImage, err := p.agentSettings.GetRuntimeImage(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving agent-runtime image: %w", err)
	}

	// opencode.json / LLM gateway provider generation is opencode-specific --
	// see agents.go's SupportsOpencodeConfig. Claude Code's only
	// configured input today is whatever env credential supplies
	// ANTHROPIC_API_KEY; skip the whole mechanism for agent types that
	// don't support it rather than mount a ConfigMap nothing reads.
	var opencodeConfigJSON string
	if agentProfiles[spec.AgentType].SupportsOpencodeConfig {
		var err error
		opencodeConfigJSON, err = buildOpencodeConfigJSON(spec)
		if err != nil {
			return nil, fmt.Errorf("building opencode.json: %w", err)
		}
	}
	// Codex's own, separate generated-config mechanism -- see
	// AgentProfile.SupportsCodexConfig's doc comment for why this isn't
	// the same code path as opencodeConfigJSON above.
	var codexConfigTOML string
	if agentProfiles[spec.AgentType].SupportsCodexConfig {
		var err error
		codexConfigTOML, err = buildCodexConfigTOML(spec)
		if err != nil {
			return nil, fmt.Errorf("building codex config.toml: %w", err)
		}
	}

	values := map[string]interface{}{
		"agentType": string(spec.AgentType),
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
		"mode": firstNonEmpty(spec.Mode, "persistent"),
		"image": map[string]interface{}{
			"repository": spec.ImageRepository,
			"tag":        spec.ImageTag,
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
		"toolsDeliveryMode": firstNonEmpty(spec.ToolsDeliveryMode, "copy"),
		"serverPassword":    serverPassword,
		"storageClassName":  spec.StorageClassName,
		"runtimeClassName":  spec.RuntimeClassName,
		"persistence": map[string]interface{}{
			"config":    map[string]interface{}{"size": spec.StorageConfigSize},
			"data":      map[string]interface{}{"size": spec.StorageDataSize},
			"workspace": map[string]interface{}{"size": spec.StorageWorkspaceSize},
		},
		"resources": map[string]interface{}{
			"requests": map[string]interface{}{
				"cpu":    spec.ResourceRequestsCPU,
				"memory": spec.ResourceRequestsMemory,
			},
			"limits": map[string]interface{}{
				"memory": spec.ResourceLimitsMemory,
			},
		},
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

	if opencodeConfigJSON != "" {
		values["opencodeConfig"] = map[string]interface{}{
			"enabled": true,
			"content": opencodeConfigJSON,
		}
	}

	if codexConfigTOML != "" {
		values["codexConfig"] = map[string]interface{}{
			"enabled": true,
			"content": codexConfigTOML,
		}
	}

	if spec.Mode == "task" {
		values["task"] = map[string]interface{}{
			"instructions": spec.TaskInstructions,
			"jobName":      spec.taskJobName(),
		}
	}

	if spec.SSHCredentialName != "" {
		values["sshSecretName"] = sshSecretName(spec.releaseName())
	}
	if len(spec.EnvCredentialNames) > 0 {
		values["envSecretName"] = envSecretName(spec.releaseName())
	}
	if len(spec.DockerConfigCredentialNames) > 0 {
		values["dockerConfigSecretName"] = dockerConfigSecretName(spec.releaseName())
	}

	// One fleet-wide routing choice (Settings -> Routing, issue #19) for
	// every exposed host, main UI and capabilities alike -- see
	// routeValues.apply, which also always overrides the chart's own
	// `ingress.enabled: true` default explicitly, in both directions.
	routing, err := p.RoutingSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving routing settings: %w", err)
	}
	routes := newRouteValues(routing)
	routes.apply(values, "ingress", "httpRoute", spec.IngressHost, true)

	// Each registered capability contributes its own chart-values entries
	// (and, for the three that ship a SKILL.md, its own `skills.<name>`
	// toggle+content -- no point mounting instructions for a daemon/
	// service that isn't there) -- see capabilities.go. Adding a sixth
	// capability means adding one entry to capabilityRegistry, not
	// another hand-written block here.
	skillContent, err := p.agentSettings.GetHarnessSkills(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving harness skills: %w", err)
	}
	capCtx := capabilityContext{spec: spec, codeServerPassword: codeServerPassword, browserPassword: browserPassword, routes: routes, harness: harness, resources: capResources}
	skills := map[string]interface{}{}
	for _, cap := range capabilityRegistry {
		cap.ApplyValues(capCtx, values)
		if _, ok := cap.(SkillProvider); ok {
			skills[cap.Name()] = map[string]interface{}{
				"enabled": cap.Enabled(spec),
				"content": skillContent[cap.Name()].Content,
			}
		}
	}
	// Managed-config skills (issue #67): tell the agent its own config
	// file is a read-only mount and where it's edited instead. Set
	// explicitly either way so the chart default never decides.
	skills[opencodeConfigSkill] = map[string]interface{}{
		"enabled": opencodeConfigJSON != "",
		"content": skillContent[opencodeConfigSkill].Content,
	}
	skills[codexConfigSkill] = map[string]interface{}{
		"enabled": codexConfigTOML != "",
		"content": skillContent[codexConfigSkill].Content,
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

	// Browser only (issue #35): Strict keeps containerd 2.2+ from
	// resolving jlesage/chromium's symlinked /etc/group, which otherwise
	// fails the whole pod -- see supplementalGroupsPolicyStrictSupported.
	// Left unset everywhere else so instances without the browser keep
	// their image-derived supplementary groups exactly as before.
	if spec.BrowserEnabled {
		strict, err := p.supplementalGroupsPolicyStrictSupported(ctx)
		if err != nil {
			log.Printf("buildValues %s: checking node supplementalGroupsPolicy support (leaving it unset): %v", spec.Name, err)
		}
		if strict {
			values["supplementalGroupsPolicy"] = "Strict"
		}
	}

	return values, nil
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
