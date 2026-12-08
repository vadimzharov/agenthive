package instances

import (
	"context"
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
	for _, name := range []string{"opencode", "claude", "codex"} {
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
					want, err := buildCodexConfigTOML(spec)
					if err != nil {
						t.Fatal(err)
					}
					if content != want {
						t.Errorf("Codex seed template differs from buildCodexConfigTOML\n got: %q\nwant: %q", content, want)
					}
				}
			}
		})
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
	if _, err := p.buildAgentValues(context.Background(), StoredSpec{AgentType: AgentType("custom")}); err == nil {
		t.Fatal("non-built-in without a definition should fail")
	}
}
