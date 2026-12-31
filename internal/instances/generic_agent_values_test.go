package instances

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestShArg(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`$AGENTHIVE_UPLOADS_DIR`, `"$AGENTHIVE_UPLOADS_DIR"`},
		{`a value with spaces`, `"a value with spaces"`},
		{`say "hello"`, `"say \"hello\""`},
		{"tick`it", "\"tick\\`it\""},
	} {
		if got := shArg(tc.in); got != tc.want {
			t.Errorf("shArg(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSplitDigestImageReference(t *testing.T) {
	for _, tc := range []struct{ ref, repository, tag, digest string }{
		{"registry.example:5000/team/claude@sha256:abcdef", "registry.example:5000/team/claude", "", "sha256:abcdef"},
		{"registry.example:5000/team/claude:2.1@sha256:abcdef", "registry.example:5000/team/claude", "2.1", "sha256:abcdef"},
	} {
		repository, tag, digest := splitDigestImageReference(tc.ref)
		if repository != tc.repository || tag != tc.tag || digest != tc.digest {
			t.Errorf("splitDigestImageReference(%q) = (%q, %q, %q)", tc.ref, repository, tag, digest)
		}
	}
}

func TestAgentFileConfigMapKey(t *testing.T) {
	a := agentFileConfigMapKey("/home/agent/.config/a file.toml")
	b := agentFileConfigMapKey("/home/agent/.config/sub/a file.toml")
	if a == b || len(a) > 253 || !regexp.MustCompile(`^[-._a-zA-Z0-9]+$`).MatchString(a) {
		t.Fatalf("invalid or colliding ConfigMap keys: %q, %q", a, b)
	}
	if a != agentFileConfigMapKey("/home/agent/.config/a file.toml") {
		t.Fatal("key is not stable")
	}
}

func TestDefinitionTemplateContext(t *testing.T) {
	def := v1alpha1.AgentDefinitionSpec{
		User:  v1alpha1.AgentUserSpec{Name: "agent", Home: "/home/agent"},
		Paths: v1alpha1.AgentPathsSpec{Config: "/cfg", Data: "/data", Uploads: "/uploads"},
	}
	ctx := definitionTemplateContext(StoredSpec{ID: "abc", Name: "demo", Mode: "task"}, def,
		map[string]interface{}{"enabled": true, "baseUrl": "https://gateway.example/v1", "models": []string{"one", "two"}, "defaultModel": "one", "keyEnv": "LLM_API_KEY"})
	got, err := renderDefinitionString("{{ .instance.id }}|{{ .instance.name }}|{{ .instance.mode }}|{{ .instance.timezone }}|{{ .paths.config }}|{{ .user.home }}|{{ .llm.models }}", ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"abc", "demo", "task", "UTC", "/cfg", "/home/agent", "one", "two"} {
		if !strings.Contains(got, expected) {
			t.Errorf("template output %q missing %q", got, expected)
		}
	}
}

func seededDefinitions(t *testing.T) *Provisioner {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	if err := agentseeds.SeedDefinitions(context.Background(), c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	for _, seed := range agentseeds.Seeds() {
		name := seed.ID
		var d v1alpha1.AgentDefinition
		if err := c.Get(context.Background(), types.NamespacedName{Namespace: "agenthive", Name: name}, &d); err != nil {
			t.Fatal(err)
		}
		d.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid"}}
		if err := c.Status().Update(context.Background(), &d); err != nil {
			t.Fatal(err)
		}
	}
	p := &Provisioner{}
	p.SetDefinitionClient(c, "agenthive")
	return p
}

func TestBuildAgentValuesFromSeededDefinitions(t *testing.T) {
	p := seededDefinitions(t)
	settings := NewAgentSettingsStore(k8sfake.NewSimpleClientset(), "agenthive")
	settings.SetDefinitionClient(p.definitionClient)
	if repo, tag, err := settings.Get(context.Background(), AgentCodex); err != nil || repo != "node" || tag != "22-alpine" {
		t.Fatalf("definition-backed image defaults = %q:%q, %v", repo, tag, err)
	}
	if cpu, memory, limit, err := settings.GetResourceDefaults(context.Background(), AgentCodex); err != nil || cpu != "250m" || memory != "512Mi" || limit != "2Gi" {
		t.Fatalf("definition-backed resource defaults = %q/%q/%q, %v", cpu, memory, limit, err)
	}
	for _, agent := range AllAgentTypes() {
		t.Run(string(agent), func(t *testing.T) {
			v, err := p.buildAgentValues(context.Background(), StoredSpec{AgentType: agent})
			if err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"image", "user", "paths", "env", "llm", "files", "interactive", "task", "setupScript", "resources"} {
				if _, ok := v[key]; !ok {
					t.Errorf("agent block lacks %q", key)
				}
			}
			if agent == AgentCodex {
				for _, baseURL := range []string{"", "https://gateway.example/v1"} {
					spec := StoredSpec{AgentType: AgentCodex, LLMBaseURL: baseURL, LLMModels: []string{"hybrid"}}
					if baseURL == "" {
						spec.LLMModels = nil
					}
					got, err := p.buildAgentValues(context.Background(), spec)
					if err != nil {
						t.Fatal(err)
					}
					files := got["files"].([]map[string]interface{})
					var content string
					for _, f := range files {
						if f["path"] == "/etc/codex/config.toml" {
							content, _ = f["content"].(string)
						}
					}
					want, err := expectedCodexConfigTOML(spec)
					if err != nil {
						t.Fatal(err)
					}
					if content != want {
						t.Errorf("Codex seed template differs from the pre-#639 buildCodexConfigTOML\n got: %q\nwant: %q", content, want)
					}
				}
			}
			if agent == AgentClaude || agent == AgentCodex || agent == AgentOpenCode || string(agent) == "pi" {
				paths := v["paths"].(map[string]interface{})
				data := paths["data"].(string)
				envs := v["env"].([]map[string]string)
				gotEnv := map[string]string{}
				for _, env := range envs {
					gotEnv[env["name"]] = env["value"]
				}
				for name, want := range map[string]string{
					"GOPATH": data + "/go", "GOMODCACHE": data + "/go/pkg/mod",
					"GOCACHE": data + "/go/build-cache", "NPM_CONFIG_CACHE": data + "/npm-cache",
				} {
					if gotEnv[name] != want {
						t.Errorf("%s = %q, want data-volume path %q", name, gotEnv[name], want)
					}
				}
				extraPath := v["extraPath"].([]interface{})
				foundGoBin := false
				for _, entry := range extraPath {
					foundGoBin = foundGoBin || entry == data+"/go/bin"
				}
				if !foundGoBin {
					t.Errorf("extraPath %v does not include GOPATH/bin", extraPath)
				}
			}
		})
	}
}

func TestBuildAgentValuesAllowsPersistentDefinitionWithoutTask(t *testing.T) {
	ctx := context.Background()
	p := seededDefinitions(t)
	var definition v1alpha1.AgentDefinition
	if err := p.definitionClient.Get(ctx, types.NamespacedName{Namespace: "agenthive", Name: string(AgentOpenCode)}, &definition); err != nil {
		t.Fatal(err)
	}
	definition.Spec.Task = nil
	if err := p.definitionClient.Update(ctx, &definition); err != nil {
		t.Fatal(err)
	}
	values, err := p.buildAgentValues(ctx, StoredSpec{AgentType: AgentOpenCode})
	if err != nil {
		t.Fatalf("render persistent-only definition: %v", err)
	}
	if got := values["task"].(map[string]interface{})["command"]; got != "" {
		t.Fatalf("task command for definition without task = %v, want empty", got)
	}
}

func TestPiDefinitionProvidesSaveConfigProfile(t *testing.T) {
	p := seededDefinitions(t)
	profile := p.agentProfile(context.Background(), AgentType("pi"))
	if profile.ConfigHomePath != "/home/pi/.pi/agent" {
		t.Fatalf("pi config home = %q", profile.ConfigHomePath)
	}
	if !containsStringTest(profile.ConfigSaveExcludes, "./lost+found") {
		t.Fatalf("pi save excludes = %v", profile.ConfigSaveExcludes)
	}
}

func TestPiChatExtensionOnlyRendersWithChatCapability(t *testing.T) {
	p := seededDefinitions(t)
	withoutChat, err := p.buildAgentValues(context.Background(), StoredSpec{AgentType: AgentType("pi")})
	if err != nil {
		t.Fatal(err)
	}
	files := withoutChat["files"].([]map[string]interface{})
	for _, file := range files {
		if file["path"] == "/home/pi/.pi/agent/extensions/agenthive-chat.ts" {
			t.Fatal("Pi Chat extension rendered without the Chat capability")
		}
	}
	withChat, err := p.buildAgentValues(context.Background(), StoredSpec{AgentType: AgentType("pi"), Capabilities: map[string]json.RawMessage{"chat": []byte("{}")}})
	if err != nil {
		t.Fatal(err)
	}
	files = withChat["files"].([]map[string]interface{})
	for _, file := range files {
		if file["path"] == "/home/pi/.pi/agent/extensions/agenthive-chat.ts" {
			if content, _ := file["content"].(string); !strings.Contains(content, "sendUserMessage") {
				t.Fatal("Pi Chat extension did not render its enabled source")
			}
			return
		}
	}
	t.Fatal("Pi Chat extension missing with Chat capability")
}

func containsStringTest(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestOnlyCodexRequiresGatewayModel(t *testing.T) {
	p := seededDefinitions(t)
	for _, agent := range []AgentType{AgentClaude, AgentOpenCode} {
		if _, err := p.buildAgentValues(context.Background(), StoredSpec{AgentType: agent, LLMBaseURL: "https://gateway.example/v1"}); err != nil {
			t.Errorf("%s rejected a gateway without configured models: %v", agent, err)
		}
	}
	if _, err := p.buildAgentValues(context.Background(), StoredSpec{AgentType: AgentCodex, LLMBaseURL: "https://gateway.example/v1"}); err == nil {
		t.Fatal("Codex accepted a gateway without a default model")
	}
}

func TestBuildAgentValuesFallsBackToEmbeddedBuiltInSeed(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	p := &Provisioner{}
	p.SetDefinitionClient(c, "agenthive")
	for _, agent := range AllAgentTypes() {
		if values, err := p.buildAgentValues(context.Background(), StoredSpec{AgentType: agent}); err != nil || values == nil {
			t.Errorf("missing %s definition fallback = %#v, %v", agent, values, err)
		}
	}
	invalid := &v1alpha1.AgentDefinition{
		ObjectMeta: metav1.ObjectMeta{Namespace: "agenthive", Name: "codex"},
		Status:     v1alpha1.AgentDefinitionStatus{Conditions: []metav1.Condition{{Type: "Valid", Status: metav1.ConditionFalse, Reason: "SchemaInvalid"}}},
	}
	if err := c.Create(context.Background(), invalid); err != nil {
		t.Fatal(err)
	}
	if values, err := p.buildAgentValues(context.Background(), StoredSpec{AgentType: AgentCodex}); err != nil || values == nil {
		t.Errorf("invalid built-in definition fallback = %#v, %v", values, err)
	}
	if _, err := p.buildAgentValues(context.Background(), StoredSpec{AgentType: AgentType("custom")}); err == nil {
		t.Fatal("non-built-in without a definition should fail")
	}
}

func TestPiSeedRendersGatewayAndDefaultSettings(t *testing.T) {
	definition, ok := agentseeds.CanonicalSeed("pi")
	if !ok {
		t.Fatal("pi seed is not registered")
	}
	llmCases := []struct {
		name string
		llm  map[string]interface{}
	}{
		{"gateway", map[string]interface{}{"enabled": true, "baseUrl": "https://gateway.example/v1", "models": []string{"model-a", "model-b"}, "defaultModel": "model-a"}},
		{"without-gateway", map[string]interface{}{"enabled": false}},
	}
	for _, tc := range llmCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := definitionTemplateContext(StoredSpec{ID: "test", Name: "test", Mode: "persistent"}, definition.Spec, tc.llm)
			files, err := renderAgentFiles("pi", StoredSpec{}, definition.Spec, ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, file := range files {
				content := file["content"].(string)
				var parsed map[string]interface{}
				if err := json.Unmarshal([]byte(content), &parsed); err != nil {
					t.Fatalf("%s is invalid JSON: %v (%s)", file["path"], err, content)
				}
				switch file["path"] {
				case "/home/pi/.pi/agent/models.json":
					if tc.llm["enabled"] == true {
						providers := parsed["providers"].(map[string]interface{})
						provider := providers["llm"].(map[string]interface{})
						if provider["apiKey"] != "${LLM_API_KEY}" || provider["baseUrl"] != "https://gateway.example/v1" {
							t.Fatalf("gateway provider values mismatch: %#v", provider)
						}
					} else if len(parsed["providers"].(map[string]interface{})) != 0 {
						t.Fatalf("gateway disabled but providers configured: %#v", parsed)
					}
				case "/home/pi/.pi/agent/settings.json":
					if tc.llm["enabled"] == true && (parsed["defaultProvider"] != "llm" || parsed["defaultModel"] != "model-a") {
						t.Fatalf("gateway default settings mismatch: %#v", parsed)
					}
					if tc.llm["enabled"] != true && len(parsed) != 0 {
						t.Fatalf("gateway disabled but default settings are non-empty: %#v", parsed)
					}
				}
			}
		})
	}
}
