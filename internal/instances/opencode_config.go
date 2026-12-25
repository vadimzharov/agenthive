package instances

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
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

const opencodeSeedImmutableMessage = "opencode.json and the LLM endpoint are set at create; edit the file in the agent's TTY"

func validateOpencodeSeedUpdate(existing StoredSpec, req UpdateRequest) error {
	if req.OpencodeConfigJSON != nil {
		incoming, err := normalizeOpencodeConfigJSON(*req.OpencodeConfigJSON)
		if err != nil {
			return err
		}
		stored, err := normalizeOpencodeConfigJSON(existing.OpencodeConfigJSON)
		if err != nil {
			return fmt.Errorf("stored opencode.json is invalid")
		}
		if incoming != stored {
			// A client may resend the JSON it created the agent with; the
			// stored seed also holds what seedOpencodeConfig added to it.
			resent := existing
			resent.OpencodeConfigJSON = *req.OpencodeConfigJSON
			seeded, err := seedOpencodeConfig(resent)
			if err != nil {
				return err
			}
			if seeded, err = normalizeOpencodeConfigJSON(seeded); err != nil {
				return err
			}
			if incoming == "" || seeded != stored {
				return fmt.Errorf("%s", opencodeSeedImmutableMessage)
			}
		}
	}
	if req.LLMBaseURL != "" && req.LLMBaseURL != existing.LLMBaseURL {
		return fmt.Errorf("%s", opencodeSeedImmutableMessage)
	}
	if req.LLMModels != nil && !slices.Equal(req.LLMModels, existing.LLMModels) {
		return fmt.Errorf("%s", opencodeSeedImmutableMessage)
	}
	return nil
}

func normalizeOpencodeConfigJSON(content string) (string, error) {
	if strings.TrimSpace(content) == "" {
		return "", nil
	}
	var value interface{}
	if err := json.Unmarshal([]byte(content), &value); err != nil {
		return "", fmt.Errorf("opencodeConfigJson is not a valid JSON object: %w", err)
	}
	normalized, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("normalizing opencodeConfigJson: %w", err)
	}
	return string(normalized), nil
}

// buildOpencodeConfigJSON reproduces the former render-time behavior for
// the one-time migration of existing records. Normal rendering now returns
// the stored seed verbatim.
func buildOpencodeConfigJSON(spec StoredSpec) (string, error) {
	return mergeOpencodeConfigWithLegacy(spec, true)
}

// seedOpencodeConfig builds the initial file once, before the spec is saved.
// It preserves user-supplied litellm providers and model names verbatim.
func seedOpencodeConfig(spec StoredSpec) (string, error) {
	return mergeOpencodeConfigWithLegacy(spec, false)
}

func mergeOpencodeConfigWithLegacy(spec StoredSpec, legacy bool) (string, error) {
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
		provider, ok := base["provider"].(map[string]interface{})
		if !ok {
			provider = map[string]interface{}{}
		}
		provider[llmProviderID] = mergeLLMProviderBlock(provider[llmProviderID], spec)
		// Issue #5: before the rename this block was generated as
		// provider.litellm, and since issue #65 saved JSON may hold a copy
		// of the old effective file -- so drop that stale copy and repoint a "model"
		// that still names it, instead of leaving opencode a second,
		// keyless provider at the old URL.
		if legacy {
			delete(provider, legacyLLMProviderID)
		}
		if legacy {
			if m, ok := base["model"].(string); ok && strings.HasPrefix(m, legacyLLMProviderID+"/") {
				base["model"] = llmProviderID + strings.TrimPrefix(m, legacyLLMProviderID)
			}
		}
		base["provider"] = provider

		// LLMSetDefault (create-time only -- see StoredSpec's doc
		// comment) sets opencode's own top-level "model" key so this
		// provider is what a brand-new session actually starts with,
		// not just one the admin picks by hand at least once. This only
		// fills the key in when the admin's JSON doesn't set "model"
		// itself (issue #65). Removing the key from the create-time JSON
		// lets this configured default take effect.
		if _, hasModel := base["model"]; spec.LLMSetDefault && !hasModel {
			if m := firstOrEmpty(spec.LLMModels); m != "" {
				base["model"] = llmProviderID + "/" + m
			}
		}
	}

	if _, hasModel := base["model"]; !hasModel && !legacy {
		if m := configuredOpencodeModel(base, spec); m != "" {
			base["model"] = m
		}
	}

	encoded, err := json.MarshalIndent(base, "", "  ")
	if err != nil {
		return "", fmt.Errorf("encoding opencode.json: %w", err)
	}
	return string(encoded), nil
}

// configuredOpencodeModel picks the starting model for a seed that configures
// providers but names no "model". OpenCode 1.x then started on a configured
// provider; 2.x starts on its own public free model instead, which would
// silently send prompts to a service the user didn't choose. The user's own
// providers win over the gateway, which is the default only on request
// (LLMSetDefault). Providers without a model list are skipped: only OpenCode
// knows their models.
func configuredOpencodeModel(config map[string]interface{}, spec StoredSpec) string {
	disabled, _ := config["disabled_providers"].([]interface{})
	enabled, hasEnabled := config["enabled_providers"].([]interface{})
	usable := func(id string) bool {
		return !slices.Contains(disabled, interface{}(id)) &&
			(!hasEnabled || slices.Contains(enabled, interface{}(id)))
	}
	// "provider" is the 1.x key, which 2.x still reads; "providers" is 2.x's.
	for _, key := range []string{"provider", "providers"} {
		providers, _ := config[key].(map[string]interface{})
		for _, id := range slices.Sorted(maps.Keys(providers)) {
			if !usable(id) || (spec.LLMBaseURL != "" && id == llmProviderID) {
				continue
			}
			block, _ := providers[id].(map[string]interface{})
			models, _ := block["models"].(map[string]interface{})
			if names := slices.Sorted(maps.Keys(models)); len(names) > 0 {
				return id + "/" + names[0]
			}
		}
	}
	if m := firstOrEmpty(spec.LLMModels); spec.LLMBaseURL != "" && m != "" && usable(llmProviderID) {
		return llmProviderID + "/" + m
	}
	return ""
}

// mergeLLMProviderBlock merges the initial generated provider.llm entry
// into the admin's own copy. AgentHive sets npm, name, options.baseURL,
// options.apiKey, and model IDs; other provider and per-model settings
// are retained in the create-time seed.
func mergeLLMProviderBlock(existing interface{}, spec StoredSpec) map[string]interface{} {
	gen := llmProviderBlock(spec)

	block, ok := existing.(map[string]interface{})
	if !ok {
		return gen
	}

	setOwned := func(m map[string]interface{}, key string, value interface{}) {
		m[key] = value
	}
	setOwned(block, "npm", gen["npm"])
	setOwned(block, "name", gen["name"])

	genOptions := gen["options"].(map[string]interface{})
	options, ok := block["options"].(map[string]interface{})
	if !ok {
		options = map[string]interface{}{}
	}
	setOwned(options, "baseURL", genOptions["baseURL"])
	setOwned(options, "apiKey", genOptions["apiKey"])
	block["options"] = options

	userModels, ok := block["models"].(map[string]interface{})
	if !ok {
		userModels = map[string]interface{}{}
	}
	models := map[string]interface{}{}
	for id := range gen["models"].(map[string]interface{}) {
		settings, ok := userModels[id].(map[string]interface{})
		if !ok {
			settings = map[string]interface{}{}
		}
		models[id] = settings
	}
	block["models"] = models
	return block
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
// mergeLLMProviderBlock merges this into the admin's own copy of the
// block rather than replacing it.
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
