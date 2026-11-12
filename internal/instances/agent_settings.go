package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// agentSettingsConfigMapName is a single ConfigMap in AgentHive's own
// namespace holding small admin-customized fleet-wide settings -- "the
// cluster is the database" again, same pattern as Store and
// credentials.Manager, just small enough not to need its own
// one-ConfigMap-per-item scheme. Per-agent-type keys are
// "<agentType>.repository" / "<agentType>.tag"; other settings (e.g.
// storageClassName below) get their own flat key. Plain strings, not
// JSON, since that's all there is to store per entry.
const agentSettingsConfigMapName = "agent-settings"

// storageClassNameKey is the flat key storing the fleet-wide default
// StorageClass -- applied to every PVC (config/data/workspace,
// code-server, buildkitd cache) of every instance, across all agent
// types. Empty means "use the cluster's own default StorageClass",
// i.e. don't set storageClassName on the PVC at all.
const storageClassNameKey = "global.storageClassName"

// AgentImageDefault is one agent type's EFFECTIVE default image -- an
// admin override if one's been saved, otherwise agentProfiles' own
// hardcoded fallback. This is what both the create-instance form (to
// auto-fill the image fields when you pick an agent type) and the
// Settings panel (to show what's currently in effect, not just raw
// overrides) actually want; neither has to know or care whether a given
// value came from an override or the hardcoded default.
type AgentImageDefault struct {
	AgentType   AgentType `json:"agentType"`
	DisplayName string    `json:"displayName"`
	Repository  string    `json:"repository"`
	Tag         string    `json:"tag"`
}

// AgentSettingsStore persists the overrides. Get/GetAll always return a
// usable value (falling back to agentProfiles) -- callers never need a
// separate "is there an override" branch.
type AgentSettingsStore struct {
	client    kubernetes.Interface
	namespace string
}

func NewAgentSettingsStore(client kubernetes.Interface, namespace string) *AgentSettingsStore {
	return &AgentSettingsStore{client: client, namespace: namespace}
}

func (s *AgentSettingsStore) rawOverrides(ctx context.Context) (map[string]string, error) {
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	return cm.Data, nil
}

// Get returns agentType's effective default image -- an override if
// saved, else agentProfiles' hardcoded default. Used by Provisioner.Create
// so a saved override actually takes effect on every new instance of that
// type, not just in what the UI displays.
func (s *AgentSettingsStore) Get(ctx context.Context, agentType AgentType) (repository, tag string, err error) {
	profile := agentProfiles[agentType]
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return "", "", err
	}
	repository = profile.DefaultImageRepository
	tag = profile.DefaultImageTag
	if v, ok := data[string(agentType)+".repository"]; ok && v != "" {
		repository = v
	}
	if v, ok := data[string(agentType)+".tag"]; ok && v != "" {
		tag = v
	}
	return repository, tag, nil
}

// GetAll returns every known agent type's effective default, in
// AllAgentTypes' stable order -- what the Settings panel and the
// create-form's agent-select auto-fill both fetch in one call.
func (s *AgentSettingsStore) GetAll(ctx context.Context) ([]AgentImageDefault, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]AgentImageDefault, 0, len(agentProfiles))
	for _, t := range AllAgentTypes() {
		profile := agentProfiles[t]
		repository, tag := profile.DefaultImageRepository, profile.DefaultImageTag
		if v, ok := data[string(t)+".repository"]; ok && v != "" {
			repository = v
		}
		if v, ok := data[string(t)+".tag"]; ok && v != "" {
			tag = v
		}
		out = append(out, AgentImageDefault{
			AgentType:   t,
			DisplayName: profile.DisplayName,
			Repository:  repository,
			Tag:         tag,
		})
	}
	return out, nil
}

// Set saves (or, with both fields empty, clears) one agent type's
// override. Validates agentType against the real registry -- this is the
// one write path into the ConfigMap, so that's the only place that check
// needs to happen.
func (s *AgentSettingsStore) Set(ctx context.Context, agentType AgentType, repository, tag string) error {
	if _, ok := agentProfiles[agentType]; !ok {
		return fmt.Errorf("unknown agentType %q", agentType)
	}

	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		cm = &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      agentSettingsConfigMapName,
				Namespace: s.namespace,
				Labels:    map[string]string{managedByLabel: managedByValue},
			},
			Data: map[string]string{},
		}
		cm.Data[string(agentType)+".repository"] = repository
		cm.Data[string(agentType)+".tag"] = tag
		_, err = s.client.CoreV1().ConfigMaps(s.namespace).Create(ctx, cm, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	if cm.Data == nil {
		cm.Data = map[string]string{}
	}
	cm.Data[string(agentType)+".repository"] = repository
	cm.Data[string(agentType)+".tag"] = tag
	_, err = s.client.CoreV1().ConfigMaps(s.namespace).Update(ctx, cm, metav1.UpdateOptions{})
	return err
}

// GetStorageClassName returns the fleet-wide StorageClass override, or ""
// if none is saved (meaning: use the cluster's own default StorageClass).
// Used by Provisioner.buildValues on every Create/Update so a saved
// override actually takes effect on every instance's PVCs, not just in
// what Settings displays.
func (s *AgentSettingsStore) GetStorageClassName(ctx context.Context) (string, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return "", err
	}
	return data[storageClassNameKey], nil
}

// SetStorageClassName saves (or, with name == "", clears) the fleet-wide
// StorageClass override.
func (s *AgentSettingsStore) SetStorageClassName(ctx context.Context, name string) error {
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		cm = &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      agentSettingsConfigMapName,
				Namespace: s.namespace,
				Labels:    map[string]string{managedByLabel: managedByValue},
			},
			Data: map[string]string{storageClassNameKey: name},
		}
		_, err = s.client.CoreV1().ConfigMaps(s.namespace).Create(ctx, cm, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	if cm.Data == nil {
		cm.Data = map[string]string{}
	}
	cm.Data[storageClassNameKey] = name
	_, err = s.client.CoreV1().ConfigMaps(s.namespace).Update(ctx, cm, metav1.UpdateOptions{})
	return err
}

// domainKey is the flat key storing the fleet-wide default domain used to
// suggest an Ingress/HTTPRoute hostname for a brand-new instance (see
// GetDomain's doc comment) -- empty means no suggestion, the create form
// leaves ingressHost/opencodeTerminalHost blank for the admin to fill in
// by hand, same as before this setting existed.
const domainKey = "global.domain"

// GetDomain returns the fleet-wide default domain, or "" if none is
// saved. Unlike GetStorageClassName/GetToolsImage, this is never read by
// Provisioner -- it has no effect on what actually gets deployed, only on
// what the create-instance form suggests before the admin even submits
// anything. The submitted ingressHost/opencodeTerminalHost (whether
// accepted as suggested or overwritten) are StoredSpec's actual source of
// truth from Create onward.
func (s *AgentSettingsStore) GetDomain(ctx context.Context) (string, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return "", err
	}
	return data[domainKey], nil
}

// SetDomain saves (or, with domain == "", clears) the fleet-wide default
// domain.
func (s *AgentSettingsStore) SetDomain(ctx context.Context, domain string) error {
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		cm = &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      agentSettingsConfigMapName,
				Namespace: s.namespace,
				Labels:    map[string]string{managedByLabel: managedByValue},
			},
			Data: map[string]string{domainKey: domain},
		}
		_, err = s.client.CoreV1().ConfigMaps(s.namespace).Create(ctx, cm, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	if cm.Data == nil {
		cm.Data = map[string]string{}
	}
	cm.Data[domainKey] = domain
	_, err = s.client.CoreV1().ConfigMaps(s.namespace).Update(ctx, cm, metav1.UpdateOptions{})
	return err
}

// toolsImageRepositoryKey/toolsImageTagKey hold the fleet-wide
// "agent-tools" image (see agents/agent-tools/Dockerfile) -- a shared
// toolbox copied into every agent pod by an init container
// (templates/statefulset.yaml's agent-tools-copy) regardless of agent
// type, unlike the per-agentType image above. Flat global keys, same
// reasoning as storageClassNameKey: there's exactly one of these fleet-wide,
// not one per agent type.
const toolsImageRepositoryKey = "global.toolsImage.repository"
const toolsImageTagKey = "global.toolsImage.tag"

// Hardcoded fallback when no admin override is saved.
const defaultToolsImageRepository = "harbor.apps.vadimtx.com/default-registry/agent-tools"
const defaultToolsImageTag = "v0.1.2"

// ToolsImageDefault is the effective fleet-wide agent-tools image --
// mirrors AgentImageDefault's "override if saved, else hardcoded default"
// shape, just without a per-agentType dimension.
type ToolsImageDefault struct {
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
}

// GetToolsImage returns the effective fleet-wide agent-tools image. Used
// by Provisioner.Create so a saved override actually takes effect on every
// new instance, not just in what Settings displays.
func (s *AgentSettingsStore) GetToolsImage(ctx context.Context) (repository, tag string, err error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return "", "", err
	}
	repository, tag = defaultToolsImageRepository, defaultToolsImageTag
	if v, ok := data[toolsImageRepositoryKey]; ok && v != "" {
		repository = v
	}
	if v, ok := data[toolsImageTagKey]; ok && v != "" {
		tag = v
	}
	return repository, tag, nil
}

// SetToolsImage saves (or, with both fields empty, clears) the fleet-wide
// agent-tools image override.
func (s *AgentSettingsStore) SetToolsImage(ctx context.Context, repository, tag string) error {
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		cm = &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      agentSettingsConfigMapName,
				Namespace: s.namespace,
				Labels:    map[string]string{managedByLabel: managedByValue},
			},
			Data: map[string]string{toolsImageRepositoryKey: repository, toolsImageTagKey: tag},
		}
		_, err = s.client.CoreV1().ConfigMaps(s.namespace).Create(ctx, cm, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	if cm.Data == nil {
		cm.Data = map[string]string{}
	}
	cm.Data[toolsImageRepositoryKey] = repository
	cm.Data[toolsImageTagKey] = tag
	_, err = s.client.CoreV1().ConfigMaps(s.namespace).Update(ctx, cm, metav1.UpdateOptions{})
	return err
}

// StorageClassOption is one StorageClass available on the cluster, for the
// Settings panel's dropdown -- IsDefault flags the one the cluster itself
// would pick when a PVC omits storageClassName, so the UI can label it
// instead of just listing bare names.
type StorageClassOption struct {
	Name      string `json:"name"`
	IsDefault bool   `json:"isDefault"`
}

// defaultStorageClassAnnotation is how Kubernetes itself marks the
// cluster-default StorageClass (kubectl get sc also reads this).
const defaultStorageClassAnnotation = "storageclass.kubernetes.io/is-default-class"

// ListStorageClasses returns every StorageClass on the cluster, sorted by
// name, for the Settings panel's dropdown. A cluster-scoped resource --
// not namespaced, unlike everything else this store manages.
func (s *AgentSettingsStore) ListStorageClasses(ctx context.Context) ([]StorageClassOption, error) {
	list, err := s.client.StorageV1().StorageClasses().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	out := make([]StorageClassOption, 0, len(list.Items))
	for _, sc := range list.Items {
		out = append(out, StorageClassOption{
			Name:      sc.Name,
			IsDefault: sc.Annotations[defaultStorageClassAnnotation] == "true",
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// RuntimeClassOption is one RuntimeClass available on the cluster, for the
// create/edit-instance form's dropdown (see StoredSpec.RuntimeClassName).
// Handler is the actual runtime binary it maps to (e.g. "runsc" for
// gVisor, "kata-qemu" for Kata) -- shown alongside Name since the two
// aren't always the same string, and it's useful context for an admin
// picking one.
type RuntimeClassOption struct {
	Name    string `json:"name"`
	Handler string `json:"handler"`
}

// ListRuntimeClasses returns every RuntimeClass on the cluster, sorted by
// name. A cluster-scoped resource, like StorageClasses above. Unlike
// StorageClassName, there's no fleet-wide default to also report here --
// RuntimeClassName is purely a per-instance, opt-in choice (see the
// create/edit-instance form), not a Settings-panel override.
func (s *AgentSettingsStore) ListRuntimeClasses(ctx context.Context) ([]RuntimeClassOption, error) {
	list, err := s.client.NodeV1().RuntimeClasses().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	out := make([]RuntimeClassOption, 0, len(list.Items))
	for _, rc := range list.Items {
		out = append(out, RuntimeClassOption{Name: rc.Name, Handler: rc.Handler})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// K8sSandboxSettings is the fleet-wide configuration for every instance's
// optional k8s-sandbox namespace -- see namespace.go's ensureK8sSandbox.
// There's only ever one of these (unlike per-agent-type image defaults):
// every sandbox namespace gets the same quota ceiling and the same
// auto-delete behavior.
type K8sSandboxSettings struct {
	QuotaMaxPods         string `json:"quotaMaxPods"`
	QuotaCPURequests     string `json:"quotaCpuRequests"`
	QuotaMemoryRequests  string `json:"quotaMemoryRequests"`
	QuotaMemoryLimits    string `json:"quotaMemoryLimits"`
	QuotaStorageRequests string `json:"quotaStorageRequests"`
	QuotaMaxPVCs         string `json:"quotaMaxPvcs"`
	// AutoDeleteNamespace: when true (the default), deleting an instance
	// that has a k8s sandbox enabled also deletes the sandbox namespace
	// itself, and everything the agent deployed into it. When false, the
	// namespace is left for the admin to deal with -- only the
	// RoleBinding granting access to it is removed.
	AutoDeleteNamespace bool `json:"autoDeleteNamespace"`
}

// defaultK8sSandboxSettings -- generous enough for a handful of test
// Deployments/Services, tight enough that a forgotten sandbox namespace
// can't quietly consume a whole shared cluster. Same shape/spirit as
// ProvisionerConfig's own instance-namespace quota defaults (config.go),
// independently overridable since this is a different namespace with a
// different purpose.
var defaultK8sSandboxSettings = K8sSandboxSettings{
	QuotaMaxPods:         "10",
	QuotaCPURequests:     "4",
	QuotaMemoryRequests:  "8Gi",
	QuotaMemoryLimits:    "16Gi",
	QuotaStorageRequests: "50Gi",
	QuotaMaxPVCs:         "10",
	AutoDeleteNamespace:  true,
}

const (
	k8sSandboxQuotaMaxPodsKey         = "k8sSandbox.quota.maxPods"
	k8sSandboxQuotaCPURequestsKey     = "k8sSandbox.quota.cpuRequests"
	k8sSandboxQuotaMemoryRequestsKey  = "k8sSandbox.quota.memoryRequests"
	k8sSandboxQuotaMemoryLimitsKey    = "k8sSandbox.quota.memoryLimits"
	k8sSandboxQuotaStorageRequestsKey = "k8sSandbox.quota.storageRequests"
	k8sSandboxQuotaMaxPVCsKey         = "k8sSandbox.quota.maxPvcs"
	k8sSandboxAutoDeleteNamespaceKey  = "k8sSandbox.autoDeleteNamespace"
)

// GetK8sSandboxSettings returns the fleet-wide k8s-sandbox configuration,
// falling back to defaultK8sSandboxSettings field by field for anything
// never saved -- callers never need a separate "is there an override"
// branch, same as GetAll/GetStorageClassName.
func (s *AgentSettingsStore) GetK8sSandboxSettings(ctx context.Context) (K8sSandboxSettings, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return K8sSandboxSettings{}, err
	}
	out := defaultK8sSandboxSettings
	if v, ok := data[k8sSandboxQuotaMaxPodsKey]; ok && v != "" {
		out.QuotaMaxPods = v
	}
	if v, ok := data[k8sSandboxQuotaCPURequestsKey]; ok && v != "" {
		out.QuotaCPURequests = v
	}
	if v, ok := data[k8sSandboxQuotaMemoryRequestsKey]; ok && v != "" {
		out.QuotaMemoryRequests = v
	}
	if v, ok := data[k8sSandboxQuotaMemoryLimitsKey]; ok && v != "" {
		out.QuotaMemoryLimits = v
	}
	if v, ok := data[k8sSandboxQuotaStorageRequestsKey]; ok && v != "" {
		out.QuotaStorageRequests = v
	}
	if v, ok := data[k8sSandboxQuotaMaxPVCsKey]; ok && v != "" {
		out.QuotaMaxPVCs = v
	}
	if v, ok := data[k8sSandboxAutoDeleteNamespaceKey]; ok && v != "" {
		out.AutoDeleteNamespace = v == "true"
	}
	return out, nil
}

// SetK8sSandboxSettings saves the fleet-wide k8s-sandbox configuration in
// one call -- the Settings panel always sends back every field, same
// pattern as SetAgentDefaults.
func (s *AgentSettingsStore) SetK8sSandboxSettings(ctx context.Context, settings K8sSandboxSettings) error {
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	create := apierrors.IsNotFound(err)
	if err != nil && !create {
		return err
	}
	if create {
		cm = &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      agentSettingsConfigMapName,
				Namespace: s.namespace,
				Labels:    map[string]string{managedByLabel: managedByValue},
			},
			Data: map[string]string{},
		}
	}
	if cm.Data == nil {
		cm.Data = map[string]string{}
	}
	cm.Data[k8sSandboxQuotaMaxPodsKey] = settings.QuotaMaxPods
	cm.Data[k8sSandboxQuotaCPURequestsKey] = settings.QuotaCPURequests
	cm.Data[k8sSandboxQuotaMemoryRequestsKey] = settings.QuotaMemoryRequests
	cm.Data[k8sSandboxQuotaMemoryLimitsKey] = settings.QuotaMemoryLimits
	cm.Data[k8sSandboxQuotaStorageRequestsKey] = settings.QuotaStorageRequests
	cm.Data[k8sSandboxQuotaMaxPVCsKey] = settings.QuotaMaxPVCs
	cm.Data[k8sSandboxAutoDeleteNamespaceKey] = strconv.FormatBool(settings.AutoDeleteNamespace)
	if create {
		_, err = s.client.CoreV1().ConfigMaps(s.namespace).Create(ctx, cm, metav1.CreateOptions{})
	} else {
		_, err = s.client.CoreV1().ConfigMaps(s.namespace).Update(ctx, cm, metav1.UpdateOptions{})
	}
	return err
}

// LiteLLMEndpoint is one platform-level LLM gateway (LiteLLM, or any
// OpenAI-/Anthropic-API-compatible proxy) an admin has pre-configured,
// selectable in the create/edit-instance form instead of typing a Base
// URL and model list by hand each time. Name is purely a UI label for
// the selector -- unlike instance/sandbox names, it's never used as a
// Kubernetes object name, so it carries none of ValidateName's DNS-1123
// constraints.
//
// Selecting one in the UI just auto-fills StoredSpec's existing
// LiteLLMBaseURL/LiteLLMModels fields (same convention as the Image
// fields auto-filling from GetAll's agent defaults) -- there is
// deliberately no separate "which endpoint is this instance using" field
// stored on the instance itself, since once copied, those two fields are
// the complete, agent-type-agnostic truth: buildOpencodeConfigJSON reads
// them for opencode, buildValues' litellm values block reads them for
// Claude's ANTHROPIC_BASE_URL/ANTHROPIC_MODEL. An admin editing or
// deleting a saved endpoint afterward never retroactively changes an
// instance that already copied its values.
type LiteLLMEndpoint struct {
	Name    string   `json:"name"`
	BaseURL string   `json:"baseUrl"`
	Models  []string `json:"models"`
}

// litellmEndpointsKey stores the whole configured list as one
// JSON-encoded array, unlike every other key in this ConfigMap (one flat
// scalar per setting) -- this is genuinely list-shaped, admin-managed
// data (arbitrary add/remove/edit), not a handful of independent
// scalars, so a single JSON blob is the natural fit, same idea as
// credentials.Manager's meta.json.
const litellmEndpointsKey = "litellm.endpoints"

// GetLiteLLMEndpoints returns every configured endpoint, in the order
// the admin saved them (never re-sorted -- that order is itself part of
// what the admin chose for the selector), or an empty slice if none are
// configured.
func (s *AgentSettingsStore) GetLiteLLMEndpoints(ctx context.Context) ([]LiteLLMEndpoint, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return nil, err
	}
	raw, ok := data[litellmEndpointsKey]
	if !ok || raw == "" {
		return []LiteLLMEndpoint{}, nil
	}
	var endpoints []LiteLLMEndpoint
	if err := json.Unmarshal([]byte(raw), &endpoints); err != nil {
		return nil, fmt.Errorf("decoding saved litellm endpoints: %w", err)
	}
	return endpoints, nil
}

// SetLiteLLMEndpoints replaces the entire configured set in one call --
// the Settings panel always sends back the complete list it's showing
// (any add/edit/remove already happened client-side), same full-replace
// convention as SetK8sSandboxSettings, just for a list instead of a
// struct.
func (s *AgentSettingsStore) SetLiteLLMEndpoints(ctx context.Context, endpoints []LiteLLMEndpoint) error {
	seen := map[string]bool{}
	for i, e := range endpoints {
		name := strings.TrimSpace(e.Name)
		if name == "" {
			return fmt.Errorf("endpoint %d: name is required", i+1)
		}
		if strings.TrimSpace(e.BaseURL) == "" {
			return fmt.Errorf("endpoint %q: base URL is required", name)
		}
		if seen[name] {
			return fmt.Errorf("duplicate endpoint name %q", name)
		}
		seen[name] = true
	}

	raw, err := json.Marshal(endpoints)
	if err != nil {
		return fmt.Errorf("encoding litellm endpoints: %w", err)
	}

	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	create := apierrors.IsNotFound(err)
	if err != nil && !create {
		return err
	}
	if create {
		cm = &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      agentSettingsConfigMapName,
				Namespace: s.namespace,
				Labels:    map[string]string{managedByLabel: managedByValue},
			},
			Data: map[string]string{},
		}
	}
	if cm.Data == nil {
		cm.Data = map[string]string{}
	}
	cm.Data[litellmEndpointsKey] = string(raw)
	if create {
		_, err = s.client.CoreV1().ConfigMaps(s.namespace).Create(ctx, cm, metav1.CreateOptions{})
	} else {
		_, err = s.client.CoreV1().ConfigMaps(s.namespace).Update(ctx, cm, metav1.UpdateOptions{})
	}
	return err
}
