package instances

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Capability is one optional, independently toggleable thing an instance can
// have beyond its base agent (a sidecar, an RBAC grant, an alternate UI).
// Adding a new one is meant to mean adding one file here implementing this
// (and, optionally, the interfaces below) plus one line in
// capabilityRegistry -- not hand-editing Create/Update/buildValues the way
// buildkit/registry/k8sSandbox/codeServer/opencodeTerminal used to be wired,
// each by hand, in five different places. See the seeded AgentDefinitions for
// the same idiom applied to agent types.
type Capability interface {
	// Name identifies this capability in errors/logs, and -- for a
	// capability that also implements SkillProvider -- is the
	// values.yaml `skills` map key (and therefore also the rendered
	// ConfigMap/volume name suffix and mount-directory name; see
	// charts/agenthive-instance/templates/skill-configmaps.yaml and
	// statefulset.yaml's skill volume/volumeMount ranges).
	Name() string
	Enabled(spec StoredSpec) bool
	// Validate reports an error iff spec's enabled state is incompatible
	// with agentType (e.g. opencodeTerminal + Claude, which already runs
	// its own terminal as the pod's only UI). nil if fine, or if this
	// capability isn't enabled at all.
	Validate(spec StoredSpec, agentType AgentType) error
	// ApplyValues contributes this capability's entries to the Helm
	// values map buildValues is assembling.
	ApplyValues(ctx capabilityContext, values map[string]interface{})
	// RequiresToolbox reports whether this capability only works with the
	// full agent-tools toolbox in the agent container (issue #102) --
	// true when the agent drives it through a toolbox binary (buildctl,
	// crane, kubectl, node). validateToolbox rejects enabling one on an
	// instance whose toolbox is off. A plain method on Capability itself,
	// not a separate marker interface, so every capability has to answer
	// it explicitly (see AGENTS.md's marker-interface gotcha).
	RequiresToolbox() bool
}

// capabilityContext carries the handful of things some capabilities'
// ApplyValues need beyond spec itself -- built once per buildValues call.
type capabilityContext struct {
	spec            StoredSpec
	browserPassword string
	// routes is the fleet-wide Ingress-vs-HTTPRoute choice plus extra
	// labels/annotations (see routing.go) -- every capability that
	// exposes a host calls routes.apply rather than building its own
	// route values, so none of them can apply it inconsistently.
	routes routeValues
	// harness is the fleet-wide buildkitd/registry/code-server images
	// (see AgentSettingsStore.GetHarnessCapabilityImages) -- resolved once
	// per buildValues call, read by buildkitCapability/registryCapability/
	// codeServerCapability's own ApplyValues.
	harness HarnessCapabilityImages
	// resources is those same three capabilities' fleet-wide CPU/memory
	// sizing (see AgentSettingsStore.GetHarnessCapabilityResources) --
	// resolved once per buildValues call alongside harness, same reasoning.
	resources HarnessCapabilityResources
	// buildkitIsolation is the fleet-wide buildkit isolation settings
	// (isolation mode, userNamespace, runtimeClassName).
	buildkitIsolation  BuildkitIsolationSettings
	agenthiveURL       string
	cliImage           AgentHiveCLIImage
	defaultMaxChildren int
}

// SkillProvider marks a capability that ships a SKILL.md the agent should
// see -- buildkit/registry/k8sSandbox today, not codeServer/
// opencodeTerminal (those are alternate UIs for a human, not something the
// agent calls). The chart owns the actual skill text (values.yaml's own
// skills.<name>.content default); ApplyValues only ever toggles .enabled,
// via the buildValues loop checking this marker with a type assertion.
//
// isSkillProvider is an unexported marker method, never called -- its only
// job is to make this interface's method set differ from Capability's. A
// prior version of this interface added nothing beyond Capability, which
// made `cap.(SkillProvider)` match every registered capability, codeServer/
// opencodeTerminal included, despite their own doc comments saying they
// aren't one. That wrote an `{"enabled": true}` entry with no `content`
// into values.yaml's skills map for either one once enabled, which
// templates/skill-configmaps.yaml's `$skill.content | nindent 4` can't
// render ("invalid value; expected string") -- caught via a real Create
// failure (codeServer enabled), not a type-checked call site, since the
// bug was the interface failing to narrow anything in the first place.
type SkillProvider interface {
	Capability
	isSkillProvider()
}

var capabilityRegistry = []Capability{
	buildkitCapability{},
	browserCapability{},
	browserHeadlessCapability{},
	agenthiveAccessCapability{},
	chatCapability{},
	agenthiveDocsCapability{},
	opencodeTerminalCapability{},
}

// agenthiveDocsCapability gives the agent read-only access to AgentHive's
// documentation site. The site is public within the cluster and requires no
// API key.
type agenthiveDocsCapability struct{}

func (agenthiveDocsCapability) Name() string          { return "agenthive-docs" }
func (agenthiveDocsCapability) RequiresToolbox() bool { return true }
func (agenthiveDocsCapability) Enabled(spec StoredSpec) bool {
	_, ok := spec.Capabilities["agenthive-docs"]
	return ok
}
func (agenthiveDocsCapability) Validate(StoredSpec, AgentType) error { return nil }
func (agenthiveDocsCapability) isSkillProvider()                     {}
func (c agenthiveDocsCapability) ApplyValues(ctx capabilityContext, values map[string]interface{}) {
	if !c.Enabled(ctx.spec) {
		return
	}
	values["agenthiveDocs"] = map[string]interface{}{
		"enabled": true,
		"docsURL": strings.TrimRight(ctx.agenthiveURL, "/") + "/docs",
	}
}

// agenthiveAccessCapability configures an agent as a depth-one orchestrator.
type agenthiveAccessCapability struct{}

func (agenthiveAccessCapability) Name() string          { return "agenthive-access" }
func (agenthiveAccessCapability) RequiresToolbox() bool { return true }
func (agenthiveAccessCapability) Enabled(spec StoredSpec) bool {
	_, ok := spec.Capabilities["agenthive-access"]
	return ok
}

// agentGetsAH centralizes which agents receive the ah CLI. Extend this when
// another capability starts installing ah.
func agentGetsAH(spec StoredSpec) bool {
	return (agenthiveAccessCapability{}).Enabled(spec) || (chatCapability{}).Enabled(spec)
}

func instanceCapabilityNeedsSignIn(spec StoredSpec) string {
	if (chatCapability{}).Enabled(spec) {
		return "chat"
	}
	if (agenthiveAccessCapability{}).Enabled(spec) {
		return "agenthive-access"
	}
	return ""
}
func (c agenthiveAccessCapability) Validate(spec StoredSpec, _ AgentType) error {
	if !c.Enabled(spec) {
		return nil
	}
	if spec.ParentID != "" {
		return fmt.Errorf("agenthive-access cannot be enabled on a child instance")
	}
	return nil
}
func (agenthiveAccessCapability) isSkillProvider() {}
func (agenthiveAccessCapability) ApplyValues(ctx capabilityContext, values map[string]interface{}) {
	if !(agenthiveAccessCapability{}).Enabled(ctx.spec) {
		return
	}
	var settings struct {
		MaxChildren int `json:"maxChildren"`
		Children    struct {
			Source    string   `json:"source"`
			Templates []string `json:"templates"`
		} `json:"children"`
	}
	_ = json.Unmarshal(ctx.spec.Capabilities["agenthive-access"], &settings)
	if settings.MaxChildren == 0 {
		settings.MaxChildren = ctx.defaultMaxChildren
	}
	if settings.MaxChildren == 0 {
		settings.MaxChildren = 3
	}
	applyAgentHiveAccessValues(ctx, values, map[string]interface{}{
		"maxChildren": settings.MaxChildren,
		"children":    map[string]interface{}{"source": settings.Children.Source, "templates": settings.Children.Templates},
	})
}

func agentHiveAccessBaseValues(ctx capabilityContext) map[string]interface{} {
	return map[string]interface{}{
		"enabled": true, "secretName": "agenthive-access", "apiURL": ctx.agenthiveURL,
		"cliImage": map[string]interface{}{
			"repository": ctx.cliImage.Repository, "tag": ctx.cliImage.Tag, "pullPolicy": ctx.cliImage.PullPolicy,
		},
	}
}

func applyAgentHiveAccessValues(ctx capabilityContext, values, additions map[string]interface{}) {
	merged := map[string]interface{}{}
	if current, ok := values["agenthiveAccess"].(map[string]interface{}); ok {
		for key, value := range current {
			merged[key] = value
		}
	}
	for key, value := range agentHiveAccessBaseValues(ctx) {
		merged[key] = value
	}
	for key, value := range additions {
		merged[key] = value
	}
	values["agenthiveAccess"] = merged
}

// chatCapability lets a persistent agent ask its owner a question through
// AgentHive and adds the per-agent chart values for that capability.
type chatCapability struct{}

func (chatCapability) Name() string          { return "chat" }
func (chatCapability) RequiresToolbox() bool { return false }
func (chatCapability) Enabled(spec StoredSpec) bool {
	_, ok := spec.Capabilities["chat"]
	return ok
}
func (chatCapability) isSkillProvider() {}
func (chatCapability) Validate(spec StoredSpec, _ AgentType) error {
	if !((chatCapability{}).Enabled(spec)) {
		return nil
	}
	if spec.Mode != "persistent" {
		return fmt.Errorf("chat can only be enabled on persistent agents")
	}
	return nil
}
func (chatCapability) ApplyValues(ctx capabilityContext, values map[string]interface{}) {
	if !(chatCapability{}).Enabled(ctx.spec) {
		return
	}
	values["agenthiveChat"] = map[string]interface{}{"enabled": true}
	applyAgentHiveAccessValues(ctx, values, nil)
}

// validateCapabilities runs every registered capability's Validate against
// spec/agentType -- the shared replacement for what used to be an inline,
// duplicated-in-two-places check specific to opencodeTerminal -- plus the
// toolbox dependency rules (validateToolbox).
func validateCapabilities(spec StoredSpec, agentType AgentType) error {
	for _, cap := range capabilityRegistry {
		if err := cap.Validate(spec, agentType); err != nil {
			return err
		}
	}
	return validateToolbox(spec)
}

const errOpencodeTerminalUnsupported = "opencodeTerminalEnabled isn't supported for agentType %q: its definition has no optional terminal (a terminal agent already runs its terminal as the pod's only UI)"

// buildkitCapability: a buildkitd sidecar Deployment the agent can point
// docker/buildctl-compatible tooling at to build and push images -- see
// charts/agenthive-instance/templates/buildkitd-deployment.yaml. Needs the
// instance's namespace at the "privileged" Pod Security Standard (its own
// containers run unprivileged workloads of their own).
type buildkitCapability struct{}

func (buildkitCapability) RequiresToolbox() bool                { return true } // buildctl
func (buildkitCapability) Name() string                         { return "buildkitd" }
func (buildkitCapability) Enabled(spec StoredSpec) bool         { return spec.BuildkitEnabled }
func (buildkitCapability) Validate(StoredSpec, AgentType) error { return nil }
func (buildkitCapability) selector(spec StoredSpec) (string, map[string]string) {
	return spec.buildNamespace(), map[string]string{"app": spec.releaseName() + "-buildkitd"}
}

// resolveBuildkitImage returns the correct image repo:tag for the given
// isolation mode. In rootless mode the -rootless variant of the tag is used
// (latest → rootless, v0.35.1 → v0.35.1-rootless). Kata/privileged use the
// tag as-is.
func resolveBuildkitImage(repo, tag, isolation string) (string, string) {
	if repo == "" {
		repo = "moby/buildkit"
	}
	if tag == "" {
		tag = "latest"
	}
	if isolation == "rootless" {
		tag = rootlessBuildkitTag(tag)
	}
	return repo, tag
}

// rootlessBuildkitTag returns the -rootless variant of a buildkit tag.
// "latest" or "" → "rootless"; already contains "rootless" → unchanged;
// anything else → "<tag>-rootless".
func rootlessBuildkitTag(tag string) string {
	if tag == "" || tag == "latest" {
		return "rootless"
	}
	if strings.Contains(tag, "rootless") {
		return tag
	}
	return tag + "-rootless"
}

func (c buildkitCapability) ApplyValues(ctx capabilityContext, values map[string]interface{}) {
	enabled := c.Enabled(ctx.spec)
	release := ctx.spec.releaseName()
	ns := ctx.spec.buildNamespace()

	imgRepo, imgTag := resolveBuildkitImage(
		ctx.harness.BuildkitRepository,
		ctx.harness.BuildkitTag,
		ctx.buildkitIsolation.Isolation,
	)

	buildkitValues := map[string]interface{}{
		"enabled":          enabled,
		"namespace":        ns,
		"isolation":        ctx.buildkitIsolation.Isolation,
		"userNamespace":    ctx.buildkitIsolation.UserNamespace,
		"runtimeClassName": ctx.buildkitIsolation.RuntimeClassName,
		"tls": map[string]interface{}{
			"serverSecretName": buildkitTLSSecretName(release),
			"clientSecretName": buildkitClientTLSSecretName(release),
		},
		"image": map[string]interface{}{
			"repository": imgRepo,
			"tag":        imgTag,
		},
		"resources": map[string]interface{}{
			"requests": map[string]interface{}{
				"cpu":    ctx.resources.BuildkitRequestsCPU,
				"memory": ctx.resources.BuildkitRequestsMemory,
			},
			"limits": map[string]interface{}{
				"cpu":    ctx.resources.BuildkitLimitsCPU,
				"memory": ctx.resources.BuildkitLimitsMemory,
			},
		},
	}
	if enabled && ctx.harness.BuildkitPullCredential != "" {
		buildkitValues["imagePullSecrets"] = pullSecretNameValues(ctx.spec, []string{ctx.harness.BuildkitPullCredential})
	}
	values["buildkit"] = buildkitValues
}
func (buildkitCapability) isSkillProvider() {}

// k8sSandboxCapability: catalog-only stub for the k8s-sandbox capability.
// The actual namespace/RBAC provisioning is handled by the generic
// capability namespace path (applyCapabilityNamespaces/teardownCapabilityNamespaces).
// This stub only provides catalog metadata and Helm values contribution.
type k8sSandboxCapability struct{}

func (k8sSandboxCapability) RequiresToolbox() bool                { return true } // kubectl/helm
func (k8sSandboxCapability) Name() string                         { return "k8s-sandbox" }
func (k8sSandboxCapability) Enabled(spec StoredSpec) bool         { return spec.K8sSandboxEnabled }
func (k8sSandboxCapability) Validate(StoredSpec, AgentType) error { return nil }
func (c k8sSandboxCapability) ApplyValues(ctx capabilityContext, values map[string]interface{}) {
	values["k8sSandbox"] = map[string]interface{}{
		"enabled":   c.Enabled(ctx.spec),
		"namespace": ctx.spec.K8sSandboxNamespace,
	}
}
func (k8sSandboxCapability) isSkillProvider() {}

// browserCapability: a real Chromium browser (agenthive-browser) as another
// container in the agent's own pod -- see the browser container block in
// statefulset.yaml and values.yaml's browser comment. Two audiences at
// once (issue #4): a human watches/drives it over the noVNC web UI
// (browser-service.yaml + the usual per-capability Ingress/HTTPRoute
// pair), and the agent drives the SAME running browser over CDP at
// localhost:9222. Runs as non-root (uid/gid 1000), read-only root
// filesystem, restricted PSA. Mutually exclusive with browser-headless.
type browserCapability struct{}

func (browserCapability) RequiresToolbox() bool { return true } // the skill's CDP helper runs on the toolbox's node
func (browserCapability) Name() string          { return "browser" }
func (browserCapability) Enabled(spec StoredSpec) bool {
	return spec.BrowserEnabled
}
func (browserCapability) Validate(spec StoredSpec, _ AgentType) error {
	if spec.BrowserEnabled && spec.BrowserHeadlessEnabled {
		return fmt.Errorf("capabilities.browser: conflicts with capabilities.browser-headless")
	}
	return nil
}
func (c browserCapability) ApplyValues(ctx capabilityContext, values map[string]interface{}) {
	values["browser"] = map[string]interface{}{
		"enabled":  c.Enabled(ctx.spec),
		"password": ctx.browserPassword,
		"image": map[string]interface{}{
			"repository": ctx.harness.BrowserRepository,
			"tag":        ctx.harness.BrowserTag,
		},
		"resources": map[string]interface{}{
			"requests": map[string]interface{}{
				"cpu":    ctx.resources.BrowserRequestsCPU,
				"memory": ctx.resources.BrowserRequestsMemory,
			},
			"limits": map[string]interface{}{
				"memory": ctx.resources.BrowserLimitsMemory,
			},
		},
	}
	ctx.routes.apply(values, "browserIngress", "browserHttpRoute", ctx.spec.BrowserHost, ctx.spec.BrowserEnabled && !hasAgentHiveProtectedSurface(ctx.spec, "browser", "web"))
}
func (browserCapability) isSkillProvider() {}

// browserHeadlessCapability: a headless Chromium browser (agenthive-browser-headless)
// as another container in the agent's own pod. CDP only, no noVNC web UI.
// The agent drives it over CDP at localhost:9222. Runs as non-root
// (uid/gid 1000), read-only root filesystem, restricted PSA. No Service,
// Ingress, or route is created. Mutually exclusive with browser.
type browserHeadlessCapability struct{}

func (browserHeadlessCapability) RequiresToolbox() bool { return true } // the skill's CDP helper runs on the toolbox's node
func (browserHeadlessCapability) Name() string          { return "browser-headless" }
func (browserHeadlessCapability) Enabled(spec StoredSpec) bool {
	return spec.BrowserHeadlessEnabled
}
func (browserHeadlessCapability) Validate(spec StoredSpec, _ AgentType) error {
	if spec.BrowserHeadlessEnabled && spec.BrowserEnabled {
		return fmt.Errorf("capabilities.browser-headless: conflicts with capabilities.browser")
	}
	return nil
}
func (c browserHeadlessCapability) ApplyValues(ctx capabilityContext, values map[string]interface{}) {
	values["browserHeadless"] = map[string]interface{}{
		"enabled": c.Enabled(ctx.spec),
		"image": map[string]interface{}{
			"repository": ctx.harness.BrowserHeadlessRepository,
			"tag":        ctx.harness.BrowserHeadlessTag,
		},
		"resources": map[string]interface{}{
			"requests": map[string]interface{}{
				"cpu":    ctx.resources.BrowserHeadlessRequestsCPU,
				"memory": ctx.resources.BrowserHeadlessRequestsMemory,
			},
			"limits": map[string]interface{}{
				"memory": ctx.resources.BrowserHeadlessLimitsMemory,
			},
		},
	}
}
func (browserHeadlessCapability) isSkillProvider() {}

// opencodeTerminalCapability: an optional ttyd+tmux terminal running the
// bare opencode TUI, for opencode instances only -- every other agent
// type (Claude, Codex) already runs its own ttyd+tmux-wrapped terminal as
// the pod's only UI, so this is rejected for anything but AgentOpenCode.
// Checked against agentType != AgentOpenCode specifically (not "==
// AgentClaude"), a bug caught while adding AgentCodex as a third type:
// the original check, and this chart's own matching guard in
// templates/opencode-terminal-service.yaml, both only excluded Claude by
// name, so a Codex instance with this enabled would have sailed past
// both and rendered a Service pointing at a "terminal" named port the
// Codex branch never defines -- silently dangling, not even a render
// failure. See templates/opencode-terminal-service.yaml.
type opencodeTerminalCapability struct{}

func (opencodeTerminalCapability) RequiresToolbox() bool { return false } // ttyd/tmux are in the minimal runtime too
func (opencodeTerminalCapability) Name() string          { return "opencodeTerminal" }
func (opencodeTerminalCapability) Enabled(spec StoredSpec) bool {
	return spec.OpencodeTerminalEnabled
}
func (opencodeTerminalCapability) Validate(spec StoredSpec, agentType AgentType) error {
	if spec.OpencodeTerminalEnabled && !agentHasOptionalTerminal(agentType) {
		return fmt.Errorf(errOpencodeTerminalUnsupported, agentType)
	}
	return nil
}
func (c opencodeTerminalCapability) ApplyValues(ctx capabilityContext, values map[string]interface{}) {
	values["opencodeTerminal"] = map[string]interface{}{"enabled": c.Enabled(ctx.spec)}
	ctx.routes.apply(values, "opencodeTerminalIngress", "opencodeTerminalHttpRoute", ctx.spec.OpencodeTerminalHost, ctx.spec.OpencodeTerminalEnabled && !hasAgentHiveProtectedSurface(ctx.spec, "terminal", "tty"))
}
