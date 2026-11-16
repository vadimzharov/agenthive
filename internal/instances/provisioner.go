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
var ErrPartiallyProvisioned = fmt.Errorf("a previous create for this name failed partway through and left a Helm release behind -- delete this instance first, then retry")

// rollbackTimeout bounds the namespace Delete and teardownK8sSandbox calls
// in Create's rollback defers. helm.Uninstall ignores its ctx (it calls
// uninstall.Run(name) with no context), so rbCtx only bounds the Kubernetes
// API calls, not the Helm side. Must be long enough for namespace deletion
// and sandbox teardown to complete on a loaded cluster — a rollback that
// times out is the very orphan we are fixing.
const rollbackTimeout = 2 * time.Minute

// Create provisions a brand new instance end to end: validates the name,
// creates its namespace with quotas/network policies, writes any ssh/env
// Secrets, installs the Helm release, and persists the (secret-free) desired
// spec to the Store. Each step is individually idempotent, but Create
// itself is not resumable: a failure partway through leaves a partially
// provisioned namespace behind with no Store record for it (so a retry
// with the same name doesn't 409 against ErrAlreadyExists) -- but Helm's
// own release history still remembers the failed attempt. A naive retry
// would otherwise sail past that: InstallOrUpgrade's own
// driver.ErrReleaseNotFound check sees history and falls through to its
// *upgrade* branch, which never re-runs a pre-install hook (e.g.
// cloneRepo's one-time clone Job) -- silently "succeeding" while skipping
// whatever that hook was supposed to do. The HasReleaseHistory check below
// catches that case explicitly and refuses instead, rather than let it
// happen quietly. Confirmed this exact failure mode against a real
// cluster before adding the check.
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
		if req.IngressHost != "" {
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
	if err := requireToolsImage(firstNonEmpty(req.ToolsImageRepository, defaultToolsRepository), firstNonEmpty(req.ToolsImageTag, defaultToolsTag)); err != nil {
		return nil, err
	}
	defaultResourceRequestsCPU, defaultResourceRequestsMemory, defaultResourceLimitsMemory, err := p.agentSettings.GetResourceDefaults(ctx, agentType)
	if err != nil {
		return nil, fmt.Errorf("resolving default resources for agentType %q: %w", agentType, err)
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
	if k8sSandboxEnabled {
		if err := validateK8sSandboxNamespace(req.K8sSandboxNamespace, req.Name); err != nil {
			return nil, err
		}
		// Checked (and, on success, fully set up) before anything else
		// in this instance's own namespace is touched -- a conflict here
		// should fail Create cleanly, not leave a half-provisioned
		// instance namespace behind just because its sandbox namespace
		// happened to collide with something.
		// Named settingsErr, deliberately not err: this is a plain
		// (non-if-scoped) ":=" statement, so an "err" here would shadow
		// Create's own named return for the rest of this block -- including
		// inside the defer below, which closes over whatever "err"
		// identifier is lexically in scope at the point it's defined, not
		// necessarily the named return. That exact shadowing is what made
		// this rollback a no-op since it was added: the defer silently
		// closed over this block-local variable (always nil by the time
		// the defer runs, since a non-nil value here returns immediately
		// above) instead of Create's real error, so a later failure
		// (confirmed against this exact bug, repeatedly) never actually
		// triggered the rollback the comment below describes -- it just
		// looked like it should have.
		quota, settingsErr := p.agentSettings.GetK8sSandboxSettings(ctx)
		if settingsErr != nil {
			return nil, fmt.Errorf("resolving k8s-sandbox settings: %w", settingsErr)
		}
		if err := p.ensureK8sSandbox(ctx, req.Name, req.K8sSandboxNamespace, quota, true); err != nil {
			return nil, err
		}
		// Rolled back if anything from here on fails -- without this, a
		// later failure (bad clone URL, quota conflict, anything in the
		// rest of Create) leaves this sandbox namespace behind with no
		// instance and no Store record to ever notice it again (Delete's
		// own sandbox teardown is keyed off a Store record, which Create
		// hasn't written yet at this point). Confirmed the hard way: a
		// failed Create (clone job failure) orphaned "<name>-sandbox",
		// which then blocked every retry of the same instance name with
		// "a namespace with that name already exists".
		defer func() {
			if err != nil {
				rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
				defer cancel()
				if cleanupErr := p.teardownK8sSandbox(rbCtx, req.K8sSandboxNamespace, true); cleanupErr != nil {
					log.Printf("Create %q: failed to roll back sandbox namespace %q after error: %v", req.Name, req.K8sSandboxNamespace, cleanupErr)
				}
			}
		}()
	}

	spec := StoredSpec{
		Name:                        req.Name,
		AgentType:                   agentType,
		WorkloadName:                agentWorkloadName(agentType, firstAgentIndex),
		RuntimeClassName:            req.RuntimeClassName,
		ImageRepository:             firstNonEmpty(req.ImageRepository, defaultRepository),
		ImageTag:                    firstNonEmpty(req.ImageTag, defaultTag),
		ToolsImageRepository:        firstNonEmpty(req.ToolsImageRepository, defaultToolsRepository),
		ToolsImageTag:               firstNonEmpty(req.ToolsImageTag, defaultToolsTag),
		ToolsDeliveryMode:           toolsDeliveryMode,
		StorageConfigSize:           firstNonEmpty(req.StorageConfigSize, p.cfg.DefaultStorageConfigSize),
		StorageDataSize:             firstNonEmpty(req.StorageDataSize, p.cfg.DefaultStorageDataSize),
		StorageWorkspaceSize:        firstNonEmpty(req.StorageWorkspaceSize, p.cfg.DefaultStorageWorkspaceSize),
		StorageClassName:            storageClassName,
		OpencodeConfigJSON:          req.OpencodeConfigJSON,
		LiteLLMBaseURL:              req.LiteLLMBaseURL,
		LiteLLMModels:               req.LiteLLMModels,
		LiteLLMSetDefault:           req.LiteLLMSetDefault != nil && *req.LiteLLMSetDefault,
		IngressHost:                 req.IngressHost,
		CodeServerEnabled:           req.CodeServerEnabled != nil && *req.CodeServerEnabled,
		CodeServerHost:              req.CodeServerHost,
		BrowserEnabled:              req.BrowserEnabled != nil && *req.BrowserEnabled,
		BrowserHost:                 req.BrowserHost,
		OpencodeTerminalEnabled:     req.OpencodeTerminalEnabled != nil && *req.OpencodeTerminalEnabled,
		OpencodeTerminalHost:        req.OpencodeTerminalHost,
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
		CreatedAt:                   time.Now(),
	}
	if mode == "task" {
		spec.TaskInstructions = req.TaskInstructions
		spec.TaskStatus = "Running"
	}
	if k8sSandboxEnabled {
		spec.K8sSandboxNamespace = req.K8sSandboxNamespace
	}

	// Moved here (was an inline req-based check before spec existed): one
	// pass over every registered capability instead of a check hand-
	// written per capability -- today still just the one real rule
	// (opencodeTerminal + Claude), but adding a second doesn't mean
	// touching this call site again. Safe to run this late -- nothing
	// between request-parsing and spec construction above depends on
	// this failing first.
	if err := validateCapabilities(spec, agentType); err != nil {
		return nil, err
	}

	if err := p.ensureNamespace(ctx, req.Name, capabilitiesRequirePrivilegedNamespace(spec)); err != nil {
		return nil, fmt.Errorf("creating namespace: %w", err)
	}
	// Rolled back if anything from here on fails -- the same reasoning,
	// and in fact the same bug, as the k8s-sandbox rollback above: a
	// clone-job failure during InstallOrUpgrade (or any later step) used
	// to leave this namespace behind with no Store record to ever notice
	// it again (Create never reaches store.Save), which blocks every
	// retry of the same name on checkNameAvailable's own HasReleaseHistory
	// check -- confirmed in practice, twice, requiring manual `helm
	// uninstall` + `kubectl delete namespace` before a retry could even
	// start. Uninstall first, then delete the namespace: Helm 3 keeps a
	// release's own tracking Secret inside its target namespace (this
	// same one), so the namespace delete alone would sweep that away too,
	// but Uninstall also runs any chart-defined pre-delete hook that a
	// bare namespace delete wouldn't. Both are best-effort (logged, not
	// returned) -- Uninstall legitimately errors when Helm never got far
	// enough to install anything yet, which is not itself a problem.
	defer func() {
		if err == nil {
			return
		}
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		if uninstallErr := p.helm.Uninstall(rbCtx, req.Name, req.Name); uninstallErr != nil {
			log.Printf("Create %q: failed to roll back Helm release after error: %v", req.Name, uninstallErr)
		}
		if nsErr := p.k8s.CoreV1().Namespaces().Delete(rbCtx, req.Name, metav1.DeleteOptions{}); nsErr != nil && !apierrors.IsNotFound(nsErr) {
			log.Printf("Create %q: failed to roll back namespace %q after error: %v", req.Name, req.Name, nsErr)
		}
	}()
	if err := p.ensureQuota(ctx, req.Name); err != nil {
		return nil, err
	}
	if err := p.ensureNetworkPolicies(ctx, req.Name, spec.workloadName()); err != nil {
		return nil, err
	}

	if err := p.applyCredentials(ctx, req.Name, spec); err != nil {
		return nil, err
	}

	// Must run before buildValues/InstallOrUpgrade below: restoreConfig
	// creates and fully populates the standalone `<name>-config` PVC the
	// chart's own restoreConfig.enabled branch (statefulset.yaml) just
	// references by name -- see values.yaml's restoreConfig comment for
	// why this can't be a Helm-templated/hook resource the way cloneRepo's
	// workspace PVC is. Covered by the namespace/Helm rollback defer
	// above like everything else in this function: a failure here still
	// tears the whole namespace (and this PVC with it) back down.
	if req.RestoreConfigFrom != "" {
		spec.RestoredConfigFrom = req.RestoreConfigFrom
		if err := p.restoreConfig(ctx, req.Name, agentType, req.RestoreConfigFrom, spec.StorageClassName, spec.StorageConfigSize, spec.ToolsImageRepository, spec.ToolsImageTag); err != nil {
			return nil, fmt.Errorf("restoring saved config %q: %w", req.RestoreConfigFrom, err)
		}
	}

	serverPassword, err := firstNonEmptyOrRandom(req.ServerPassword)
	if err != nil {
		return nil, err
	}
	codeServerPassword, err := firstNonEmptyOrRandom(req.CodeServerPassword)
	if err != nil {
		return nil, err
	}
	browserPassword, err := firstNonEmptyOrRandom(req.BrowserPassword)
	if err != nil {
		return nil, err
	}

	values, err := p.buildValues(ctx, spec, serverPassword, codeServerPassword, browserPassword, resolvedSkills)
	if err != nil {
		return nil, err
	}
	if _, err := p.helm.InstallOrUpgrade(ctx, req.Name, req.Name, values); err != nil {
		return nil, fmt.Errorf("installing opencode-instance release: %w", err)
	}

	spec.UpdatedAt = spec.CreatedAt
	if err := p.store.Save(ctx, spec); err != nil {
		return nil, fmt.Errorf("saving instance record (release was installed, but AgentHive won't know about it until you retry): %w", err)
	}

	return p.toInstance(ctx, spec), nil
}

// checkNameAvailable is Create's own first three checks (name shape,
// duplicate instance, a stale Helm release left behind by an earlier
// failed Create), factored out so CheckCreateAvailable below can run
// exactly the same checks without duplicating them.
func (p *Provisioner) checkNameAvailable(ctx context.Context, name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}

	if _, err := p.store.Get(ctx, name); err == nil {
		return ErrAlreadyExists
	} else if !apierrors.IsNotFound(err) {
		return fmt.Errorf("checking for existing instance: %w", err)
	}

	if hasHistory, err := p.helm.HasReleaseHistory(ctx, name, name); err != nil {
		return fmt.Errorf("checking for a stale release: %w", err)
	} else if hasHistory {
		return ErrPartiallyProvisioned
	}

	return nil
}

// CheckCreateAvailable runs only Create's read-only, side-effect-free
// pre-flight checks -- name shape, a duplicate instance, a stale Helm
// release, and (if a k8s sandbox is requested) whether its namespace
// already exists -- without performing any of Create's mutating steps
// (no namespace/quota/secret/Helm-release is touched). It exists so the
// create-instance dialog can surface a fast rejection (a name already
// taken, or a sandbox namespace orphaned by an earlier failed Create --
// see the rollback comment on Create's own k8sSandbox branch for how that
// happens) while the dialog is still open and the admin's typed fields
// are still intact, instead of only finding out ~10-15s later once the
// backgrounded real Create fails and the dialog has already closed.
//
// This is a convenience, not a replacement for Create's own authoritative
// checks -- it re-validates the identical conditions right before each
// matching mutation, so a name taken between this call and the real one
// (same check-then-act race any such pre-flight has) still fails there,
// just later than the admin would like.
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

	toolsRepository, toolsTag, err := p.agentSettings.GetToolsImage(ctx)
	if err != nil {
		return fmt.Errorf("resolving default tools image: %w", err)
	}
	if err := requireToolsImage(firstNonEmpty(req.ToolsImageRepository, toolsRepository), firstNonEmpty(req.ToolsImageTag, toolsTag)); err != nil {
		return err
	}
	if len(req.CustomSkills) > 0 {
		if _, err := p.resolveCustomSkills(ctx, req.CustomSkills); err != nil {
			return err
		}
	}

	if req.K8sSandboxEnabled != nil && *req.K8sSandboxEnabled {
		if err := validateK8sSandboxNamespace(req.K8sSandboxNamespace, req.Name); err != nil {
			return err
		}
		exists, err := p.sandboxNamespaceExists(ctx, req.K8sSandboxNamespace)
		if err != nil {
			return err
		}
		if exists {
			return ErrSandboxNamespaceExists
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
	if err := requireToolsImage(spec.ToolsImageRepository, spec.ToolsImageTag); err != nil {
		return nil, err
	}
	// firstNonEmpty's third fallback backfills instances created before
	// this field existed, same reasoning as ToolsImageRepository/Tag
	// above -- their stored spec has "" (not "deliberately copy"), and
	// without a fallback that would stay empty forever.
	spec.ToolsDeliveryMode = firstNonEmpty(req.ToolsDeliveryMode, spec.ToolsDeliveryMode, "copy")
	spec.StorageConfigSize = firstNonEmpty(req.StorageConfigSize, spec.StorageConfigSize)
	spec.StorageDataSize = firstNonEmpty(req.StorageDataSize, spec.StorageDataSize)
	spec.StorageWorkspaceSize = firstNonEmpty(req.StorageWorkspaceSize, spec.StorageWorkspaceSize)
	if req.OpencodeConfigJSON != nil {
		spec.OpencodeConfigJSON = *req.OpencodeConfigJSON
	}
	spec.LiteLLMBaseURL = firstNonEmpty(req.LiteLLMBaseURL, spec.LiteLLMBaseURL)
	if req.LiteLLMModels != nil {
		spec.LiteLLMModels = req.LiteLLMModels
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
	if req.K8sSandboxEnabled != nil {
		switch {
		case *req.K8sSandboxEnabled && spec.K8sSandboxEnabled:
			// Already enabled -- the namespace itself is create-only;
			// see StoredSpec.K8sSandboxNamespace's doc comment on why
			// renaming isn't handled in place.
			if req.K8sSandboxNamespace != "" && req.K8sSandboxNamespace != spec.K8sSandboxNamespace {
				return nil, fmt.Errorf("k8sSandboxNamespace can't be changed while enabled (currently %q) -- disable it first, then re-enable with the new name", spec.K8sSandboxNamespace)
			}
			// Idempotent re-apply, not skipped -- this is how a
			// fleet-wide quota change in Settings actually reaches an
			// already-enabled sandbox.
			quota, err := p.agentSettings.GetK8sSandboxSettings(ctx)
			if err != nil {
				return nil, fmt.Errorf("resolving k8s-sandbox settings: %w", err)
			}
			if err := p.ensureK8sSandbox(ctx, name, spec.K8sSandboxNamespace, quota, false); err != nil {
				return nil, err
			}
		case *req.K8sSandboxEnabled && !spec.K8sSandboxEnabled:
			if err := validateK8sSandboxNamespace(req.K8sSandboxNamespace, name); err != nil {
				return nil, err
			}
			quota, err := p.agentSettings.GetK8sSandboxSettings(ctx)
			if err != nil {
				return nil, fmt.Errorf("resolving k8s-sandbox settings: %w", err)
			}
			if err := p.ensureK8sSandbox(ctx, name, req.K8sSandboxNamespace, quota, true); err != nil {
				return nil, err
			}
			spec.K8sSandboxEnabled = true
			spec.K8sSandboxNamespace = req.K8sSandboxNamespace
		case !*req.K8sSandboxEnabled && spec.K8sSandboxEnabled:
			settings, err := p.agentSettings.GetK8sSandboxSettings(ctx)
			if err != nil {
				return nil, fmt.Errorf("resolving k8s-sandbox settings: %w", err)
			}
			if err := p.teardownK8sSandbox(ctx, spec.K8sSandboxNamespace, settings.AutoDeleteNamespace); err != nil {
				return nil, err
			}
			spec.K8sSandboxEnabled = false
			spec.K8sSandboxNamespace = ""
		}
	}
	if req.K8sAwarenessEnabled != nil {
		spec.K8sAwarenessEnabled = *req.K8sAwarenessEnabled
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
	if err := p.applyCredentials(ctx, name, spec); err != nil {
		return nil, err
	}

	serverPassword, err := p.resolvePassword(ctx, req.ServerPassword, func(ctx context.Context, _ string) (string, bool) {
		return p.existingServerPassword(ctx, spec)
	}, name)
	if err != nil {
		return nil, err
	}
	codeServerPassword, err := p.resolvePassword(ctx, req.CodeServerPassword, p.existingCodeServerPassword, name)
	if err != nil {
		return nil, err
	}
	browserPassword, err := p.resolvePassword(ctx, req.BrowserPassword, p.existingBrowserPassword, name)
	if err != nil {
		return nil, err
	}

	// Re-applied every time, not just when something actually changed --
	// cheap and idempotent, and it's how a BuildkitEnabled flip (namespace
	// PSS level) or a ProvisionerConfig change (a AgentHive redeploy
	// with new quota defaults) actually takes effect on an existing
	// instance.
	if err := p.ensureNamespace(ctx, name, capabilitiesRequirePrivilegedNamespace(spec)); err != nil {
		return nil, fmt.Errorf("updating namespace: %w", err)
	}
	if err := p.ensureQuota(ctx, name); err != nil {
		return nil, err
	}
	if err := p.ensureNetworkPolicies(ctx, name, spec.workloadName()); err != nil {
		return nil, err
	}

	values, err := p.buildValues(ctx, spec, serverPassword, codeServerPassword, browserPassword, resolvedSkills)
	if err != nil {
		return nil, err
	}
	if _, err := p.helm.InstallOrUpgrade(ctx, name, name, values); err != nil {
		return nil, fmt.Errorf("upgrading opencode-instance release: %w", err)
	}

	// Wait for the StatefulSet controller to process the new generation
	// so computeRestartState sees the updated updateRevision. Without
	// this, the save response can miss the pending state when the
	// controller is slow (issue #56, step 3).
	p.waitForStatefulSetGeneration(ctx, name, spec)

	if err := p.store.Save(ctx, spec); err != nil {
		return nil, fmt.Errorf("saving instance record: %w", err)
	}
	return p.toInstance(ctx, spec), nil
}

// Delete uninstalls the Helm release and deletes the whole namespace --
// which takes every Secret/ConfigMap/PVC in it down too. PVC deletion
// typically also deletes the underlying volume (most StorageClasses default
// to reclaimPolicy: Delete), so this is NOT recoverable: the opencode
// session history, auth.json, and workspace repos for this instance are
// gone. The API handler is expected to make the caller confirm that
// explicitly -- this method does not ask twice.
//
// Checks the namespace directly, not just the Store: a Create that failed
// partway through (see ErrPartiallyProvisioned) leaves a namespace behind
// with no Store record for it at all -- checking the Store alone would
// 404 on exactly the instance an admin most needs to be able to delete to
// recover. Only ErrNotFound if genuinely neither exists.
func (p *Provisioner) Delete(ctx context.Context, name string) error {
	spec, storeErr := p.store.Get(ctx, name)
	_, nsErr := p.k8s.CoreV1().Namespaces().Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(storeErr) && apierrors.IsNotFound(nsErr) {
		return ErrNotFound
	}

	if err := p.helm.Uninstall(ctx, name, name); err != nil {
		return fmt.Errorf("uninstalling release: %w", err)
	}
	if err := p.k8s.CoreV1().Namespaces().Delete(ctx, name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("deleting namespace: %w", err)
	}
	// spec is nil if storeErr was NotFound (a partially-provisioned
	// instance with no Store record -- see this func's own doc comment)
	// -- nothing to tear down in that case, since a k8s sandbox is only
	// ever granted after Create has already written the Store record.
	if spec != nil && spec.K8sSandboxEnabled {
		settings, err := p.agentSettings.GetK8sSandboxSettings(ctx)
		if err != nil {
			return fmt.Errorf("resolving k8s-sandbox settings: %w", err)
		}
		if err := p.teardownK8sSandbox(ctx, spec.K8sSandboxNamespace, settings.AutoDeleteNamespace); err != nil {
			return err
		}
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

	// opencode.json / LiteLLM provider generation is opencode-specific --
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
		// through a generated config file. Same spec.LiteLLMBaseURL/
		// LiteLLMModels either way -- see those fields' own doc comment
		// for how a value gets here (typed by hand, or copied from a
		// Settings-panel LiteLLMEndpoint by the create-instance form).
		"litellm": map[string]interface{}{
			"enabled": spec.LiteLLMBaseURL != "",
			"baseUrl": spec.LiteLLMBaseURL,
			"model":   firstOrEmpty(spec.LiteLLMModels),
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
		values["sshSecretName"] = sshSecretName(spec.Name)
	}
	if len(spec.EnvCredentialNames) > 0 {
		values["envSecretName"] = envSecretName(spec.Name)
	}
	if len(spec.DockerConfigCredentialNames) > 0 {
		values["dockerConfigSecretName"] = dockerConfigSecretName(spec.Name)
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
// pick Claude's ANTHROPIC_MODEL out of LiteLLMModels, which is otherwise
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
func (p *Provisioner) waitForStatefulSetGeneration(ctx context.Context, ns string, spec StoredSpec) {
	if spec.Mode == "task" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		sts, err := p.k8s.AppsV1().StatefulSets(ns).Get(ctx, spec.workloadName(), metav1.GetOptions{})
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
