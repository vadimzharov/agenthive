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
// OpencodeConfigJSON and, if an LLM gateway is configured, injecting/
// overwriting just the `provider.llm` entry -- every other top-level key
// the admin wrote (agents, instructions, other providers, ...) survives
// untouched.
//
// Returns "" (meaning "don't template a ConfigMap at all", same as always)
// when there's neither custom JSON nor LLM gateway settings -- unchanged
// from before the gateway existed.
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
	useLLM := spec.LLMBaseURL != ""
	if strings.TrimSpace(spec.OpencodeConfigJSON) == "" && !useLLM {
		return "", nil
	}

	base := map[string]interface{}{}
	if strings.TrimSpace(spec.OpencodeConfigJSON) != "" {
		if err := json.Unmarshal([]byte(spec.OpencodeConfigJSON), &base); err != nil {
			return "", fmt.Errorf("opencode.json is not valid JSON: %w", err)
		}
	}

	if useLLM {
		provider, _ := base["provider"].(map[string]interface{})
		if provider == nil {
			provider = map[string]interface{}{}
		}
		provider[llmProviderID] = llmProviderBlock(spec)
		// Issue #5: before the rename this block was generated as
		// provider.litellm, and since issue #65 an admin's saved JSON
		// usually holds a copy of the whole effective file -- so drop that
		// stale copy (it was always ours: it got overwritten on every
		// render while the gateway was configured) and repoint a "model"
		// that still names it, instead of leaving opencode a second,
		// keyless provider at the old URL.
		delete(provider, legacyLLMProviderID)
		if m, ok := base["model"].(string); ok && strings.HasPrefix(m, legacyLLMProviderID+"/") {
			base["model"] = llmProviderID + strings.TrimPrefix(m, legacyLLMProviderID)
		}
		base["provider"] = provider

		// LLMSetDefault (create-time only -- see StoredSpec's doc
		// comment) sets opencode's own top-level "model" key so this
		// provider is what a brand-new session actually starts with,
		// not just one the admin picks by hand at least once. Unlike
		// provider.llm above, this only fills the key in when the
		// admin's JSON doesn't set "model" itself (issue #65): the Edit
		// dialog shows the effective file, so a "model" the admin
		// changes there has to stick, not be silently reset on every
		// save. Removing the key brings the default back.
		if _, hasModel := base["model"]; spec.LLMSetDefault && !hasModel {
			if m := firstOrEmpty(spec.LLMModels); m != "" {
				base["model"] = llmProviderID + "/" + m
			}
		}
	}

	encoded, err := json.MarshalIndent(base, "", "  ")
	if err != nil {
		return "", fmt.Errorf("encoding opencode.json: %w", err)
	}
	return string(encoded), nil
}

// llmProviderBlock is opencode's own documented shape for a custom
// OpenAI-compatible provider (https://opencode.ai/docs/providers/,
// cross-checked against LiteLLM's own opencode integration guide, LiteLLM
// being the most common gateway behind this):
// `@ai-sdk/openai-compatible` pointed at the proxy's baseURL, with models
// keyed by the exact model names the proxy's own config exposes -- opencode does no discovery/validation of these, they just
// have to match.
//
// apiKey always references {env:LLM_API_KEY} -- opencode's own
// documented env-var-substitution syntax -- unconditionally, matching
// every worked example in opencode's and LiteLLM's own docs, rather than
// AgentHive trying to detect whether that env var will actually be
// set and omitting the option otherwise. Getting the actual value there
// is on the admin: attach an env credential named exactly
// LLM_API_KEY (see StoredSpec's doc comment and internal/
// credentials) if the proxy requires one. A proxy that doesn't will just
// see an empty/absent Authorization header either way.
//
// The provider id is llmProviderID ("llm"), so models show up in opencode
// as "llm/<model>"; legacyLLMProviderID is the id it had before issue #5.
func llmProviderBlock(spec StoredSpec) map[string]interface{} {
	models := map[string]interface{}{}
	for _, m := range spec.LLMModels {
		if m != "" {
			models[m] = map[string]interface{}{}
		}
	}

	return map[string]interface{}{
		"npm":  "@ai-sdk/openai-compatible",
		"name": "LLM gateway",
		"options": map[string]interface{}{
			"baseURL": spec.LLMBaseURL,
			"apiKey":  "{env:LLM_API_KEY}",
		},
		"models": models,
	}
}

const (
	llmProviderID       = "llm"
	legacyLLMProviderID = "litellm"
)
