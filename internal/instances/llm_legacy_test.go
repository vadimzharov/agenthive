package instances

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// Issue #5: a store record written before the rename still carries the
// litellm* field names.
func TestStoredSpecDecodesLegacyLLMFields(t *testing.T) {
	var spec StoredSpec
	raw := `{"name":"a","litellmBaseUrl":"https://gw","litellmModels":["m1","m2"],"litellmSetDefault":true}`
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		t.Fatal(err)
	}
	if spec.Name != "a" || spec.LLMBaseURL != "https://gw" || len(spec.LLMModels) != 2 || !spec.LLMSetDefault {
		t.Fatalf("legacy fields not carried forward: %+v", spec)
	}

	out, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "litellm") || !strings.Contains(string(out), `"llmBaseUrl":"https://gw"`) {
		t.Fatalf("re-encoded record should use only the new names: %s", out)
	}
}

func TestStoredSpecNewLLMFieldsWin(t *testing.T) {
	var spec StoredSpec
	raw := `{"llmBaseUrl":"https://new","llmModels":["n"],"litellmBaseUrl":"https://old","litellmModels":["o"]}`
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		t.Fatal(err)
	}
	if spec.LLMBaseURL != "https://new" || spec.LLMModels[0] != "n" {
		t.Fatalf("new fields should win: %+v", spec)
	}
}

func TestStoredSpecUnknownFieldsRemainLenient(t *testing.T) {
	var spec StoredSpec
	if err := json.Unmarshal([]byte(`{"name":"legacy-record","removedField":"old-value"}`), &spec); err != nil {
		t.Fatalf("unknown stored field should remain lenient: %v", err)
	}
	if spec.Name != "legacy-record" {
		t.Fatalf("stored spec = %+v", spec)
	}
}

func TestRequestsDecodeLegacyLLMFields(t *testing.T) {
	var c CreateRequest
	if err := json.Unmarshal([]byte(`{"name":"a","litellmBaseUrl":"https://gw","litellmModels":["m"],"litellmSetDefault":true}`), &c); err != nil {
		t.Fatal(err)
	}
	if c.Name != "a" || c.LLMBaseURL != "https://gw" || len(c.LLMModels) != 1 || c.LLMSetDefault == nil || !*c.LLMSetDefault {
		t.Fatalf("create: legacy fields not carried forward: %+v", c)
	}

	var u UpdateRequest
	if err := json.Unmarshal([]byte(`{"litellmModels":[]}`), &u); err != nil {
		t.Fatal(err)
	}
	if u.LLMModels == nil || len(u.LLMModels) != 0 {
		t.Fatalf("update: an explicit empty legacy list must still mean \"clear\": %#v", u.LLMModels)
	}
	var u2 UpdateRequest
	if err := json.Unmarshal([]byte(`{}`), &u2); err != nil {
		t.Fatal(err)
	}
	if u2.LLMModels != nil {
		t.Fatalf("update: absent models must stay nil (leave as-is): %#v", u2.LLMModels)
	}
}

func TestLLMEndpointsLegacyKeyMigration(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "ns"},
		Data:       map[string]string{legacyLLMEndpointsKey: `[{"name":"gw","baseUrl":"https://gw","models":["m"]}]`},
	})
	s := NewAgentSettingsStore(client, "ns")

	got, err := s.GetLLMEndpoints(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "gw" || got[0].BaseURL != "https://gw" {
		t.Fatalf("legacy endpoints not carried forward: %+v", got)
	}
	cm, err := client.CoreV1().ConfigMaps("ns").Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cm.Data[llmEndpointsKey] == "" {
		t.Fatalf("endpoints not re-saved under %s: %v", llmEndpointsKey, cm.Data)
	}

	// Once migrated, the new key is authoritative.
	if err := s.SetLLMEndpoints(ctx, []LLMEndpoint{}); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetLLMEndpoints(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("legacy key resurrected after the new key was saved empty: %+v", got)
	}
}

func TestBuildCodexConfigTOMLUsesGenericNames(t *testing.T) {
	out, err := buildCodexConfigTOML(StoredSpec{LLMBaseURL: "https://gw", LLMModels: []string{"m"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`model_provider = "llm"`, `[model_providers.llm]`, `env_key = "LLM_API_KEY"`, `check_for_update_on_startup = false`, `[features]`, `daemon_auto_start = false`, `plugins = false`} {
		if !strings.Contains(out, want) {
			t.Errorf("config.toml missing %q:\n%s", want, out)
		}
	}

	// Parse the TOML to verify structure (decision 1 from plan v3).
	var parsed map[string]interface{}
	if err := toml.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("gateway config is not valid TOML: %v\n%s", err, out)
	}
	if parsed["check_for_update_on_startup"] != false {
		t.Errorf("check_for_update_on_startup = %v, want false", parsed["check_for_update_on_startup"])
	}
	features, ok := parsed["features"].(map[string]interface{})
	if !ok {
		t.Fatal("features not a table")
	}
	for _, key := range []string{"daemon_auto_start", "plugins"} {
		if features[key] != false {
			t.Errorf("features.%s = %v, want false", key, features[key])
		}
	}
	// The gateway provider structure must still parse.
	mp, ok := parsed["model_providers"].(map[string]interface{})
	if !ok {
		t.Fatal("model_providers not a table")
	}
	llm, ok := mp["llm"].(map[string]interface{})
	if !ok {
		t.Fatal("model_providers.llm not a table")
	}
	if llm["base_url"] != "https://gw" {
		t.Errorf("llm base_url = %v", llm["base_url"])
	}
}

func TestBuildCodexConfigTOMLNoGateway(t *testing.T) {
	out, err := buildCodexConfigTOML(StoredSpec{})
	if err != nil {
		t.Fatal(err)
	}
	if out == "" {
		t.Fatal("no-gateway config must not be empty")
	}

	// Parse the TOML to verify structure.
	var parsed map[string]interface{}
	if err := toml.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("no-gateway config is not valid TOML: %v\n%s", err, out)
	}
	if parsed["check_for_update_on_startup"] != false {
		t.Errorf("check_for_update_on_startup = %v, want false", parsed["check_for_update_on_startup"])
	}
	features, ok := parsed["features"].(map[string]interface{})
	if !ok {
		t.Fatal("features not a table")
	}
	for _, key := range []string{"daemon_auto_start", "plugins"} {
		if features[key] != false {
			t.Errorf("features.%s = %v, want false", key, features[key])
		}
	}
	// Should not contain gateway-specific content.
	if _, hasMP := parsed["model_providers"]; hasMP {
		t.Error("no-gateway config must not contain model_providers")
	}
	if _, hasModel := parsed["model"]; hasModel {
		t.Error("no-gateway config must not contain model")
	}
}

func TestBuildCodexConfigTOMLSandboxAndTUI(t *testing.T) {
	// Both gateway and no-gateway configs must include the sandbox,
	// env-policy, and TUI settings (issues #374, #375).
	for _, tc := range []struct {
		name string
		spec StoredSpec
	}{
		{"no-gateway", StoredSpec{}},
		{"gateway", StoredSpec{LLMBaseURL: "https://gw", LLMModels: []string{"m"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := buildCodexConfigTOML(tc.spec)
			if err != nil {
				t.Fatal(err)
			}

			var parsed map[string]interface{}
			if err := toml.Unmarshal([]byte(out), &parsed); err != nil {
				t.Fatalf("invalid TOML: %v\n%s", err, out)
			}

			// sandbox_mode is a top-level Codex config key.
			if parsed["sandbox_mode"] != "danger-full-access" {
				t.Errorf("sandbox_mode = %v, want danger-full-access", parsed["sandbox_mode"])
			}

			// [shell_environment_policy] ignore_default_excludes = true
			envPolicy, ok := parsed["shell_environment_policy"].(map[string]interface{})
			if !ok {
				t.Fatal("missing [shell_environment_policy] table")
			}
			if envPolicy["ignore_default_excludes"] != true {
				t.Errorf("ignore_default_excludes = %v, want true", envPolicy["ignore_default_excludes"])
			}

			// [tui] alternate_screen = "never"
			tui, ok := parsed["tui"].(map[string]interface{})
			if !ok {
				t.Fatal("missing [tui] table")
			}
			if tui["alternate_screen"] != "never" {
				t.Errorf("tui.alternate_screen = %v, want never", tui["alternate_screen"])
			}
		})
	}
}

func TestBuildCodexConfigTOMLGatewayTopLevelKeys(t *testing.T) {
	// Regression: previously [shell_environment_policy] and [tui] were
	// written BEFORE the gateway's bare keys (model, model_provider),
	// causing TOML to place them inside [tui] instead of at the top
	// level. This broke the gateway for both interactive and task mode.
	out, err := buildCodexConfigTOML(StoredSpec{LLMBaseURL: "https://gw", LLMModels: []string{"m"}})
	if err != nil {
		t.Fatal(err)
	}

	var parsed map[string]interface{}
	if err := toml.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("invalid TOML: %v\n%s", err, out)
	}

	// model and model_provider must be top-level, not inside tui.
	if parsed["model"] != "m" {
		t.Errorf("top-level model = %v, want m", parsed["model"])
	}
	if parsed["model_provider"] != "llm" {
		t.Errorf("top-level model_provider = %v, want llm", parsed["model_provider"])
	}
	if parsed["sandbox_mode"] != "danger-full-access" {
		t.Errorf("top-level sandbox_mode = %v, want danger-full-access", parsed["sandbox_mode"])
	}

	// Confirm tui table does NOT contain model or model_provider.
	tui, ok := parsed["tui"].(map[string]interface{})
	if !ok {
		t.Fatal("missing [tui] table")
	}
	if _, hasModel := tui["model"]; hasModel {
		t.Error("tui.model must not exist — model is a top-level key")
	}
	if _, hasMP := tui["model_provider"]; hasMP {
		t.Error("tui.model_provider must not exist — model_provider is a top-level key")
	}
	if tui["alternate_screen"] != "never" {
		t.Errorf("tui.alternate_screen = %v, want never", tui["alternate_screen"])
	}
}
