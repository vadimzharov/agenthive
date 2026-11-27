package instances

import (
	"fmt"
	"strings"
)

// buildCodexConfigTOML produces the config.toml content that reaches the
// chart (charts/agenthive-instance/templates/codex-config-configmap.yaml)
// for a Codex instance -- Codex's own equivalent of
// buildOpencodeConfigJSON, but deliberately NOT the same mechanism: Codex
// has no way to point at a custom OpenAI-compatible provider via a plain
// env var the way Claude does (ANTHROPIC_BASE_URL) -- LiteLLM's own Codex
// integration guide documents a `config.toml` `[model_providers.<id>]` block
// as the supported path instead. The chart mounts it as Codex's system config
// so the user-owned `~/.codex/config.toml` can override and persist settings.
// See AgentProfile.SupportsCodexConfig's doc comment for why this stayed a
// separate function/field rather than forcing a shared "config builder"
// abstraction with opencode's JSON-shaped one.
//
// Always returns a non-empty config for every Codex instance. The system
// config always includes `check_for_update_on_startup = false` to disable
// the in-pod npm self-update check (issue #180). It also sets
// `[shell.sandbox] mode = "danger-full-access"` (Codex's bubblewrap sandbox
// cannot run under restricted PSS — issue #374),
// `[shell_environment_policy] ignore_default_excludes = true` (so commands
// see all env vars including attached credentials, matching Claude/opencode),
// and `[tui] alternate_screen = "never"` (keeps the chat on the normal
// screen so tmux mouse and copy work — issue #375). When a gateway is
// configured, it also includes the default model and `[model_providers.llm]`
// table.
func buildCodexConfigTOML(spec StoredSpec) (string, error) {
	// check_for_update_on_startup is a top-level key that MUST appear
	// before any [table] header -- TOML places bare keys after a table
	// header into that table, not at the top level. The key disables
	// Codex's in-pod npm self-update check. Users can re-enable it in
	// ~/.codex/config.toml (User layer, precedence 20 > System layer 10).
	var buf strings.Builder
	buf.WriteString(`check_for_update_on_startup = false
sandbox_mode = "danger-full-access"
`)

	buf.WriteString(`
[shell_environment_policy]
ignore_default_excludes = true

[tui]
alternate_screen = "never"
`)

	if spec.LLMBaseURL == "" {
		return buf.String(), nil
	}

	model := firstOrEmpty(spec.LLMModels)
	if model == "" {
		return "", fmt.Errorf("llmModels must have at least one entry to configure Codex's default model")
	}

	// env_key names LLM_API_KEY, not a Codex-specific variable --
	// same credential name opencode's own llmProviderBlock already
	// expects (see its doc comment): one env credential named exactly
	// LLM_API_KEY covers every agent type's gateway wiring, not a
	// per-agent-type name to remember.
	//
	// wire_api = "responses" is the ONLY value this Codex CLI version
	// accepts -- confirmed the hard way: trying "chat" (an older
	// third-party guide's recommendation) fails outright at startup with
	// "wire_api = \"chat\" is no longer supported." A separate live
	// failure against this project's real LiteLLM endpoint ("Model
	// metadata for `hybrid` not found", repeated "Reconnecting...", "high
	// demand" errors) turned out to be an upstream/model-availability
	// issue, not a wire_api problem -- don't re-diagnose that as a config
	// bug without re-confirming against the actual provider first.
	fmt.Fprintf(&buf, `

model = %q
model_provider = "llm"

[model_providers.llm]
name = "LLM gateway"
base_url = %q
env_key = "LLM_API_KEY"
wire_api = "responses"
stream_idle_timeout_ms = 300000
stream_max_retries = 10
`, model, spec.LLMBaseURL)

	return buf.String(), nil
}
