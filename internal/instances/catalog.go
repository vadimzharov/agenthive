package instances

import (
	_ "embed"
	"encoding/json"
)

//go:embed catalogdocs/toolbox.md
var toolboxDescription string

//go:embed catalogdocs/terminal.md
var terminalDescription string

//go:embed catalogdocs/browser.md
var browserDescription string

//go:embed catalogdocs/buildkit.md
var buildkitDescription string

//go:embed catalogdocs/registry.md
var registryDescription string

//go:embed catalogdocs/code-server.md
var codeServerDescription string

//go:embed catalogdocs/k8s-awareness.md
var k8sAwarenessDescription string

//go:embed catalogdocs/k8s-sandbox.md
var k8sSandboxDescription string

// CapabilityInfo is the catalog entry for one capability.
type CapabilityInfo struct {
	ID                string              `json:"id"`
	Tier              string              `json:"tier"`
	Source            string              `json:"source"`
	DisplayName       string              `json:"displayName"`
	Category          string              `json:"category"`
	HiveLabel         string              `json:"hiveLabel"`
	Summary           string              `json:"summary"`
	Description       string              `json:"description,omitempty"`
	Requires          *CapabilityRequires `json:"requires"`
	Compatibility     *CapabilityCompat   `json:"compatibility"`
	Adds              *CapabilityAdds     `json:"adds"`
	Skill             *SkillInfo          `json:"skill,omitempty"`
	Settings          []SettingSchema     `json:"settings"`
	FleetSettings     []SettingSchema     `json:"fleetSettings"`
	Available         bool                `json:"available"`
	UnavailableReason *string             `json:"unavailableReason,omitempty"`
}

// CapabilityRequires describes what a capability depends on.
type CapabilityRequires struct {
	Toolbox           bool    `json:"toolbox"`
	AdminOnly         bool    `json:"adminOnly"`
	KubernetesVersion *string `json:"kubernetesVersion,omitempty"`
}

// CapabilityCompat describes which agent types and modes a capability supports.
type CapabilityCompat struct {
	AgentTypes []string `json:"agentTypes"`
	Modes      []string `json:"modes"`
	BuiltInFor []string `json:"builtInFor,omitempty"`
}

// CapabilityAdds describes what infrastructure a capability adds.
type CapabilityAdds struct {
	Sidecars    []string `json:"sidecars"`
	Namespaces  []string `json:"namespaces"`
	PodSecurity string   `json:"podSecurity"`
	Surfaces    []string `json:"surfaces"`
}

// SkillInfo describes the skill associated with a capability.
type SkillInfo struct {
	Name    string `json:"name"`
	Content string `json:"content,omitempty"`
}

// SettingSchema describes one fleet or per-instance setting.
type SettingSchema struct {
	Key            string          `json:"key"`
	Type           string          `json:"type"`
	Default        json.RawMessage `json:"default,omitempty"`
	Label          string          `json:"label,omitempty"`
	Help           string          `json:"help,omitempty"`
	AdminOnly      bool            `json:"adminOnly,omitempty"`
	CreateOnly     bool            `json:"createOnly,omitempty"`
	Required       bool            `json:"required,omitempty"`
	Values         []string        `json:"values,omitempty"`
	Min            *int            `json:"min,omitempty"`
	Max            *int            `json:"max,omitempty"`
	Pattern        string          `json:"pattern,omitempty"`
	CredentialType string          `json:"credentialType,omitempty"`
	Password       bool            `json:"password,omitempty"`
	HostSuffix     string          `json:"hostSuffix,omitempty"`
	HostAdminOnly  bool            `json:"hostAdminOnly,omitempty"`
	UI             *UIComponent    `json:"ui,omitempty"`
}

// UIComponent is the ui.component escape hatch for custom frontend rendering.
type UIComponent struct {
	Component string `json:"component"`
}

// FleetSettingsResponse is returned by GET /api/capabilities/{id}/fleet-settings.
type FleetSettingsResponse struct {
	Schema []SettingSchema        `json:"schema"`
	Values map[string]interface{} `json:"values"`
}

// FleetSettingsPutRequest is the body for PUT /api/capabilities/{id}/fleet-settings.
type FleetSettingsPutRequest struct {
	Values map[string]interface{} `json:"values"`
}

// CatalogCapability wraps a Capability with catalog metadata.
// Exported so the apiserver can call DescribeForCatalog.
type CatalogCapability struct {
	cap         Capability
	catalogID   string
	tier        string
	displayName string
	category    string
	hiveLabel   string
	summary     string
	description string
}

// AllCatalogCapabilities returns all capabilities with catalog metadata in the
// catalog order. The toolbox entry is not a registered Capability but a catalog-only entry.
func AllCatalogCapabilities() []CatalogCapability {
	return []CatalogCapability{
		// Toolbox is catalog-only, not in capabilityRegistry.
		{
			catalogID:   "toolbox",
			tier:        "core",
			displayName: "Toolbox",
			category:    "Dev tools",
			hiveLabel:   defaultToolboxLabel,
			summary:     "The full agent-tools toolbox (binaries, compilers, utilities) copied or mounted into the agent container",
			description: toolboxDescription,
		},
		{
			cap:         opencodeTerminalCapability{},
			catalogID:   "terminal",
			tier:        "core",
			displayName: "Terminal",
			category:    "Dev tools",
			hiveLabel:   defaultTerminalLabel,
			summary:     "A ttyd+tmux terminal for interactive access to the agent's shell",
			description: terminalDescription,
		},
		{
			cap:         browserCapability{},
			catalogID:   "browser",
			tier:        "core",
			displayName: "Browser",
			category:    "Dev tools",
			hiveLabel:   defaultBrowserLabel,
			summary:     "A Chromium browser the agent drives over CDP for web debugging and screenshots",
			description: browserDescription,
		},
		{
			cap:         buildkitCapability{},
			catalogID:   "buildkit",
			tier:        "core",
			displayName: "Docker build",
			category:    "Build & ship",
			hiveLabel:   defaultBuildkitLabel,
			summary:     "A buildkitd daemon for building and pushing container images",
			description: buildkitDescription,
		},
		{
			cap:         registryCapability{},
			catalogID:   "registry",
			tier:        "extension",
			displayName: "Registry",
			category:    "Build & ship",
			hiveLabel:   defaultRegistryLabel,
			summary:     "An in-cluster container registry for push/pull",
			description: registryDescription,
		},
		{
			cap:         codeServerCapability{},
			catalogID:   "code-server",
			tier:        "extension",
			displayName: "Code Server",
			category:    "Dev tools",
			hiveLabel:   defaultCodeServerLabel,
			summary:     "A code-server IDE sidecar sharing the agent's workspace",
			description: codeServerDescription,
		},
		{
			cap:         k8sAwarenessCapability{},
			catalogID:   "k8s-awareness",
			tier:        "extension",
			displayName: "K8s Awareness",
			category:    "Kubernetes",
			hiveLabel:   defaultK8sAwarenessLabel,
			summary:     "Informational skill: tells the agent it runs in a Kubernetes pod",
			description: k8sAwarenessDescription,
		},
		{
			cap:         k8sSandboxCapability{},
			catalogID:   "k8s-sandbox",
			tier:        "extension",
			displayName: "K8s Sandbox",
			category:    "Kubernetes",
			hiveLabel:   defaultK8sSandboxLabel,
			summary:     "A separate namespace with admin RBAC for deploying workloads",
			description: k8sSandboxDescription,
		},
	}
}

// ID returns the catalog ID of this capability.
func (c CatalogCapability) ID() string { return c.catalogID }

// FleetSettingsSchema returns the fleet settings schema for this capability.
func (c CatalogCapability) FleetSettingsSchema() []SettingSchema {
	return c.DescribeForCatalog(true, UserFieldGatingSettings{}, HarnessCapabilityLabels{}, nil).FleetSettings
}

// DescribeForCatalog returns the CapabilityInfo for this catalog entry.
// isAdmin, gating, and labels are used to compute dynamic fields.
func (c CatalogCapability) DescribeForCatalog(isAdmin bool, gating UserFieldGatingSettings, labels HarnessCapabilityLabels, skills map[string]HarnessSkill) CapabilityInfo {
	info := CapabilityInfo{
		ID:          c.catalogID,
		Tier:        c.tier,
		Source:      "builtin",
		DisplayName: c.displayName,
		Category:    c.category,
		HiveLabel:   c.hiveLabel,
		Summary:     c.summary,
	}

	switch c.catalogID {
	case "toolbox":
		info.HiveLabel = labels.ToolboxLabel
		info.Requires = &CapabilityRequires{Toolbox: false}
		info.Compatibility = &CapabilityCompat{AgentTypes: []string{"*"}, Modes: []string{"persistent", "task"}}
		info.Adds = &CapabilityAdds{Sidecars: []string{}, Namespaces: []string{}, PodSecurity: "", Surfaces: []string{}}
		info.Settings = []SettingSchema{
			{Key: "image", Type: "string", Label: "Toolbox image", UI: &UIComponent{Component: "toolbox-image"}},
			{Key: "delivery", Type: "enum", Label: "Delivery mode", Values: []string{"copy", "image-volume"}, Default: json.RawMessage(`"copy"`)},
		}
		info.FleetSettings = []SettingSchema{
			{Key: "label", Type: "string", Default: json.RawMessage(`"` + defaultToolboxLabel + `"`), Label: "Hive label", Max: intPtr(maxHexLabelLen)},
		}

	case "terminal":
		info.HiveLabel = labels.TerminalLabel
		info.Requires = &CapabilityRequires{Toolbox: false}
		info.Compatibility = &CapabilityCompat{AgentTypes: []string{"*"}, Modes: []string{"persistent"}, BuiltInFor: []string{"claude", "codex"}}
		info.Adds = &CapabilityAdds{Sidecars: []string{}, Namespaces: []string{}, PodSecurity: "", Surfaces: []string{"web"}}
		info.Settings = []SettingSchema{
			{Key: "tty", Type: "surface", Label: "Terminal UI", HostSuffix: "tty"},
		}
		info.FleetSettings = []SettingSchema{
			{Key: "label", Type: "string", Default: json.RawMessage(`"` + defaultTerminalLabel + `"`), Label: "Hive label", Max: intPtr(maxHexLabelLen)},
		}

	case "browser":
		info.HiveLabel = labels.BrowserLabel
		info.Requires = &CapabilityRequires{Toolbox: true}
		info.Compatibility = &CapabilityCompat{AgentTypes: []string{"*"}, Modes: []string{"persistent", "task"}}
		info.Adds = &CapabilityAdds{Sidecars: []string{"browser"}, Namespaces: []string{}, PodSecurity: "baseline", Surfaces: []string{"web"}}
		info.Skill = &SkillInfo{Name: "browser"}
		info.Settings = []SettingSchema{
			{Key: "web", Type: "surface", Label: "Web UI", Password: true, HostSuffix: "browser"},
		}
		info.FleetSettings = []SettingSchema{
			{Key: "image", Type: "image", Default: json.RawMessage(`{"repository":"` + defaultBrowserRepository + `","tag":"` + defaultBrowserTag + `"}`)},
			{Key: "resources", Type: "resources", Default: json.RawMessage(`{"requests":{"cpu":"` + defaultBrowserRequestsCPU + `","memory":"` + defaultBrowserRequestsMemory + `"},"limits":{"memory":"` + defaultBrowserLimitsMemory + `"}}`)},
			{Key: "label", Type: "string", Default: json.RawMessage(`"` + defaultBrowserLabel + `"`), Label: "Hive label", Max: intPtr(maxHexLabelLen)},
		}

	case "buildkit":
		info.HiveLabel = labels.BuildkitLabel
		info.Requires = &CapabilityRequires{Toolbox: true}
		info.Compatibility = &CapabilityCompat{AgentTypes: []string{"*"}, Modes: []string{"persistent", "task"}}
		info.Adds = &CapabilityAdds{Sidecars: []string{}, Namespaces: []string{"hive-<id>-build"}, PodSecurity: "", Surfaces: []string{}}
		info.Skill = &SkillInfo{Name: "buildkitd"}
		info.Settings = []SettingSchema{
			{Key: "registryCredentialIds", Type: "credentialRefs", CredentialType: "registry", Label: "Registry credentials"},
		}
		info.FleetSettings = []SettingSchema{
			{Key: "image", Type: "image", Default: json.RawMessage(`{"repository":"` + defaultBuildkitRepository + `","tag":"` + defaultBuildkitTag + `"}`)},
			{Key: "resources", Type: "resources", Default: json.RawMessage(`{"requests":{"cpu":"` + defaultBuildkitRequestsCPU + `","memory":"` + defaultBuildkitRequestsMemory + `"},"limits":{"cpu":"` + defaultBuildkitLimitsCPU + `","memory":"` + defaultBuildkitLimitsMemory + `"}}`)},
			{Key: "isolation", Type: "enum", Values: []string{"rootless", "kata", "privileged"}, Default: json.RawMessage(`"rootless"`)},
			{Key: "userNamespace", Type: "bool", Default: json.RawMessage("true")},
			{Key: "runtimeClassName", Type: "string", Label: "Runtime class (kata)"},
			{Key: "label", Type: "string", Default: json.RawMessage(`"` + defaultBuildkitLabel + `"`), Label: "Hive label", Max: intPtr(maxHexLabelLen)},
		}

	case "registry":
		info.HiveLabel = labels.RegistryLabel
		info.Requires = &CapabilityRequires{Toolbox: true}
		info.Compatibility = &CapabilityCompat{AgentTypes: []string{"*"}, Modes: []string{"persistent", "task"}}
		info.Adds = &CapabilityAdds{Sidecars: []string{}, Namespaces: []string{}, PodSecurity: "", Surfaces: []string{}}
		info.Skill = &SkillInfo{Name: "registry"}
		info.Settings = []SettingSchema{}
		info.FleetSettings = []SettingSchema{
			{Key: "image", Type: "image", Default: json.RawMessage(`{"repository":"` + defaultRegistryRepository + `","tag":"` + defaultRegistryTag + `"}`)},
			{Key: "resources", Type: "resources", Default: json.RawMessage(`{"requests":{"cpu":"` + defaultRegistryRequestsCPU + `","memory":"` + defaultRegistryRequestsMemory + `"},"limits":{"memory":"` + defaultRegistryLimitsMemory + `"}}`)},
			{Key: "label", Type: "string", Default: json.RawMessage(`"` + defaultRegistryLabel + `"`), Label: "Hive label", Max: intPtr(maxHexLabelLen)},
		}

	case "code-server":
		info.HiveLabel = labels.CodeServerLabel
		info.Requires = &CapabilityRequires{Toolbox: false}
		info.Compatibility = &CapabilityCompat{AgentTypes: []string{"*"}, Modes: []string{"persistent"}}
		info.Adds = &CapabilityAdds{Sidecars: []string{"code-server"}, Namespaces: []string{}, PodSecurity: "", Surfaces: []string{"web"}}
		info.Settings = []SettingSchema{
			{Key: "ide", Type: "surface", Label: "IDE web UI", Password: true, HostSuffix: "code"},
		}
		info.FleetSettings = []SettingSchema{
			{Key: "image", Type: "image", Default: json.RawMessage(`{"repository":"` + defaultCodeServerRepository + `","tag":"` + defaultCodeServerTag + `"}`)},
			{Key: "resources", Type: "resources", Default: json.RawMessage(`{"requests":{"cpu":"` + defaultCodeServerRequestsCPU + `","memory":"` + defaultCodeServerRequestsMemory + `"},"limits":{"memory":"` + defaultCodeServerLimitsMemory + `"}}`)},
			{Key: "label", Type: "string", Default: json.RawMessage(`"` + defaultCodeServerLabel + `"`), Label: "Hive label", Max: intPtr(maxHexLabelLen)},
		}

	case "k8s-awareness":
		info.HiveLabel = labels.K8sAwarenessLabel
		info.Requires = &CapabilityRequires{Toolbox: false}
		info.Compatibility = &CapabilityCompat{AgentTypes: []string{"*"}, Modes: []string{"persistent", "task"}}
		info.Adds = &CapabilityAdds{Sidecars: []string{}, Namespaces: []string{}, PodSecurity: "", Surfaces: []string{}}
		info.Skill = &SkillInfo{Name: "k8s-awareness"}
		info.Settings = []SettingSchema{}
		info.FleetSettings = []SettingSchema{
			{Key: "label", Type: "string", Default: json.RawMessage(`"` + defaultK8sAwarenessLabel + `"`), Label: "Hive label", Max: intPtr(maxHexLabelLen)},
		}

	case "k8s-sandbox":
		info.HiveLabel = labels.K8sSandboxLabel
		info.Requires = &CapabilityRequires{Toolbox: true}
		info.Compatibility = &CapabilityCompat{AgentTypes: []string{"*"}, Modes: []string{"persistent", "task"}}
		info.Adds = &CapabilityAdds{Sidecars: []string{}, Namespaces: []string{"hive-<id>-sandbox"}, PodSecurity: "", Surfaces: []string{}}
		info.Skill = &SkillInfo{Name: "k8s-sandbox"}
		info.Settings = []SettingSchema{}
		info.FleetSettings = []SettingSchema{
			{Key: "quota", Type: "quota", Default: json.RawMessage(`{"pods":"` + defaultK8sSandboxSettings.QuotaMaxPods + `","requests.cpu":"` + defaultK8sSandboxSettings.QuotaCPURequests + `","requests.memory":"` + defaultK8sSandboxSettings.QuotaMemoryRequests + `","limits.memory":"` + defaultK8sSandboxSettings.QuotaMemoryLimits + `","requests.storage":"` + defaultK8sSandboxSettings.QuotaStorageRequests + `","pvcs":"` + defaultK8sSandboxSettings.QuotaMaxPVCs + `"}`)},
			{Key: "deletePolicy", Type: "enum", Values: []string{"delete", "retain"}, Default: json.RawMessage(`"delete"`)},
			{Key: "podSecurity", Type: "enum", Values: []string{"restricted", "baseline"}, Default: json.RawMessage(`"restricted"`)},
			{Key: "label", Type: "string", Default: json.RawMessage(`"` + defaultK8sSandboxLabel + `"`), Label: "Hive label", Max: intPtr(maxHexLabelLen)},
		}
	}

	for i := range info.Settings {
		if info.Settings[i].Type == "surface" {
			info.Settings[i].HostAdminOnly = !gating.AllowHostnameOverrides
		}
	}

	// Compute adminOnly from gating.
	switch c.catalogID {
	case "buildkit":
		info.Requires.AdminOnly = !gating.AllowBuildkit
	case "k8s-sandbox":
		info.Requires.AdminOnly = !gating.AllowK8sSandbox
	}

	// Compute availability.
	info.Available, info.UnavailableReason = computeAvailability(info, isAdmin, gating)

	// Populate skill content from skills map if applicable.
	if info.Skill != nil && skills != nil {
		if s, ok := skills[info.Skill.Name]; ok {
			info.Skill.Content = s.Content
		}
	}

	// Set description (only for detail endpoint).
	info.Description = c.description

	return info
}

// computeAvailability determines whether a capability is available to the
// caller based on their role and gating settings.
func computeAvailability(cap CapabilityInfo, isAdmin bool, gating UserFieldGatingSettings) (bool, *string) {
	if isAdmin {
		return true, nil
	}
	if cap.Requires != nil && cap.Requires.AdminOnly {
		reason := "requires admin role"
		return false, &reason
	}
	return true, nil
}

// FindCatalogCapability returns the CatalogCapability with the given ID, or nil.
func FindCatalogCapability(id string) *CatalogCapability {
	for i := range AllCatalogCapabilities() {
		c := AllCatalogCapabilities()[i]
		if c.catalogID == id {
			return &c
		}
	}
	return nil
}

// intPtr returns a pointer to i.
func intPtr(i int) *int {
	return &i
}
