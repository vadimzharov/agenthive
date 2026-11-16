package instances

import (
	"encoding/json"
	"fmt"
	"strings"
)

// validateOpencodeConfigJSON rejects admin-supplied opencode.json content
// that isn't a JSON object, before anything touches the cluster (issue
// #65) -- previously this only surfaced from buildOpencodeConfigJSON,
// after credentials and the namespace had already been re-applied.
// Empty (or whitespace-only) means "no custom config" and is valid.
func validateOpencodeConfigJSON(content string) error {
	if strings.TrimSpace(content) == "" {
		return nil
	}
	var obj map[string]interface{}
	if err := json.Unmarshal([]byte(content), &obj); err != nil {
		return fmt.Errorf("opencodeConfigJson is not a valid JSON object: %w", err)
	}
	return nil
}

// buildOpencodeConfigJSON produces the actual opencode.json content that
// reaches the chart (charts/agenthive-instance/templates/
// opencode-config-configmap.yaml), by taking whatever the admin typed into
// OpencodeConfigJSON and, if LiteLLM is configured, injecting/overwriting
// just the `provider.litellm` entry -- every other top-level key the admin
// wrote (agents, instructions, other providers, ...) survives untouched.
//
// Returns "" (meaning "don't template a ConfigMap at all", same as always)
// when there's neither custom JSON nor LiteLLM settings -- unchanged from
// before LiteLLM existed.
func buildOpencodeConfigJSON(spec StoredSpec) (string, error) {
	// Deliberately no separate "enabled" flag: unlike codeServer/buildkit
	// (which gate real infrastructure -- containers, PVCs, a namespace's
	// Pod Security level -- where a standing on/off switch independent
	// of other fields earns its keep), this is just config content. A
	// separate checkbox here was a pure footgun: confirmed against a
	// real instance where the admin filled in BaseURL/Models but left
	// the (then-separate) enabled checkbox unchecked, and got no
	// opencode.json at all with no obvious reason why. BaseURL presence
	// alone is both necessary and sufficient.
	useLiteLLM := spec.LiteLLMBaseURL != ""
	if strings.TrimSpace(spec.OpencodeConfigJSON) == "" && !useLiteLLM {
		return "", nil
	}

	base := map[string]interface{}{}
	if strings.TrimSpace(spec.OpencodeConfigJSON) != "" {
		if err := json.Unmarshal([]byte(spec.OpencodeConfigJSON), &base); err != nil {
			return "", fmt.Errorf("opencode.json is not valid JSON: %w", err)
		}
	}

	if useLiteLLM {
		provider, _ := base["provider"].(map[string]interface{})
		if provider == nil {
			provider = map[string]interface{}{}
		}
		provider["litellm"] = litellmProviderBlock(spec)
		base["provider"] = provider

		// LiteLLMSetDefault (create-time only -- see StoredSpec's doc
		// comment) sets opencode's own top-level "model" key so this
		// provider is what a brand-new session actually starts with,
		// not just one the admin picks by hand at least once. Unlike
		// provider.litellm above, this only fills the key in when the
		// admin's JSON doesn't set "model" itself (issue #65): the Edit
		// dialog shows the effective file, so a "model" the admin
		// changes there has to stick, not be silently reset on every
		// save. Removing the key brings the default back.
		if _, hasModel := base["model"]; spec.LiteLLMSetDefault && !hasModel {
			if m := firstOrEmpty(spec.LiteLLMModels); m != "" {
				base["model"] = "litellm/" + m
			}
		}
	}

	encoded, err := json.MarshalIndent(base, "", "  ")
	if err != nil {
		return "", fmt.Errorf("encoding opencode.json: %w", err)
	}
	return string(encoded), nil
}

// litellmProviderBlock is opencode's own documented shape for a custom
// OpenAI-compatible provider (https://opencode.ai/docs/providers/,
// cross-checked against LiteLLM's own opencode integration guide):
// `@ai-sdk/openai-compatible` pointed at the proxy's baseURL, with models
// keyed by the exact model_name values the LiteLLM proxy's own config
// exposes -- opencode does no discovery/validation of these, they just
// have to match.
//
// apiKey always references {env:LITELLM_API_KEY} -- opencode's own
// documented env-var-substitution syntax -- unconditionally, matching
// every worked example in opencode's and LiteLLM's own docs, rather than
// AgentHive trying to detect whether that env var will actually be
// set and omitting the option otherwise. Getting the actual value there
// is on the admin: attach an env credential named exactly
// LITELLM_API_KEY (see StoredSpec's doc comment and internal/
// credentials) if the proxy requires one. A proxy that doesn't will just
// see an empty/absent Authorization header either way.
func litellmProviderBlock(spec StoredSpec) map[string]interface{} {
	models := map[string]interface{}{}
	for _, m := range spec.LiteLLMModels {
		if m != "" {
			models[m] = map[string]interface{}{}
		}
	}

	return map[string]interface{}{
		"npm":  "@ai-sdk/openai-compatible",
		"name": "LiteLLM",
		"options": map[string]interface{}{
			"baseURL": spec.LiteLLMBaseURL,
			"apiKey":  "{env:LITELLM_API_KEY}",
		},
		"models": models,
	}
}
