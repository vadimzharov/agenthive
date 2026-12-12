package instances

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"k8s.io/client-go/kubernetes/fake"
)

// With the toolbox off, everything that needs a toolbox binary is
// rejected (as a 400-mapped ValidationError); with it on, nothing changes.
func TestValidateToolbox(t *testing.T) {
	off := StoredSpec{ToolboxDisabled: true}
	cases := []struct {
		name    string
		spec    StoredSpec
		wantErr string
	}{
		{"toolbox on, everything enabled", StoredSpec{BuildkitEnabled: true, RegistryEnabled: true, K8sSandboxEnabled: true, BrowserEnabled: true, SSHCredentialName: "k", Repos: []RepoSpec{{URL: "https://x/y.git"}}}, ""},
		{"toolbox off, bare", off, ""},
		{"toolbox off, code-server ok", with(off, func(s *StoredSpec) { s.CodeServerEnabled = true }), ""},
		{"toolbox off, k8s-awareness ok", with(off, func(s *StoredSpec) { s.K8sAwarenessEnabled = true }), ""},
		{"toolbox off, opencode terminal ok", with(off, func(s *StoredSpec) { s.OpencodeTerminalEnabled = true }), ""},
		{"toolbox off, repo", with(off, func(s *StoredSpec) { s.Repos = []RepoSpec{{URL: "https://x/y.git"}} }), "cloning repositories"},
		{"toolbox off, legacy repo url", with(off, func(s *StoredSpec) { s.RepoURL = "https://x/y.git" }), "cloning repositories"},
		{"toolbox off, ssh", with(off, func(s *StoredSpec) { s.SSHCredentialName = "k" }), "SSH credential"},
		{"toolbox off, buildkitd", with(off, func(s *StoredSpec) { s.BuildkitEnabled = true }), "buildkitd"},
		{"toolbox off, registry", with(off, func(s *StoredSpec) { s.RegistryEnabled = true }), ""},
		{"toolbox off, k8s-sandbox", with(off, func(s *StoredSpec) { s.K8sSandboxEnabled = true }), "k8s-sandbox"},
		{"toolbox off, browser", with(off, func(s *StoredSpec) { s.BrowserEnabled = true }), "browser"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := validateToolbox(c.spec)
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("got %v, want error containing %q", err, c.wantErr)
			}
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("want a ValidationError (400), got %T", err)
			}
		})
	}
}

func with(s StoredSpec, f func(*StoredSpec)) StoredSpec {
	f(&s)
	return s
}

// The pre-flight's partial spec must carry every field validateToolbox
// reads, or the dialog would accept what Create then rejects.
func TestToolboxCheckSpecMatchesCreate(t *testing.T) {
	req := CreateRequest{Capabilities: map[string]json.RawMessage{"buildkit": json.RawMessage("{}")}}
	if err := validateToolbox(toolboxCheckSpec(req)); err == nil {
		t.Fatal("pre-flight accepted buildkitd with the toolbox off")
	}
	req = CreateRequest{Capabilities: map[string]json.RawMessage{}, RepoURL: "https://x/y.git"}
	if err := validateToolbox(toolboxCheckSpec(req)); err == nil {
		t.Fatal("pre-flight accepted a repo with the toolbox off")
	}
	if toolboxCheckSpec(CreateRequest{}).ToolboxDisabled {
		t.Fatal("omitted toolboxEnabled must default to on")
	}
}

func TestValidateToolRequirements(t *testing.T) {
	settings := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	settings.SetDefaultToolsImage("repo/minimal", "v1")
	ctx := context.Background()
	if err := settings.SetHarnessToolImages(ctx, []HarnessToolImage{{Name: "Minimal", Repository: "repo/minimal", Tag: "v1", IsDefault: true, Tools: []string{"git", "jq"}}}); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{agentSettings: settings}
	spec := StoredSpec{ToolsImageRepository: "repo/minimal", ToolsImageTag: "v1", Capabilities: map[string]json.RawMessage{"buildkit": json.RawMessage(`{}`)}}
	if err := p.validateToolRequirements(ctx, spec); err == nil || !strings.Contains(err.Error(), "needs buildctl") {
		t.Fatalf("error = %v, want missing buildctl", err)
	}
	if err := settings.SetHarnessToolImages(ctx, []HarnessToolImage{{Name: "Custom", Repository: "repo/custom", Tag: "v1", IsDefault: true}}); err != nil {
		t.Fatal(err)
	}
	spec.ToolsImageRepository, spec.ToolsImageTag = "repo/custom", "v1"
	if err := p.validateToolRequirements(ctx, spec); err != nil {
		t.Fatalf("undeclared custom tools rejected: %v", err)
	}
}

// Saved override wins over the chart default field by field; neither set
// means requireRuntimeImage refuses.
func TestRuntimeImageSettings(t *testing.T) {
	ctx := context.Background()
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	img, err := s.GetRuntimeImage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if requireRuntimeImage(img) == nil {
		t.Fatal("empty runtime image accepted")
	}
	s.SetDefaultRuntimeImage(" ghcr.io/o/agenthive-agent-runtime ", "v1")
	if err := s.SetRuntimeImage(ctx, RuntimeImage{Tag: "sha-abc"}); err != nil {
		t.Fatal(err)
	}
	img, err = s.GetRuntimeImage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if img.Repository != "ghcr.io/o/agenthive-agent-runtime" || img.Tag != "sha-abc" {
		t.Fatalf("got %+v", img)
	}
	if err := requireRuntimeImage(img); err != nil {
		t.Fatal(err)
	}
}
