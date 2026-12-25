package instances

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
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

func TestValidateOpencodeSeedUpdate(t *testing.T) {
	base := StoredSpec{OpencodeConfigJSON: `{"theme":"dark","model":"llm/fast"}`, LLMBaseURL: "https://gateway.example", LLMModels: []string{"fast", "steady"}}
	changedJSON := `{"theme":"light","model":"llm/fast"}`
	changedURL := "https://other.example"
	for _, tc := range []struct {
		name string
		req  UpdateRequest
		want bool
	}{
		{"omitted", UpdateRequest{}, false},
		{"same full payload", UpdateRequest{OpencodeConfigJSON: ptr(`{"theme": "dark", "model": "llm/fast"}`), LLMBaseURL: base.LLMBaseURL, LLMModels: []string{"fast", "steady"}}, false},
		{"changed json", UpdateRequest{OpencodeConfigJSON: &changedJSON}, true},
		{"changed endpoint", UpdateRequest{LLMBaseURL: changedURL}, true},
		{"changed model", UpdateRequest{LLMModels: []string{"steady", "fast"}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateOpencodeSeedUpdate(base, tc.req)
			if (err != nil) != tc.want {
				t.Fatalf("error=%v, want error %v", err, tc.want)
			}
			if err != nil && err.Error() != opencodeSeedImmutableMessage {
				t.Fatalf("error=%q", err)
			}
		})
	}
}

func TestOpencodeAdapterRendersStoredSeedVerbatim(t *testing.T) {
	seed := "{\n  \"theme\": \"dark\"\n}"
	files, err := (opencodeAdapter{}).RenderFiles(StoredSpec{OpencodeConfigJSON: seed}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 0 {
		t.Fatalf("unexpected files without definition entries: %v", files)
	}
	files, err = (opencodeAdapter{}).RenderFiles(StoredSpec{OpencodeConfigJSON: seed}, []v1alpha1.AgentFileSpec{{Path: "/home/opencode/.config/opencode/opencode.json"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := files["/home/opencode/.config/opencode/opencode.json"]; got != seed {
		t.Fatalf("rendered seed=%q, want verbatim %q", got, seed)
	}
}

func ptr(value string) *string { return &value }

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

func TestSeedOpencodeConfig(t *testing.T) {
	tests := []struct {
		name  string
		spec  StoredSpec
		check func(*testing.T, map[string]interface{}, string)
	}{
		{
			name: "json and llm",
			spec: StoredSpec{OpencodeConfigJSON: `{"theme":"dark"}`, LLMBaseURL: "https://gateway.example", LLMModels: []string{"fast"}, LLMSetDefault: true},
			check: func(t *testing.T, got map[string]interface{}, _ string) {
				if got["theme"] != "dark" || got["model"] != "llm/fast" {
					t.Fatalf("unexpected seeded fields: %#v", got)
				}
			},
		},
		{
			name: "json only",
			spec: StoredSpec{OpencodeConfigJSON: `{"model":"litellm/custom","provider":{"litellm":{"npm":"user"}}}`},
			check: func(t *testing.T, got map[string]interface{}, _ string) {
				if got["model"] != "litellm/custom" || got["provider"].(map[string]interface{})["litellm"].(map[string]interface{})["npm"] != "user" {
					t.Fatalf("user JSON was changed: %#v", got)
				}
			},
		},
		{
			name: "llm only",
			spec: StoredSpec{LLMBaseURL: "https://gateway.example", LLMModels: []string{"fast"}},
			check: func(t *testing.T, got map[string]interface{}, _ string) {
				if _, ok := got["provider"].(map[string]interface{})["llm"]; !ok {
					t.Fatalf("provider.llm missing: %#v", got)
				}
			},
		},
		{
			name: "user litellm survives llm merge",
			spec: StoredSpec{OpencodeConfigJSON: `{"model":"litellm/custom","provider":{"litellm":{"npm":"user"}}}`, LLMBaseURL: "https://gateway.example", LLMModels: []string{"fast"}},
			check: func(t *testing.T, got map[string]interface{}, _ string) {
				provider := got["provider"].(map[string]interface{})
				if got["model"] != "litellm/custom" || provider["litellm"].(map[string]interface{})["npm"] != "user" {
					t.Fatalf("legacy provider/model was rewritten: %#v", got)
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			first, err := seedOpencodeConfig(tc.spec)
			if err != nil {
				t.Fatal(err)
			}
			if first == "" {
				t.Fatal("expected config")
			}
			parsed := decodeOpencodeConfig(t, first)
			tc.check(t, parsed, first)
			tc.spec.OpencodeConfigJSON = first
			second, err := seedOpencodeConfig(tc.spec)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(decodeOpencodeConfig(t, first), decodeOpencodeConfig(t, second)) {
				t.Fatalf("seed merge was not idempotent:\n%s\n%s", first, second)
			}
		})
	}
	if got, err := seedOpencodeConfig(StoredSpec{}); err != nil || got != "" {
		t.Fatalf("empty seed = %q, %v; want empty", got, err)
	}
}

// OpenCode 2.x starts on its public free model when "model" is missing, so the
// seed names a configured provider's model.
func TestSeedOpencodeConfigStartsOnConfiguredProvider(t *testing.T) {
	const custom = `"zeta":{"models":{"z":{}}},"mine":{"models":{"b":{},"a":{}}}`
	tests := []struct {
		name, json, baseURL string
		models              []string
		setDefault          bool
		want                interface{}
	}{
		{name: "custom provider", json: `{"provider":{` + custom + `}}`, want: "mine/a"},
		{name: "2.x providers key", json: `{"providers":{` + custom + `}}`, want: "mine/a"},
		{name: "user model wins", json: `{"model":"zeta/z","provider":{` + custom + `}}`, want: "zeta/z"},
		{name: "disabled provider skipped", json: `{"disabled_providers":["mine"],"provider":{` + custom + `}}`, want: "zeta/z"},
		{name: "enabled list respected", json: `{"enabled_providers":["zeta"],"provider":{` + custom + `}}`, want: "zeta/z"},
		{name: "provider without models", json: `{"provider":{"anthropic":{"options":{}}}}`},
		{name: "no provider", json: `{"theme":"dark"}`},
		{name: "gateway without default", baseURL: "https://gw", models: []string{"org/fast", "slow"}, want: "llm/org/fast"},
		{name: "own provider before gateway", json: `{"provider":{` + custom + `}}`, baseURL: "https://gw", models: []string{"fast"}, want: "mine/a"},
		{name: "gateway as default", json: `{"provider":{` + custom + `}}`, baseURL: "https://gw", models: []string{"fast"}, setDefault: true, want: "llm/fast"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			spec := StoredSpec{OpencodeConfigJSON: tc.json, LLMBaseURL: tc.baseURL, LLMModels: tc.models, LLMSetDefault: tc.setDefault}
			out, err := seedOpencodeConfig(spec)
			if err != nil {
				t.Fatal(err)
			}
			if got := decodeOpencodeConfig(t, out)["model"]; got != tc.want {
				t.Fatalf("model = %v, want %v", got, tc.want)
			}
			if tc.json == "" {
				return
			}
			spec.OpencodeConfigJSON = out
			if err := validateOpencodeSeedUpdate(spec, UpdateRequest{OpencodeConfigJSON: &tc.json}); err != nil {
				t.Errorf("resending the create-time JSON was rejected: %v", err)
			}
		})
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

func TestBuildOpencodeConfigJSONKeepsPerModelSettings(t *testing.T) {
	// Issue #128: settings inside provider.llm that AgentHive doesn't own
	// must survive the merge instead of being reset to {}.
	spec := StoredSpec{
		OpencodeConfigJSON: `{"provider": {"llm": {
			"npm": "@ai-sdk/openai-compatible",
			"options": {"baseURL": "https://gw.example", "timeout": 600000},
			"models": {"hybrid": {"name": "Hybrid", "limit": {"context": 180000}}, "extra": {"name": "Extra"}}
		}}}`,
		LLMBaseURL: "https://gw.example",
		LLMModels:  []string{"hybrid", "fast"},
	}
	out, err := buildOpencodeConfigJSON(spec)
	if err != nil {
		t.Fatal(err)
	}
	block := decodeOpencodeConfig(t, out)["provider"].(map[string]interface{})["llm"].(map[string]interface{})
	models := block["models"].(map[string]interface{})
	hybrid := models["hybrid"].(map[string]interface{})
	if hybrid["name"] != "Hybrid" || hybrid["limit"].(map[string]interface{})["context"] != float64(180000) {
		t.Errorf("models.hybrid = %v, want the admin's name/limit", hybrid)
	}
	if fast, ok := models["fast"].(map[string]interface{}); !ok || len(fast) != 0 {
		t.Errorf("models.fast = %v, want {} (in LLMModels, not in the JSON)", models["fast"])
	}
	if _, ok := models["extra"]; ok {
		t.Errorf("models.extra kept, want it dropped (not in LLMModels)")
	}
	opts := block["options"].(map[string]interface{})
	if opts["timeout"] != float64(600000) || opts["apiKey"] != "{env:LLM_API_KEY}" {
		t.Errorf("options = %v, want admin's timeout plus generated apiKey", opts)
	}
	if block["name"] != "LLM gateway" {
		t.Errorf("name = %v, want the generated name", block["name"])
	}
}
