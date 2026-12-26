package instances

import (
	"context"
	"fmt"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// seededCapabilityDocs maps seeded extension capabilities to their user guides.
// Keep this in sync with internal/capabilityseeds/seeds.
var seededCapabilityDocs = map[string]string{
	"code-server":   "/docs/use/capabilities/code-server/",
	"k8s-awareness": "/docs/use/capabilities/k8s-awareness/",
	"k8s-sandbox":   "/docs/use/capabilities/k8s-sandbox/",
	"registry":      "/docs/use/capabilities/container-registry/",
	"telegram":      "/docs/use/capabilities/telegram/#set-up-a-telegram-bot",
	"web-share":     "/docs/use/capabilities/web-share/",
}

// ExtensionCatalogEntries returns catalog entries for valid AgentCapability
// objects. Only seeded built-in capabilities are included; custom ones are
// rejected until #192.
func ExtensionCatalogEntries(ctx context.Context, c client.Client, namespace string, isAdmin bool, gating UserFieldGatingSettings, labels HarnessCapabilityLabels, skills map[string]HarnessSkill) ([]CapabilityInfo, error) {
	var list v1alpha1.AgentCapabilityList
	if err := c.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return nil, fmt.Errorf("listing AgentCapabilities: %w", err)
	}

	var entries []CapabilityInfo
	for i := range list.Items {
		cap := &list.Items[i]
		if !isValid(cap) {
			continue
		}
		info := capabilityToInfo(cap, isAdmin, gating, labels, skills)
		entries = append(entries, info)
	}
	return entries, nil
}

func isValid(cap *v1alpha1.AgentCapability) bool {
	condition := apiMeta.FindStatusCondition(cap.Status.Conditions, "Valid")
	return condition != nil && condition.Status == metav1.ConditionTrue
}

func capabilityToInfo(cap *v1alpha1.AgentCapability, isAdmin bool, gating UserFieldGatingSettings, labels HarnessCapabilityLabels, skills map[string]HarnessSkill) CapabilityInfo {
	info := CapabilityInfo{
		ID:          cap.Name,
		Tier:        "extension",
		Source:      "builtin",
		DisplayName: cap.Spec.DisplayName,
		Category:    cap.Spec.Category,
		HiveLabel:   cap.Spec.HiveLabel,
		Summary:     cap.Spec.Summary,
		Description: cap.Spec.Description,
		Docs:        seededCapabilityDocs[cap.Name],
	}

	if cap.Spec.Requires != nil {
		info.Requires = &CapabilityRequires{
			Toolbox:           cap.Spec.Requires.Toolbox,
			EnvCredentialKeys: append([]string(nil), cap.Spec.Requires.EnvCredentialKeys...),
			AdminOnly:         cap.Spec.Requires.AdminOnly,
			Tools:             append([]string(nil), cap.Spec.Requires.Tools...),
		}
	}

	if cap.Spec.Compatibility != nil {
		info.Compatibility = &CapabilityCompat{
			AgentTypes: cap.Spec.Compatibility.AgentTypes,
			Modes:      cap.Spec.Compatibility.Modes,
		}
	}

	if cap.Spec.Skill != nil {
		info.Skill = &SkillInfo{Name: cap.Spec.Skill.Name}
		if skills != nil {
			if s, ok := skills[cap.Spec.Skill.Name]; ok {
				info.Skill.Content = s.Content
			} else {
				info.Skill.Content = cap.Spec.Skill.Content
			}
		} else {
			info.Skill.Content = cap.Spec.Skill.Content
		}
	}

	// Map settings from the CR spec.
	signInSurfaces := map[string]bool{}
	if cap.Spec.Agent != nil {
		for _, surface := range cap.Spec.Agent.Surfaces {
			if surface.SignIn != nil {
				signInSurfaces[surface.Key] = true
			}
		}
	}
	for _, s := range cap.Spec.Settings {
		setting := extensionSettingSchema(s)
		if setting.Type == "surface" && signInSurfaces[setting.Key] {
			setting.AuthModes = []string{"password", "agenthive"}
		}
		// Hostname gating (validateCreateGating): admins are exempt.
		if setting.Type == "surface" && !isAdmin && !gating.AllowHostnameOverrides {
			setting.HostAdminOnly = true
		}
		info.Settings = append(info.Settings, setting)
	}
	info.FleetSettings = ExtensionFleetSchema(cap)

	// What the capability adds, from its definition: same shape as the
	// hard-coded entries (empty lists, never null), including the capability
	// namespace a namespace block creates (hive-<id>-<shortName>).
	adds := &CapabilityAdds{Sidecars: []string{}, Namespaces: []string{}, Surfaces: []string{}}
	if cap.Spec.Agent != nil {
		for _, sc := range cap.Spec.Agent.Sidecars {
			adds.Sidecars = append(adds.Sidecars, sc.Name)
		}
		adds.PodSecurity = cap.Spec.Agent.PodSecurity
		for _, s := range cap.Spec.Agent.Surfaces {
			adds.Surfaces = append(adds.Surfaces, s.Key)
		}
	}
	if cap.Spec.Namespace != nil && cap.Spec.ShortName != "" {
		adds.Namespaces = append(adds.Namespaces, "hive-<id>-"+cap.Spec.ShortName)
	}
	info.Adds = adds

	// Apply label override from fleet settings.
	if capabilityseeds.IsSeed(cap.Name) {
		// Seed capabilities can override the CR-defined label from fleet settings.
	}

	// Compute adminOnly from gating.
	if info.Requires != nil && !isAdmin && info.Requires.AdminOnly {
		info.Available = false
		reason := "requires admin role"
		info.UnavailableReason = &reason
		return info
	}
	info.Available = true

	// For list endpoint, description and skill content are stripped by caller.
	return info
}

// extensionSettingSchema converts one per-instance setting of an
// AgentCapability to its catalog schema, every field included: dropping
// password/hostSuffix here once hid code-server's surface password field
// from the dialog and left extension surfaces with no default hostname.
func extensionSettingSchema(s v1alpha1.SettingSpec) SettingSchema {
	schema := SettingSchema{
		Key:             s.Key,
		Type:            s.Type,
		Default:         s.Default.Raw,
		Label:           s.Label,
		Help:            s.Help,
		AdminOnly:       s.AdminOnly,
		CreateOnly:      s.CreateOnly,
		Required:        s.Required,
		Values:          s.Values,
		Min:             s.Min,
		Max:             s.Max,
		Pattern:         s.Pattern,
		CredentialType:  s.CredentialType,
		Password:        s.Password,
		HostSuffix:      s.HostSuffix,
		DefaultExternal: s.DefaultExternal,
		HostAdminOnly:   s.HostAdminOnly,
	}
	if s.UI != nil {
		schema.UI = &UIComponent{Component: s.UI.Component}
	}
	return schema
}

// CapabilitySeeds returns the embedded seeds (for tests).
func CapabilitySeeds() []capabilityseeds.Seed {
	return capabilityseeds.Seeds()
}

// ExtensionFleetSchema is an extension's fleet-settings schema, from its
// AgentCapability definition.
func ExtensionFleetSchema(cap *v1alpha1.AgentCapability) []SettingSchema {
	var schema []SettingSchema
	for _, s := range cap.Spec.FleetSettings {
		schema = append(schema, SettingSchema{
			Key:     s.Key,
			Type:    s.Type,
			Default: s.Default.Raw,
			Label:   s.Label,
			Help:    s.Help,
		})
	}
	return schema
}
