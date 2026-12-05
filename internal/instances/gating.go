package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/vadimzharov/agenthive/internal/role"
)

// validateCreateGating checks a CreateRequest for gated fields that a
// non-admin is not allowed to set. Returns nil if the caller is admin
// or all fields pass. Returns *FieldGatedError with every refused field
// named, so the UI can highlight each one.
func (p *Provisioner) validateCreateGating(ctx context.Context, req CreateRequest) error {
	isAdmin := role.IsAdmin(ctx)
	if isAdmin {
		return nil
	}
	if p.agentSettings == nil {
		return nil
	}

	settings, err := p.agentSettings.GetUserFieldGatingSettings(ctx)
	if err != nil {
		return fmt.Errorf("reading user-field-gating settings: %w", err)
	}

	var fields []string
	var details []string

	// Hostname overrides
	if !settings.AllowHostnameOverrides {
		if req.IngressHost != nil && *req.IngressHost != "" {
			fields = append(fields, "ingressHost")
		}
		if req.CodeServerHost != nil && *req.CodeServerHost != "" {
			fields = append(fields, "codeServerHost")
		}
		if req.BrowserHost != nil && *req.BrowserHost != "" {
			fields = append(fields, "browserHost")
		}
		if req.OpencodeTerminalHost != nil && *req.OpencodeTerminalHost != "" {
			fields = append(fields, "opencodeTerminalHost")
		}
		for _, surface := range []struct{ capability, key, field string }{
			{"browser", "web", "capabilities.browser.web.host"},
			{"code-server", "ide", "capabilities.code-server.ide.host"},
			{"terminal", "tty", "capabilities.terminal.tty.host"},
		} {
			if host := capabilitySurfaceHost(req.Capabilities, surface.capability, surface.key); host != "" {
				fields = append(fields, surface.field)
			}
		}
		fields = append(fields, extensionSurfaceHostFields(req.Capabilities, nil)...)
	}

	// Buildkit
	if !settings.AllowBuildkit {
		if req.BuildkitEnabled != nil && *req.BuildkitEnabled || capabilityMapEnables(req.Capabilities, "buildkit") {
			fields = append(fields, "capabilities.buildkit")
		}
	}

	// K8s sandbox
	if !settings.AllowK8sSandbox {
		if req.K8sSandboxEnabled != nil && *req.K8sSandboxEnabled || capabilityMapEnables(req.Capabilities, "k8s-sandbox") {
			fields = append(fields, "capabilities.k8s-sandbox")
		}
	}

	// Runtime class
	if req.RuntimeClassName != "" {
		if !isValidRuntimeClass(req.RuntimeClassName, settings) {
			fields = append(fields, "runtimeClassName")
			details = append(details, "allowed runtime classes: "+strings.Join(allowedRuntimeClassNames(settings), ", "))
		}
	}

	// Agent image: only allowed values are the agent-defaults for the
	// selected agent type. Non-admins can't set arbitrary images.
	if req.ImageRepository != "" || req.ImageTag != "" {
		agentType, err := resolveAgentType(req.AgentType)
		if err != nil {
			// Unknown agentType — skip the image check; Create will
			// reject it later with a proper error.
		} else {
			defaultRepo, defaultTag, err := p.agentSettings.Get(ctx, agentType)
			if err != nil {
				return fmt.Errorf("resolving default image for agentType %q: %w", agentType, err)
			}
			effectiveRepo := firstNonEmpty(req.ImageRepository, defaultRepo)
			effectiveTag := firstNonEmpty(req.ImageTag, defaultTag)
			if effectiveRepo != defaultRepo || effectiveTag != defaultTag {
				fields = append(fields, "imageRepository", "imageTag")
			}
		}
	}

	// Tools image: must be from the harness catalog or the fleet default.
	if req.ToolsImageRepository != "" || req.ToolsImageTag != "" {
		defaultToolsRepo, defaultToolsTag, err := p.agentSettings.GetToolsImage(ctx)
		if err != nil {
			return fmt.Errorf("resolving default tools image: %w", err)
		}
		effectiveToolsRepo := firstNonEmpty(req.ToolsImageRepository, defaultToolsRepo)
		effectiveToolsTag := firstNonEmpty(req.ToolsImageTag, defaultToolsTag)
		catalog, err := p.agentSettings.GetHarnessToolImages(ctx)
		if err != nil {
			return fmt.Errorf("listing tool images: %w", err)
		}
		if !isValidToolsImage(effectiveToolsRepo, effectiveToolsTag, defaultToolsRepo, defaultToolsTag, catalog) {
			fields = append(fields, "toolsImageRepository", "toolsImageTag")
		}
	}

	if len(fields) == 0 {
		return nil
	}

	detail := ""
	if len(details) > 0 {
		detail = details[0]
	}
	return &FieldGatedError{Fields: fields, Detail: detail}
}

// validateUpdateGating checks an UpdateRequest for gated fields that a
// non-admin is not allowed to change. The comparison is against the
// existing stored spec. Only a change to a gated value is refused.
// De-escalation (turning off buildkit/sandbox) is always allowed.
func (p *Provisioner) validateUpdateGating(ctx context.Context, req UpdateRequest, existing *StoredSpec) error {
	isAdmin := role.IsAdmin(ctx)
	if isAdmin {
		return nil
	}
	if p.agentSettings == nil {
		return nil
	}

	settings, err := p.agentSettings.GetUserFieldGatingSettings(ctx)
	if err != nil {
		return fmt.Errorf("reading user-field-gating settings: %w", err)
	}

	var fields []string
	var details []string

	// Hostname overrides: only gate if the value would change AND it's not
	// equal to the existing value. UpdateRequest host fields are *string:
	// nil means "keep current" (not a change), non-nil means the caller
	// wants to set a specific value ("" removes it, non-empty replaces).
	if !settings.AllowHostnameOverrides {
		if req.IngressHost != nil && *req.IngressHost != "" && *req.IngressHost != existing.IngressHost {
			fields = append(fields, "ingressHost")
		}
		if req.CodeServerHost != nil && *req.CodeServerHost != "" && *req.CodeServerHost != existing.CodeServerHost {
			fields = append(fields, "codeServerHost")
		}
		if req.BrowserHost != nil && *req.BrowserHost != "" && *req.BrowserHost != existing.BrowserHost {
			fields = append(fields, "browserHost")
		}
		if req.OpencodeTerminalHost != nil && *req.OpencodeTerminalHost != "" && *req.OpencodeTerminalHost != existing.OpencodeTerminalHost {
			fields = append(fields, "opencodeTerminalHost")
		}
		for _, surface := range []struct{ capability, key, field, existing string }{
			{"browser", "web", "capabilities.browser.web.host", existing.BrowserHost},
			{"code-server", "ide", "capabilities.code-server.ide.host", existing.CodeServerHost},
			{"terminal", "tty", "capabilities.terminal.tty.host", existing.OpencodeTerminalHost},
		} {
			if host := capabilitySurfaceHost(req.Capabilities, surface.capability, surface.key); host != "" && host != surface.existing {
				fields = append(fields, surface.field)
			}
		}
		fields = append(fields, extensionSurfaceHostFields(req.Capabilities, existing.Capabilities)...)
	}

	// Buildkit: only gate escalation (false → true). De-escalation is allowed.
	if !settings.AllowBuildkit {
		if req.BuildkitEnabled != nil && *req.BuildkitEnabled && !existing.BuildkitEnabled || capabilityMapEnables(req.Capabilities, "buildkit") && !capabilityMapEnables(existing.Capabilities, "buildkit") {
			fields = append(fields, "capabilities.buildkit")
		}
	}

	// K8s sandbox: only gate escalation (false → true). De-escalation is allowed.
	if !settings.AllowK8sSandbox {
		if req.K8sSandboxEnabled != nil && *req.K8sSandboxEnabled && !existing.K8sSandboxEnabled || capabilityMapEnables(req.Capabilities, "k8s-sandbox") && !capabilityMapEnables(existing.Capabilities, "k8s-sandbox") {
			fields = append(fields, "capabilities.k8s-sandbox")
		}
	}

	// Runtime class: only gate if the value would change to something
	// outside the allowed set.
	if req.RuntimeClassName != "" && req.RuntimeClassName != existing.RuntimeClassName {
		if !isValidRuntimeClass(req.RuntimeClassName, settings) {
			fields = append(fields, "runtimeClassName")
			details = append(details, "allowed runtime classes: "+strings.Join(allowedRuntimeClassNames(settings), ", "))
		}
	}

	// Agent image: only gate if the value would change to something
	// outside the agent-defaults.
	if req.ImageRepository != "" || req.ImageTag != "" {
		defaultRepo, defaultTag, err := p.agentSettings.Get(ctx, existing.AgentType)
		if err != nil {
			return fmt.Errorf("resolving default image for agentType %q: %w", existing.AgentType, err)
		}
		effectiveRepo := firstNonEmpty(req.ImageRepository, existing.ImageRepository)
		effectiveTag := firstNonEmpty(req.ImageTag, existing.ImageTag)
		// Allowed: existing value OR agent-defaults value
		if effectiveRepo != existing.ImageRepository || effectiveTag != existing.ImageTag {
			if effectiveRepo != defaultRepo || effectiveTag != defaultTag {
				fields = append(fields, "imageRepository", "imageTag")
			}
		}
	}

	// Tools image: must be from the harness catalog, the fleet default,
	// or the existing value.
	if req.ToolsImageRepository != "" || req.ToolsImageTag != "" {
		defaultToolsRepo, defaultToolsTag, err := p.agentSettings.GetToolsImage(ctx)
		if err != nil {
			return fmt.Errorf("resolving default tools image: %w", err)
		}
		effectiveToolsRepo := firstNonEmpty(req.ToolsImageRepository, existing.ToolsImageRepository)
		effectiveToolsTag := firstNonEmpty(req.ToolsImageTag, existing.ToolsImageTag)
		// Allowed: existing value OR fleet default OR catalog entry
		if effectiveToolsRepo != existing.ToolsImageRepository || effectiveToolsTag != existing.ToolsImageTag {
			if effectiveToolsRepo != defaultToolsRepo || effectiveToolsTag != defaultToolsTag {
				catalog, err := p.agentSettings.GetHarnessToolImages(ctx)
				if err != nil {
					return fmt.Errorf("listing tool images: %w", err)
				}
				if !isValidToolsImage(effectiveToolsRepo, effectiveToolsTag, defaultToolsRepo, defaultToolsTag, catalog) {
					fields = append(fields, "toolsImageRepository", "toolsImageTag")
				}
			}
		}
	}

	if len(fields) == 0 {
		return nil
	}

	detail := ""
	if len(details) > 0 {
		detail = details[0]
	}
	return &FieldGatedError{Fields: fields, Detail: detail}
}

// isValidRuntimeClass checks whether the given runtime class name is
// allowed for non-admin callers according to the current settings.
// An empty default + empty allowlist means "only the default" (empty string).
func isValidRuntimeClass(name string, settings UserFieldGatingSettings) bool {
	if name == settings.DefaultRuntimeClass {
		return true
	}
	return slices.Contains(settings.AllowedRuntimeClasses, name)
}

// allowedRuntimeClassNames returns a human-readable list of allowed
// runtime class names for the error detail string.
func allowedRuntimeClassNames(settings UserFieldGatingSettings) []string {
	names := settings.AllowedRuntimeClasses
	if settings.DefaultRuntimeClass != "" {
		if !slices.Contains(names, settings.DefaultRuntimeClass) {
			names = append([]string{settings.DefaultRuntimeClass}, names...)
		}
	}
	if len(names) == 0 {
		return []string{"(cluster default)"}
	}
	return names
}

// isValidToolsImage checks whether the given tools image (repo:tag) is
// allowed for non-admin callers. Allowed values are the fleet default
// or any entry in the harness catalog.
func isValidToolsImage(repo, tag, defaultRepo, defaultTag string, catalog []HarnessToolImage) bool {
	if repo == defaultRepo && tag == defaultTag {
		return true
	}
	for _, img := range catalog {
		if img.Repository == repo && img.Tag == tag {
			return true
		}
	}
	return false
}

func capabilityMapEnables(capabilities map[string]json.RawMessage, id string) bool {
	raw, ok := capabilities[id]
	return ok && len(raw) > 0 && string(raw) != "null"
}

func capabilitySurfaceHost(capabilities map[string]json.RawMessage, id, surface string) string {
	var capability map[string]json.RawMessage
	if json.Unmarshal(capabilities[id], &capability) != nil {
		return ""
	}
	var settings map[string]json.RawMessage
	if json.Unmarshal(capability[surface], &settings) != nil {
		return ""
	}
	var host string
	_ = json.Unmarshal(settings["host"], &host)
	return host
}

// extensionSurfaceHostFields lists capabilities.<id>.<key>.host for every
// surface of an extension capability (other than code-server, which the
// explicit lists above already cover) whose request sets a host that
// differs from the stored one. A surface left without a host still gets
// its generated default, which isn't an override.
func extensionSurfaceHostFields(requested, stored map[string]json.RawMessage) []string {
	ids := make([]string, 0, len(requested))
	for id := range requested {
		if id == "code-server" || isHardcodedCatalogID(id) {
			continue
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var fields []string
	for _, id := range ids {
		var capability map[string]json.RawMessage
		if json.Unmarshal(requested[id], &capability) != nil {
			continue
		}
		keys := make([]string, 0, len(capability))
		for key := range capability {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			host := capabilitySurfaceHost(requested, id, key)
			if host == "" || host == capabilitySurfaceHost(stored, id, key) {
				continue
			}
			fields = append(fields, fmt.Sprintf("capabilities.%s.%s.host", id, key))
		}
	}
	return fields
}
