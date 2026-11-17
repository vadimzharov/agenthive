package instances

import (
	"encoding/json"
	"testing"
)

func decodeOpencodeConfig(t *testing.T, s string) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("effective opencode.json isn't valid JSON: %v\n%s", err, s)
	}
	return m
}

func TestValidateOpencodeConfigJSON(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		wantErr bool
	}{
		{"empty", "", false},
		{"whitespace", "  \n\t", false},
		{"object", `{"theme": "dark"}`, false},
		{"syntax error", `{"theme": "dark",}`, true},
		{"array", `[1, 2]`, true},
		{"string", `"x"`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateOpencodeConfigJSON(tc.content)
			if (err != nil) != tc.wantErr {
				t.Fatalf("validateOpencodeConfigJSON(%q) error = %v, wantErr %v", tc.content, err, tc.wantErr)
			}
		})
	}
}

func TestBuildOpencodeConfigJSONLLMOnly(t *testing.T) {
	// The k8s03 shape from issue #65: nothing typed by hand, the whole file
	// comes from the LLM provider fields.
	spec := StoredSpec{
		LLMBaseURL:    "https://litellm.example",
		LLMModels:     []string{"hybrid"},
		LLMSetDefault: true,
	}
	out, err := buildOpencodeConfigJSON(spec)
	if err != nil {
		t.Fatal(err)
	}
	m := decodeOpencodeConfig(t, out)
	if m["model"] != "llm/hybrid" {
		t.Errorf("model = %v, want llm/hybrid", m["model"])
	}
	provider, _ := m["provider"].(map[string]interface{})
	block, ok := provider["llm"].(map[string]interface{})
	if !ok {
		t.Fatalf("provider.llm missing: %s", out)
	}
	if key := block["options"].(map[string]interface{})["apiKey"]; key != "{env:LLM_API_KEY}" {
		t.Errorf("apiKey = %v, want {env:LLM_API_KEY}", key)
	}
}

func TestBuildOpencodeConfigJSONAdminModelWins(t *testing.T) {
	// Saving the effective file back from the editor with a changed
	// "model" must keep that model, not reset it to the gateway default.
	spec := StoredSpec{
		OpencodeConfigJSON: `{"model": "anthropic/claude-sonnet-5", "theme": "dark"}`,
		LLMBaseURL:         "https://litellm.example",
		LLMModels:          []string{"hybrid"},
		LLMSetDefault:      true,
	}
	out, err := buildOpencodeConfigJSON(spec)
	if err != nil {
		t.Fatal(err)
	}
	m := decodeOpencodeConfig(t, out)
	if m["model"] != "anthropic/claude-sonnet-5" {
		t.Errorf("model = %v, want the admin's anthropic/claude-sonnet-5", m["model"])
	}
	if m["theme"] != "dark" {
		t.Errorf("theme = %v, want dark", m["theme"])
	}
}

func TestBuildOpencodeConfigJSONRoundTripIsStable(t *testing.T) {
	// Prefill → save unchanged → render again must give the same file.
	spec := StoredSpec{
		LLMBaseURL:    "https://litellm.example",
		LLMModels:     []string{"hybrid", "fast"},
		LLMSetDefault: true,
	}
	first, err := buildOpencodeConfigJSON(spec)
	if err != nil {
		t.Fatal(err)
	}
	spec.OpencodeConfigJSON = first
	second, err := buildOpencodeConfigJSON(spec)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Errorf("round trip changed the file:\nfirst:  %s\nsecond: %s", first, second)
	}
}

func TestBuildOpencodeConfigJSONProviderStaysManaged(t *testing.T) {
	// provider.llm is still owned by the LLM provider section: a stale
	// copy saved from the editor is replaced, other providers survive.
	spec := StoredSpec{
		OpencodeConfigJSON: `{"provider": {"llm": {"options": {"baseURL": "https://old"}}, "other": {"npm": "x"}}}`,
		LLMBaseURL:         "https://new",
		LLMModels:          []string{"hybrid"},
	}
	out, err := buildOpencodeConfigJSON(spec)
	if err != nil {
		t.Fatal(err)
	}
	provider := decodeOpencodeConfig(t, out)["provider"].(map[string]interface{})
	opts := provider["llm"].(map[string]interface{})["options"].(map[string]interface{})
	if opts["baseURL"] != "https://new" {
		t.Errorf("provider.llm baseURL = %v, want https://new", opts["baseURL"])
	}
	if _, ok := provider["other"]; !ok {
		t.Errorf("provider.other was dropped: %s", out)
	}
}

func TestBuildOpencodeConfigJSONEmpty(t *testing.T) {
	out, err := buildOpencodeConfigJSON(StoredSpec{OpencodeConfigJSON: "  \n"})
	if err != nil || out != "" {
		t.Fatalf("whitespace-only, no LLM gateway: got %q, %v; want no ConfigMap", out, err)
	}
}

func TestBuildOpencodeConfigJSONMigratesLegacyProvider(t *testing.T) {
	// Issue #5: an editor-saved file from before the rename still carries
	// the old generated provider.litellm block and a "litellm/..." model.
	spec := StoredSpec{
		OpencodeConfigJSON: `{"model": "litellm/fast", "provider": {"litellm": {"options": {"apiKey": "{env:LITELLM_API_KEY}"}}, "other": {"npm": "x"}}}`,
		LLMBaseURL:         "https://gw.example",
		LLMModels:          []string{"hybrid", "fast"},
	}
	out, err := buildOpencodeConfigJSON(spec)
	if err != nil {
		t.Fatal(err)
	}
	m := decodeOpencodeConfig(t, out)
	if m["model"] != "llm/fast" {
		t.Errorf("model = %v, want llm/fast", m["model"])
	}
	provider := m["provider"].(map[string]interface{})
	if _, ok := provider["litellm"]; ok {
		t.Errorf("stale provider.litellm kept: %s", out)
	}
	for _, k := range []string{"llm", "other"} {
		if _, ok := provider[k]; !ok {
			t.Errorf("provider.%s missing: %s", k, out)
		}
	}
}

func TestBuildOpencodeConfigJSONLeavesLitellmAloneWithoutGateway(t *testing.T) {
	// No gateway configured: a hand-written provider.litellm is the admin's
	// own and must survive untouched.
	spec := StoredSpec{OpencodeConfigJSON: `{"model": "litellm/x", "provider": {"litellm": {"npm": "y"}}}`}
	out, err := buildOpencodeConfigJSON(spec)
	if err != nil {
		t.Fatal(err)
	}
	m := decodeOpencodeConfig(t, out)
	if m["model"] != "litellm/x" {
		t.Errorf("model = %v, want litellm/x", m["model"])
	}
	if _, ok := m["provider"].(map[string]interface{})["litellm"]; !ok {
		t.Errorf("provider.litellm dropped: %s", out)
	}
}
