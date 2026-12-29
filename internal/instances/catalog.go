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

//go:embed catalogdocs/k8s-sandbox.md
var k8sSandboxDescription string

//go:embed catalogdocs/agenthive-access.md
var agenthiveAccessDescription string

const agenthiveDocsDescription = "Lets the agent read the documentation served by this AgentHive instance."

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
	Docs              string              `json:"docs,omitempty"`
	Requires          *CapabilityRequires `json:"requires"`
	Compatibility     *CapabilityCompat   `json:"compatibility"`
	Adds              *CapabilityAdds     `json:"adds"`
	Skill             *SkillInfo          `json:"skill,omitempty"`
	Settings          []SettingSchema     `json:"settings"`
	FleetSettings     []SettingSchema     `json:"fleetSettings"`
	Available         bool                `json:"available"`
	UnavailableReason *string             `json:"unavailableReason,omitempty"`
	DefinitionStatus  *DefinitionStatus   `json:"definitionStatus,omitempty"`
}

// DefinitionStatus holds the definition status for an extension capability
// in the catalog list (admins only).
type DefinitionStatus struct {
	Valid                 bool   `json:"valid"`
	Modified              bool   `json:"modified"`
	NewerBuiltInAvailable bool   `json:"newerBuiltInAvailable"`
	Message               string `json:"message,omitempty"`
}

// CapabilityRequires describes what a capability depends on.
type CapabilityRequires struct {
	Toolbox           bool     `json:"toolbox"`
	AdminOnly         bool     `json:"adminOnly"`
	KubernetesVersion *string  `json:"kubernetesVersion,omitempty"`
	Tools             []string `json:"tools,omitempty"`
	EnvCredentialKeys []string `json:"envCredentialKeys,omitempty"`
}

// CapabilityCompat describes which agent types and modes a capability supports.
type CapabilityCompat struct {
	AgentTypes    []string `json:"agentTypes"`
	Modes         []string `json:"modes"`
	BuiltInFor    []string `json:"builtInFor,omitempty"`
	ConflictsWith []string `json:"conflictsWith,omitempty"`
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
	Name                  string `json:"name"`
	Content               string `json:"content,omitempty"`
	Edited                bool   `json:"edited"`
	NewerBuiltInAvailable bool   `json:"newerBuiltInAvailable"`
	Default               string `json:"default,omitempty"`
}

// SettingSchema describes one fleet or per-instance setting.
type SettingSchema struct {
	Key             string          `json:"key"`
	Type            string          `json:"type"`
	Default         json.RawMessage `json:"default,omitempty"`
	Label           string          `json:"label,omitempty"`
	Help            string          `json:"help,omitempty"`
	AdminOnly       bool            `json:"adminOnly,omitempty"`
	CreateOnly      bool            `json:"createOnly,omitempty"`
	Required        bool            `json:"required,omitempty"`
	Values          []string        `json:"values,omitempty"`
	Min             *int            `json:"min,omitempty"`
	Max             *int            `json:"max,omitempty"`
	Pattern         string          `json:"pattern,omitempty"`
	CredentialType  string          `json:"credentialType,omitempty"`
	Password        bool            `json:"password,omitempty"`
	HostSuffix      string          `json:"hostSuffix,omitempty"`
	DefaultExternal bool            `json:"defaultExternal,omitempty"`
	HostAdminOnly   bool            `json:"hostAdminOnly,omitempty"`
	AuthModes       []string        `json:"authModes,omitempty"`
	UI              *UIComponent    `json:"ui,omitempty"`
}

// UIComponent is the ui.component escape hatch for custom frontend rendering.
type UIComponent struct {
	Component string `json:"component"`
}

// FleetSettingsResponse is returned by GET /api/capabilities/{id}/fleet-settings.
type FleetSettingsResponse struct {
	Schema     []SettingSchema        `json:"schema"`
	Values     map[string]interface{} `json:"values"`
	Overridden []string               `json:"overridden"`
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
	docs        string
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
			docs:        "/docs/use/capabilities/toolbox/",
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
			docs:        "/docs/use/capabilities/terminal/",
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
			docs:        "/docs/use/capabilities/browser/",
		},
		{
			cap:         browserHeadlessCapability{},
			catalogID:   "browser-headless",
			tier:        "core",
			displayName: "Browser (headless)",
			category:    "Dev tools",
			hiveLabel:   defaultBrowserLabel + "-H",
			summary:     "A headless Chromium browser the agent drives over CDP (CDP only, no noVNC web UI)",
			description: browserDescription,
			docs:        "/docs/use/capabilities/browser-headless/",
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
			docs:        "/docs/use/capabilities/docker-build/",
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
			docs:        "/docs/use/capabilities/k8s-sandbox/",
		},
		{
			cap: agenthiveAccessCapability{}, catalogID: "agenthive-access", tier: "core",
			displayName: "AgentHive access", category: "Orchestration", hiveLabel: "AH",
			summary:     "Lets this agent create, run and delete its own child agents through the AgentHive API",
			description: agenthiveAccessDescription, docs: "/docs/use/capabilities/agenthive-access/",
		},
		{
			cap: chatCapability{}, catalogID: "chat", tier: "core",
			displayName: "Chat", category: "Collaboration", hiveLabel: "CHAT",
			summary: "Lets this agent ask its owner a question and continue with the answer",
			docs:    "/docs/use/capabilities/chat/",
		},
		{
			cap: agenthiveDocsCapability{}, catalogID: "agenthive-docs", tier: "core",
			displayName: "AgentHive docs", category: "AgentHive", hiveLabel: "DOCS",
			summary:     "Lets this agent read the documentation served by this AgentHive instance",
			description: agenthiveDocsDescription, docs: "/docs/",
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
			{Key: "image", Type: "string", Label: "Toolbox image", Help: "Name of a toolbox image in the Harness catalog.", UI: &UIComponent{Component: "toolbox-image"}},
			{Key: "delivery", Type: "enum", Label: "Delivery mode", Values: []string{"copy", "image-volume"}, Default: json.RawMessage(`"copy"`)},
		}
		info.FleetSettings = []SettingSchema{
			{Key: "label", Type: "string", Default: json.RawMessage(`"` + defaultToolboxLabel + `"`), Label: "Hive label", Max: intPtr(maxHexLabelLen)},
		}

	case "terminal":
		info.HiveLabel = labels.TerminalLabel
		info.Requires = &CapabilityRequires{Toolbox: false}
		info.Compatibility = &CapabilityCompat{AgentTypes: []string{"*"}, Modes: []string{"persistent", "task"}, BuiltInFor: []string{"claude", "codex"}}
		info.Adds = &CapabilityAdds{Sidecars: []string{}, Namespaces: []string{}, PodSecurity: "", Surfaces: []string{"web"}}
		info.Settings = []SettingSchema{
			{Key: "tty", Type: "surface", Label: "Terminal UI", HostSuffix: "tty", AuthModes: []string{"password", "agenthive"}},
		}
		info.FleetSettings = []SettingSchema{
			{Key: "label", Type: "string", Default: json.RawMessage(`"` + defaultTerminalLabel + `"`), Label: "Hive label", Max: intPtr(maxHexLabelLen)},
		}

	case "browser":
		info.HiveLabel = labels.BrowserLabel
		info.Requires = &CapabilityRequires{Toolbox: true, Tools: []string{"node"}}
		info.Compatibility = &CapabilityCompat{AgentTypes: []string{"*"}, Modes: []string{"persistent", "task"}, ConflictsWith: []string{"browser-headless"}}
		info.Adds = &CapabilityAdds{Sidecars: []string{"browser"}, Namespaces: []string{}, PodSecurity: "", Surfaces: []string{"web"}}
		info.Skill = &SkillInfo{Name: "browser"}
		info.Settings = []SettingSchema{
			{Key: "web", Type: "surface", Label: "Web UI", Password: true, HostSuffix: "browser", AuthModes: []string{"password", "agenthive"}},
		}
		info.FleetSettings = []SettingSchema{
			{Key: "image", Type: "image", Default: json.RawMessage(`{"repository":"` + defaultBrowserRepository + `","tag":"` + defaultBrowserTag + `"}`)},
			{Key: "resources", Type: "resources", Default: json.RawMessage(`{"requests":{"cpu":"` + defaultBrowserRequestsCPU + `","memory":"` + defaultBrowserRequestsMemory + `"},"limits":{"memory":"` + defaultBrowserLimitsMemory + `"}}`)},
			{Key: "label", Type: "string", Default: json.RawMessage(`"` + defaultBrowserLabel + `"`), Label: "Hive label", Max: intPtr(maxHexLabelLen)},
		}

	case "browser-headless":
		info.HiveLabel = labels.BrowserLabel + "-H"
		info.Requires = &CapabilityRequires{Toolbox: true, Tools: []string{"node"}}
		info.Compatibility = &CapabilityCompat{AgentTypes: []string{"*"}, Modes: []string{"persistent", "task"}, ConflictsWith: []string{"browser"}}
		info.Adds = &CapabilityAdds{Sidecars: []string{"browser"}, Namespaces: []string{}, PodSecurity: "", Surfaces: []string{}}
		info.Skill = &SkillInfo{Name: "browser-headless"}
		info.Settings = []SettingSchema{}
		info.FleetSettings = []SettingSchema{
			{Key: "image", Type: "image", Default: json.RawMessage(`{"repository":"` + defaultBrowserHeadlessRepository + `","tag":"` + defaultBrowserHeadlessTag + `"}`)},
			{Key: "resources", Type: "resources", Default: json.RawMessage(`{"requests":{"cpu":"` + defaultBrowserHeadlessRequestsCPU + `","memory":"` + defaultBrowserHeadlessRequestsMemory + `"},"limits":{"memory":"` + defaultBrowserHeadlessLimitsMemory + `"}}`)},
		}

	case "buildkit":
		info.HiveLabel = labels.BuildkitLabel
		info.Requires = &CapabilityRequires{Toolbox: true, Tools: []string{"buildctl"}}
		info.Compatibility = &CapabilityCompat{AgentTypes: []string{"*"}, Modes: []string{"persistent", "task"}}
		info.Adds = &CapabilityAdds{Sidecars: []string{}, Namespaces: []string{"hive-<id>-build"}, PodSecurity: "", Surfaces: []string{}}
		info.Skill = &SkillInfo{Name: "buildkitd"}
		info.Settings = []SettingSchema{
			{Key: "registryCredentialIds", Type: "credentialRefs", CredentialType: "registry", Label: "Registry credentials"},
			{Key: "buildEgressPresets", Type: "stringArray", Default: json.RawMessage(`[]`), Label: "Build egress presets", Help: "Egress presets applied only to the build namespace."},
		}
		info.FleetSettings = []SettingSchema{
			{Key: "image", Type: "image", Default: json.RawMessage(`{"repository":"` + defaultBuildkitRepository + `","tag":"` + defaultBuildkitTag + `"}`)},
			{Key: "resources", Type: "resources", Default: json.RawMessage(`{"requests":{"cpu":"` + defaultBuildkitRequestsCPU + `","memory":"` + defaultBuildkitRequestsMemory + `"},"limits":{"cpu":"` + defaultBuildkitLimitsCPU + `","memory":"` + defaultBuildkitLimitsMemory + `"}}`)},
			{Key: "isolation", Type: "enum", Values: []string{"rootless", "kata", "privileged"}, Default: json.RawMessage(`"rootless"`)},
			{Key: "userNamespace", Type: "bool", Default: json.RawMessage("true")},
			{Key: "runtimeClassName", Type: "string", Label: "Runtime class (kata)"},
			{Key: "label", Type: "string", Default: json.RawMessage(`"` + defaultBuildkitLabel + `"`), Label: "Hive label", Max: intPtr(maxHexLabelLen)},
			{Key: "defaultBuildEgressPresets", Type: "stringArray", Default: json.RawMessage(`["internet-only"]`), Label: "Default build egress presets"},
			{Key: "ownersMayChangeBuildEgress", Type: "bool", Default: json.RawMessage(`false`), Label: "Allow owners to change build egress"},
		}

	case "k8s-sandbox":
		info.HiveLabel = labels.K8sSandboxLabel
		info.Requires = &CapabilityRequires{Toolbox: true, Tools: []string{"kubectl", "helm"}}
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

	case "agenthive-access":
		info.Requires = &CapabilityRequires{Toolbox: true, Tools: []string{"curl", "jq"}}
		info.Compatibility = &CapabilityCompat{AgentTypes: []string{"*"}, Modes: []string{"persistent", "task"}}
		info.Adds = &CapabilityAdds{Sidecars: []string{}, Namespaces: []string{}, PodSecurity: "", Surfaces: []string{}}
		info.Skill = &SkillInfo{Name: "agenthive-access"}
		info.Settings = []SettingSchema{
			{Key: "maxChildren", Type: "integer", Default: json.RawMessage("3"), Label: "Max concurrent children", Min: intPtr(1), Max: intPtr(100)},
			{Key: "children", Type: "object", Default: json.RawMessage(`{"source":"any","templates":[]}`), Label: "Children can be created"},
			{Key: "childEgressPresets", Type: "stringArray", Label: "Child egress presets", Help: "Preset names child agents created with this agent's API key may select. Defaults to this agent's chosen presets."},
		}
		info.FleetSettings = []SettingSchema{
			{Key: "defaultMaxChildren", Type: "integer", Default: json.RawMessage("3"), Label: "Default max children", Help: "Used when an agent does not set its own child limit.", Min: intPtr(1), Max: intPtr(10)},
			{Key: "maxChildrenLimit", Type: "integer", Default: json.RawMessage("10"), Label: "Max children limit", Help: "The highest child limit an agent can configure.", Min: intPtr(1), Max: intPtr(100)},
			{Key: "finishedChildTTL", Type: "duration", Default: json.RawMessage(`"24h"`), Label: "Finished child TTL", Help: "How long finished child agents are kept before cleanup."},
			{Key: "apiURL", Type: "string", Default: json.RawMessage(`""`), Label: "API URL", Help: "Override the AgentHive API URL used by child agents."},
		}

	case "agenthive-docs":
		info.Requires = &CapabilityRequires{Toolbox: true, Tools: []string{"curl", "jq"}}
		info.Compatibility = &CapabilityCompat{AgentTypes: []string{"*"}, Modes: []string{"persistent", "task"}}
		info.Adds = &CapabilityAdds{Sidecars: []string{}, Namespaces: []string{}, PodSecurity: "", Surfaces: []string{}}
		info.Skill = &SkillInfo{Name: "agenthive-docs"}
		info.Settings = []SettingSchema{}
		info.FleetSettings = []SettingSchema{}

	case "chat":
		info.Requires = &CapabilityRequires{Toolbox: false}
		info.Compatibility = &CapabilityCompat{AgentTypes: []string{"*"}, Modes: []string{"persistent"}}
		info.Adds = &CapabilityAdds{Sidecars: []string{}, Namespaces: []string{}, PodSecurity: "", Surfaces: []string{}}
		info.Settings = []SettingSchema{}
		info.FleetSettings = []SettingSchema{}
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
	if c.catalogID == "agenthive-access" && gating.AuthMode == "none" {
		reason := "requires authentication (auth.mode local, proxy or oidc)"
		info.Available, info.UnavailableReason = false, &reason
	}

	// Populate skill content from skills map if applicable.
	if info.Skill != nil && skills != nil {
		if s, ok := skills[info.Skill.Name]; ok {
			info.Skill.Content = s.Content
			info.Skill.Edited = isAdmin && s.IsOverride
			info.Skill.NewerBuiltInAvailable = isAdmin && s.IsOverride && s.BaseHash != "" && s.BaseHash != skillHash(s.Default)
			if isAdmin && s.IsOverride {
				info.Skill.Default = s.Default
			}
		}
	}

	// Set description (only for detail endpoint).
	info.Description = c.description

	// Set docs link for built-in capabilities.
	info.Docs = c.docs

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
