package instances

import (
	"fmt"
	"strings"
)

// Capability is one optional, independently toggleable thing an instance can
// have beyond its base agent (a sidecar, an RBAC grant, an alternate UI).
// Adding a new one is meant to mean adding one file here implementing this
// (and, optionally, the interfaces below) plus one line in
// capabilityRegistry -- not hand-editing Create/Update/buildValues the way
// buildkit/registry/k8sSandbox/codeServer/opencodeTerminal used to be wired,
// each by hand, in five different places. See agents.go's agentProfiles for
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
	spec               StoredSpec
	codeServerPassword string
	browserPassword    string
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
	// codeServerDataInTemplate: the live StatefulSet already has
	// code-server-data as a volumeClaimTemplate (an instance created
	// before #40), so the chart has to keep it there -- see
	// codeServerDataInTemplate in provisioner.go.
	codeServerDataInTemplate bool
	// buildkitIsolation is the fleet-wide buildkit isolation settings
	// (isolation mode, userNamespace, runtimeClassName).
	buildkitIsolation BuildkitIsolationSettings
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
	registryCapability{},
	k8sSandboxCapability{},
	k8sAwarenessCapability{},
	codeServerCapability{},
	browserCapability{},
	opencodeTerminalCapability{},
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

const errOpencodeTerminalUnsupported = "opencodeTerminalEnabled is only supported for agentType %q, which already runs its own terminal as the pod's only UI"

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

	values["buildkit"] = map[string]interface{}{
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
}
func (buildkitCapability) isSkillProvider() {}

// registryCapability: an in-cluster container registry the agent can push
// images it builds to -- see templates/registry-deployment.yaml.
type registryCapability struct{}

func (registryCapability) RequiresToolbox() bool                { return true } // buildctl/crane push to it
func (registryCapability) Name() string                         { return "registry" }
func (registryCapability) Enabled(spec StoredSpec) bool         { return spec.RegistryEnabled }
func (registryCapability) Validate(StoredSpec, AgentType) error { return nil }
func (c registryCapability) ApplyValues(ctx capabilityContext, values map[string]interface{}) {
	values["registry"] = map[string]interface{}{
		"enabled": c.Enabled(ctx.spec),
		"image": map[string]interface{}{
			"repository": ctx.harness.RegistryRepository,
			"tag":        ctx.harness.RegistryTag,
		},
		"resources": map[string]interface{}{
			"requests": map[string]interface{}{
				"cpu":    ctx.resources.RegistryRequestsCPU,
				"memory": ctx.resources.RegistryRequestsMemory,
			},
			"limits": map[string]interface{}{
				"memory": ctx.resources.RegistryLimitsMemory,
			},
		},
	}
}
func (registryCapability) isSkillProvider() {}

// k8sSandboxCapability: a separate namespace the agent's ServiceAccount
// gets `admin` RBAC in, to deploy its own workloads into. This capability
// only covers the values-map contribution and (today, a no-op) agent-type
// validation -- the actual namespace/RBAC provisioning is a genuinely
// bespoke, multi-step lifecycle (create-time-only naming, idempotent
// re-apply on Update, rollback-on-failure) that stays as explicit
// ensureK8sSandbox/teardownK8sSandbox/validateK8sSandboxNamespace calls in
// Create/Update/Delete -- see namespace.go.
type k8sSandboxCapability struct{}

func (k8sSandboxCapability) RequiresToolbox() bool                { return true } // kubectl/helm
func (k8sSandboxCapability) Name() string                         { return "k8s-sandbox" }
func (k8sSandboxCapability) Enabled(spec StoredSpec) bool         { return spec.K8sSandboxEnabled }
func (k8sSandboxCapability) Validate(StoredSpec, AgentType) error { return nil }
func (c k8sSandboxCapability) ApplyValues(ctx capabilityContext, values map[string]interface{}) {
	// Only tells the chart which namespace/whether to mention it --
	// creating that namespace and its RBAC is ensureK8sSandbox's job
	// (see Create/Update), not something this Helm release does.
	values["k8sSandbox"] = map[string]interface{}{
		"enabled":   c.Enabled(ctx.spec),
		"namespace": ctx.spec.K8sSandboxNamespace,
	}
}
func (k8sSandboxCapability) isSkillProvider() {}

// k8sAwarenessCapability: a pure skill, no infrastructure at all -- unlike
// every other capability here, ApplyValues contributes nothing to the
// values map beyond what the shared skills-loop in buildValues already
// adds for any SkillProvider (enabled/content). Tells the agent what its
// own hosting actually is (a pod, not Compose/a VM) -- see
// charts/agenthive-instance/values.yaml's skills.k8s-awareness content.
type k8sAwarenessCapability struct{}

func (k8sAwarenessCapability) RequiresToolbox() bool                                 { return false } // a pure skill, no binaries
func (k8sAwarenessCapability) Name() string                                          { return "k8s-awareness" }
func (k8sAwarenessCapability) Enabled(spec StoredSpec) bool                          { return spec.K8sAwarenessEnabled }
func (k8sAwarenessCapability) Validate(StoredSpec, AgentType) error                  { return nil }
func (k8sAwarenessCapability) ApplyValues(capabilityContext, map[string]interface{}) {}
func (k8sAwarenessCapability) isSkillProvider()                                      {}

// codeServerCapability: code-server as a second, browser-based IDE sidecar
// -- see templates/code-server-service.yaml and the codeServer container
// block in statefulset.yaml. Not a SkillProvider: it's an alternate UI for
// a human, not something the agent itself calls.
type codeServerCapability struct{}

func (codeServerCapability) RequiresToolbox() bool                { return false } // its own container and image
func (codeServerCapability) Name() string                         { return "codeServer" }
func (codeServerCapability) Enabled(spec StoredSpec) bool         { return spec.CodeServerEnabled }
func (codeServerCapability) Validate(StoredSpec, AgentType) error { return nil }
func (c codeServerCapability) ApplyValues(ctx capabilityContext, values map[string]interface{}) {
	values["codeServer"] = map[string]interface{}{
		"enabled":  c.Enabled(ctx.spec),
		"password": ctx.codeServerPassword,
		"image": map[string]interface{}{
			"repository": ctx.harness.CodeServerRepository,
			"tag":        ctx.harness.CodeServerTag,
		},
		"resources": map[string]interface{}{
			"requests": map[string]interface{}{
				"cpu":    ctx.resources.CodeServerRequestsCPU,
				"memory": ctx.resources.CodeServerRequestsMemory,
			},
			"limits": map[string]interface{}{
				"memory": ctx.resources.CodeServerLimitsMemory,
			},
		},
		// Set whether or not code-server is enabled: a pre-#40 instance
		// keeps its volumeClaimTemplate even after code-server is turned
		// off, since removing it would be the same immutable change.
		"persistence": map[string]interface{}{
			"inTemplate": ctx.codeServerDataInTemplate,
		},
	}
	ctx.routes.apply(values, "codeServerIngress", "codeServerHttpRoute", ctx.spec.CodeServerHost, ctx.spec.CodeServerEnabled)
}

// browserCapability: a real Chromium browser (jlesage/chromium) as another
// container in the agent's own pod -- see the browser container block in
// statefulset.yaml and values.yaml's browser comment. Two audiences at
// once (issue #4): a human watches/drives it over the web-VNC UI
// (browser-service.yaml + the usual per-capability Ingress/HTTPRoute
// pair), and the agent drives the SAME running browser over CDP at
// localhost:9222 -- which is why, unlike codeServer/opencodeTerminal,
// this IS a SkillProvider: the skill teaches the agent the CDP endpoint
// and how to call it from its guaranteed bash tool.
type browserCapability struct{}

func (browserCapability) RequiresToolbox() bool                { return true } // the skill's CDP helper runs on the toolbox's node
func (browserCapability) Name() string                         { return "browser" }
func (browserCapability) Enabled(spec StoredSpec) bool         { return spec.BrowserEnabled }
func (browserCapability) Validate(StoredSpec, AgentType) error { return nil }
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
	ctx.routes.apply(values, "browserIngress", "browserHttpRoute", ctx.spec.BrowserHost, ctx.spec.BrowserEnabled)
}
func (browserCapability) isSkillProvider() {}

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
	if spec.OpencodeTerminalEnabled && agentType != AgentOpenCode {
		return fmt.Errorf(errOpencodeTerminalUnsupported, AgentOpenCode)
	}
	return nil
}
func (c opencodeTerminalCapability) ApplyValues(ctx capabilityContext, values map[string]interface{}) {
	values["opencodeTerminal"] = map[string]interface{}{"enabled": c.Enabled(ctx.spec)}
	ctx.routes.apply(values, "opencodeTerminalIngress", "opencodeTerminalHttpRoute", ctx.spec.OpencodeTerminalHost, ctx.spec.OpencodeTerminalEnabled)
}
