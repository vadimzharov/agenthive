package apiserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/instances"
	"k8s.io/apimachinery/pkg/types"
)

const (
	buildkitPullCredentialSettingKey        = "harness.buildkit.pullCredential"
	registryPullCredentialSettingKey        = "capability.registry.image.pullCredential"
	codeServerPullCredentialSettingKey      = "capability.code-server.image.pullCredential"
	browserPullCredentialSettingKey         = "harness.browser.pullCredential"
	browserHeadlessPullCredentialSettingKey = "harness.browserHeadless.pullCredential"
)

type capabilityFleetValidationError struct {
	message       string
	unprocessable bool
}

func (e *capabilityFleetValidationError) Error() string { return e.message }

type capabilityFleetRule struct {
	kind      string
	values    []string
	children  map[string]capabilityFleetRule
	configKey string
}

func fleetObject(children map[string]capabilityFleetRule) capabilityFleetRule {
	return capabilityFleetRule{kind: "object", children: children}
}

func fleetTypedObject(kind string, children map[string]capabilityFleetRule) capabilityFleetRule {
	return capabilityFleetRule{kind: kind, children: children}
}

func fleetString(configKey string) capabilityFleetRule {
	return capabilityFleetRule{kind: "string", configKey: configKey}
}

func fleetBool(configKey string) capabilityFleetRule {
	return capabilityFleetRule{kind: "bool", configKey: configKey}
}

func fleetStringArray(configKey string) capabilityFleetRule {
	return capabilityFleetRule{kind: "stringArray", configKey: configKey}
}

func fleetInteger(configKey string) capabilityFleetRule {
	return capabilityFleetRule{kind: "integer", configKey: configKey}
}

func fleetEnum(configKey string, values ...string) capabilityFleetRule {
	return capabilityFleetRule{kind: "enum", configKey: configKey, values: values}
}

var capabilityFleetRules = map[string]map[string]capabilityFleetRule{
	"toolbox": {
		"label": fleetString("harness.labels.toolbox"),
	},
	"terminal": {
		"label": fleetString("harness.labels.terminal"),
	},
	"browser": {
		"image": fleetTypedObject("image", map[string]capabilityFleetRule{
			"repository":     fleetString("harness.browser.repository"),
			"tag":            fleetString("harness.browser.tag"),
			"pullCredential": fleetString(browserPullCredentialSettingKey),
		}),
		"resources": fleetTypedObject("resources", map[string]capabilityFleetRule{
			"requests": fleetObject(map[string]capabilityFleetRule{
				"cpu":    fleetString("harness.browser.resources.requestsCpu"),
				"memory": fleetString("harness.browser.resources.requestsMemory"),
			}),
			"limits": fleetObject(map[string]capabilityFleetRule{
				"memory": fleetString("harness.browser.resources.limitsMemory"),
			}),
		}),
		"label": fleetString("harness.labels.browser"),
	},
	"buildkit": {
		"defaultBuildEgressPresets":  fleetStringArray("capability.buildkit.defaultBuildEgressPresets"),
		"ownersMayChangeBuildEgress": fleetBool("capability.buildkit.ownersMayChangeBuildEgress"),
		"image": fleetTypedObject("image", map[string]capabilityFleetRule{
			"repository":     fleetString("harness.buildkit.repository"),
			"tag":            fleetString("harness.buildkit.tag"),
			"pullCredential": fleetString(buildkitPullCredentialSettingKey),
		}),
		"resources": fleetTypedObject("resources", map[string]capabilityFleetRule{
			"requests": fleetObject(map[string]capabilityFleetRule{
				"cpu":    fleetString("harness.buildkit.resources.requestsCpu"),
				"memory": fleetString("harness.buildkit.resources.requestsMemory"),
			}),
			"limits": fleetObject(map[string]capabilityFleetRule{
				"cpu":    fleetString("harness.buildkit.resources.limitsCpu"),
				"memory": fleetString("harness.buildkit.resources.limitsMemory"),
			}),
		}),
		"isolation":        fleetEnum("buildkit.isolation", "rootless", "kata", "privileged"),
		"userNamespace":    fleetBool("buildkit.userNamespace"),
		"runtimeClassName": fleetString("buildkit.runtimeClassName"),
		"label":            fleetString("harness.labels.buildkit"),
	},
	"registry": {
		"image": fleetTypedObject("image", map[string]capabilityFleetRule{
			"repository":     fleetString("capability.registry.image.repository"),
			"tag":            fleetString("capability.registry.image.tag"),
			"pullCredential": fleetString(registryPullCredentialSettingKey),
		}),
		"resources": fleetTypedObject("resources", map[string]capabilityFleetRule{
			"requests": fleetObject(map[string]capabilityFleetRule{
				"cpu":    fleetString("capability.registry.resources.requests.cpu"),
				"memory": fleetString("capability.registry.resources.requests.memory"),
			}),
			"limits": fleetObject(map[string]capabilityFleetRule{
				"memory": fleetString("capability.registry.resources.limits.memory"),
			}),
		}),
		"label": fleetString("harness.labels.registry"),
	},
	"code-server": {
		"image": fleetTypedObject("image", map[string]capabilityFleetRule{
			"repository":     fleetString("harness.codeServer.repository"),
			"tag":            fleetString("harness.codeServer.tag"),
			"pullCredential": fleetString(codeServerPullCredentialSettingKey),
		}),
		"resources": fleetTypedObject("resources", map[string]capabilityFleetRule{
			"requests": fleetObject(map[string]capabilityFleetRule{
				"cpu":    fleetString("harness.codeServer.resources.requestsCpu"),
				"memory": fleetString("harness.codeServer.resources.requestsMemory"),
			}),
			"limits": fleetObject(map[string]capabilityFleetRule{
				"memory": fleetString("harness.codeServer.resources.limitsMemory"),
			}),
		}),
		"label": fleetString("harness.labels.codeServer"),
	},
	"k8s-sandbox": {
		"quota": fleetTypedObject("quota", map[string]capabilityFleetRule{
			"pods":             fleetString("k8sSandbox.quota.maxPods"),
			"requests.cpu":     fleetString("k8sSandbox.quota.cpuRequests"),
			"requests.memory":  fleetString("k8sSandbox.quota.memoryRequests"),
			"limits.memory":    fleetString("k8sSandbox.quota.memoryLimits"),
			"requests.storage": fleetString("k8sSandbox.quota.storageRequests"),
			"pvcs":             fleetString("k8sSandbox.quota.maxPvcs"),
		}),
		"deletePolicy": fleetEnum("k8sSandbox.autoDeleteNamespace", "delete", "retain"),
		"podSecurity":  fleetEnum("k8sSandbox.podSecurityLevel", "restricted", "baseline"),
		"label":        fleetString("harness.labels.k8sSandbox"),
	},
	"agenthive-access": {
		"defaultMaxChildren": fleetInteger("capability.agenthive-access.defaultMaxChildren"),
		"maxChildrenLimit":   fleetInteger("capability.agenthive-access.maxChildrenLimit"),
		"finishedChildTTL":   {kind: "duration", configKey: "capability.agenthive-access.finishedChildTTL"},
		"apiURL":             fleetString("capability.agenthive-access.apiURL"),
	},
}

func (s *Server) applyCapabilityFleetSettings(ctx context.Context, c *instances.CatalogCapability, values map[string]interface{}) error {
	id := c.ID()
	rules, ok := capabilityFleetRules[id]
	if !ok {
		return &capabilityFleetValidationError{message: fmt.Sprintf("capability %q has no fleet settings", id)}
	}
	patches := make(map[string]string)
	removals := make([]string, 0)
	changes := make(map[string]interface{})
	resetDefaults := make(map[string]interface{})
	stored, err := s.agentSettings.GetHarnessCapabilityImages(ctx)
	if err != nil {
		return err
	}
	for key, value := range values {
		rule, ok := rules[key]
		if !ok {
			return fleetValidationError(id, key, "unknown key")
		}
		if value == nil {
			collectFleetRuleKeys(rule, &removals)
			if raw := fleetSchemaDefault(c, key); len(raw) > 0 {
				var defaultValue interface{}
				if err := json.Unmarshal(raw, &defaultValue); err == nil {
					resetDefaults[key] = defaultValue
				}
			}
			continue
		}
		removalCount := len(removals)
		if err := parseCapabilityFleetValue(id, key, rule, value, patches, changes, &removals); err != nil {
			return err
		}
		if len(removals) > removalCount {
			if raw := fleetSchemaDefault(c, key); len(raw) > 0 {
				var defaultValue interface{}
				if err := json.Unmarshal(raw, &defaultValue); err == nil {
					resetDefaults[key] = defaultValue
				}
			}
		}
		if image, ok := value.(map[string]interface{}); ok {
			if credential, ok := image["pullCredential"].(string); ok {
				var previous string
				switch id {
				case "buildkit":
					previous = stored.BuildkitPullCredential
				case "registry":
					previous = stored.RegistryPullCredential
				case "code-server":
					previous = stored.CodeServerPullCredential
				case "browser":
					previous = stored.BrowserPullCredential
				case "browser-headless":
					previous = stored.BrowserHeadlessPullCredential
				}
				if credential != previous {
					if err := s.adminOwnedPullCredential(ctx, credential); err != nil {
						return fleetValidationError(id, key+".pullCredential", err.Error())
					}
				}
			}
		}
	}
	if len(patches) == 0 && len(removals) == 0 {
		return nil
	}

	effective, err := s.buildCapabilityFleetValues(ctx, c)
	if err != nil {
		return err
	}
	for key, value := range resetDefaults {
		effective[key] = value
	}
	for key, value := range changes {
		path := strings.Split(key, ".")
		if path[0] == "quota" {
			path = []string{"quota", strings.Join(path[1:], ".")}
		}
		setCapabilityFleetValue(effective, path, value)
	}
	if id == "buildkit" {
		if names, ok := changes["defaultBuildEgressPresets"].([]string); ok {
			if err := s.validateBuildPresetNames(ctx, names); err != nil {
				return fleetValidationError(id, "defaultBuildEgressPresets", err.Error())
			}
		}
	}
	if id == "agenthive-access" {
		defaultCount, _ := effective["defaultMaxChildren"].(int)
		limit, _ := effective["maxChildrenLimit"].(int)
		if defaultCount < 1 || limit < 1 || defaultCount > limit {
			return fleetValidationError(id, "defaultMaxChildren", "must be between 1 and maxChildrenLimit")
		}
		apiURL, _ := effective["apiURL"].(string)
		if err := validateAgentHiveURL(apiURL); err != nil {
			return fleetValidationError(id, "apiURL", err.Error())
		}
	}
	labels, err := s.agentSettings.GetHarnessCapabilityLabels(ctx)
	if err != nil {
		return err
	}
	labelValues := map[string]string{
		"toolbox": labels.ToolboxLabel, "terminal": labels.TerminalLabel,
		"browser": labels.BrowserLabel, "buildkit": labels.BuildkitLabel,
		"registry": labels.RegistryLabel, "code-server": labels.CodeServerLabel,
		"k8s-sandbox": labels.K8sSandboxLabel,
	}
	if label, ok := changes["label"].(string); ok {
		labelValues[id] = label
	}
	for capability, label := range labelValues {
		c := instances.FindCatalogCapability(capability)
		if c == nil {
			continue
		}
		for _, setting := range c.FleetSettingsSchema() {
			if setting.Key == "label" && setting.Max != nil && len(label) > *setting.Max {
				return fleetValidationError(capability, "label", fmt.Sprintf("must be at most %d characters", *setting.Max))
			}
		}
	}
	if id == "k8s-sandbox" {
		podSecurity, _ := effective["podSecurity"].(string)
		if podSecurity != "restricted" && podSecurity != "baseline" {
			return fleetValidationError(id, "podSecurity", "must be \"restricted\" or \"baseline\"")
		}
	}
	if id == "buildkit" {
		isolation, _ := effective["isolation"].(string)
		if !containsString([]string{"rootless", "kata", "privileged"}, isolation) {
			return fleetValidationError(id, "isolation", "must be \"rootless\", \"kata\", or \"privileged\"")
		}
		runtimeClassName, _ := effective["runtimeClassName"].(string)
		if isolation == "kata" {
			if runtimeClassName == "" {
				return fleetValidationError(id, "runtimeClassName", "kata isolation requires a runtime class")
			}
			classes, err := s.agentSettings.ListRuntimeClasses(ctx)
			if err != nil {
				return fmt.Errorf("listing RuntimeClasses: %w", err)
			}
			found := false
			for _, class := range classes {
				if class.Name == runtimeClassName {
					found = true
					break
				}
			}
			if !found {
				return fleetValidationError(id, "runtimeClassName", fmt.Sprintf("RuntimeClass %q does not exist", runtimeClassName))
			}
		}
	}
	if err := s.agentSettings.PatchCapabilityFleetSettings(ctx, patches, removals); err != nil {
		return err
	}
	// podSecurity change no longer relabels existing namespaces immediately.
	// Instead, affected sandbox agents show "Update available" and are
	// re-rendered on their next Update (fleet setting hash change).
	return nil
}

func (s *Server) validateBuildPresetNames(ctx context.Context, names []string) error {
	if s.definitionClient == nil && len(names) > 0 {
		return fmt.Errorf("egress preset storage is unavailable")
	}
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			return fmt.Errorf("duplicate egress preset %q", name)
		}
		seen[name] = true
		var preset v1alpha1.EgressPreset
		if err := s.definitionClient.Get(ctx, types.NamespacedName{Namespace: s.agentSettings.Namespace(), Name: name}, &preset); err != nil {
			return fmt.Errorf("unknown egress preset %q", name)
		}
		if preset.Spec.Attach == "required" {
			return fmt.Errorf("required preset %q cannot be a build default", name)
		}
	}
	return nil
}

func fleetSchemaDefault(c *instances.CatalogCapability, key string) json.RawMessage {
	for _, setting := range c.FleetSettingsSchema() {
		if setting.Key == key {
			return setting.Default
		}
	}
	return nil
}

func collectFleetRuleKeys(rule capabilityFleetRule, removals *[]string) {
	if rule.configKey != "" {
		*removals = append(*removals, rule.configKey)
	}
	for _, child := range rule.children {
		collectFleetRuleKeys(child, removals)
	}
}

func collectOverriddenFleetKeys(rule capabilityFleetRule, prefix string, raw map[string]string, keys *[]string) {
	if rule.configKey != "" {
		if _, ok := raw[rule.configKey]; ok {
			*keys = append(*keys, prefix)
		}
		return
	}
	for name, child := range rule.children {
		path := name
		if prefix != "" {
			path = prefix + "." + name
		}
		collectOverriddenFleetKeys(child, path, raw, keys)
	}
}

func parseCapabilityFleetValue(capability, key string, rule capabilityFleetRule, value interface{}, patches map[string]string, changes map[string]interface{}, removals *[]string) error {
	if value == nil {
		collectFleetRuleKeys(rule, removals)
		return nil
	}
	if rule.kind == "object" || rule.kind == "image" || rule.kind == "resources" || rule.kind == "quota" {
		object, ok := value.(map[string]interface{})
		if !ok {
			return fleetValidationError(capability, key, "must be an object")
		}
		for name, nestedValue := range object {
			nestedRule, ok := rule.children[name]
			if !ok {
				return fleetValidationError(capability, key+"."+name, "unknown key")
			}
			if err := parseCapabilityFleetValue(capability, key+"."+name, nestedRule, nestedValue, patches, changes, removals); err != nil {
				return err
			}
		}
		return nil
	}
	switch rule.kind {
	case "string", "enum":
		text, ok := value.(string)
		if !ok {
			return fleetValidationError(capability, key, "must be a string")
		}
		if rule.kind == "enum" && text == "" {
			if key == "isolation" {
				text = "rootless"
			} else if key == "podSecurity" {
				text = "restricted"
			}
		}
		if rule.kind == "enum" && !containsString(rule.values, text) {
			return fleetValidationError(capability, key, fmt.Sprintf("must be one of %s", strings.Join(rule.values, ", ")))
		}
		patchValue := text
		if key == "deletePolicy" {
			patchValue = map[string]string{"delete": "true", "retain": "false"}[text]
		}
		patches[rule.configKey] = patchValue
		changes[key] = text
	case "bool":
		boolean, ok := value.(bool)
		if !ok {
			return fleetValidationError(capability, key, "must be a boolean")
		}
		patches[rule.configKey] = fmt.Sprint(boolean)
		changes[key] = boolean
	case "stringArray":
		items, ok := value.([]interface{})
		if !ok {
			return fleetValidationError(capability, key, "must be an array of preset names")
		}
		names := make([]string, 0, len(items))
		for _, item := range items {
			name, ok := item.(string)
			if !ok || name == "" {
				return fleetValidationError(capability, key, "must contain only non-empty strings")
			}
			names = append(names, name)
		}
		encoded, _ := json.Marshal(names)
		patches[rule.configKey] = string(encoded)
		changes[key] = names
	case "integer":
		number, ok := value.(float64)
		if !ok || number != float64(int(number)) || number < 1 || number > 100 {
			return fleetValidationError(capability, key, "must be an integer from 1 to 100")
		}
		patches[rule.configKey] = strconv.Itoa(int(number))
		changes[key] = int(number)
	case "duration":
		text, ok := value.(string)
		if !ok {
			return fleetValidationError(capability, key, "must be a duration string")
		}
		duration, err := time.ParseDuration(text)
		if err != nil || duration <= 0 {
			return fleetValidationError(capability, key, "must be a positive duration")
		}
		patches[rule.configKey] = text
		changes[key] = text
	default:
		return fleetValidationError(capability, key, "has an unsupported type")
	}
	return nil
}

func validateAgentHiveURL(value string) error {
	if value == "" {
		return nil
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return fmt.Errorf("apiURL must be an https:// URL with a host and no credentials")
	}
	return nil
}

func fleetValidationError(capability, key, problem string) error {
	return &capabilityFleetValidationError{message: fmt.Sprintf("capability %q key %q: %s", capability, key, problem), unprocessable: strings.Contains(problem, "unknown egress preset") || strings.Contains(problem, "duplicate egress preset")}
}

func setCapabilityFleetValue(values map[string]interface{}, path []string, value interface{}) {
	current := values
	for _, part := range path[:len(path)-1] {
		next, ok := current[part].(map[string]interface{})
		if !ok {
			if stringValues, stringMap := current[part].(map[string]string); stringMap {
				next = make(map[string]interface{}, len(stringValues))
				for key, value := range stringValues {
					next[key] = value
				}
			} else {
				next = make(map[string]interface{})
			}
			current[part] = next
		}
		current = next
	}
	current[path[len(path)-1]] = value
}
