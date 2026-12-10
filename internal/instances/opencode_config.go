package instances

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sort"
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
			return fmt.Errorf("%s", opencodeSeedImmutableMessage)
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

// buildOpencodeConfigJSON produces the actual opencode.json content that
// reaches the chart (charts/agenthive-instance/templates/
// opencode-config-configmap.yaml), by taking whatever the admin typed into
// OpencodeConfigJSON and, if an LLM gateway is configured, merging the
// generated `provider.llm` entry into it -- every other key the admin
// wrote (agents, instructions, other providers, per-model settings under
// provider.llm.models.<id>, ...) survives untouched.
//
// Returns "" (meaning "don't template a ConfigMap at all", same as always)
// when there's neither custom JSON nor LLM gateway settings -- unchanged
// from before the gateway existed.
func buildOpencodeConfigJSON(spec StoredSpec) (string, error) {
	out, _, err := mergeOpencodeConfigWithLegacy(spec, true)
	return out, err
}

// seedOpencodeConfig builds the initial file once, before the spec is saved.
// Unlike the legacy render-time merge, it preserves user-supplied litellm
// providers and model names verbatim.
func seedOpencodeConfig(spec StoredSpec) (string, error) {
	out, _, err := mergeOpencodeConfigWithLegacy(spec, false)
	return out, err
}

// mergeOpencodeConfig is buildOpencodeConfigJSON plus the paths of every
// key in spec.OpencodeConfigJSON the merge overwrote or removed because
// the LLM provider section owns it (issue #128). See
// opencodeConfigRegenerated for how that's reported back to the admin.
func mergeOpencodeConfig(spec StoredSpec) (string, [][]string, error) {
	return mergeOpencodeConfigWithLegacy(spec, true)
}

func mergeOpencodeConfigWithLegacy(spec StoredSpec, legacy bool) (string, [][]string, error) {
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
		return "", nil, nil
	}

	base := map[string]interface{}{}
	if strings.TrimSpace(spec.OpencodeConfigJSON) != "" {
		if err := json.Unmarshal([]byte(spec.OpencodeConfigJSON), &base); err != nil {
			return "", nil, fmt.Errorf("opencode.json is not valid JSON: %w", err)
		}
	}

	var regenerated [][]string
	if useLLM {
		provider, ok := base["provider"].(map[string]interface{})
		if !ok {
			if _, present := base["provider"]; present {
				regenerated = append(regenerated, []string{"provider"})
			}
			provider = map[string]interface{}{}
		}
		var block map[string]interface{}
		block, regenerated = mergeLLMProviderBlock(provider[llmProviderID], spec, regenerated)
		provider[llmProviderID] = block
		// Issue #5: before the rename this block was generated as
		// provider.litellm, and since issue #65 an admin's saved JSON
		// usually holds a copy of the whole effective file -- so drop that
		// stale copy (it was always ours: it got overwritten on every
		// render while the gateway was configured) and repoint a "model"
		// that still names it, instead of leaving opencode a second,
		// keyless provider at the old URL.
		if legacy {
			if _, present := provider[legacyLLMProviderID]; present {
				regenerated = append(regenerated, []string{"provider", legacyLLMProviderID})
				delete(provider, legacyLLMProviderID)
			}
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
		// itself (issue #65): the Edit dialog shows the effective file,
		// so a "model" the admin changes there has to stick, not be
		// silently reset on every save. Removing the key brings the
		// default back.
		if _, hasModel := base["model"]; spec.LLMSetDefault && !hasModel {
			if m := firstOrEmpty(spec.LLMModels); m != "" {
				base["model"] = llmProviderID + "/" + m
			}
		}
	}

	encoded, err := json.MarshalIndent(base, "", "  ")
	if err != nil {
		return "", nil, fmt.Errorf("encoding opencode.json: %w", err)
	}
	return string(encoded), regenerated, nil
}

// mergeLLMProviderBlock merges the generated provider.llm entry into the
// admin's own copy of it (existing, which may be nil or not an object).
// AgentHive owns only npm, name, options.baseURL, options.apiKey and the
// set of model IDs (exactly spec.LLMModels); everything else -- per-model
// settings under models.<id> (name, limit, options, ...), other options
// keys (timeout, headers, ...), other block keys -- comes from the admin
// (issue #128). Before that the whole block was replaced on every render,
// so an edit inside it saved fine and then never reached the agent.
//
// A model the admin lists that isn't in spec.LLMModels is dropped: the
// editor saves back a copy of the effective file, so keeping such entries
// would mean a model removed in the LLM provider section never actually
// goes away. Every overwritten or dropped key's path is appended to
// regenerated.
func mergeLLMProviderBlock(existing interface{}, spec StoredSpec, regenerated [][]string) (map[string]interface{}, [][]string) {
	path := func(p ...string) []string { return append([]string{"provider", llmProviderID}, p...) }
	gen := llmProviderBlock(spec)

	block, ok := existing.(map[string]interface{})
	if !ok {
		if existing != nil {
			regenerated = append(regenerated, path())
		}
		return gen, regenerated
	}

	// setOwned writes an owned key into m, recording it when the admin's
	// value was present and different.
	setOwned := func(m map[string]interface{}, key string, value interface{}, p []string) {
		if old, present := m[key]; present && !reflect.DeepEqual(old, value) {
			regenerated = append(regenerated, p)
		}
		m[key] = value
	}
	setOwned(block, "npm", gen["npm"], path("npm"))
	setOwned(block, "name", gen["name"], path("name"))

	genOptions := gen["options"].(map[string]interface{})
	options, ok := block["options"].(map[string]interface{})
	if !ok {
		if _, present := block["options"]; present {
			regenerated = append(regenerated, path("options"))
		}
		options = map[string]interface{}{}
	}
	setOwned(options, "baseURL", genOptions["baseURL"], path("options", "baseURL"))
	setOwned(options, "apiKey", genOptions["apiKey"], path("options", "apiKey"))
	block["options"] = options

	userModels, ok := block["models"].(map[string]interface{})
	if !ok {
		if _, present := block["models"]; present {
			regenerated = append(regenerated, path("models"))
		}
		userModels = map[string]interface{}{}
	}
	models := map[string]interface{}{}
	for id := range gen["models"].(map[string]interface{}) {
		settings, ok := userModels[id].(map[string]interface{})
		if !ok {
			if _, present := userModels[id]; present {
				regenerated = append(regenerated, path("models", id))
			}
			settings = map[string]interface{}{}
		}
		models[id] = settings
	}
	var dropped []string
	for id := range userModels {
		if _, kept := models[id]; !kept {
			dropped = append(dropped, id)
		}
	}
	sort.Strings(dropped)
	for _, id := range dropped {
		regenerated = append(regenerated, path("models", id))
	}
	block["models"] = models
	return block, regenerated
}

// opencodeConfigRegenerated lists, for a Create/Update response, the keys
// of the submitted opencode.json that the LLM provider section overwrote
// or removed (issue #128: "never silently drop an edit"). A key only
// counts when the admin actually changed it: if the submitted value is
// the same as in the instance's previous effective file (previous, ""
// on Create), it's just the editor's stale copy of a value AgentHive
// generated -- e.g. the old baseURL after the admin changed it in the
// LLM provider section -- and not worth a warning.
//
// Paths are dot-joined for display ("provider.llm.models.gpt-4.1"); a
// model ID can itself contain dots, which only matters to a reader.
func opencodeConfigRegenerated(spec StoredSpec, previous string) []string {
	_, paths, err := mergeOpencodeConfig(spec)
	if err != nil || len(paths) == 0 {
		return nil
	}
	var submitted, prev map[string]interface{}
	_ = json.Unmarshal([]byte(spec.OpencodeConfigJSON), &submitted)
	if strings.TrimSpace(previous) != "" {
		_ = json.Unmarshal([]byte(previous), &prev)
	}
	var out []string
	for _, p := range paths {
		value, _ := lookupJSONPath(submitted, p)
		if old, ok := lookupJSONPath(prev, p); ok && reflect.DeepEqual(old, value) {
			continue
		}
		out = append(out, strings.Join(p, "."))
	}
	return out
}

func lookupJSONPath(m map[string]interface{}, path []string) (interface{}, bool) {
	var cur interface{} = m
	for _, key := range path {
		obj, ok := cur.(map[string]interface{})
		if !ok {
			return nil, false
		}
		if cur, ok = obj[key]; !ok {
			return nil, false
		}
	}
	return cur, true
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
