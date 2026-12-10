package instances

import (
	"context"
	"fmt"

	"github.com/vadimzharov/agenthive/internal/agentseeds"
)

// AgentType selects which coding agent an instance runs -- see
// charts/agenthive-instance/values.yaml's agentType comment for how this
// reaches the chart (it just selects a template branch; the chart itself
// carries no per-agent-type defaulting of its own).
type AgentType string

const (
	AgentOpenCode AgentType = "opencode"
	AgentClaude   AgentType = "claude"
	AgentCodex    AgentType = "codex"
)

// AgentProfile is what AgentHive itself needs to know about an agent
// type before an instance's values ever reach the chart: which image to
// default to, and which (if any) of this package's generated-config-file
// mechanisms applies. SupportsOpencodeConfig/SupportsCodexConfig are each
// specific to their own agent (see buildOpencodeConfigJSON/
// the Codex definition's config.toml template) -- neither is a gate on LLM gateway support itself,
// which every agent type gets (see buildValues' "llm" values block
// and StoredSpec's LLM* fields), just via three genuinely different
// mechanisms: opencode gets a generated opencode.json, Codex a generated
// config.toml, Claude talks to a configured endpoint via
// ANTHROPIC_BASE_URL/ANTHROPIC_MODEL env vars with no generated file at
// all. Confirmed (not assumed) while adding Codex as the third agent
// type: this is the one place the two-agent abstraction didn't have an
// obvious shared slot to drop a third mechanism into -- worth keeping
// these as separate fields/functions rather than forcing a premature
// shared "config builder" abstraction neither of the other two would
// actually fit cleanly.
type AgentProfile struct {
	DisplayName            string
	DefaultImageRepository string
	DefaultImageTag        string
	SupportsOpencodeConfig bool
	SupportsCodexConfig    bool

	// ConfigHomePath is the absolute path, inside the main container,
	// that the `config` PVC is mounted at -- see statefulset.yaml's
	// Claude/Codex/opencode branches (/home/claude/.claude,
	// /home/codex/.codex, /home/opencode/.config/opencode). Empty means
	// this agent type doesn't support save/restore.
	ConfigHomePath string

	// ConfigOwner is the in-container user the entrypoint (charts/
	// agenthive-instance/files/<agent>-entrypoint.sh) creates, chowns
	// ConfigHomePath to and su-exec's down to before starting the agent.
	// SaveConfig runs its `tar` as this user, not as the exec's default
	// root: the container drops DAC_OVERRIDE/DAC_READ_SEARCH, so root
	// can't read the agent's own 0600 files (issue #41). Named rather
	// than a numeric uid so a PUID override keeps working.
	ConfigOwner string

	// ConfigSaveExcludes is a list of relative paths (from ConfigHomePath)
	// to exclude from the saved config tarball. These are vendor caches
	// and other disposable files that aren't part of user config. Mount
	// points nested under ConfigHomePath (skills ConfigMaps, subPath
	// overlays like opencode.json or config.toml) are excluded dynamically
	// from the pod's volumeMounts at save time -- see configsave.go's
	// buildTarExcludes.
	ConfigSaveExcludes []string

	// TerminalAlwaysOn marks agent types whose only UI is the ttyd+tmux
	// terminal (statefulset.yaml's Claude/Codex branches), so the
	// terminal can't be turned off. opencode's terminal is optional
	// instead (StoredSpec.OpencodeTerminalEnabled). See
	// Instance.TerminalEnabled, which the Hive map reads.
	TerminalAlwaysOn bool
}

// agentProfiles is the whole registry. Adding a third agent type (Codex,
// or anything else) is meant to mean adding one entry here plus a new
// branch in charts/agenthive-instance/templates/statefulset.yaml's
// agentType conditional -- not touching every call site that currently
// assumes "opencode" implicitly.
var agentProfiles = map[AgentType]AgentProfile{
	AgentOpenCode: {
		DisplayName: "opencode",
		// The unmodified upstream vendor image, not a custom-built
		// wrapper -- see docs/architecture.md's "Vendor images plus the
		// agent-tools toolbox" section. Missing tools come from the
		// toolsImage init container instead (AgentSettingsStore.
		// GetToolsImage), not a rebuilt image. agents/claude/Dockerfile's
		// older sibling, ghcr.io/vadimzharov/opencode-container (built
		// from the separate opencode-docker repo), still works fine if
		// pointed at deliberately.
		DefaultImageRepository: "ghcr.io/anomalyco/opencode",
		DefaultImageTag:        "1.19.6",
		SupportsOpencodeConfig: true,
		ConfigHomePath:         "/home/opencode/.config/opencode",
		ConfigOwner:            "opencode",
		ConfigSaveExcludes:     []string{"./node_modules", "./lost+found"},
	},
	AgentClaude: {
		DisplayName: "Claude Code",
		// Plain upstream node:22-alpine -- there's no official "Claude
		// Code" vendor image; the CLI itself is npm-installed into the
		// agent-runtime image (agents/agent-runtime/Dockerfile's
		// fetch-claude-cli stage), mounted into every pod with or without
		// a toolbox, rather than baked into a custom image
		// (agents/claude/Dockerfile, still around and still works if
		// pointed at deliberately).
		DefaultImageRepository: "node",
		DefaultImageTag:        "22-alpine",
		SupportsOpencodeConfig: false,
		ConfigHomePath:         "/home/claude/.claude",
		ConfigOwner:            "claude",
		ConfigSaveExcludes:     []string{"./lost+found", "./backups"},
		TerminalAlwaysOn:       true,
	},
	AgentCodex: {
		DisplayName: "Codex CLI",
		// Same reasoning as AgentClaude above: no vendor image of its
		// own either, plain node:22-alpine, CLI npm-installed into the
		// agent-runtime image (agents/agent-runtime/Dockerfile's
		// fetch-codex-cli stage) rather than baked into a custom image.
		DefaultImageRepository: "node",
		DefaultImageTag:        "22-alpine",
		SupportsOpencodeConfig: false,
		SupportsCodexConfig:    true,
		ConfigHomePath:         "/home/codex/.codex",
		ConfigOwner:            "codex",
		ConfigSaveExcludes:     []string{"./lost+found", "./app-server-control", "./app-server-daemon"},
		TerminalAlwaysOn:       true,
	},
}

// AllAgentTypes returns every known agent type in a stable order --
// callers that need to enumerate them all (the /api/agent-defaults
// handler, the Settings panel) shouldn't get map-iteration-order jitter.
func AllAgentTypes() []AgentType {
	seeds := agentseeds.Seeds()
	types := make([]AgentType, 0, len(seeds))
	for _, seed := range seeds {
		types = append(types, AgentType(seed.ID))
	}
	return types
}

// ConfigHomePathFor returns the agent's configured home used for config saves.
// ConfigHomePathFor returns the config directory from the current definition lookup.
func ConfigHomePathFor(agentType AgentType) string {
	if spec := agentSpecFor(agentType); spec != nil {
		return spec.Paths.Config
	}
	return ""
}

// ConfigHomePath resolves the config directory from the current definition.
func (p *Provisioner) ConfigHomePath(ctx context.Context, agentType AgentType) string {
	return p.agentProfile(ctx, agentType).ConfigHomePath
}

// resolveAgentType validates the shape of a possibly-empty agentType string
// from a request, defaulting "" to AgentOpenCode for existing clients. The
// configured definition client checks that the id exists and is valid.
func resolveAgentType(s string) (AgentType, error) {
	if s == "" {
		return AgentOpenCode, nil
	}
	if len(s) > 63 {
		return "", fmt.Errorf("agentType %q is longer than 63 characters", s)
	}
	for i, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' && i > 0 && i < len(s)-1) {
			return "", fmt.Errorf("agentType %q must be a DNS-1123 label", s)
		}
	}
	return AgentType(s), nil
}
