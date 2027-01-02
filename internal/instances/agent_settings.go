package instances

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
	k8syaml "sigs.k8s.io/yaml"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/charts"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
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

// settingsUpdatedAnnotation is the annotation on agent-settings ConfigMap
// that tracks which settings key was last updated by whom and when (issue #223).
// Value is JSON: {"<key>":{"by":"<actor>","at":"<RFC3339>"}}
const settingsUpdatedAnnotation = "agenthive.io/settings-updated"

const networkPolicySettingKey = "global.networkPolicy"

// NetworkPolicySetting is the live fleet-wide instance ingress policy.
type NetworkPolicySetting struct {
	Mode        string              `json:"mode"`
	IngressFrom []NetworkPolicyPeer `json:"ingressFrom"`
	// AgentEgress controls outbound policy generation independently of ingress.
	// Missing values retain the historical open behavior.
	AgentEgress string `json:"agentEgress,omitempty"`
	// EgressProxyMode controls proxy use by newly created and restarted agents.
	// Empty values from older saved settings mean off.
	EgressProxyMode string `json:"egressProxyMode,omitempty"`
}

// EffectiveEgressProxy applies fleet policy to an optional owner preference.
func EgressProxyModeOrOff(mode string) string {
	if mode == "" {
		return "off"
	}
	return mode
}

func EffectiveEgressProxy(mode string, requested *bool) bool {
	switch EgressProxyModeOrOff(mode) {
	case "required":
		return true
	case "off":
		return false
	case "default":
		return requested == nil || *requested
	default: // optional and legacy empty settings
		return requested != nil && *requested
	}
}

func (p *Provisioner) effectiveEgressProxy(ctx context.Context, spec StoredSpec) (bool, error) {
	setting, _, err := p.NetworkPolicySettings(ctx)
	if err != nil {
		return false, err
	}
	return EffectiveEgressProxy(setting.EgressProxyMode, spec.EgressProxy), nil
}

func (p *Provisioner) currentEgressProxyMode(ctx context.Context) (string, error) {
	if setting := p.networkPolicySetting.Load(); setting != nil {
		return EgressProxyModeOrOff(setting.EgressProxyMode), nil
	}
	setting, _, err := p.NetworkPolicySettings(ctx)
	if err != nil {
		return "", err
	}
	return EgressProxyModeOrOff(setting.EgressProxyMode), nil
}

func validateEgressProxyPreference(mode string, requested *bool) error {
	mode = EgressProxyModeOrOff(mode)
	if requested == nil {
		return nil
	}
	if mode == "off" && *requested {
		return EgressProxyPreferenceError{Message: "egressProxy cannot be enabled while the fleet egress proxy mode is off"}
	}
	if mode == "required" && !*requested {
		return EgressProxyPreferenceError{Message: "egressProxy cannot be disabled while the fleet egress proxy mode is required"}
	}
	return nil
}

type EgressProxyPreferenceError struct{ Message string }

func (e EgressProxyPreferenceError) Error() string { return e.Message }

type EgressProxyNotInstalledError struct{}

func (EgressProxyNotInstalledError) Error() string {
	return "egress proxy must be installed before enabling egressProxyMode"
}

func (s *AgentSettingsStore) GetNetworkPolicySetting(ctx context.Context) (*NetworkPolicySetting, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return nil, err
	}
	if raw := data[networkPolicySettingKey]; raw != "" {
		var setting NetworkPolicySetting
		if err := json.Unmarshal([]byte(raw), &setting); err != nil {
			return nil, fmt.Errorf("decoding network policy setting: %w", err)
		}
		if setting.AgentEgress == "" {
			setting.AgentEgress = "open"
		}
		if setting.EgressProxyMode == "" {
			setting.EgressProxyMode = "off"
		}
		return &setting, nil
	}
	return nil, nil
}

func (s *AgentSettingsStore) SetNetworkPolicySetting(ctx context.Context, setting NetworkPolicySetting) error {
	raw, err := json.Marshal(setting)
	if err != nil {
		return err
	}
	return s.setJSONKey(ctx, networkPolicySettingKey, string(raw))
}

// storageClassNameKey is the flat key storing the fleet-wide default
// StorageClass -- applied to every PVC (config/data/workspace,
// code-server, buildkitd cache) of every instance, across all agent
// types. Empty means "use the cluster's own default StorageClass",
// i.e. don't set storageClassName on the PVC at all.
const storageClassNameKey = "global.storageClassName"

const (
	storageConfigSizeKey             = "global.storageConfigSize"
	storageDataSizeKey               = "global.storageDataSize"
	storageWorkspaceSizeKey          = "global.storageWorkspaceSize"
	storageTemporaryWorkspaceSizeKey = "global.temporaryWorkspaceSize"
	storageHomeSizeKey               = "global.storageHomeSize"
)

// StorageDefaults are the effective fleet defaults for newly created PVCs.
type StorageDefaults struct {
	StorageConfigSize      string `json:"storageConfigSize"`
	StorageDataSize        string `json:"storageDataSize"`
	StorageWorkspaceSize   string `json:"storageWorkspaceSize"`
	TemporaryWorkspaceSize string `json:"temporaryWorkspaceSize"`
	StorageHomeSize        string `json:"storageHomeSize"`
}

var defaultStorageDefaults = StorageDefaults{StorageConfigSize: "10Gi", StorageDataSize: "40Gi", StorageWorkspaceSize: "40Gi", TemporaryWorkspaceSize: "10Gi", StorageHomeSize: "10Gi"}

func (s *AgentSettingsStore) GetStorageDefaults(ctx context.Context) (StorageDefaults, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return StorageDefaults{}, err
	}
	out := defaultStorageDefaults
	if data[storageConfigSizeKey] != "" {
		out.StorageConfigSize = data[storageConfigSizeKey]
	}
	if data[storageDataSizeKey] != "" {
		out.StorageDataSize = data[storageDataSizeKey]
	}
	if data[storageWorkspaceSizeKey] != "" {
		out.StorageWorkspaceSize = data[storageWorkspaceSizeKey]
	}
	if data[storageTemporaryWorkspaceSizeKey] != "" {
		out.TemporaryWorkspaceSize = data[storageTemporaryWorkspaceSizeKey]
	}
	if data[storageHomeSizeKey] != "" {
		out.StorageHomeSize = data[storageHomeSizeKey]
	}
	return out, nil
}

func (s *AgentSettingsStore) SetStorageDefaults(ctx context.Context, value StorageDefaults) error {
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		data[storageConfigSizeKey] = value.StorageConfigSize
		data[storageDataSizeKey] = value.StorageDataSize
		data[storageWorkspaceSizeKey] = value.StorageWorkspaceSize
		data[storageTemporaryWorkspaceSizeKey] = value.TemporaryWorkspaceSize
		if value.StorageHomeSize == "" {
			delete(data, storageHomeSizeKey)
		} else {
			data[storageHomeSizeKey] = value.StorageHomeSize
		}
	})
}

// AgentImageDefault is one agent type's EFFECTIVE default image -- an
// admin override if one's been saved, otherwise built-in seed's own
// default. This is what both the create-instance form (to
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
// usable value (falling back to built-in seed values) -- callers never need a
// separate "is there an override" branch.
type AgentSettingsStore struct {
	client      kubernetes.Interface
	namespace   string
	definitions client.Client

	// defaultToolsRepository/defaultToolsTag seed the Harness catalog the
	// first time it's read with nothing saved -- see SetDefaultToolsImage.
	defaultToolsRepository string
	defaultToolsTag        string

	// defaultRuntimeRepository/defaultRuntimeTag are the chart's
	// instanceDefaults.runtimeImage -- see SetDefaultRuntimeImage.
	defaultRuntimeRepository string
	defaultRuntimeTag        string
	defaultAgentResources    string
}

// SetDefinitionClient makes seeded, validated definitions the default source
// for built-in agent images and resource requests.
func (s *AgentSettingsStore) SetDefinitionClient(c client.Client) { s.definitions = c }

func (s *AgentSettingsStore) SetDefaultAgentResourcesJSON(raw string) {
	s.defaultAgentResources = strings.TrimSpace(raw)
}

// SeedAgentDefinitionResources applies chart values once; after the key
// exists, the live ConfigMap is the authoritative source.
func (s *AgentSettingsStore) SeedAgentDefinitionResources(ctx context.Context) error {
	if s.defaultAgentResources == "" {
		return nil
	}
	seed := map[string]AgentDefinitionResources{}
	if err := json.Unmarshal([]byte(s.defaultAgentResources), &seed); err != nil {
		return fmt.Errorf("decoding chart agent resource defaults: %w", err)
	}
	for id, value := range seed {
		for name, q := range map[string]string{"requestsCpu": value.RequestsCPU, "requestsMemory": value.RequestsMemory, "limitsCpu": value.LimitsCPU, "limitsMemory": value.LimitsMemory} {
			if q != "" {
				if parsed, err := resource.ParseQuantity(q); err != nil {
					return fmt.Errorf("chart agent resource default %s.%s: %w", id, name, err)
				} else if parsed.Sign() <= 0 {
					return fmt.Errorf("chart agent resource default %s.%s must be positive", id, name)
				}
			}
		}
		if s.definitions != nil {
			var d v1alpha1.AgentDefinition
			if err := s.definitions.Get(ctx, types.NamespacedName{Namespace: s.namespace, Name: id}, &d); apierrors.IsNotFound(err) {
				log.Printf("agent resource defaults: retaining chart seed for unknown definition %q", id)
			} else if err != nil {
				return err
			}
		}
	}
	return s.updateConfigMapDataWithError(ctx, func(data map[string]string) error {
		if data[agentDefinitionSettingsKey] != "" {
			return nil
		}
		all := map[string]AgentDefinitionSettings{}
		for id, resources := range seed {
			all[id] = AgentDefinitionSettings{Resources: resources}
		}
		raw, err := json.Marshal(all)
		if err != nil {
			return err
		}
		data[agentDefinitionSettingsKey] = string(raw)
		return nil
	})
}

func (s *AgentSettingsStore) definitionDefaults(ctx context.Context, t AgentType) (image, tag, cpu, memory, limit string, display string) {
	d, ok := agentseeds.CanonicalSeed(string(t))
	if s.definitions != nil {
		var live v1alpha1.AgentDefinition
		if err := s.definitions.Get(ctx, types.NamespacedName{Namespace: s.namespace, Name: string(t)}, &live); err == nil {
			c := apiMeta.FindStatusCondition(live.Status.Conditions, "Valid")
			if c != nil && c.Status == metav1.ConditionTrue {
				d, ok = &live, true
			}
		}
	}
	if !ok {
		return
	}
	installImage := d.Spec.Install.Image
	if d.Spec.Install.NPM != nil {
		installImage = d.Spec.Install.BaseImage
	}
	if installImage != "" {
		parts := strings.SplitN(installImage, ":", 2)
		image = parts[0]
		if len(parts) == 2 {
			tag = parts[1]
		}
	}
	cpu, memory, limit = defaultAgentRequestsCPU, defaultAgentRequestsMemory, defaultAgentLimitsMemory
	if q := d.Spec.Resources.Requests[corev1.ResourceCPU]; !q.IsZero() {
		cpu = q.String()
	}
	if q := d.Spec.Resources.Requests[corev1.ResourceMemory]; !q.IsZero() {
		memory = q.String()
	}
	if q := d.Spec.Resources.Limits[corev1.ResourceMemory]; !q.IsZero() {
		limit = q.String()
	}
	display = d.Spec.DisplayName
	return
}

func NewAgentSettingsStore(client kubernetes.Interface, namespace string) *AgentSettingsStore {
	return &AgentSettingsStore{client: client, namespace: namespace}
}

// Namespace returns the namespace AgentHive's settings ConfigMap lives in.
func (s *AgentSettingsStore) Namespace() string {
	return s.namespace
}

// SetDefaultToolsImage sets the operator-supplied agent-tools image (the
// agenthive chart's instanceDefaults.toolsImage, passed in as env vars --
// see cmd/agenthive) that seeds an empty Harness catalog. There is no
// built-in default: with neither this nor a saved catalog entry, Create
// refuses with a "no agent-tools image configured" error.
func (s *AgentSettingsStore) SetDefaultToolsImage(repository, tag string) {
	s.defaultToolsRepository = strings.TrimSpace(repository)
	s.defaultToolsTag = strings.TrimSpace(tag)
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
// saved, else built-in seed default. Used by Provisioner.Create
// so a saved override actually takes effect on every new instance of that
// type, not just in what the UI displays.
func (s *AgentSettingsStore) Get(ctx context.Context, agentType AgentType) (repository, tag string, err error) {
	repository, tag, _, _, _, _ = s.definitionDefaults(ctx, agentType)
	if s.definitions == nil {
		data, err := s.rawOverrides(ctx)
		if err != nil {
			return "", "", err
		}
		if data[string(agentType)+".repository"] != "" {
			repository = data[string(agentType)+".repository"]
		}
		if data[string(agentType)+".tag"] != "" {
			tag = data[string(agentType)+".tag"]
		}
	}
	return repository, tag, nil
}

// settingAgentTypes returns the legacy agent list before definitions are
// available, and the current built-in seed list once definition-backed
// settings are active.
func (s *AgentSettingsStore) settingAgentTypes() []AgentType {
	if s.definitions == nil {
		return AllAgentTypes()
	}
	seeds := agentseeds.Seeds()
	types := make([]AgentType, 0, len(seeds))
	for _, seed := range seeds {
		types = append(types, AgentType(seed.ID))
	}
	return types
}

// GetAll returns every built-in definition's effective default in seed order
// once definitions are available, or the legacy agent list before then.
func (s *AgentSettingsStore) GetAll(ctx context.Context) ([]AgentImageDefault, error) {
	types := s.settingAgentTypes()
	out := make([]AgentImageDefault, 0, len(types))
	var legacy map[string]string
	if s.definitions == nil {
		var err error
		legacy, err = s.rawOverrides(ctx)
		if err != nil {
			return nil, err
		}
	}
	for _, t := range types {
		repository, tag, _, _, _, display := s.definitionDefaults(ctx, t)
		if legacy != nil {
			if legacy[string(t)+".repository"] != "" {
				repository = legacy[string(t)+".repository"]
			}
			if legacy[string(t)+".tag"] != "" {
				tag = legacy[string(t)+".tag"]
			}
		}
		out = append(out, AgentImageDefault{
			AgentType:   t,
			DisplayName: display,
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
	if s.definitions == nil {
		if _, ok := agentseeds.CanonicalSeed(string(agentType)); !ok {
			return fmt.Errorf("unknown agentType %q", agentType)
		}
	} else if _, ok := agentseeds.CanonicalSeed(string(agentType)); !ok {
		return fmt.Errorf("unknown built-in agentType %q", agentType)
	}
	if s.definitions == nil {
		return s.updateConfigMapData(ctx, func(data map[string]string) {
			data[string(agentType)+".repository"] = repository
			data[string(agentType)+".tag"] = tag
		})
	}
	return s.updateBuiltInDefinition(ctx, agentType, func(d *v1alpha1.AgentDefinition) {
		canonical, _ := agentseeds.CanonicalSeed(string(agentType))
		seedImage := canonical.Spec.Install.Image
		if canonical.Spec.Install.NPM != nil {
			seedImage = canonical.Spec.Install.BaseImage
		}
		seedRepo, seedTag := splitImageTag(seedImage)
		newRepo, newTag := strings.TrimSpace(repository), strings.TrimSpace(tag)
		if newRepo == "" {
			newRepo = seedRepo
		}
		if newTag == "" {
			newTag = seedTag
		}
		image := newRepo
		if newTag != "" {
			image += ":" + newTag
		}
		if d.Spec.Install.NPM != nil {
			d.Spec.Install.BaseImage = image
		} else {
			d.Spec.Install.Image = image
		}
	})
}

// AgentResourceDefault is one agent type's effective default CPU/memory
// for its main container -- an admin override if saved, else the
// hardcoded fallback below. Mirrors AgentImageDefault's shape/purpose,
// just for sizing instead of the image. CPU is request-only, memory gets
// both request and limit -- same asymmetry StoredSpec's own
// ResourceRequestsCPU/ResourceRequestsMemory/ResourceLimitsMemory trio
// already has (no ResourceLimitsCPU exists anywhere for the main agent
// container).
type AgentResourceDefault struct {
	AgentType           AgentType `json:"agentType"`
	DisplayName         string    `json:"displayName"`
	RequestsCPU         string    `json:"requestsCpu"`
	RequestsMemory      string    `json:"requestsMemory"`
	LimitsCPU           string    `json:"limitsCpu,omitempty"`
	LimitsMemory        string    `json:"limitsMemory"`
	Orphan              bool      `json:"orphan,omitempty"`
	FleetRequestsCPU    string    `json:"fleetRequestsCpu,omitempty"`
	FleetRequestsMemory string    `json:"fleetRequestsMemory,omitempty"`
	FleetLimitsCPU      string    `json:"fleetLimitsCpu,omitempty"`
	FleetLimitsMemory   string    `json:"fleetLimitsMemory,omitempty"`
}

type AgentResourceDefaultRequest struct {
	AgentType      AgentType `json:"agentType"`
	DisplayName    string    `json:"displayName,omitempty"`
	RequestsCPU    *string   `json:"requestsCpu,omitempty"`
	RequestsMemory *string   `json:"requestsMemory,omitempty"`
	LimitsCPU      *string   `json:"limitsCpu,omitempty"`
	LimitsMemory   *string   `json:"limitsMemory,omitempty"`
	Remove         bool      `json:"remove,omitempty"`
}

// AgentDefinitionSettings keeps definition-level overrides outside the
// definition so built-in seed updates cannot overwrite operator policy.
type AgentDefinitionSettings struct {
	Resources AgentDefinitionResources `json:"resources,omitempty"`
	Image     *AgentDefinitionImage    `json:"image,omitempty"` // Reserved for #958.
}

type AgentDefinitionResources struct {
	RequestsCPU    string `json:"requestsCpu,omitempty"`
	RequestsMemory string `json:"requestsMemory,omitempty"`
	LimitsCPU      string `json:"limitsCpu,omitempty"`
	LimitsMemory   string `json:"limitsMemory,omitempty"`
}

type AgentDefinitionImage struct {
	Reference    string `json:"reference"`
	CredentialID string `json:"credentialId,omitempty"`
	CLIVersion   string `json:"cliVersion,omitempty"`
	BuildID      string `json:"buildId,omitempty"`
}

const agentDefinitionSettingsKey = "agent.definitionSettings"

// Hardcoded fallback when no admin override is saved -- same literals
// every instance got before this was overridable (see
// charts/agenthive-instance/values.yaml's own top-level `resources:`).
const (
	defaultAgentRequestsCPU    = "250m"
	defaultAgentRequestsMemory = "512Mi"
	defaultAgentLimitsMemory   = "2Gi"
)

// GetResourceDefaults returns agentType's effective default CPU/memory --
// an override if saved, else the hardcoded fallback above. Used by
// Provisioner.Create so a saved override actually takes effect on every
// new instance of that type, not just in what Settings displays.
func (s *AgentSettingsStore) GetResourceDefaults(ctx context.Context, agentType AgentType) (requestsCPU, requestsMemory, limitsMemory string, err error) {
	_, _, requestsCPU, requestsMemory, limitsMemory, _ = s.definitionDefaults(ctx, agentType)
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return "", "", "", err
	}
	if raw := data[agentDefinitionSettingsKey]; raw != "" {
		var all map[string]AgentDefinitionSettings
		if err := json.Unmarshal([]byte(raw), &all); err != nil {
			return "", "", "", fmt.Errorf("decoding agent definition settings: %w", err)
		}
		v := all[string(agentType)].Resources
		requestsCPU = firstNonEmpty(v.RequestsCPU, requestsCPU)
		requestsMemory = firstNonEmpty(v.RequestsMemory, requestsMemory)
		limitsMemory = firstNonEmpty(v.LimitsMemory, limitsMemory)
	}
	if s.definitions == nil {
		if data[string(agentType)+".resources.requestsCpu"] != "" {
			requestsCPU = data[string(agentType)+".resources.requestsCpu"]
		}
		if data[string(agentType)+".resources.requestsMemory"] != "" {
			requestsMemory = data[string(agentType)+".resources.requestsMemory"]
		}
		if data[string(agentType)+".resources.limitsMemory"] != "" {
			limitsMemory = data[string(agentType)+".resources.limitsMemory"]
		}
	}
	return requestsCPU, requestsMemory, limitsMemory, nil
}

// GetAllResourceDefaults returns every known agent type's effective
// resource defaults, in AllAgentTypes' stable order -- what the Settings
// panel's Agent resources tile fetches in one call.
func (s *AgentSettingsStore) GetAllResourceDefaults(ctx context.Context) ([]AgentResourceDefault, error) {
	types := s.settingAgentTypes()
	if s.definitions != nil {
		var defs v1alpha1.AgentDefinitionList
		if err := s.definitions.List(ctx, &defs, client.InNamespace(s.namespace)); err != nil {
			return nil, err
		}
		seen := map[AgentType]bool{}
		for _, t := range types {
			seen[t] = true
		}
		for _, d := range defs.Items {
			id := AgentType(d.Name)
			if !seen[id] {
				types = append(types, id)
				seen[id] = true
			}
		}
	}
	out := make([]AgentResourceDefault, 0, len(types))
	definitionSettings, err := s.GetAgentDefinitionSettings(ctx)
	if err != nil {
		return nil, err
	}
	var legacy map[string]string
	if s.definitions == nil {
		var err error
		legacy, err = s.rawOverrides(ctx)
		if err != nil {
			return nil, err
		}
	}
	for _, t := range types {
		_, _, requestsCPU, requestsMemory, limitsMemory, display := s.definitionDefaults(ctx, t)
		effective, effectiveErr := s.GetEffectiveDefinitionResources(ctx, string(t))
		if effectiveErr != nil {
			return nil, effectiveErr
		}
		setting := definitionSettings[string(t)].Resources
		requestsCPU = firstNonEmpty(setting.RequestsCPU, requestsCPU)
		requestsMemory = firstNonEmpty(setting.RequestsMemory, requestsMemory)
		limitsMemory = firstNonEmpty(setting.LimitsMemory, limitsMemory)
		if legacy != nil {
			if legacy[string(t)+".resources.requestsCpu"] != "" {
				requestsCPU = legacy[string(t)+".resources.requestsCpu"]
			}
			if legacy[string(t)+".resources.requestsMemory"] != "" {
				requestsMemory = legacy[string(t)+".resources.requestsMemory"]
			}
			if legacy[string(t)+".resources.limitsMemory"] != "" {
				limitsMemory = legacy[string(t)+".resources.limitsMemory"]
			}
		}
		out = append(out, AgentResourceDefault{
			AgentType:           t,
			DisplayName:         display,
			RequestsCPU:         requestsCPU,
			RequestsMemory:      requestsMemory,
			LimitsCPU:           effective.LimitsCPU,
			LimitsMemory:        limitsMemory,
			FleetRequestsCPU:    setting.RequestsCPU,
			FleetRequestsMemory: setting.RequestsMemory,
			FleetLimitsCPU:      setting.LimitsCPU,
			FleetLimitsMemory:   setting.LimitsMemory,
		})
	}
	known := map[string]bool{}
	for _, row := range out {
		known[string(row.AgentType)] = true
	}
	for id := range definitionSettings {
		if !known[id] {
			out = append(out, AgentResourceDefault{AgentType: AgentType(id), DisplayName: id, Orphan: true})
		}
	}
	return out, nil
}

func (s *AgentSettingsStore) GetAgentDefinitionSettings(ctx context.Context) (map[string]AgentDefinitionSettings, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]AgentDefinitionSettings{}
	if raw := data[agentDefinitionSettingsKey]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			return nil, fmt.Errorf("decoding agent definition settings: %w", err)
		}
	}
	return out, nil
}

func (s *AgentSettingsStore) GetAgentDefinitionResourceSettings(ctx context.Context, id string) (AgentDefinitionResources, error) {
	all, err := s.GetAgentDefinitionSettings(ctx)
	if err != nil {
		return AgentDefinitionResources{}, err
	}
	return all[id].Resources, nil
}

// GetEffectiveDefinitionResources returns fleet overrides over the selected
// definition's resource block. Empty fields fall through independently.
func (s *AgentSettingsStore) GetEffectiveDefinitionResources(ctx context.Context, id string) (AgentDefinitionResources, error) {
	base := AgentDefinitionResources{}
	if s.definitions != nil {
		var d v1alpha1.AgentDefinition
		if err := s.definitions.Get(ctx, types.NamespacedName{Namespace: s.namespace, Name: id}, &d); err == nil {
			base = AgentDefinitionResources{RequestsCPU: quantityText(d.Spec.Resources.Requests, corev1.ResourceCPU), RequestsMemory: quantityText(d.Spec.Resources.Requests, corev1.ResourceMemory), LimitsCPU: quantityText(d.Spec.Resources.Limits, corev1.ResourceCPU), LimitsMemory: quantityText(d.Spec.Resources.Limits, corev1.ResourceMemory)}
		}
	} else {
		_, _, base.RequestsCPU, base.RequestsMemory, base.LimitsMemory, _ = s.definitionDefaults(ctx, AgentType(id))
	}
	base.RequestsCPU = firstNonEmpty(base.RequestsCPU, defaultAgentRequestsCPU)
	base.RequestsMemory = firstNonEmpty(base.RequestsMemory, defaultAgentRequestsMemory)
	base.LimitsMemory = firstNonEmpty(base.LimitsMemory, defaultAgentLimitsMemory)
	fleet, err := s.GetAgentDefinitionResourceSettings(ctx, id)
	if err != nil {
		return AgentDefinitionResources{}, err
	}
	return AgentDefinitionResources{RequestsCPU: firstNonEmpty(fleet.RequestsCPU, base.RequestsCPU), RequestsMemory: firstNonEmpty(fleet.RequestsMemory, base.RequestsMemory), LimitsCPU: firstNonEmpty(fleet.LimitsCPU, base.LimitsCPU), LimitsMemory: firstNonEmpty(fleet.LimitsMemory, base.LimitsMemory)}, nil
}

// SetResourceDefaults saves one agent type's resource override -- same
// create-ConfigMap-if-missing-else-update shape as Set.
func (s *AgentSettingsStore) SetResourceDefaults(ctx context.Context, agentType AgentType, requestsCPU, requestsMemory, limitsMemory string) error {
	return s.SetDefinitionResourceDefaults(ctx, agentType, AgentDefinitionResources{RequestsCPU: requestsCPU, RequestsMemory: requestsMemory, LimitsMemory: limitsMemory})
}

func (s *AgentSettingsStore) SetDefinitionResourceDefaults(ctx context.Context, agentType AgentType, values AgentDefinitionResources) error {
	if s.definitions == nil {
		if _, ok := agentseeds.CanonicalSeed(string(agentType)); !ok {
			return fmt.Errorf("unknown agentType %q", agentType)
		}
	} else {
		var d v1alpha1.AgentDefinition
		if err := s.definitions.Get(ctx, types.NamespacedName{Namespace: s.namespace, Name: string(agentType)}, &d); err != nil {
			return fmt.Errorf("unknown agentType %q: %w", agentType, err)
		}
	}
	for field, value := range map[string]string{"requestsCpu": values.RequestsCPU, "requestsMemory": values.RequestsMemory, "limitsCpu": values.LimitsCPU, "limitsMemory": values.LimitsMemory} {
		if value != "" {
			if parsed, err := resource.ParseQuantity(value); err != nil {
				return fmt.Errorf("invalid %s: %w", field, err)
			} else if parsed.Sign() <= 0 {
				return fmt.Errorf("invalid %s: must be positive", field)
			}
		}
	}
	return s.updateConfigMapDataWithError(ctx, func(data map[string]string) error {
		all := map[string]AgentDefinitionSettings{}
		if raw := data[agentDefinitionSettingsKey]; raw != "" {
			if err := json.Unmarshal([]byte(raw), &all); err != nil {
				return err
			}
		}
		setting := all[string(agentType)]
		setting.Resources = values // image and any future fields are preserved only when omitted by this API in #958.
		all[string(agentType)] = setting
		raw, err := json.Marshal(all)
		if err != nil {
			return err
		}
		data[agentDefinitionSettingsKey] = string(raw)
		return nil
	})
}

// PatchDefinitionResourceDefaults atomically patches only supplied fields.
// The JSON map is read inside the ConfigMap retry callback so concurrent
// resource or image updates for a definition cannot erase one another.
func (s *AgentSettingsStore) PatchDefinitionResourceDefaults(ctx context.Context, id AgentType, patch AgentResourceDefaultRequest) error {
	if patch.Remove {
		return s.updateConfigMapDataWithError(ctx, func(data map[string]string) error {
			all := map[string]AgentDefinitionSettings{}
			if raw := data[agentDefinitionSettingsKey]; raw != "" {
				if err := json.Unmarshal([]byte(raw), &all); err != nil {
					return err
				}
			}
			delete(all, string(id))
			raw, err := json.Marshal(all)
			if err != nil {
				return err
			}
			data[agentDefinitionSettingsKey] = string(raw)
			return nil
		})
	}
	if s.definitions == nil {
		if _, ok := agentseeds.CanonicalSeed(string(id)); !ok {
			return fmt.Errorf("unknown agentType %q", id)
		}
	} else {
		var d v1alpha1.AgentDefinition
		if err := s.definitions.Get(ctx, types.NamespacedName{Namespace: s.namespace, Name: string(id)}, &d); err != nil {
			return fmt.Errorf("unknown agentType %q: %w", id, err)
		}
	}
	return s.updateConfigMapDataWithError(ctx, func(data map[string]string) error {
		all := map[string]AgentDefinitionSettings{}
		if raw := data[agentDefinitionSettingsKey]; raw != "" {
			if err := json.Unmarshal([]byte(raw), &all); err != nil {
				return err
			}
		}
		setting := all[string(id)]
		if patch.RequestsCPU != nil {
			setting.Resources.RequestsCPU = *patch.RequestsCPU
		}
		if patch.RequestsMemory != nil {
			setting.Resources.RequestsMemory = *patch.RequestsMemory
		}
		if patch.LimitsCPU != nil {
			setting.Resources.LimitsCPU = *patch.LimitsCPU
		}
		if patch.LimitsMemory != nil {
			setting.Resources.LimitsMemory = *patch.LimitsMemory
		}
		for field, value := range map[string]string{"requestsCpu": setting.Resources.RequestsCPU, "requestsMemory": setting.Resources.RequestsMemory, "limitsCpu": setting.Resources.LimitsCPU, "limitsMemory": setting.Resources.LimitsMemory} {
			if value != "" {
				if parsed, err := resource.ParseQuantity(value); err != nil {
					return fmt.Errorf("invalid %s: %w", field, err)
				} else if parsed.Sign() <= 0 {
					return fmt.Errorf("invalid %s: must be positive", field)
				}
			}
		}
		all[string(id)] = setting
		raw, err := json.Marshal(all)
		if err != nil {
			return err
		}
		data[agentDefinitionSettingsKey] = string(raw)
		return nil
	})
}

// SetDefinitionImageOverride atomically changes only the image field, preserving
// resource settings and any concurrently updated definition entries.
func (s *AgentSettingsStore) SetDefinitionImageOverride(ctx context.Context, id AgentType, image *AgentDefinitionImage) error {
	if image != nil {
		if !strings.Contains(image.Reference, "@sha256:") || len(strings.SplitN(image.Reference, "@sha256:", 2)[1]) != 64 {
			return fmt.Errorf("image reference must be pinned by a sha256 digest")
		}
	}
	if s.definitions != nil {
		var d v1alpha1.AgentDefinition
		if err := s.definitions.Get(ctx, types.NamespacedName{Namespace: s.namespace, Name: string(id)}, &d); err != nil {
			return fmt.Errorf("unknown definition %q: %w", id, err)
		}
		if d.Spec.Install.NPM == nil {
			return fmt.Errorf("definition %q does not use install.npm", id)
		}
	} else if _, ok := agentseeds.CanonicalSeed(string(id)); !ok {
		return fmt.Errorf("unknown definition %q", id)
	}
	return s.updateConfigMapDataWithError(ctx, func(data map[string]string) error {
		all := map[string]AgentDefinitionSettings{}
		if raw := data[agentDefinitionSettingsKey]; raw != "" {
			if err := json.Unmarshal([]byte(raw), &all); err != nil {
				return err
			}
		}
		entry := all[string(id)]
		entry.Image = image
		if entry.Resources == (AgentDefinitionResources{}) && image == nil {
			delete(all, string(id))
		} else {
			all[string(id)] = entry
		}
		raw, err := json.Marshal(all)
		if err != nil {
			return err
		}
		data[agentDefinitionSettingsKey] = string(raw)
		return nil
	})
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
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		data[storageClassNameKey] = name
	})
}

// domainKey is the flat key storing the fleet-wide default domain used to
// suggest an Ingress/HTTPRoute hostname for a brand-new instance (see
// GetDomain's doc comment) -- empty means no suggestion, the create form
// leaves ingressHost/opencodeTerminalHost blank for the admin to fill in
// by hand, same as before this setting existed.
const domainKey = "global.domain"

// npmRegistryKey holds the fleet-wide npm registry the agent-cli-install
// init container uses (#640), e.g. an internal mirror. Empty: npm's default.
const npmRegistryKey = "global.npmRegistry"

// GetNPMRegistry returns the fleet-wide npm registry ("" = npm's default).
func (s *AgentSettingsStore) GetNPMRegistry(ctx context.Context) (string, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return "", err
	}
	return data[npmRegistryKey], nil
}

// ValidateNPMRegistry accepts "" or an absolute http(s) URL with a host.
func ValidateNPMRegistry(registry string) error {
	if registry == "" {
		return nil
	}
	u, err := url.Parse(registry)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("npm registry must be an http(s) URL, e.g. https://registry.npmjs.org/")
	}
	return nil
}

// SetNPMRegistry saves (or, with "", clears) the fleet-wide npm registry.
func (s *AgentSettingsStore) SetNPMRegistry(ctx context.Context, registry string) error {
	if err := ValidateNPMRegistry(registry); err != nil {
		return err
	}
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		if registry == "" {
			delete(data, npmRegistryKey)
		} else {
			data[npmRegistryKey] = registry
		}
	})
}

// domainExposeByDefaultKey controls whether new instances get a default
// hostname automatically when a host field is omitted on create. When
// true (the pre-v0.6 behavior), omitting a host generates the default
// hostname. When false (default), omitting a host produces no hostname.
// Only affects create; existing instances are unaffected.
const domainExposeByDefaultKey = "global.domainExposeByDefault"
const surfaceAuthDefaultKey = "global.surfaceAuthDefault"

// EnsureSurfaceAuthDefault decides the first-install default once. Existing
// installs with agents retain password URLs; a fresh install starts with sign-in.
func (s *AgentSettingsStore) EnsureSurfaceAuthDefault(ctx context.Context, hasAgents bool) error {
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		if data[surfaceAuthDefaultKey] != "" {
			return
		}
		data[surfaceAuthDefaultKey] = "agenthive"
		if hasAgents {
			data[surfaceAuthDefaultKey] = "password"
		}
	})
}

// HasStoredSettings reports whether this install already had any persisted
// fleet settings before startup initializes new defaults.
func (s *AgentSettingsStore) HasStoredSettings(ctx context.Context) (bool, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return false, err
	}
	return len(data) > 0, nil
}

func (s *AgentSettingsStore) GetSurfaceAuthDefault(ctx context.Context) (string, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return "", err
	}
	if data[surfaceAuthDefaultKey] != "agenthive" {
		return "password", nil
	}
	return "agenthive", nil
}

func (s *AgentSettingsStore) SetSurfaceAuthDefault(ctx context.Context, value string) error {
	if value != "agenthive" && value != "password" {
		return fmt.Errorf("surface auth default must be agenthive or password")
	}
	return s.updateConfigMapData(ctx, func(data map[string]string) { data[surfaceAuthDefaultKey] = value })
}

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
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		data[domainKey] = domain
	})
}

func (s *AgentSettingsStore) GetDomainExposeByDefault(ctx context.Context) (bool, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return false, err
	}
	return data[domainExposeByDefaultKey] == "true", nil
}

func (s *AgentSettingsStore) SetDomainExposeByDefault(ctx context.Context, enabled bool) error {
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		data[domainExposeByDefaultKey] = strconv.FormatBool(enabled)
	})
}

// nodeSchedulingKey controls whether agents can set node selectors and
// tolerations on their pods (issue #793). When true, users can configure
// scheduling constraints per agent. When false (default), the API rejects
// non-empty values and clears existing values on any edit.
const nodeSchedulingKey = "global.allowNodeScheduling"

func (s *AgentSettingsStore) GetAllowNodeScheduling(ctx context.Context) (bool, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return false, err
	}
	return data[nodeSchedulingKey] == "true", nil
}

func (s *AgentSettingsStore) SetAllowNodeScheduling(ctx context.Context, enabled bool) error {
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		data[nodeSchedulingKey] = strconv.FormatBool(enabled)
	})
}

const customPodLabelsKey = "global.allowCustomPodLabels"

func (s *AgentSettingsStore) GetAllowCustomPodLabels(ctx context.Context) (bool, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return false, err
	}
	return data[customPodLabelsKey] == "true", nil
}

func (s *AgentSettingsStore) SetAllowCustomPodLabels(ctx context.Context, enabled bool) error {
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		data[customPodLabelsKey] = strconv.FormatBool(enabled)
	})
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

// HarnessToolImage is one admin-catalogued "agent-tools" image (see
// agents/agent-tools/Dockerfile) -- the shared toolbox copied/mounted into
// every agent pod. Name is purely a UI label for the New Instance dialog's
// selector, same as LLMEndpoint.Name -- never used as a Kubernetes
// object name, so it carries none of ValidateName's DNS-1123 constraints.
// Exactly one entry in a saved catalog has IsDefault set (enforced by
// SetHarnessToolImages); that's the one new instances get when they don't
// pick a different one, and the one GetToolsImage resolves to.
type HarnessToolImage struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Repository     string   `json:"repository"`
	Tag            string   `json:"tag"`
	PullCredential string   `json:"pullCredential,omitempty"`
	Comment        string   `json:"-"`
	Description    string   `json:"description"`
	IsDefault      bool     `json:"isDefault"`
	SourceBuild    string   `json:"sourceBuild,omitempty"`
	Tools          []string `json:"tools,omitempty"`
}

// MarshalJSON emits the current public toolbox image contract. Comment is
// retained only for decoding catalogs written by older releases.
func (h HarnessToolImage) MarshalJSON() ([]byte, error) {
	val := h.Description
	if val == "" {
		val = h.Comment
	}
	type Plain struct {
		ID             string   `json:"id"`
		Name           string   `json:"name"`
		Repository     string   `json:"repository"`
		Tag            string   `json:"tag"`
		PullCredential string   `json:"pullCredential,omitempty"`
		Description    string   `json:"description"`
		IsDefault      bool     `json:"isDefault"`
		SourceBuild    string   `json:"sourceBuild,omitempty"`
		Tools          []string `json:"tools,omitempty"`
	}
	return json.Marshal(Plain{
		ID:             h.ID,
		Name:           h.Name,
		Repository:     h.Repository,
		Tag:            h.Tag,
		PullCredential: h.PullCredential,
		Description:    val,
		IsDefault:      h.IsDefault,
		SourceBuild:    h.SourceBuild,
		Tools:          h.Tools,
	})
}

// UnmarshalJSON implements custom JSON unmarshaling for HarnessToolImage
// to support both 'description' and 'comment' fields. If both are present
// and non-empty they must be equal, otherwise unmarshal returns an error.
func (h *HarnessToolImage) UnmarshalJSON(data []byte) error {
	type Alias HarnessToolImage
	aux := &struct {
		*Alias
	}{
		Alias: (*Alias)(h),
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	allowed := map[string]bool{"id": true, "name": true, "repository": true, "tag": true, "pullCredential": true, "comment": true, "description": true, "isDefault": true, "sourceBuild": true, "tools": true}
	for key := range raw {
		if !allowed[key] {
			return fmt.Errorf("json: unknown field %q", key)
		}
	}

	var commentVal, descVal string
	var hasComment, hasDesc bool
	if v, ok := raw["comment"]; ok {
		hasComment = true
		if err := json.Unmarshal(v, &commentVal); err != nil {
			return fmt.Errorf("comment: %w", err)
		}
	}
	if v, ok := raw["description"]; ok {
		hasDesc = true
		if err := json.Unmarshal(v, &descVal); err != nil {
			return fmt.Errorf("description: %w", err)
		}
	}

	// If both are present and non-empty, they must be equal.
	if hasComment && hasDesc && commentVal != "" && descVal != "" {
		if commentVal != descVal {
			return fmt.Errorf("comment and description must be equal when both are provided")
		}
	} else if hasComment && commentVal != "" {
		// comment takes precedence when description is absent or empty.
		h.Description = commentVal
	} else if hasDesc && descVal != "" {
		// description takes precedence when comment is absent or empty.
		h.Comment = descVal
	}

	if err := json.Unmarshal(data, &aux.Alias); err != nil {
		return err
	}

	// Sync both fields so they always hold the same value.
	if h.Description != "" && h.Comment == "" {
		h.Comment = h.Description
	}
	if h.Comment != "" && h.Description == "" {
		h.Description = h.Comment
	}

	return nil
}

// harnessToolImagesKey stores the whole catalog as one JSON-encoded array,
// same reasoning as llmEndpointsKey -- genuinely list-shaped,
// admin-managed data, not a handful of independent scalars.
//
// legacyHarnessToolImagesKey is this same shape under its name from before
// the "Agent Tools" page was renamed to "Harness" -- GetHarnessToolImages
// adopts whatever's there once (if the new key is still unset) so an
// already-upgraded cluster's catalog isn't lost, same idea one tier
// removed as the toolsImageRepositoryKey/toolsImageTagKey fallback below.
const harnessToolImagesKey = "harness.toolImages"
const legacyHarnessToolImagesKey = "agentTools.images"

// ErrCatalogChanged is returned when an If-Match header doesn't match the
// current catalog ETag (issue #1355). The caller should re-read the catalog
// and retry the change.
var ErrCatalogChanged = fmt.Errorf("toolbox catalog has changed; re-read and retry")

// MatchETag checks whether the If-Match value matches the current ETag.
// It handles:
//   - "*" (wildcard, always matches)
//   - "W/\"...\"" (weak ETag prefix from proxies that compress responses)
//   - comma-separated lists of ETags (RFC 7232 §3.2)
//   - exact strong ETag match
//
// It returns true when the precondition is satisfied.
func MatchETag(ifMatch string, currentETag string) bool {
	if ifMatch == "*" {
		return true
	}
	// Split comma-separated list (RFC 7232 §3.2).
	for _, token := range strings.Split(ifMatch, ",") {
		token = strings.TrimSpace(token)
		// Strip weak ETag prefix "W/" (RFC 7232 §2.3.2).
		if strings.HasPrefix(token, "W/") {
			token = token[2:]
		}
		if token == currentETag {
			return true
		}
	}
	return false
}

// GetHarnessToolImages returns the configured catalog, in the order the
// admin saved it, and a strong ETag for conditional writes (see
// SetHarnessToolImages). If nothing has been saved under the current key, it
// lazily migrates forward: first from legacyHarnessToolImagesKey (an
// already-upgraded cluster's catalog under its old name), else from
// whatever the original single-override scalar keys held
// (toolsImageRepositoryKey/toolsImageTagKey -- the only place this shape
// existed before any catalog), else the operator-supplied default (see
// SetDefaultToolsImage) -- persisting under the current key immediately so
// each tier only runs once. With none of those, the catalog is empty and
// nothing is persisted, so a default configured later still seeds it.
func (s *AgentSettingsStore) GetHarnessToolImages(ctx context.Context) ([]HarnessToolImage, string, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return nil, "", err
	}
	if raw, ok := data[harnessToolImagesKey]; ok && raw != "" {
		var images []HarnessToolImage
		if err := json.Unmarshal([]byte(raw), &images); err != nil {
			return nil, "", fmt.Errorf("decoding saved harness tool images: %w", err)
		}
		assignLegacyToolImageIDs(images)
		seeded, err := s.seedShippedToolboxEntries(ctx, images)
		if err != nil {
			return nil, "", err
		}
		assignLegacyToolImageIDs(seeded)
		return seeded, ComputeHarnessToolImageETag(seeded), nil
	}
	if raw, ok := data[legacyHarnessToolImagesKey]; ok && raw != "" {
		var images []HarnessToolImage
		if err := json.Unmarshal([]byte(raw), &images); err != nil {
			return nil, "", fmt.Errorf("decoding saved agent tools images: %w", err)
		}
		assignLegacyToolImageIDs(images)
		if _, _, err := s.SetHarnessToolImages(ctx, images, nil); err != nil {
			return nil, "", fmt.Errorf("migrating agent tools images to the harness catalog: %w", err)
		}
		seeded, err := s.seedShippedToolboxEntries(ctx, images)
		if err != nil {
			return nil, "", err
		}
		assignLegacyToolImageIDs(seeded)
		return seeded, ComputeHarnessToolImageETag(seeded), nil
	}

	repository, tag := s.defaultToolsRepository, s.defaultToolsTag
	if v, ok := data[toolsImageRepositoryKey]; ok && v != "" {
		repository = v
	}
	if v, ok := data[toolsImageTagKey]; ok && v != "" {
		tag = v
	}
	if repository == "" || tag == "" {
		return []HarnessToolImage{}, ComputeHarnessToolImageETag([]HarnessToolImage{}), nil
	}
	seeded := []HarnessToolImage{{Name: "Developer", Repository: repository, Tag: tag, IsDefault: true, Description: "Full development toolbox.", Tools: developerToolNames}}
	seeded = append(seeded, shippedToolboxEntries...)
	encoded, _ := json.Marshal(seeded)
	if err := s.updateConfigMapDataWithError(ctx, func(data map[string]string) error {
		if data[harnessToolImagesKey] == "" {
			data[harnessToolImagesKey] = string(encoded)
		}
		data[harnessToolboxShippedSeededKey] = "true"
		return nil
	}); err != nil {
		log.Printf("warning: seeding initial harness tool catalog: %v", err)
	}
	assignLegacyToolImageIDs(seeded)
	return seeded, ComputeHarnessToolImageETag(seeded), nil
}

// seedShippedToolboxEntries adds newly shipped entries once to an existing
// catalog. The marker survives admin removal, so a deleted entry stays gone.
func (s *AgentSettingsStore) seedShippedToolboxEntries(ctx context.Context, images []HarnessToolImage) ([]HarnessToolImage, error) {
	saved := append([]HarnessToolImage(nil), images...)
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return images, nil
	}
	if data[harnessToolboxShippedSeededKey] == "true" {
		return images, nil
	}
	hasDefault := false
	for _, image := range images {
		hasDefault = hasDefault || image.IsDefault
	}
	if !hasDefault {
		return images, nil
	}
	result := append([]HarnessToolImage(nil), saved...)
	for _, shipped := range shippedToolboxEntries {
		found := false
		for _, existing := range result {
			if strings.EqualFold(existing.Name, shipped.Name) || existing.Repository == shipped.Repository {
				found = true
				break
			}
		}
		if !found {
			result = append(result, shipped)
		}
	}
	migrationErr := s.updateConfigMapDataWithError(ctx, func(data map[string]string) error {
		if data[harnessToolboxShippedSeededKey] == "true" {
			return nil
		}
		var current []HarnessToolImage
		if raw := data[harnessToolImagesKey]; raw != "" {
			if err := json.Unmarshal([]byte(raw), &current); err != nil {
				return err
			}
		} else {
			return nil
		}
		if !validToolboxCatalogForMigration(current) {
			return fmt.Errorf("saved toolbox catalog no longer passes validation")
		}
		for _, shipped := range shippedToolboxEntries {
			found := false
			for _, existing := range current {
				if strings.EqualFold(existing.Name, shipped.Name) || existing.Repository == shipped.Repository {
					found = true
					break
				}
			}
			if !found {
				current = append(current, shipped)
			}
		}
		validated, _ := json.Marshal(current)
		data[harnessToolImagesKey] = string(validated)
		data[harnessToolboxShippedSeededKey] = "true"
		return nil
	})
	if migrationErr != nil {
		log.Printf("warning: seeding shipped toolbox catalog entries: %v", migrationErr)
		return saved, nil
	}
	return result, nil
}

func validToolboxCatalogForMigration(images []HarnessToolImage) bool {
	defaults := 0
	seenNames := map[string]bool{}
	for _, image := range images {
		name := strings.TrimSpace(image.Name)
		if name == "" || strings.TrimSpace(image.Repository) == "" || strings.TrimSpace(image.Tag) == "" || seenNames[name] {
			return false
		}
		seenNames[name] = true
		if image.IsDefault {
			defaults++
		}
		for _, tool := range image.Tools {
			if strings.TrimSpace(tool) == "" || strings.Contains(tool, "/") || strings.IndexFunc(tool, unicode.IsSpace) >= 0 {
				return false
			}
		}
	}
	return defaults == 1
}

// EnsureShippedToolboxEntries runs the one-time catalog migration at process
// startup. A missing default or an admin-owned empty catalog remains untouched.
func (s *AgentSettingsStore) EnsureShippedToolboxEntries(ctx context.Context) error {
	_, _, err := s.GetHarnessToolImages(ctx)
	return err
}

// SetHarnessToolImages replaces the entire catalog in one call -- the
// Harness page always sends back the complete list it's showing (any add/
// edit/remove already happened client-side), same full-replace convention
// as SetLLMEndpoints. Validates that names are non-empty/unique,
// repository/tag are non-empty, and -- when the catalog isn't being
// cleared entirely -- that exactly one entry is the default, since
// GetToolsImage has nothing sensible to fall back on otherwise.
// When ifMatch is non-nil, it is compared against the current ETag inside
// the ConfigMap update callback. A mismatch returns ErrCatalogChanged.
// Returns the new ETag on success.
func (s *AgentSettingsStore) SetHarnessToolImages(ctx context.Context, images []HarnessToolImage, ifMatch *string) ([]HarnessToolImage, string, error) {
	seen := map[string]bool{}
	defaults := 0
	for i, img := range images {
		if img.ID == "" {
			id, err := newHarnessToolImageID()
			if err != nil {
				return nil, "", fmt.Errorf("image %q: generating ID: %w", img.Name, err)
			}
			images[i].ID = id
			img.ID = id
		}
		name := strings.TrimSpace(img.Name)
		if name == "" {
			return nil, "", fmt.Errorf("image %d: name is required", i+1)
		}
		if strings.TrimSpace(img.Repository) == "" {
			return nil, "", fmt.Errorf("image %q: repository is required", name)
		}
		if strings.TrimSpace(img.Tag) == "" {
			return nil, "", fmt.Errorf("image %q: tag is required", name)
		}
		if seen[name] {
			return nil, "", fmt.Errorf("duplicate image name %q", name)
		}
		seen[name] = true
		if img.IsDefault {
			defaults++
		}
		tools := make([]string, 0, len(img.Tools))
		toolSeen := map[string]bool{}
		for _, tool := range img.Tools {
			tool = strings.TrimSpace(tool)
			if tool == "" {
				continue
			}
			if strings.Contains(tool, "/") || strings.IndexFunc(tool, unicode.IsSpace) >= 0 {
				return nil, "", fmt.Errorf("image %q: tool names must not contain whitespace or slashes", name)
			}
			if !toolSeen[tool] {
				tools = append(tools, tool)
				toolSeen[tool] = true
			}
		}
		images[i].Tools = tools
	}
	if len(images) > 0 && defaults != 1 {
		return nil, "", fmt.Errorf("exactly one image must be marked default, got %d", defaults)
	}

	raw, err := json.Marshal(images)
	if err != nil {
		return nil, "", fmt.Errorf("encoding harness tool images: %w", err)
	}
	if err := s.updateConfigMapDataWithError(ctx, func(data map[string]string) error {
		if ifMatch != nil {
			// Compare against the current catalog stored in the ConfigMap,
			// inside the retry callback so a concurrent change is caught.
			if stored, ok := data[harnessToolImagesKey]; ok && stored != "" {
				var current []HarnessToolImage
				if err := json.Unmarshal([]byte(stored), &current); err != nil {
					return fmt.Errorf("decoding stored harness tool images for If-Match check: %w", err)
				}
				assignLegacyToolImageIDs(current)
				currentETag := ComputeHarnessToolImageETag(current)
				if !MatchETag(*ifMatch, currentETag) {
					return ErrCatalogChanged
				}
			} else if ifMatchStr := *ifMatch; ifMatchStr != "" && ifMatchStr != "*" {
				// No stored catalog but the caller sent an ETag — means
				// the catalog was cleared since the caller read it.
				return ErrCatalogChanged
			}
		}
		data[harnessToolImagesKey] = string(raw)
		return nil
	}); err != nil {
		return nil, "", err
	}
	assignLegacyToolImageIDs(images)
	return images, ComputeHarnessToolImageETag(images), nil
}

// assignLegacyToolImageIDs gives entries from catalogs written before IDs
// existed a stable identity without requiring a write during a read.
func assignLegacyToolImageIDs(images []HarnessToolImage) {
	for i := range images {
		if images[i].ID != "" {
			continue
		}
		sum := sha256.Sum256([]byte(strings.TrimSpace(images[i].Name)))
		images[i].ID = "legacy-" + hex.EncodeToString(sum[:12])
	}
}

func newHarnessToolImageID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}

// ComputeHarnessToolImageETag returns a strong ETag for the catalog.
// It hashes the canonical JSON of the images so that it changes only when
// a stored field actually changes, and two reads of the same catalog
// always produce the same value.
func ComputeHarnessToolImageETag(images []HarnessToolImage) string {
	raw, _ := json.Marshal(images)
	sum := sha256.Sum256(raw)
	return "\"" + hex.EncodeToString(sum[:]) + "\""
}

// GetToolsImage returns the effective fleet-wide agent-tools image -- the
// catalog's default entry. Used by Provisioner.Create/Update so a saved
// default actually takes effect on every new instance that doesn't pick a
// different catalog entry, not just in what the UI displays. Both are
// empty (not an error) when nothing is configured anywhere -- callers that
// actually need an image check with requireToolsImage, so a request that
// names its own tools image still works.
func (s *AgentSettingsStore) GetToolsImage(ctx context.Context) (repository, tag string, err error) {
	images, _, err := s.GetHarnessToolImages(ctx)
	if err != nil {
		return "", "", err
	}
	for _, img := range images {
		if img.IsDefault {
			return img.Repository, img.Tag, nil
		}
	}
	if len(images) > 0 {
		return images[0].Repository, images[0].Tag, nil
	}
	return s.defaultToolsRepository, s.defaultToolsTag, nil
}

// requireToolsImage rejects an empty resolved agent-tools image up front --
// otherwise the chart renders the agent-tools-copy initContainer as image
// ":" and the pod fails with InvalidImageName long after Create returned.
func requireToolsImage(repository, tag string) error {
	if repository == "" || tag == "" {
		return validationErrorf("no agent-tools image configured: add one on the Harness page (or set the agenthive chart's instanceDefaults.toolsImage)")
	}
	return nil
}

// HarnessCapabilityImages is the fleet-wide repository/tag for each optional
// capability an instance can enable -- buildkitd (Docker build), the
// in-cluster registry (buildkitd's default push target), and code-server
// (the alternate browser IDE). Not all three are even the same pod
// topology (buildkitd/registry are their own Deployments, code-server is
// an in-pod container -- see capabilities.go), so "capability" names what
// they have in common (each is one togglable Capability) rather than
// implying a shared one. Unlike HarnessToolImage, there's no catalog/
// default concept here and no per-instance override: these are
// single-purpose infra images, not something an instance picks a variant
// of, so GetHarnessCapabilityImages is read fresh on every Create/Update
// rather than snapshotted onto StoredSpec.
type HarnessCapabilityImages struct {
	BuildkitRepository            string `json:"buildkitRepository"`
	BuildkitTag                   string `json:"buildkitTag"`
	RegistryRepository            string `json:"registryRepository"`
	RegistryTag                   string `json:"registryTag"`
	CodeServerRepository          string `json:"codeServerRepository"`
	CodeServerTag                 string `json:"codeServerTag"`
	BrowserRepository             string `json:"browserRepository"`
	BrowserTag                    string `json:"browserTag"`
	BrowserHeadlessRepository     string `json:"browserHeadlessRepository"`
	BrowserHeadlessTag            string `json:"browserHeadlessTag"`
	BuildkitPullCredential        string `json:"buildkitPullCredential,omitempty"`
	RegistryPullCredential        string `json:"registryPullCredential,omitempty"`
	CodeServerPullCredential      string `json:"codeServerPullCredential,omitempty"`
	BrowserPullCredential         string `json:"browserPullCredential,omitempty"`
	BrowserHeadlessPullCredential string `json:"browserHeadlessPullCredential,omitempty"`
}

// Hardcoded fallback when no admin override is saved -- same literals as
// charts/agenthive-instance/values.yaml's own defaults.
const (
	defaultBuildkitRepository        = "moby/buildkit"
	defaultBuildkitTag               = "latest"
	defaultRegistryRepository        = "registry"
	defaultRegistryTag               = "2"
	defaultCodeServerRepository      = "codercom/code-server"
	defaultCodeServerTag             = "4.140.0"
	defaultBrowserRepository         = "ghcr.io/vadimzharov/agenthive-browser"
	defaultBrowserTag                = "v0.1.1"
	defaultBrowserHeadlessRepository = "ghcr.io/vadimzharov/agenthive-browser-headless"
	defaultBrowserHeadlessTag        = "v0.1.1"
	defaultToolboxMinimalRepository  = "ghcr.io/vadimzharov/agenthive-agent-tools-minimal"
	defaultToolboxMinimalTag         = "v0.2.2"
	defaultToolboxK8sRepository      = "ghcr.io/vadimzharov/agenthive-agent-tools-k8s"
	defaultToolboxK8sTag             = "v0.2.2"
)

const harnessToolboxShippedSeededKey = "harness.toolImages.shippedSeeded"

var shippedToolboxEntries = []HarnessToolImage{
	{Name: "Minimal", Repository: defaultToolboxMinimalRepository, Tag: defaultToolboxMinimalTag, Description: "Small toolbox for orchestration and light editing.", Tools: []string{"git", "ssh", "gh", "curl", "jq", "bash", "less", "diff", "patch", "find", "grep", "lsof"}},
	{Name: "Kubernetes", Repository: defaultToolboxK8sRepository, Tag: defaultToolboxK8sTag, Description: "Toolbox for Kubernetes cluster debugging.", Tools: []string{"git", "ssh", "gh", "curl", "jq", "bash", "less", "diff", "patch", "find", "grep", "kubectl", "helm", "kustomize", "stern", "k9s", "kubectx", "kubens", "yq", "crane", "dig", "nslookup", "openssl", "nc", "vim", "lsof"}},
}

var developerToolNames = []string{"git", "ssh", "ssh-keygen", "scp", "sftp", "gh", "curl", "jq", "bash", "less", "diff", "patch", "find", "grep", "lsof", "vim", "tmux", "ttyd", "python3", "go", "gofmt", "golangci-lint", "gcc", "g++", "make", "node", "npm", "kubectl", "helm", "crane", "skopeo", "buildctl"}

const (
	harnessBuildkitRepositoryKey            = "harness.buildkit.repository"
	harnessBuildkitTagKey                   = "harness.buildkit.tag"
	harnessRegistryRepositoryKey            = "harness.registry.repository"
	harnessRegistryTagKey                   = "harness.registry.tag"
	harnessCodeServerRepositoryKey          = "harness.codeServer.repository"
	harnessCodeServerTagKey                 = "harness.codeServer.tag"
	harnessBrowserRepositoryKey             = "harness.browser.repository"
	harnessBrowserTagKey                    = "harness.browser.tag"
	harnessBrowserHeadlessRepositoryKey     = "harness.browserHeadless.repository"
	harnessBrowserHeadlessTagKey            = "harness.browserHeadless.tag"
	harnessBuildkitPullCredentialKey        = "harness.buildkit.pullCredential"
	harnessRegistryPullCredentialKey        = "capability.registry.image.pullCredential"
	harnessCodeServerPullCredentialKey      = "capability.code-server.image.pullCredential"
	harnessBrowserPullCredentialKey         = "harness.browser.pullCredential"
	harnessBrowserHeadlessPullCredentialKey = "harness.browserHeadless.pullCredential"
)

// GetHarnessCapabilityImages returns the effective fleet-wide capability images,
// falling back to the hardcoded defaults field by field for anything never
// saved -- same "callers never need a separate is-there-an-override
// branch" contract as GetK8sSandboxSettings.
// isLegacyBrowserImage reports whether repo is the pre-v0.6.1 browser image
// (jlesage/chromium or another jlesage GUI image, on Docker Hub with or
// without an explicit registry prefix).
func isLegacyBrowserImage(repo string) bool {
	if repo == "" {
		return false
	}
	r := strings.TrimPrefix(strings.TrimPrefix(repo, "docker.io/"), "index.docker.io/")
	return strings.HasPrefix(r, "jlesage/")
}

func (s *AgentSettingsStore) GetHarnessCapabilityImages(ctx context.Context) (HarnessCapabilityImages, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return HarnessCapabilityImages{}, err
	}
	out := HarnessCapabilityImages{
		BuildkitRepository:        defaultBuildkitRepository,
		BuildkitTag:               defaultBuildkitTag,
		RegistryRepository:        defaultRegistryRepository,
		RegistryTag:               defaultRegistryTag,
		CodeServerRepository:      defaultCodeServerRepository,
		CodeServerTag:             defaultCodeServerTag,
		BrowserRepository:         defaultBrowserRepository,
		BrowserTag:                defaultBrowserTag,
		BrowserHeadlessRepository: defaultBrowserHeadlessRepository,
		BrowserHeadlessTag:        defaultBrowserHeadlessTag,
	}
	if v, ok := data[harnessBuildkitRepositoryKey]; ok && v != "" {
		out.BuildkitRepository = v
	}
	if v, ok := data[harnessBuildkitTagKey]; ok && v != "" {
		out.BuildkitTag = v
	}
	if v, ok := data[harnessRegistryRepositoryKey]; ok && v != "" {
		out.RegistryRepository = v
	}
	if v, ok := data[harnessRegistryTagKey]; ok && v != "" {
		out.RegistryTag = v
	}
	// Registry fleet settings moved to capability.registry.* (same pattern as code-server).
	if v := data["capability.registry.image.repository"]; v != "" {
		out.RegistryRepository = v
	}
	if v := data["capability.registry.image.tag"]; v != "" {
		out.RegistryTag = v
	}
	if v := data["capability.code-server.image.repository"]; v != "" {
		out.CodeServerRepository = v
	}
	if v := data["capability.code-server.image.tag"]; v != "" {
		out.CodeServerTag = v
	}
	if v, ok := data[harnessBrowserRepositoryKey]; ok && v != "" {
		out.BrowserRepository = v
	}
	if v, ok := data[harnessBrowserTagKey]; ok && v != "" {
		out.BrowserTag = v
	}
	if v, ok := data[harnessBrowserHeadlessRepositoryKey]; ok && v != "" {
		out.BrowserHeadlessRepository = v
	}
	if v, ok := data[harnessBrowserHeadlessTagKey]; ok && v != "" {
		out.BrowserHeadlessTag = v
	}
	out.BuildkitPullCredential = data[harnessBuildkitPullCredentialKey]
	out.RegistryPullCredential = data[harnessRegistryPullCredentialKey]
	out.CodeServerPullCredential = data[harnessCodeServerPullCredentialKey]
	out.BrowserPullCredential = data[harnessBrowserPullCredentialKey]
	out.BrowserHeadlessPullCredential = data[harnessBrowserHeadlessPullCredentialKey]
	return out, nil
}

// SetHarnessCapabilityImages saves the fleet-wide capability images in one call --
// the Harness page always sends back every field, same full-replace
// convention as SetK8sSandboxSettings. Empty fields just mean "use the
// hardcoded default" (GetHarnessCapabilityImages' own fallback), so no
// validation is needed here.
func (s *AgentSettingsStore) SetHarnessCapabilityImages(ctx context.Context, images HarnessCapabilityImages) error {
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		data[harnessBuildkitRepositoryKey] = images.BuildkitRepository
		data[harnessBuildkitTagKey] = images.BuildkitTag
		data[harnessRegistryRepositoryKey] = images.RegistryRepository
		data[harnessRegistryTagKey] = images.RegistryTag
		// Registry fleet settings are stored under capability.registry.*
		data["capability.registry.image.repository"] = images.RegistryRepository
		data["capability.registry.image.tag"] = images.RegistryTag
		// code-server fleet settings are stored under capability.code-server.*
		data["capability.code-server.image.repository"] = images.CodeServerRepository
		data["capability.code-server.image.tag"] = images.CodeServerTag
		data[harnessBrowserRepositoryKey] = images.BrowserRepository
		data[harnessBrowserTagKey] = images.BrowserTag
		data[harnessBrowserHeadlessRepositoryKey] = images.BrowserHeadlessRepository
		data[harnessBrowserHeadlessTagKey] = images.BrowserHeadlessTag
		data[harnessBuildkitPullCredentialKey] = images.BuildkitPullCredential
		data[harnessRegistryPullCredentialKey] = images.RegistryPullCredential
		data[harnessCodeServerPullCredentialKey] = images.CodeServerPullCredential
		data[harnessBrowserPullCredentialKey] = images.BrowserPullCredential
		data[harnessBrowserHeadlessPullCredentialKey] = images.BrowserHeadlessPullCredential
	})
}

// HarnessCapabilityResources is the fleet-wide CPU/memory sizing for each
// optional capability's own container -- same "no catalog/no per-instance
// override, read fresh on every Create/Update" reasoning as
// HarnessCapabilityImages. Buildkit alone gets a CPU limit (a real build
// can starve the node -- see values.yaml's own comment on
// buildkit.resources); registry/codeServer only get a memory limit, same
// asymmetry the main agent container's own resources already have (see
// AgentResourceDefault's doc comment).
type HarnessCapabilityResources struct {
	BuildkitRequestsCPU    string `json:"buildkitRequestsCpu"`
	BuildkitRequestsMemory string `json:"buildkitRequestsMemory"`
	BuildkitLimitsCPU      string `json:"buildkitLimitsCpu"`
	BuildkitLimitsMemory   string `json:"buildkitLimitsMemory"`

	RegistryRequestsCPU    string `json:"registryRequestsCpu"`
	RegistryRequestsMemory string `json:"registryRequestsMemory"`
	RegistryLimitsMemory   string `json:"registryLimitsMemory"`

	CodeServerRequestsCPU    string `json:"codeServerRequestsCpu"`
	CodeServerRequestsMemory string `json:"codeServerRequestsMemory"`
	CodeServerLimitsMemory   string `json:"codeServerLimitsMemory"`

	BrowserRequestsCPU    string `json:"browserRequestsCpu"`
	BrowserRequestsMemory string `json:"browserRequestsMemory"`
	BrowserLimitsMemory   string `json:"browserLimitsMemory"`

	BrowserHeadlessRequestsCPU    string `json:"browserHeadlessRequestsCpu"`
	BrowserHeadlessRequestsMemory string `json:"browserHeadlessRequestsMemory"`
	BrowserHeadlessLimitsMemory   string `json:"browserHeadlessLimitsMemory"`
}

// Hardcoded fallback when no admin override is saved -- same literals as
// charts/agenthive-instance/values.yaml's own defaults.
const (
	defaultBuildkitRequestsCPU    = "500m"
	defaultBuildkitRequestsMemory = "1Gi"
	defaultBuildkitLimitsCPU      = "2"
	defaultBuildkitLimitsMemory   = "4Gi"

	defaultRegistryRequestsCPU    = "50m"
	defaultRegistryRequestsMemory = "64Mi"
	defaultRegistryLimitsMemory   = "512Mi"

	defaultCodeServerRequestsCPU    = "100m"
	defaultCodeServerRequestsMemory = "256Mi"
	defaultCodeServerLimitsMemory   = "1Gi"

	defaultBrowserRequestsCPU    = "200m"
	defaultBrowserRequestsMemory = "512Mi"
	defaultBrowserLimitsMemory   = "2Gi"

	defaultBrowserHeadlessRequestsCPU    = "200m"
	defaultBrowserHeadlessRequestsMemory = "256Mi"
	defaultBrowserHeadlessLimitsMemory   = "1Gi"
)

const (
	harnessBuildkitRequestsCPUKey    = "harness.buildkit.resources.requestsCpu"
	harnessBuildkitRequestsMemoryKey = "harness.buildkit.resources.requestsMemory"
	harnessBuildkitLimitsCPUKey      = "harness.buildkit.resources.limitsCpu"
	harnessBuildkitLimitsMemoryKey   = "harness.buildkit.resources.limitsMemory"

	harnessRegistryRequestsCPUKey    = "harness.registry.resources.requestsCpu"
	harnessRegistryRequestsMemoryKey = "harness.registry.resources.requestsMemory"
	harnessRegistryLimitsMemoryKey   = "harness.registry.resources.limitsMemory"

	harnessCodeServerRequestsCPUKey    = "harness.codeServer.resources.requestsCpu"
	harnessCodeServerRequestsMemoryKey = "harness.codeServer.resources.requestsMemory"
	harnessCodeServerLimitsMemoryKey   = "harness.codeServer.resources.limitsMemory"

	harnessBrowserRequestsCPUKey    = "harness.browser.resources.requestsCpu"
	harnessBrowserRequestsMemoryKey = "harness.browser.resources.requestsMemory"
	harnessBrowserLimitsMemoryKey   = "harness.browser.resources.limitsMemory"

	harnessBrowserHeadlessRequestsCPUKey    = "harness.browserHeadless.resources.requestsCpu"
	harnessBrowserHeadlessRequestsMemoryKey = "harness.browserHeadless.resources.requestsMemory"
	harnessBrowserHeadlessLimitsMemoryKey   = "harness.browserHeadless.resources.limitsMemory"
)

// GetHarnessCapabilityResources returns the effective fleet-wide
// capability resources, falling back to the hardcoded defaults above
// field by field for anything never saved -- same contract as
// GetHarnessCapabilityImages.
func (s *AgentSettingsStore) GetHarnessCapabilityResources(ctx context.Context) (HarnessCapabilityResources, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return HarnessCapabilityResources{}, err
	}
	out := HarnessCapabilityResources{
		BuildkitRequestsCPU:    defaultBuildkitRequestsCPU,
		BuildkitRequestsMemory: defaultBuildkitRequestsMemory,
		BuildkitLimitsCPU:      defaultBuildkitLimitsCPU,
		BuildkitLimitsMemory:   defaultBuildkitLimitsMemory,

		RegistryRequestsCPU:    defaultRegistryRequestsCPU,
		RegistryRequestsMemory: defaultRegistryRequestsMemory,
		RegistryLimitsMemory:   defaultRegistryLimitsMemory,

		CodeServerRequestsCPU:    defaultCodeServerRequestsCPU,
		CodeServerRequestsMemory: defaultCodeServerRequestsMemory,
		CodeServerLimitsMemory:   defaultCodeServerLimitsMemory,

		BrowserRequestsCPU:    defaultBrowserRequestsCPU,
		BrowserRequestsMemory: defaultBrowserRequestsMemory,
		BrowserLimitsMemory:   defaultBrowserLimitsMemory,

		BrowserHeadlessRequestsCPU:    defaultBrowserHeadlessRequestsCPU,
		BrowserHeadlessRequestsMemory: defaultBrowserHeadlessRequestsMemory,
		BrowserHeadlessLimitsMemory:   defaultBrowserHeadlessLimitsMemory,
	}
	if v, ok := data[harnessBuildkitRequestsCPUKey]; ok && v != "" {
		out.BuildkitRequestsCPU = v
	}
	if v, ok := data[harnessBuildkitRequestsMemoryKey]; ok && v != "" {
		out.BuildkitRequestsMemory = v
	}
	if v, ok := data[harnessBuildkitLimitsCPUKey]; ok && v != "" {
		out.BuildkitLimitsCPU = v
	}
	if v, ok := data[harnessBuildkitLimitsMemoryKey]; ok && v != "" {
		out.BuildkitLimitsMemory = v
	}
	if v, ok := data[harnessRegistryRequestsCPUKey]; ok && v != "" {
		out.RegistryRequestsCPU = v
	}
	if v, ok := data[harnessRegistryRequestsMemoryKey]; ok && v != "" {
		out.RegistryRequestsMemory = v
	}
	if v, ok := data[harnessRegistryLimitsMemoryKey]; ok && v != "" {
		out.RegistryLimitsMemory = v
	}
	// Registry fleet settings moved to capability.registry.* (same pattern as code-server).
	if v := data["capability.registry.resources.requests.cpu"]; v != "" {
		out.RegistryRequestsCPU = v
	}
	if v := data["capability.registry.resources.requests.memory"]; v != "" {
		out.RegistryRequestsMemory = v
	}
	if v := data["capability.registry.resources.limits.memory"]; v != "" {
		out.RegistryLimitsMemory = v
	}
	if v := data["capability.code-server.resources.requests.cpu"]; v != "" {
		out.CodeServerRequestsCPU = v
	}
	if v := data["capability.code-server.resources.requests.memory"]; v != "" {
		out.CodeServerRequestsMemory = v
	}
	if v := data["capability.code-server.resources.limits.memory"]; v != "" {
		out.CodeServerLimitsMemory = v
	}
	if v, ok := data[harnessBrowserRequestsCPUKey]; ok && v != "" {
		out.BrowserRequestsCPU = v
	}
	if v, ok := data[harnessBrowserRequestsMemoryKey]; ok && v != "" {
		out.BrowserRequestsMemory = v
	}
	if v, ok := data[harnessBrowserLimitsMemoryKey]; ok && v != "" {
		out.BrowserLimitsMemory = v
	}
	if v, ok := data[harnessBrowserHeadlessRequestsCPUKey]; ok && v != "" {
		out.BrowserHeadlessRequestsCPU = v
	}
	if v, ok := data[harnessBrowserHeadlessRequestsMemoryKey]; ok && v != "" {
		out.BrowserHeadlessRequestsMemory = v
	}
	if v, ok := data[harnessBrowserHeadlessLimitsMemoryKey]; ok && v != "" {
		out.BrowserHeadlessLimitsMemory = v
	}
	return out, nil
}

// SetHarnessCapabilityResources saves the fleet-wide capability resources
// in one call -- the Harness page always sends back every field, same
// full-replace convention as SetHarnessCapabilityImages. Empty fields
// just mean "use the hardcoded default", so no validation is needed here.
func (s *AgentSettingsStore) SetHarnessCapabilityResources(ctx context.Context, r HarnessCapabilityResources) error {
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		data[harnessBuildkitRequestsCPUKey] = r.BuildkitRequestsCPU
		data[harnessBuildkitRequestsMemoryKey] = r.BuildkitRequestsMemory
		data[harnessBuildkitLimitsCPUKey] = r.BuildkitLimitsCPU
		data[harnessBuildkitLimitsMemoryKey] = r.BuildkitLimitsMemory
		data[harnessRegistryRequestsCPUKey] = r.RegistryRequestsCPU
		data[harnessRegistryRequestsMemoryKey] = r.RegistryRequestsMemory
		data[harnessRegistryLimitsMemoryKey] = r.RegistryLimitsMemory
		// Registry fleet settings are stored under capability.registry.*
		data["capability.registry.resources.requests.cpu"] = r.RegistryRequestsCPU
		data["capability.registry.resources.requests.memory"] = r.RegistryRequestsMemory
		data["capability.registry.resources.limits.memory"] = r.RegistryLimitsMemory
		// code-server fleet settings are stored under capability.code-server.*
		data["capability.code-server.resources.requests.cpu"] = r.CodeServerRequestsCPU
		data["capability.code-server.resources.requests.memory"] = r.CodeServerRequestsMemory
		data["capability.code-server.resources.limits.memory"] = r.CodeServerLimitsMemory
		data[harnessBrowserRequestsCPUKey] = r.BrowserRequestsCPU
		data[harnessBrowserRequestsMemoryKey] = r.BrowserRequestsMemory
		data[harnessBrowserLimitsMemoryKey] = r.BrowserLimitsMemory
		data[harnessBrowserHeadlessRequestsCPUKey] = r.BrowserHeadlessRequestsCPU
		data[harnessBrowserHeadlessRequestsMemoryKey] = r.BrowserHeadlessRequestsMemory
		data[harnessBrowserHeadlessLimitsMemoryKey] = r.BrowserHeadlessLimitsMemory
	})
}

// HarnessCapabilityLabels is the fleet-wide short label shown on each
// capability's hex in the Agents page's Hive map (see web/src/components/
// HiveMap.jsx's CAPABILITIES array, which this struct's fields line up
// with one-to-one) -- purely cosmetic, has no effect on what actually
// gets deployed, unlike HarnessCapabilityImages/Resources above.
// maxHexLabelLen caps each field so a long label can't overflow the
// hex shape it's centered in.
type HarnessCapabilityLabels struct {
	BuildkitLabel     string `json:"buildkitLabel"`
	RegistryLabel     string `json:"registryLabel"`
	K8sSandboxLabel   string `json:"k8sSandboxLabel"`
	K8sAwarenessLabel string `json:"k8sAwarenessLabel"`
	CodeServerLabel   string `json:"codeServerLabel"`
	BrowserLabel      string `json:"browserLabel"`
	// TerminalLabel is the hex label for the ttyd+tmux terminal on every
	// agent type -- optional for opencode (opencodeTerminalEnabled), always
	// on for agent types whose profile sets TerminalAlwaysOn (Claude
	// Code, Codex CLI). Stored as harnessTerminalLabelKey; a value saved
	// under the pre-#34 harnessLegacyOpencodeTerminalLabelKey is still
	// read as a fallback so an earlier customization isn't lost.
	TerminalLabel string `json:"terminalLabel"`
	// ToolboxLabel is the hex label for the full agent-tools toolbox
	// (issue #102), drawn on every instance that has it on.
	ToolboxLabel string `json:"toolboxLabel"`
}

// maxHexLabelLen is the longest a hex label can be -- long enough for
// something like "K8SSBX", short enough to still fit inside the hex at
// the Hive map's fixed hex size.
const maxHexLabelLen = 6

// Hardcoded fallback when no admin override is saved -- the same literal
// abbreviations the Hive map used before this was overridable.
const (
	defaultBuildkitLabel     = "BK"
	defaultRegistryLabel     = "REG"
	defaultK8sSandboxLabel   = "SBX"
	defaultK8sAwarenessLabel = "K8S"
	defaultCodeServerLabel   = "IDE"
	defaultBrowserLabel      = "WEB"
	defaultTerminalLabel     = "TTY"
	defaultToolboxLabel      = "TOOLS"
)

const (
	harnessBuildkitLabelKey     = "harness.labels.buildkit"
	harnessRegistryLabelKey     = "harness.labels.registry"
	harnessK8sSandboxLabelKey   = "harness.labels.k8sSandbox"
	harnessK8sAwarenessLabelKey = "harness.labels.k8sAwareness"
	harnessCodeServerLabelKey   = "harness.labels.codeServer"
	harnessBrowserLabelKey      = "harness.labels.browser"
	harnessTerminalLabelKey     = "harness.labels.terminal"
	harnessToolboxLabelKey      = "harness.labels.toolbox"
	// harnessLegacyOpencodeTerminalLabelKey is where the terminal label
	// lived when it was opencode-only (before issue #34). Read as a
	// fallback, and removed once a save writes harnessTerminalLabelKey.
	harnessLegacyOpencodeTerminalLabelKey = "harness.labels.opencodeTerminal"
)

// GetHarnessCapabilityLabels returns the effective fleet-wide hex labels,
// falling back to the hardcoded defaults above field by field for
// anything never saved -- same contract as GetHarnessCapabilityImages.
func (s *AgentSettingsStore) GetHarnessCapabilityLabels(ctx context.Context) (HarnessCapabilityLabels, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return HarnessCapabilityLabels{}, err
	}
	out := HarnessCapabilityLabels{
		BuildkitLabel:     defaultBuildkitLabel,
		RegistryLabel:     defaultRegistryLabel,
		K8sSandboxLabel:   defaultK8sSandboxLabel,
		K8sAwarenessLabel: defaultK8sAwarenessLabel,
		CodeServerLabel:   defaultCodeServerLabel,
		BrowserLabel:      defaultBrowserLabel,
		TerminalLabel:     defaultTerminalLabel,
		ToolboxLabel:      defaultToolboxLabel,
	}
	if v, ok := data[harnessToolboxLabelKey]; ok && v != "" {
		out.ToolboxLabel = v
	}
	if v, ok := data[harnessBuildkitLabelKey]; ok && v != "" {
		out.BuildkitLabel = v
	}
	if v, ok := data[harnessRegistryLabelKey]; ok && v != "" {
		out.RegistryLabel = v
	}
	if v, ok := data[harnessK8sSandboxLabelKey]; ok && v != "" {
		out.K8sSandboxLabel = v
	}
	if v, ok := data[harnessK8sAwarenessLabelKey]; ok && v != "" {
		out.K8sAwarenessLabel = v
	}
	if v := data["capability.code-server.label"]; v != "" {
		out.CodeServerLabel = v
	}
	if v, ok := data[harnessBrowserLabelKey]; ok && v != "" {
		out.BrowserLabel = v
	}
	if v, ok := data[harnessTerminalLabelKey]; ok && v != "" {
		out.TerminalLabel = v
	} else if _, saved := data[harnessTerminalLabelKey]; !saved {
		// Never saved under the new key yet: carry forward a label
		// customized back when it was the opencode-terminal label.
		if v := data[harnessLegacyOpencodeTerminalLabelKey]; v != "" {
			out.TerminalLabel = v
		}
	}
	return out, nil
}

// SetHarnessCapabilityLabels saves the fleet-wide hex labels in one call --
// the Harness page always sends back every field, same full-replace
// convention as SetHarnessCapabilityImages. Empty fields mean "use the
// hardcoded default"; non-empty fields longer than maxHexLabelLen are
// rejected so an admin can't save a label that would overflow its hex.
func (s *AgentSettingsStore) SetHarnessCapabilityLabels(ctx context.Context, labels HarnessCapabilityLabels) error {
	fields := map[string]string{
		"buildkit label":      labels.BuildkitLabel,
		"registry label":      labels.RegistryLabel,
		"k8s-sandbox label":   labels.K8sSandboxLabel,
		"k8s-awareness label": labels.K8sAwarenessLabel,
		"code-server label":   labels.CodeServerLabel,
		"browser label":       labels.BrowserLabel,
		"terminal label":      labels.TerminalLabel,
		"toolbox label":       labels.ToolboxLabel,
	}
	for name, v := range fields {
		if len(v) > maxHexLabelLen {
			return fmt.Errorf("%s: %q is longer than %d characters", name, v, maxHexLabelLen)
		}
	}

	return s.updateConfigMapData(ctx, func(data map[string]string) {
		data[harnessBuildkitLabelKey] = labels.BuildkitLabel
		data[harnessRegistryLabelKey] = labels.RegistryLabel
		data[harnessK8sSandboxLabelKey] = labels.K8sSandboxLabel
		data[harnessK8sAwarenessLabelKey] = labels.K8sAwarenessLabel
		data["capability.code-server.label"] = labels.CodeServerLabel
		data[harnessBrowserLabelKey] = labels.BrowserLabel
		data[harnessTerminalLabelKey] = labels.TerminalLabel
		data[harnessToolboxLabelKey] = labels.ToolboxLabel
		delete(data, harnessLegacyOpencodeTerminalLabelKey)
	})
}

// updateConfigMapData is the one Get-or-Create-then-Update dance every
// setting in this file needs against the single shared agentSettings
// ConfigMap -- mutate applies the caller's changes to cm.Data (creating
// the map if this is the first write of any kind), and the whole
// read-modify-write retries on a 409 Conflict instead of surfacing it to
// the caller.
//
// This ConfigMap backs a dozen independent Settings/Harness tiles, and
// two saves landing close together is a real, observed scenario, not a
// hypothetical to defend against: the Harness Capabilities card's own
// combined images+resources save does two sequential writes to it on
// every click, and a second click (even on a different card, while the
// first is still in flight) used to reach the browser as "Operation
// cannot be fulfilled on configmaps \"agent-settings\": the object has
// been modified; please apply your changes to the latest version and
// try again" -- retrying here instead means the frontend no longer has
// to serialize unrelated saves against each other just to avoid that.
func (s *AgentSettingsStore) updateConfigMapData(ctx context.Context, mutate func(data map[string]string)) error {
	return s.updateConfigMapDataWithError(ctx, func(data map[string]string) error {
		mutate(data)
		return nil
	})
}

func (s *AgentSettingsStore) updateConfigMapDataWithError(ctx context.Context, mutate func(data map[string]string) error) error {
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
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
			if err := mutate(cm.Data); err != nil {
				return err
			}
			// Stamp updatedBy/updatedAt annotation (issue #223)
			if actor := ActorFrom(ctx); actor != "" {
				if cm.Annotations == nil {
					cm.Annotations = map[string]string{}
				}
				stampTime := time.Now().UTC().Format(time.RFC3339)
				stampMap := make(map[string]map[string]string)
				for k := range cm.Data {
					stampMap[k] = map[string]string{"by": actor, "at": stampTime}
				}
				raw, _ := json.Marshal(stampMap)
				cm.Annotations[settingsUpdatedAnnotation] = string(raw)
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
		// Snapshot data before mutation to detect which keys changed.
		before := make(map[string]string, len(cm.Data))
		for k, v := range cm.Data {
			before[k] = v
		}
		if err := mutate(cm.Data); err != nil {
			return err
		}
		// Stamp updatedBy/updatedAt annotation (issue #223) — per-key map.
		if actor := ActorFrom(ctx); actor != "" {
			if cm.Annotations == nil {
				cm.Annotations = map[string]string{}
			}
			// Load existing stamp map
			var stampMap map[string]map[string]string
			if raw := cm.Annotations[settingsUpdatedAnnotation]; raw != "" {
				_ = json.Unmarshal([]byte(raw), &stampMap)
			}
			if stampMap == nil {
				stampMap = make(map[string]map[string]string)
			}
			stampTime := time.Now().UTC().Format(time.RFC3339)
			// Find changed keys (new or modified)
			for k := range cm.Data {
				if cm.Data[k] != before[k] {
					stampMap[k] = map[string]string{"by": actor, "at": stampTime}
				}
			}
			raw, _ := json.Marshal(stampMap)
			cm.Annotations[settingsUpdatedAnnotation] = string(raw)
		}
		_, err = s.client.CoreV1().ConfigMaps(s.namespace).Update(ctx, cm, metav1.UpdateOptions{})
		return err
	})
}

// setJSONKey writes one pre-encoded JSON value into agentSettingsConfigMapName
// under key -- the shared JSON-blob setting (agent tools images, LLM
// endpoints) convention, on top of updateConfigMapData above.
func (s *AgentSettingsStore) setJSONKey(ctx context.Context, key, value string) error {
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		data[key] = value
	})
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
	// PodSecurityLevel: the PSA enforcement level for the sandbox namespace.
	// "restricted" (default) or "baseline". When changed, all existing
	// sandbox namespaces are re-labeled to match.
	PodSecurityLevel string `json:"podSecurityLevel"`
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
	PodSecurityLevel:     "restricted",
}

const (
	k8sSandboxQuotaMaxPodsKey         = "k8sSandbox.quota.maxPods"
	k8sSandboxQuotaCPURequestsKey     = "k8sSandbox.quota.cpuRequests"
	k8sSandboxQuotaMemoryRequestsKey  = "k8sSandbox.quota.memoryRequests"
	k8sSandboxQuotaMemoryLimitsKey    = "k8sSandbox.quota.memoryLimits"
	k8sSandboxQuotaStorageRequestsKey = "k8sSandbox.quota.storageRequests"
	k8sSandboxQuotaMaxPVCsKey         = "k8sSandbox.quota.maxPvcs"
	k8sSandboxAutoDeleteNamespaceKey  = "k8sSandbox.autoDeleteNamespace"
	k8sSandboxPodSecurityLevelKey     = "k8sSandbox.podSecurityLevel"
)

// Legacy sandbox.* keys (alias for backward compatibility).
// Dual-write: new writes go to both k8sSandbox.* and sandbox.*.
// Startup migration: if sandbox.* exists but k8sSandbox.* doesn't,
// copy sandbox.* → k8sSandbox.*.
var k8sSandboxAliasPairs = []struct {
	legacy    string
	canonical string
}{
	{"sandbox.quota.maxPods", k8sSandboxQuotaMaxPodsKey},
	{"sandbox.quota.cpuRequests", k8sSandboxQuotaCPURequestsKey},
	{"sandbox.quota.memoryRequests", k8sSandboxQuotaMemoryRequestsKey},
	{"sandbox.quota.memoryLimits", k8sSandboxQuotaMemoryLimitsKey},
	{"sandbox.quota.storageRequests", k8sSandboxQuotaStorageRequestsKey},
	{"sandbox.quota.maxPvcs", k8sSandboxQuotaMaxPVCsKey},
	{"sandbox.autoDeleteNamespace", k8sSandboxAutoDeleteNamespaceKey},
	{"sandbox.podSecurityLevel", k8sSandboxPodSecurityLevelKey},
}

// BuildkitIsolationSettings is the fleet-wide configuration for buildkitd
// isolation mode — see plan v2, correction 6.
type BuildkitIsolationSettings struct {
	// Isolation: "rootless" (default), "kata", or "privileged".
	Isolation string `json:"isolation"`
	// UserNamespace: when true (default), buildkitd runs with
	// hostUsers: false (requires Kubernetes >= 1.33 + runtime support).
	UserNamespace bool `json:"userNamespace"`
	// RuntimeClassName: required when Isolation is "kata"; must be a
	// RuntimeClass that exists on the cluster.
	RuntimeClassName string `json:"runtimeClassName"`
}

// defaultBuildkitIsolationSettings — rootless, user namespace on, no
// RuntimeClass (kata is opt-in).
var defaultBuildkitIsolationSettings = BuildkitIsolationSettings{
	Isolation:     "rootless",
	UserNamespace: true,
}

const (
	buildkitIsolationKey        = "buildkit.isolation"
	buildkitUserNamespaceKey    = "buildkit.userNamespace"
	buildkitRuntimeClassNameKey = "buildkit.runtimeClassName"
)

// UserFieldGatingSettings controls which instance fields non-admin users
// may set (issue #228). Defaults are all false/empty, meaning non-admins
// can only use defaults and de-escalate existing gated fields. Admin
// changes settings with PUT, but anyone may GET the values so dialogs can
// adjust their UI.
type UserFieldGatingSettings struct {
	AuthMode               string   `json:"-"`
	AllowHostnameOverrides bool     `json:"allowHostnameOverrides"`
	AllowBuildkit          bool     `json:"allowBuildkit"`
	AllowK8sSandbox        bool     `json:"allowK8sSandbox"`
	AllowedRuntimeClasses  []string `json:"allowedRuntimeClasses"`
	DefaultRuntimeClass    string   `json:"defaultRuntimeClass"`
}

var defaultUserFieldGatingSettings = UserFieldGatingSettings{}

const (
	userGatingAllowHostnameOverrides = "userGating.allowHostnameOverrides"
	userGatingAllowBuildkit          = "userGating.allowBuildkit"
	userGatingAllowK8sSandbox        = "userGating.allowK8sSandbox"
	userGatingAllowedRuntimeClasses  = "userGating.allowedRuntimeClasses"
	userGatingDefaultRuntimeClass    = "userGating.defaultRuntimeClass"
)

// GetUserFieldGatingSettings returns the effective user-field-gating
// configuration, falling back to defaults (all false/empty) for anything
// never saved.
func (s *AgentSettingsStore) GetUserFieldGatingSettings(ctx context.Context) (UserFieldGatingSettings, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return UserFieldGatingSettings{}, err
	}
	out := defaultUserFieldGatingSettings
	if v, ok := data[userGatingAllowHostnameOverrides]; ok && v != "" {
		out.AllowHostnameOverrides = v == "true"
	}
	if v, ok := data[userGatingAllowBuildkit]; ok && v != "" {
		out.AllowBuildkit = v == "true"
	}
	if v, ok := data[userGatingAllowK8sSandbox]; ok && v != "" {
		out.AllowK8sSandbox = v == "true"
	}
	if raw, ok := data[userGatingAllowedRuntimeClasses]; ok && raw != "" {
		var classes []string
		if err := json.Unmarshal([]byte(raw), &classes); err != nil {
			return UserFieldGatingSettings{}, fmt.Errorf("decoding allowed runtime classes: %w", err)
		}
		out.AllowedRuntimeClasses = classes
	}
	if v, ok := data[userGatingDefaultRuntimeClass]; ok {
		out.DefaultRuntimeClass = v
	}
	return out, nil
}

// SetUserFieldGatingSettings saves the fleet-wide user-field-gating
// configuration in one call.
func (s *AgentSettingsStore) SetUserFieldGatingSettings(ctx context.Context, settings UserFieldGatingSettings) error {
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		data[userGatingAllowHostnameOverrides] = strconv.FormatBool(settings.AllowHostnameOverrides)
		data[userGatingAllowBuildkit] = strconv.FormatBool(settings.AllowBuildkit)
		data[userGatingAllowK8sSandbox] = strconv.FormatBool(settings.AllowK8sSandbox)
		raw, err := json.Marshal(settings.AllowedRuntimeClasses)
		if err != nil {
			raw = []byte("[]")
		}
		data[userGatingAllowedRuntimeClasses] = string(raw)
		data[userGatingDefaultRuntimeClass] = settings.DefaultRuntimeClass
	})
}

// GetK8sSandboxSettings returns the fleet-wide k8s-sandbox configuration,
// falling back to defaultK8sSandboxSettings field by field for anything
// never saved -- callers never need a separate "is there an override"
// branch, same as GetAll/GetStorageClassName. Also checks the legacy
// sandbox.* keys for backward compatibility.
func (s *AgentSettingsStore) GetK8sSandboxSettings(ctx context.Context) (K8sSandboxSettings, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return K8sSandboxSettings{}, err
	}
	out := defaultK8sSandboxSettings
	// Helper: read from canonical key first, fall back to legacy alias.
	read := func(canonical, legacy string) (string, bool) {
		if v, ok := data[canonical]; ok && v != "" {
			return v, true
		}
		if v, ok := data[legacy]; ok && v != "" {
			return v, true
		}
		return "", false
	}
	if v, ok := read(k8sSandboxQuotaMaxPodsKey, "sandbox.quota.maxPods"); ok {
		out.QuotaMaxPods = v
	}
	if v, ok := read(k8sSandboxQuotaCPURequestsKey, "sandbox.quota.cpuRequests"); ok {
		out.QuotaCPURequests = v
	}
	if v, ok := read(k8sSandboxQuotaMemoryRequestsKey, "sandbox.quota.memoryRequests"); ok {
		out.QuotaMemoryRequests = v
	}
	if v, ok := read(k8sSandboxQuotaMemoryLimitsKey, "sandbox.quota.memoryLimits"); ok {
		out.QuotaMemoryLimits = v
	}
	if v, ok := read(k8sSandboxQuotaStorageRequestsKey, "sandbox.quota.storageRequests"); ok {
		out.QuotaStorageRequests = v
	}
	if v, ok := read(k8sSandboxQuotaMaxPVCsKey, "sandbox.quota.maxPvcs"); ok {
		out.QuotaMaxPVCs = v
	}
	if v, ok := read(k8sSandboxAutoDeleteNamespaceKey, "sandbox.autoDeleteNamespace"); ok {
		out.AutoDeleteNamespace = v == "true"
	}
	if v, ok := read(k8sSandboxPodSecurityLevelKey, "sandbox.podSecurityLevel"); ok {
		out.PodSecurityLevel = v
	}
	return out, nil
}

// SetK8sSandboxSettings saves the fleet-wide k8s-sandbox configuration in
// one call -- the Settings panel always sends back every field, same
// pattern as SetAgentDefaults. Dual-write: writes to both k8sSandbox.*
// and sandbox.* keys for backward compatibility.
func (s *AgentSettingsStore) SetK8sSandboxSettings(ctx context.Context, settings K8sSandboxSettings) error {
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		// Canonical keys.
		data[k8sSandboxQuotaMaxPodsKey] = settings.QuotaMaxPods
		data[k8sSandboxQuotaCPURequestsKey] = settings.QuotaCPURequests
		data[k8sSandboxQuotaMemoryRequestsKey] = settings.QuotaMemoryRequests
		data[k8sSandboxQuotaMemoryLimitsKey] = settings.QuotaMemoryLimits
		data[k8sSandboxQuotaStorageRequestsKey] = settings.QuotaStorageRequests
		data[k8sSandboxQuotaMaxPVCsKey] = settings.QuotaMaxPVCs
		data[k8sSandboxAutoDeleteNamespaceKey] = strconv.FormatBool(settings.AutoDeleteNamespace)
		data[k8sSandboxPodSecurityLevelKey] = settings.PodSecurityLevel
		// Legacy aliases (dual-write for backward compatibility).
		data["sandbox.quota.maxPods"] = settings.QuotaMaxPods
		data["sandbox.quota.cpuRequests"] = settings.QuotaCPURequests
		data["sandbox.quota.memoryRequests"] = settings.QuotaMemoryRequests
		data["sandbox.quota.memoryLimits"] = settings.QuotaMemoryLimits
		data["sandbox.quota.storageRequests"] = settings.QuotaStorageRequests
		data["sandbox.quota.maxPvcs"] = settings.QuotaMaxPVCs
		data["sandbox.autoDeleteNamespace"] = strconv.FormatBool(settings.AutoDeleteNamespace)
		data["sandbox.podSecurityLevel"] = settings.PodSecurityLevel
	})
}

// CapabilityNamespaceDefaults holds the fleet-wide default ResourceQuota
// and LimitRange values applied to every extension capability namespace
// (k8s-sandbox uses K8sSandboxSettings instead). Defaults match what
// ensureCapabilityNamespace applies today: the sandbox quota defaults
// for the quota, and the ProvisionerConfig's LimitRange defaults for
// the limitRange.
type CapabilityNamespaceDefaults struct {
	// Quota fields (same shape as K8sSandboxSettings quota).
	QuotaMaxPods         string `json:"quotaMaxPods"`
	QuotaCPURequests     string `json:"quotaCpuRequests"`
	QuotaMemoryRequests  string `json:"quotaMemoryRequests"`
	QuotaMemoryLimits    string `json:"quotaMemoryLimits"`
	QuotaStorageRequests string `json:"quotaStorageRequests"`
	QuotaMaxPVCs         string `json:"quotaMaxPvcs"`

	// LimitRange defaults.
	DefaultRequestCPU    string `json:"defaultRequestCpu"`
	DefaultRequestMemory string `json:"defaultRequestMemory"`
	DefaultLimitMemory   string `json:"defaultLimitMemory"`
}

// defaultCapabilityNamespaceDefaults — quota matches the sandbox defaults;
// LimitRange matches ProvisionerConfig's own defaults (250m/512Mi/2Gi).
var defaultCapabilityNamespaceDefaults = CapabilityNamespaceDefaults{
	QuotaMaxPods:         "10",
	QuotaCPURequests:     "4",
	QuotaMemoryRequests:  "8Gi",
	QuotaMemoryLimits:    "16Gi",
	QuotaStorageRequests: "50Gi",
	QuotaMaxPVCs:         "10",
	DefaultRequestCPU:    "250m",
	DefaultRequestMemory: "512Mi",
	DefaultLimitMemory:   "2Gi",
}

const (
	capNSQuotaMaxPodsKey         = "capabilityNS.quota.maxPods"
	capNSQuotaCPURequestsKey     = "capabilityNS.quota.cpuRequests"
	capNSQuotaMemoryRequestsKey  = "capabilityNS.quota.memoryRequests"
	capNSQuotaMemoryLimitsKey    = "capabilityNS.quota.memoryLimits"
	capNSQuotaStorageRequestsKey = "capabilityNS.quota.storageRequests"
	capNSQuotaMaxPVCsKey         = "capabilityNS.quota.maxPvcs"
	capNSLimitDefaultCPUKey      = "capabilityNS.limits.defaultRequestCpu"
	capNSLimitDefaultMemReqKey   = "capabilityNS.limits.defaultRequestMemory"
	capNSLimitDefaultMemLimKey   = "capabilityNS.limits.defaultLimitMemory"
)

// GetCapabilityNamespaceDefaults returns the fleet-wide default quota and
// LimitRange for extension capability namespaces, falling back to the
// hardcoded defaults field by field.
func (s *AgentSettingsStore) GetCapabilityNamespaceDefaults(ctx context.Context) (CapabilityNamespaceDefaults, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return CapabilityNamespaceDefaults{}, err
	}
	out := defaultCapabilityNamespaceDefaults
	if v, ok := data[capNSQuotaMaxPodsKey]; ok && v != "" {
		out.QuotaMaxPods = v
	}
	if v, ok := data[capNSQuotaCPURequestsKey]; ok && v != "" {
		out.QuotaCPURequests = v
	}
	if v, ok := data[capNSQuotaMemoryRequestsKey]; ok && v != "" {
		out.QuotaMemoryRequests = v
	}
	if v, ok := data[capNSQuotaMemoryLimitsKey]; ok && v != "" {
		out.QuotaMemoryLimits = v
	}
	if v, ok := data[capNSQuotaStorageRequestsKey]; ok && v != "" {
		out.QuotaStorageRequests = v
	}
	if v, ok := data[capNSQuotaMaxPVCsKey]; ok && v != "" {
		out.QuotaMaxPVCs = v
	}
	if v, ok := data[capNSLimitDefaultCPUKey]; ok && v != "" {
		out.DefaultRequestCPU = v
	}
	if v, ok := data[capNSLimitDefaultMemReqKey]; ok && v != "" {
		out.DefaultRequestMemory = v
	}
	if v, ok := data[capNSLimitDefaultMemLimKey]; ok && v != "" {
		out.DefaultLimitMemory = v
	}
	return out, nil
}

// SetCapabilityNamespaceDefaults saves the fleet-wide capability namespace
// defaults. Validates every value with resource.ParseQuantity (pods and
// PVCs must be integers > 0) and returns an error naming the field.
func (s *AgentSettingsStore) SetCapabilityNamespaceDefaults(ctx context.Context, settings CapabilityNamespaceDefaults) error {
	// Validate quota fields.
	quotaFields := map[string]string{
		"quotaMaxPods":         settings.QuotaMaxPods,
		"quotaCpuRequests":     settings.QuotaCPURequests,
		"quotaMemoryRequests":  settings.QuotaMemoryRequests,
		"quotaMemoryLimits":    settings.QuotaMemoryLimits,
		"quotaStorageRequests": settings.QuotaStorageRequests,
		"quotaMaxPvcs":         settings.QuotaMaxPVCs,
	}
	for name, v := range quotaFields {
		if v == "" {
			continue
		}
		qty, err := resource.ParseQuantity(v)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		// pods and pvcs must be positive integers
		if name == "quotaMaxPods" || name == "quotaMaxPvcs" {
			if qty.Sign() != 1 {
				return fmt.Errorf("%s: must be a positive integer", name)
			}
			if qty.MilliValue()%(1000) != 0 {
				return fmt.Errorf("%s: must be a positive integer", name)
			}
		}
	}
	// Validate LimitRange fields.
	limitFields := map[string]string{
		"defaultRequestCpu":    settings.DefaultRequestCPU,
		"defaultRequestMemory": settings.DefaultRequestMemory,
		"defaultLimitMemory":   settings.DefaultLimitMemory,
	}
	for name, v := range limitFields {
		if v == "" {
			continue
		}
		if _, err := resource.ParseQuantity(v); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}

	return s.updateConfigMapData(ctx, func(data map[string]string) {
		data[capNSQuotaMaxPodsKey] = settings.QuotaMaxPods
		data[capNSQuotaCPURequestsKey] = settings.QuotaCPURequests
		data[capNSQuotaMemoryRequestsKey] = settings.QuotaMemoryRequests
		data[capNSQuotaMemoryLimitsKey] = settings.QuotaMemoryLimits
		data[capNSQuotaStorageRequestsKey] = settings.QuotaStorageRequests
		data[capNSQuotaMaxPVCsKey] = settings.QuotaMaxPVCs
		data[capNSLimitDefaultCPUKey] = settings.DefaultRequestCPU
		data[capNSLimitDefaultMemReqKey] = settings.DefaultRequestMemory
		data[capNSLimitDefaultMemLimKey] = settings.DefaultLimitMemory
	})
}

// MigrateSandboxSettingsAliases copies sandbox.* keys to k8sSandbox.*
// if the canonical key doesn't exist yet. Called once at startup.
// Idempotent: safe to call every time.
func (s *AgentSettingsStore) MigrateSandboxSettingsAliases(ctx context.Context) error {

	data, err := s.rawOverrides(ctx)
	if err != nil {
		return err
	}
	needsUpdate := false
	for _, pair := range k8sSandboxAliasPairs {
		if _, hasCanonical := data[pair.canonical]; hasCanonical {
			continue
		}
		if v, hasLegacy := data[pair.legacy]; hasLegacy && v != "" {
			needsUpdate = true
			break
		}
	}
	if !needsUpdate {
		return nil
	}
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		for _, pair := range k8sSandboxAliasPairs {
			if _, hasCanonical := data[pair.canonical]; hasCanonical {
				continue
			}
			if v, hasLegacy := data[pair.legacy]; hasLegacy && v != "" {
				data[pair.canonical] = v
			}
		}
	})
}

// MigrateRegistrySettingsAliases copies harness.registry.* keys to
// capability.registry.* if the canonical key doesn't exist yet.
// Called once at startup. Idempotent: safe to call every time.
func (s *AgentSettingsStore) MigrateRegistrySettingsAliases(ctx context.Context) error {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return err
	}
	needsUpdate := false
	for _, pair := range registryAliasPairs {
		if _, hasCanonical := data[pair.canonical]; hasCanonical {
			continue
		}
		if v, hasLegacy := data[pair.legacy]; hasLegacy && v != "" {
			needsUpdate = true
			break
		}
	}
	if !needsUpdate {
		return nil
	}
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		for _, pair := range registryAliasPairs {
			if _, hasCanonical := data[pair.canonical]; hasCanonical {
				continue
			}
			if v, hasLegacy := data[pair.legacy]; hasLegacy && v != "" {
				data[pair.canonical] = v
			}
		}
	})
}

// MigrateLegacyBrowserImage removes a saved pre-v0.6.1 browser image
// (jlesage/*, the old default the Harness page stored with every save) so
// every reader -- the Harness page, the capability catalog's fleet
// settings, instance rendering -- sees the agenthive-browser default. The
// old image runs as root and can't start in the restricted namespaces
// browser instances get since #317. Called once at startup; idempotent. A
// custom non-jlesage image is left alone.
func (s *AgentSettingsStore) MigrateLegacyBrowserImage(ctx context.Context) error {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return err
	}
	if !isLegacyBrowserImage(data[harnessBrowserRepositoryKey]) {
		return nil
	}
	log.Printf("settings: dropping the saved pre-v0.6.1 browser image %q (%q); using the agenthive-browser default", data[harnessBrowserRepositoryKey], data[harnessBrowserTagKey])
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		if isLegacyBrowserImage(data[harnessBrowserRepositoryKey]) {
			delete(data, harnessBrowserRepositoryKey)
			delete(data, harnessBrowserTagKey)
		}
	})
}

// legacyCodeServerImages are code-server images that earlier releases used
// as their built-in default and that may have been saved into the settings
// ConfigMap: the pre-v0.6.5 Harness page stored every image with each save.
// None of them works with the full-home IDE volume from v0.9.1 (#1127): they
// can't move the volume's old contents, and their terminal is broken.
var legacyCodeServerImages = map[string]string{
	"codercom/code-server":                      "4.140.0",
	"ghcr.io/vadimzharov/agenthive-code-server": "v0.1.0",
}

func isLegacyCodeServerImage(repo, tag string) bool {
	r := strings.TrimPrefix(strings.TrimPrefix(repo, "docker.io/"), "index.docker.io/")
	want, ok := legacyCodeServerImages[r]
	return ok && tag == want
}

// MigrateLegacyCodeServerImage removes a saved code-server image that is
// exactly an earlier built-in default (#1134), so every reader sees the
// code-server definition's current default. Called once at startup;
// idempotent. Any other saved image, including another tag of the same
// repository, is left alone.
func (s *AgentSettingsStore) MigrateLegacyCodeServerImage(ctx context.Context) error {
	const repoKey, tagKey = "capability.code-server.image.repository", "capability.code-server.image.tag"
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return err
	}
	if !isLegacyCodeServerImage(data[repoKey], data[tagKey]) {
		return nil
	}
	log.Printf("settings: dropping the saved code-server image %q:%q, an earlier default; using the code-server definition's default", data[repoKey], data[tagKey])
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		if isLegacyCodeServerImage(data[repoKey], data[tagKey]) {
			delete(data, repoKey)
			delete(data, tagKey)
		}
	})
}

var registryAliasPairs = []struct {
	legacy    string
	canonical string
}{
	{harnessRegistryRepositoryKey, "capability.registry.image.repository"},
	{harnessRegistryTagKey, "capability.registry.image.tag"},
	{harnessRegistryRequestsCPUKey, "capability.registry.resources.requests.cpu"},
	{harnessRegistryRequestsMemoryKey, "capability.registry.resources.requests.memory"},
	{harnessRegistryLimitsMemoryKey, "capability.registry.resources.limits.memory"},
}

// GetBuildkitIsolationSettings returns the fleet-wide buildkit isolation
// configuration, falling back to defaultBuildkitIsolationSettings field by
// field for anything never saved.
func (s *AgentSettingsStore) GetBuildkitIsolationSettings(ctx context.Context) (BuildkitIsolationSettings, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return BuildkitIsolationSettings{}, err
	}
	out := defaultBuildkitIsolationSettings
	if v, ok := data[buildkitIsolationKey]; ok && v != "" {
		out.Isolation = v
	}
	if v, ok := data[buildkitUserNamespaceKey]; ok && v != "" {
		out.UserNamespace = v == "true"
	}
	if v, ok := data[buildkitRuntimeClassNameKey]; ok {
		out.RuntimeClassName = v
	}
	return out, nil
}

// SetBuildkitIsolationSettings saves the fleet-wide buildkit isolation
// configuration. The caller must validate the settings first.
func (s *AgentSettingsStore) SetBuildkitIsolationSettings(ctx context.Context, settings BuildkitIsolationSettings) error {
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		data[buildkitIsolationKey] = settings.Isolation
		data[buildkitUserNamespaceKey] = strconv.FormatBool(settings.UserNamespace)
		data[buildkitRuntimeClassNameKey] = settings.RuntimeClassName
	})
}

var capabilityFleetSettingKeys = map[string]bool{
	harnessBuildkitRepositoryKey: true, harnessBuildkitTagKey: true,
	harnessRegistryRepositoryKey: true, harnessRegistryTagKey: true,
	harnessCodeServerRepositoryKey: true, harnessCodeServerTagKey: true,
	harnessBrowserRepositoryKey: true, harnessBrowserTagKey: true,
	harnessBuildkitRequestsCPUKey: true, harnessBuildkitRequestsMemoryKey: true,
	harnessBuildkitLimitsCPUKey: true, harnessBuildkitLimitsMemoryKey: true,
	harnessRegistryRequestsCPUKey: true, harnessRegistryRequestsMemoryKey: true,
	harnessRegistryLimitsMemoryKey:  true,
	harnessCodeServerRequestsCPUKey: true, harnessCodeServerRequestsMemoryKey: true,
	harnessCodeServerLimitsMemoryKey: true,
	harnessBrowserRequestsCPUKey:     true, harnessBrowserRequestsMemoryKey: true,
	harnessBrowserLimitsMemoryKey: true,
	harnessBuildkitLabelKey:       true, harnessRegistryLabelKey: true,
	harnessK8sSandboxLabelKey: true, harnessK8sAwarenessLabelKey: true,
	harnessCodeServerLabelKey: true, harnessBrowserLabelKey: true,
	harnessTerminalLabelKey: true, harnessToolboxLabelKey: true,
	buildkitIsolationKey: true, buildkitUserNamespaceKey: true, buildkitRuntimeClassNameKey: true,
	k8sSandboxQuotaMaxPodsKey: true, k8sSandboxQuotaCPURequestsKey: true,
	k8sSandboxQuotaMemoryRequestsKey: true, k8sSandboxQuotaMemoryLimitsKey: true,
	k8sSandboxQuotaStorageRequestsKey: true, k8sSandboxQuotaMaxPVCsKey: true,
	k8sSandboxAutoDeleteNamespaceKey: true, k8sSandboxPodSecurityLevelKey: true,
	// New capability.registry.* keys.
	"capability.registry.image.repository": true, "capability.registry.image.tag": true,
	"capability.registry.resources.requests.cpu": true, "capability.registry.resources.requests.memory": true,
	"capability.registry.resources.limits.memory":    true,
	"capability.agenthive-access.defaultMaxChildren": true,
	"capability.agenthive-access.maxChildrenLimit":   true,
	"capability.agenthive-access.finishedChildTTL":   true,
	"capability.agenthive-access.apiURL":             true,
	"capability.buildkit.defaultBuildEgressPresets":  true,
	"capability.buildkit.ownersMayChangeBuildEgress": true,
}

func (s *AgentSettingsStore) PatchCapabilityFleetSettings(ctx context.Context, patches map[string]string, removalSets ...[]string) error {

	for key := range patches {
		if !capabilityFleetSettingKeys[key] {
			return fmt.Errorf("unsupported capability fleet setting key %q", key)
		}
	}
	for _, keys := range removalSets {
		for _, key := range keys {
			if !capabilityFleetSettingKeys[key] {
				return fmt.Errorf("unsupported capability fleet setting key %q", key)
			}
		}
	}
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		for key, value := range patches {
			data[key] = value
		}
		for _, keys := range removalSets {
			for _, key := range keys {
				delete(data, key)
			}
		}
	})
}

func (s *AgentSettingsStore) RemoveCapabilityFleetSettings(ctx context.Context, keys []string) error {
	for _, key := range keys {
		if !capabilityFleetSettingKeys[key] {
			return fmt.Errorf("unsupported capability fleet setting key %q", key)
		}
	}
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		for _, key := range keys {
			delete(data, key)
		}
	})
}

func (s *AgentSettingsStore) GetCapabilityFleetSettingKeys(ctx context.Context) ([]string, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0)
	for key := range capabilityFleetSettingKeys {
		if _, ok := data[key]; ok {
			keys = append(keys, key)
		}
	}
	return keys, nil
}

// BuildEgressFleetSettings returns the configured build-only preset defaults
// and owner override flag. Unset values preserve the documented defaults.
func (s *AgentSettingsStore) BuildEgressFleetSettings(ctx context.Context) ([]string, bool, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return nil, false, err
	}
	defaults := []string{"internet-only"}
	if raw := data["capability.buildkit.defaultBuildEgressPresets"]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &defaults); err != nil {
			return nil, false, fmt.Errorf("decoding build egress defaults: %w", err)
		}
	}
	owners := data["capability.buildkit.ownersMayChangeBuildEgress"] == "true"
	return defaults, owners, nil
}

// GetExtensionFleetSettings returns the fleet settings for an extension
// capability stored under capability.<id>.<key> in the ConfigMap.
// For k8s-sandbox, also reads legacy k8sSandbox.* keys and maps them
// to the capability schema keys (dual-read alias).
func (s *AgentSettingsStore) GetExtensionFleetSettings(ctx context.Context, id string) (map[string]string, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return nil, err
	}
	prefix := "capability." + id + "."
	result := make(map[string]string)
	for k, v := range data {
		if strings.HasPrefix(k, prefix) {
			key := strings.TrimPrefix(k, prefix)
			result[key] = v
		}
	}
	// Dual-read alias for k8s-sandbox: also check legacy k8sSandbox.* keys.
	if id == "k8s-sandbox" {
		legacyMap := map[string]string{
			k8sSandboxPodSecurityLevelKey:    "podSecurity",
			k8sSandboxAutoDeleteNamespaceKey: "deletePolicy",
		}
		for legacyKey, schemaKey := range legacyMap {
			if v, ok := data[legacyKey]; ok && v != "" {
				if _, exists := result[schemaKey]; !exists {
					// Map deletePolicy: "true"/"false" -> "delete"/"retain"
					if schemaKey == "deletePolicy" {
						result[schemaKey] = mapDeletePolicy(v)
					} else {
						result[schemaKey] = v
					}
				}
			}
		}
	}
	return result, nil
}

func mapDeletePolicy(v string) string {
	if v == "false" {
		return "retain"
	}
	return "delete"
}

// SetExtensionFleetSettings writes fleet settings for an extension
// capability under capability.<id>.<key> in the ConfigMap.
func (s *AgentSettingsStore) SetExtensionFleetSettings(ctx context.Context, id string, settings map[string]string, removalSets ...[]string) error {
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		prefix := "capability." + id + "."
		for k, v := range settings {
			data[prefix+k] = v
		}
		for _, keys := range removalSets {
			for _, key := range keys {
				fullKey := prefix + key
				delete(data, fullKey)
				for storedKey := range data {
					if strings.HasPrefix(storedKey, fullKey+".") {
						delete(data, storedKey)
					}
				}
				if id == "k8s-sandbox" {
					if key == "podSecurity" {
						delete(data, k8sSandboxPodSecurityLevelKey)
					}
					if key == "deletePolicy" {
						delete(data, k8sSandboxAutoDeleteNamespaceKey)
					}
				}
			}
		}
	})
}

// LLMEndpoint is one platform-level LLM gateway (LiteLLM, or any
// OpenAI-/Anthropic-API-compatible proxy) an admin has pre-configured,
// selectable in the create/edit-instance form instead of typing a Base
// URL and model list by hand each time. Name is purely a UI label for
// the selector -- unlike instance/sandbox names, it's never used as a
// Kubernetes object name, so it carries none of ValidateName's DNS-1123
// constraints.
//
// Selecting one in the UI just auto-fills StoredSpec's existing
// LLMBaseURL/LLMModels fields (same convention as the Image
// fields auto-filling from GetAll's agent defaults) -- there is
// deliberately no separate "which endpoint is this instance using" field
// stored on the instance itself, since once copied, those two fields are
// the complete, agent-type-agnostic truth: seedOpencodeConfig reads
// them once at create, buildValues' llm values block reads them for
// Claude's ANTHROPIC_BASE_URL/ANTHROPIC_MODEL. An admin editing or
// deleting a saved endpoint afterward never retroactively changes an
// instance that already copied its values.
type LLMEndpoint struct {
	Name    string   `json:"name"`
	BaseURL string   `json:"baseUrl"`
	Models  []string `json:"models"`
}

// llmEndpointsKey stores the whole configured list as one
// JSON-encoded array, unlike every other key in this ConfigMap (one flat
// scalar per setting) -- this is genuinely list-shaped, admin-managed
// data (arbitrary add/remove/edit), not a handful of independent
// scalars, so a single JSON blob is the natural fit, same idea as
// credentials.Manager's meta.json.
const llmEndpointsKey = "llm.endpoints"

// legacyLLMEndpointsKey is this same list under its name from before
// issue #5 renamed the LiteLLM-specific settings to a generic LLM gateway
// -- GetLLMEndpoints adopts whatever's there once (if the new key is still
// unset), same migration as legacyHarnessToolImagesKey.
const legacyLLMEndpointsKey = "litellm.endpoints"

// GetLLMEndpoints returns every configured endpoint, in the order
// the admin saved them (never re-sorted -- that order is itself part of
// what the admin chose for the selector), or an empty slice if none are
// configured.
func (s *AgentSettingsStore) GetLLMEndpoints(ctx context.Context) ([]LLMEndpoint, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return nil, err
	}
	if raw, ok := data[llmEndpointsKey]; ok && raw != "" {
		var endpoints []LLMEndpoint
		if err := json.Unmarshal([]byte(raw), &endpoints); err != nil {
			return nil, fmt.Errorf("decoding saved LLM endpoints: %w", err)
		}
		return endpoints, nil
	}
	if raw, ok := data[legacyLLMEndpointsKey]; ok && raw != "" {
		var endpoints []LLMEndpoint
		if err := json.Unmarshal([]byte(raw), &endpoints); err != nil {
			return nil, fmt.Errorf("decoding saved litellm endpoints: %w", err)
		}
		if err := s.SetLLMEndpoints(ctx, endpoints); err != nil {
			return nil, fmt.Errorf("migrating litellm endpoints to %s: %w", llmEndpointsKey, err)
		}
		return endpoints, nil
	}
	return []LLMEndpoint{}, nil
}

// SetLLMEndpoints replaces the entire configured set in one call --
// the Settings panel always sends back the complete list it's showing
// (any add/edit/remove already happened client-side), same full-replace
// convention as SetK8sSandboxSettings, just for a list instead of a
// struct.
func (s *AgentSettingsStore) SetLLMEndpoints(ctx context.Context, endpoints []LLMEndpoint) error {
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
		return fmt.Errorf("encoding LLM endpoints: %w", err)
	}
	return s.setJSONKey(ctx, llmEndpointsKey, string(raw))
}

// chartSkillDefaults mirrors just enough of charts/agenthive-instance/
// values.yaml's shape to pull each skill's default content back out --
// unmarshaled fresh from the embedded chart (charts.AgentHiveInstanceFS)
// rather than duplicated as a Go string constant the way the short scalar
// defaults elsewhere in this file are: a skill's content is pages of
// prose, which would be a real drift risk copied a second time. The
// chart itself stays the single source of truth.
type chartSkillDefaults struct {
	Skills map[string]struct {
		Content string `json:"content"`
	} `json:"skills"`
}

// defaultSkillContent returns the chart's own default content for every
// skill, keyed by the same strings capabilityRegistry's SkillProviders
// return from Name() ("buildkitd", "registry", "k8s-sandbox").
func defaultSkillContent() (map[string]string, error) {
	raw, err := charts.AgentHiveInstanceFS.ReadFile("agenthive-instance/values.yaml")
	if err != nil {
		return nil, fmt.Errorf("reading embedded chart values.yaml: %w", err)
	}
	var parsed chartSkillDefaults
	if err := k8syaml.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("parsing embedded chart values.yaml: %w", err)
	}
	out := make(map[string]string, len(parsed.Skills))
	for name, skill := range parsed.Skills {
		out[name] = skill.Content
	}
	return out, nil
}

// HarnessSkill is one skill's effective state -- Content is what actually
// gets mounted as that capability's SKILL.md (an admin override if saved,
// else Default), Default is the chart's own text (so the UI's "revert to
// default" has something to reset to without a second round trip), and
// IsOverride says which one Content currently is.
type HarnessSkill struct {
	Content    string `json:"content"`
	Default    string `json:"default"`
	IsOverride bool   `json:"isOverride"`
	BaseHash   string `json:"baseHash,omitempty"`
}

// harnessSkillsKey stores admin overrides of each skill's SKILL.md text,
// keyed by the same capability name the chart's own skills.<name> map
// uses. One JSON object, not an array, like agentToolImagesKey's list --
// a fixed, known set of keys (one per SkillProvider capability), not an
// open-ended admin-created catalog.
const harnessSkillsKey = "harness.skills"
const harnessSkillBasesKey = "harness.skillBases"

func skillHash(content string) string {
	sum := sha256.Sum256([]byte(strings.TrimRight(content, "\n")))
	return hex.EncodeToString(sum[:])
}

// GetHarnessSkills returns every known skill's effective state. Used by
// Provisioner.buildValues so a saved override actually reaches the
// rendered SKILL.md, not just what the Harness page displays.
func (s *AgentSettingsStore) GetHarnessSkills(ctx context.Context) (map[string]HarnessSkill, error) {
	defaults, err := defaultSkillContent()
	if err != nil {
		return nil, err
	}
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return nil, err
	}
	var overrides map[string]string
	if raw, ok := data[harnessSkillsKey]; ok && raw != "" {
		if err := json.Unmarshal([]byte(raw), &overrides); err != nil {
			return nil, fmt.Errorf("decoding saved harness skills: %w", err)
		}
	}
	var bases map[string]string
	if raw, ok := data[harnessSkillBasesKey]; ok && raw != "" {
		if err := json.Unmarshal([]byte(raw), &bases); err != nil {
			return nil, fmt.Errorf("decoding saved harness skill bases: %w", err)
		}
	}
	out := make(map[string]HarnessSkill, len(defaults))
	for name, def := range defaults {
		if override, ok := overrides[name]; ok && override != "" {
			out[name] = HarnessSkill{Content: override, Default: def, IsOverride: true, BaseHash: bases[name]}
		} else {
			out[name] = HarnessSkill{Content: def, Default: def, IsOverride: false}
		}
	}
	return out, nil
}

// SetHarnessSkills replaces the saved override set in one call -- the
// Harness page's Skills tab always sends back every skill it's showing,
// unchanged ones included, same full-replace convention as
// SetHarnessToolImages. A value equal to (or blank, meaning cleared to)
// that skill's own default is dropped rather than stored, so "revert to
// default" is just saving with the field reset, not a separate code path.
// Extension skills (from AgentCapability CRs) are rejected with a 400.
func (s *AgentSettingsStore) SetHarnessSkills(ctx context.Context, skills map[string]string) error {
	defaults, err := defaultSkillContent()
	if err != nil {
		return err
	}
	overrides := map[string]string{}
	bases := map[string]string{}
	for name, content := range skills {
		def, known := defaults[name]
		if !known {
			return fmt.Errorf("unknown skill %q — edit it through the capability definition (PUT /api/capabilities/<id>)", name)
		}
		if strings.TrimRight(content, "\n") != strings.TrimRight(def, "\n") && strings.TrimSpace(content) != "" {
			overrides[name] = content
			bases[name] = skillHash(def)
		}
	}
	raw, err := json.Marshal(overrides)
	if err != nil {
		return fmt.Errorf("encoding harness skills: %w", err)
	}
	baseRaw, err := json.Marshal(bases)
	if err != nil {
		return fmt.Errorf("encoding harness skill bases: %w", err)
	}
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		data[harnessSkillsKey] = string(raw)
		data[harnessSkillBasesKey] = string(baseRaw)
	})
}

// SetHarnessSkill updates one built-in skill override within the ConfigMap
// conflict retry, so concurrent edits to different skills cannot overwrite
// one another. Blank or default content removes the override.
func (s *AgentSettingsStore) SetHarnessSkill(ctx context.Context, name, content string) error {
	defaults, err := defaultSkillContent()
	if err != nil {
		return err
	}
	def, ok := defaults[name]
	if !ok {
		return fmt.Errorf("unknown skill %q — edit it through the capability definition (PUT /api/capabilities/<id>)", name)
	}
	return s.updateConfigMapDataWithError(ctx, func(data map[string]string) error {
		overrides := map[string]string{}
		if raw := data[harnessSkillsKey]; raw != "" {
			if err := json.Unmarshal([]byte(raw), &overrides); err != nil {
				return fmt.Errorf("decoding saved harness skills: %w", err)
			}
		}
		if overrides == nil {
			overrides = map[string]string{}
		}
		bases := map[string]string{}
		if raw := data[harnessSkillBasesKey]; raw != "" {
			if err := json.Unmarshal([]byte(raw), &bases); err != nil {
				return fmt.Errorf("decoding saved harness skill bases: %w", err)
			}
		}
		if strings.TrimRight(content, "\n") == strings.TrimRight(def, "\n") || strings.TrimSpace(content) == "" {
			delete(overrides, name)
			delete(bases, name)
		} else {
			overrides[name] = content
			bases[name] = skillHash(def)
		}
		raw, err := json.Marshal(overrides)
		if err != nil {
			return fmt.Errorf("encoding harness skills: %w", err)
		}
		data[harnessSkillsKey] = string(raw)
		baseRaw, err := json.Marshal(bases)
		if err != nil {
			return fmt.Errorf("encoding harness skill bases: %w", err)
		}
		data[harnessSkillBasesKey] = string(baseRaw)
		return nil
	})
}

// GetHarnessSkillOverride returns the saved override content for the given
// skill name, or ("", false) if there is none. Used by the seeding migration.
func (s *AgentSettingsStore) GetHarnessSkillOverride(ctx context.Context, skillName string) (string, bool) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return "", false
	}
	var overrides map[string]string
	if raw, ok := data[harnessSkillsKey]; ok && raw != "" {
		if err := json.Unmarshal([]byte(raw), &overrides); err != nil {
			return "", false
		}
	}
	if content, ok := overrides[skillName]; ok && content != "" {
		return content, true
	}
	return "", false
}

// RemoveHarnessSkillOverride removes the saved override for the given skill
// name from the settings store. Used by the seeding migration.
func (s *AgentSettingsStore) RemoveHarnessSkillOverride(ctx context.Context, skillName string) error {
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		var overrides map[string]string
		if raw, ok := data[harnessSkillsKey]; ok && raw != "" {
			_ = json.Unmarshal([]byte(raw), &overrides)
		}
		if overrides == nil {
			overrides = map[string]string{}
		}
		delete(overrides, skillName)
		var bases map[string]string
		if raw := data[harnessSkillBasesKey]; raw != "" {
			_ = json.Unmarshal([]byte(raw), &bases)
		}
		delete(bases, skillName)
		baseRaw, _ := json.Marshal(bases)
		data[harnessSkillBasesKey] = string(baseRaw)
		if len(overrides) == 0 {
			delete(data, harnessSkillsKey)
		} else {
			raw, _ := json.Marshal(overrides)
			data[harnessSkillsKey] = string(raw)
		}
		if len(bases) == 0 {
			delete(data, harnessSkillBasesKey)
		}
	})
}

// DropMatchingHarnessSkillOverrides removes overrides that have converged
// with the bundled skill. It is safe to call on every startup.
func (s *AgentSettingsStore) DropMatchingHarnessSkillOverrides(ctx context.Context) error {
	defaults, err := defaultSkillContent()
	if err != nil {
		return err
	}
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var overrides map[string]string
	if err := json.Unmarshal([]byte(cm.Data[harnessSkillsKey]), &overrides); err != nil && cm.Data[harnessSkillsKey] != "" {
		return fmt.Errorf("decoding saved harness skills: %w", err)
	}
	for name, value := range overrides {
		if def, ok := defaults[name]; ok && strings.TrimRight(value, "\n") == strings.TrimRight(def, "\n") {
			log.Printf("dropping matching core skill override %s", name)
			if err := s.RemoveHarnessSkillOverride(ctx, name); err != nil {
				return err
			}
		}
	}
	return nil
}

// API key expiry settings (issue #268).
const (
	apiKeyDefaultExpiryKey = "auth.apiKey.defaultExpiryDays"
	apiKeyMaxExpiryKey     = "auth.apiKey.maxExpiryDays"
	helperAgentIDKey       = "helper.agentID"
)

// GetHelperAgentID returns the configured helper agent ID. An empty value
// means that the question helper is disabled.
func (s *AgentSettingsStore) GetHelperAgentID(ctx context.Context) (string, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(data[helperAgentIDKey]), nil
}

// SetHelperAgentID saves the configured helper agent ID. Blank disables it.
func (s *AgentSettingsStore) SetHelperAgentID(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		if id == "" {
			delete(data, helperAgentIDKey)
			return
		}
		data[helperAgentIDKey] = id
	})
}

// GetAPIKeyDefaultExpiryDays returns the configured default key lifetime
// in days. Falls back to 30 if not set.
func (s *AgentSettingsStore) GetAPIKeyDefaultExpiryDays(ctx context.Context) (int, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return 30, err
	}
	if raw, ok := data[apiKeyDefaultExpiryKey]; ok && raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			return 30, nil
		}
		return v, nil
	}
	return 30, nil
}

// GetAPIKeyMaxExpiryDays returns the configured maximum key lifetime
// in days. Falls back to 90 if not set.
func (s *AgentSettingsStore) GetAPIKeyMaxExpiryDays(ctx context.Context) (int, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return 90, err
	}
	if raw, ok := data[apiKeyMaxExpiryKey]; ok && raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			return 90, nil
		}
		return v, nil
	}
	return 90, nil
}

// SetAPIKeyExpirySettings saves the default and max expiry settings.
func (s *AgentSettingsStore) SetAPIKeyExpirySettings(ctx context.Context, defaultDays, maxDays int) error {
	if defaultDays < 1 || maxDays < 1 || defaultDays > maxDays {
		return fmt.Errorf("expiry days must satisfy 1 <= default <= max")
	}
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		if data == nil {
			data = map[string]string{}
		}
		data[apiKeyDefaultExpiryKey] = strconv.Itoa(defaultDays)
		data[apiKeyMaxExpiryKey] = strconv.Itoa(maxDays)
	})
}

// GetAPIKeyExpirySettings returns the current expiry settings.
func (s *AgentSettingsStore) GetAPIKeyExpirySettings(ctx context.Context) (defaultDays, maxDays int, err error) {
	defaultDays, err = s.GetAPIKeyDefaultExpiryDays(ctx)
	if err != nil {
		return
	}
	maxDays, err = s.GetAPIKeyMaxExpiryDays(ctx)
	if err != nil {
		return
	}
	return
}

const taskHandoffMaxBytesKey = "global.taskHandoffMaxBytes"

func (s *AgentSettingsStore) GetTaskHandoffMaxBytes(ctx context.Context) (int, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return DefaultTaskHandoffMaxBytes, err
	}
	if data[taskHandoffMaxBytesKey] == "16384" {
		return 16384, nil
	}
	return DefaultTaskHandoffMaxBytes, nil
}

func (s *AgentSettingsStore) SetTaskHandoffMaxBytes(ctx context.Context, value int) error {
	if value != 8192 && value != 16384 {
		return fmt.Errorf("maxBytes must be 8192 or 16384")
	}
	return s.updateConfigMapData(ctx, func(data map[string]string) { data[taskHandoffMaxBytesKey] = strconv.Itoa(value) })
}

const imageBuildTargetKey = "global.imageBuildTarget"

type ImageBuildTarget struct {
	Registry     string `json:"registry"`
	Credential   string `json:"credential"`
	Architecture string `json:"architecture,omitempty"`
}

func (s *AgentSettingsStore) GetImageBuildTarget(ctx context.Context) (ImageBuildTarget, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return ImageBuildTarget{}, err
	}
	var target ImageBuildTarget
	if raw := data[imageBuildTargetKey]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &target); err != nil {
			return ImageBuildTarget{}, fmt.Errorf("decoding image build target: %w", err)
		}
	}
	return target, nil
}

func (s *AgentSettingsStore) SetImageBuildTarget(ctx context.Context, target ImageBuildTarget) error {
	target.Architecture = ""
	raw, err := json.Marshal(target)
	if err != nil {
		return err
	}
	return s.setJSONKey(ctx, imageBuildTargetKey, string(raw))
}
