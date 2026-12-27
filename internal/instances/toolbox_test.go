package instances

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"time"

	"github.com/vadimzharov/agenthive/internal/role"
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
	if _, _, err := settings.SetHarnessToolImages(ctx, []HarnessToolImage{{Name: "Minimal", Repository: "repo/minimal", Tag: "v1", IsDefault: true, Tools: []string{"git", "jq"}}}, nil); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{agentSettings: settings}
	spec := StoredSpec{ToolsImageRepository: "repo/minimal", ToolsImageTag: "v1", Capabilities: map[string]json.RawMessage{"buildkit": json.RawMessage(`{}`)}}
	if err := p.validateToolRequirements(ctx, &spec, nil); err == nil || !strings.Contains(err.Error(), "needs buildctl") {
		t.Fatalf("error = %v, want missing buildctl", err)
	}
	if _, _, err := settings.SetHarnessToolImages(ctx, []HarnessToolImage{{Name: "Custom", Repository: "repo/custom", Tag: "v1", IsDefault: true}}, nil); err != nil {
		t.Fatal(err)
	}
	spec.ToolsImageRepository, spec.ToolsImageTag = "repo/custom", "v1"
	if err := p.validateToolRequirements(ctx, &spec, nil); err != nil {
		t.Fatalf("undeclared custom tools rejected: %v", err)
	}
}

func TestResolveToolboxCatalogName(t *testing.T) {
	ctx := context.Background()
	settings := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	settings.SetDefaultToolsImage("repo/dev", "v1")
	if _, _, err := settings.SetHarnessToolImages(ctx, []HarnessToolImage{{Name: "Developer", Repository: "repo/dev", Tag: "v1", IsDefault: true}}, nil); err != nil {
		t.Fatal(err)
	}
	capabilities := map[string]json.RawMessage{"toolbox": json.RawMessage(`{"delivery":"copy","image":"Developer"}`)}
	got, repo, tag, _, err := settings.resolveToolboxCatalogName(ctx, capabilities, "", "")
	if err != nil || repo != "repo/dev" || tag != "v1" {
		t.Fatalf("resolved %s:%s err=%v", repo, tag, err)
	}
	if strings.Contains(string(got["toolbox"]), "image") {
		t.Fatalf("stored toolbox retains image name: %s", got["toolbox"])
	}
	if !strings.Contains(string(capabilities["toolbox"]), `"image":"Developer"`) {
		t.Fatalf("resolver modified caller capability map: %s", capabilities["toolbox"])
	}
	if !CapabilityMapEnables(got, "toolbox") {
		t.Fatal("image-only toolbox selection disabled the toolbox")
	}
	if _, _, _, _, err := settings.resolveToolboxCatalogName(ctx, map[string]json.RawMessage{"toolbox": json.RawMessage(`{"image":"Missing"}`)}, "", ""); err == nil || !strings.Contains(err.Error(), "Developer") {
		t.Fatalf("unknown name error = %v", err)
	}
	if _, _, _, _, err := settings.resolveToolboxCatalogName(ctx, map[string]json.RawMessage{"toolbox": json.RawMessage(`{"image":"Developer"}`)}, "repo/other", "v1"); err == nil {
		t.Fatal("conflicting toolbox image was accepted")
	}
	legacy := map[string]json.RawMessage{"toolbox": json.RawMessage(`{"delivery":"copy","image":"ignored"}`)}
	stripResolvedToolboxImage(legacy)
	if strings.Contains(string(legacy["toolbox"]), "image") {
		t.Fatalf("legacy image was not stripped: %s", legacy["toolbox"])
	}
	var absent map[string]json.RawMessage
	resolved, _, _, _, err := settings.resolveToolboxCatalogName(ctx, absent, "", "")
	if err != nil || resolved != nil {
		t.Fatalf("nil capability map became non-nil: %#v err=%v", resolved, err)
	}
}

func TestUpdateFollowedToolboxImageID(t *testing.T) {
	current := &StoredSpec{ToolsImageRepository: "tools", ToolsImageTag: "v1", FollowedToolboxImageID: "catalog-id"}
	cases := []struct {
		name       string
		req        UpdateRequest
		selectedID string
		want       string
	}{
		{name: "omitted image preserves follow", want: "catalog-id"},
		{name: "same image preserves follow", req: UpdateRequest{ToolsImageRepository: "tools", ToolsImageTag: "v1"}, want: "catalog-id"},
		{name: "changed explicit image pins", req: UpdateRequest{ToolsImageRepository: "tools", ToolsImageTag: "v2"}},
		{name: "explicit pin pins current", req: UpdateRequest{PinToolsImage: true}},
		{name: "explicit pin wins over catalog image choice", req: UpdateRequest{PinToolsImage: true}, selectedID: "next-id"},
		{name: "catalog selection follows", selectedID: "next-id", want: "next-id"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := updateFollowedToolboxImageID(current, tc.req, tc.selectedID); got != tc.want {
				t.Fatalf("followed ID = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSelectingToolboxImagePreservesDeliverySetting(t *testing.T) {
	ctx := context.Background()
	settings := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	if _, _, err := settings.SetHarnessToolImages(ctx, []HarnessToolImage{{ID: "target", Name: "Target", Repository: "tools", Tag: "v2", IsDefault: true}}, nil); err != nil {
		t.Fatal(err)
	}
	caps := map[string]json.RawMessage{"toolbox": json.RawMessage(`{"image":"Target"}`)}
	resolved, repo, tag, id, err := settings.resolveToolboxCatalogName(ctx, caps, "", "")
	if err != nil {
		t.Fatal(err)
	}
	spec := StoredSpec{AgentType: AgentOpenCode, Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{"delivery":"image-volume"}`)}}
	req := UpdateRequest{Capabilities: resolved, ToolsImageRepository: repo, ToolsImageTag: tag}
	if id != "target" {
		t.Fatalf("selected ID = %q", id)
	}
	if _, _, _, err := translateUpdateFlatToCapabilities(&req, &spec); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(spec.Capabilities["toolbox"], &got); err != nil {
		t.Fatal(err)
	}
	if got["delivery"] != "image-volume" {
		t.Fatalf("toolbox settings = %v", got)
	}
}

func TestCreateUsesConfiguredToolsDeliveryDefault(t *testing.T) {
	ctx := role.With(context.Background(), "admin")
	p := newTestProvisionerWithVersion(t, "v1.31.0")
	p.cfg.DefaultToolsDeliveryMode = "image-volume"
	created, err := p.Create(ctx, CreateRequest{Name: "default-delivery", AgentType: "opencode", Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`)}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if created.Spec.ToolsDeliveryMode != "image-volume" {
		t.Fatalf("created delivery mode = %q, want image-volume", created.Spec.ToolsDeliveryMode)
	}

	created, err = p.Create(ctx, CreateRequest{Name: "explicit-copy", AgentType: "opencode", Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{"delivery":"copy"}`)}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if created.Spec.ToolsDeliveryMode != "copy" {
		t.Fatalf("explicit delivery mode = %q, want copy", created.Spec.ToolsDeliveryMode)
	}

	p.cfg.DefaultToolsDeliveryMode = "copy"
	created, err = p.Create(ctx, CreateRequest{Name: "explicit-image-volume", AgentType: "opencode", Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{"delivery":"image-volume"}`)}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if created.Spec.ToolsDeliveryMode != "image-volume" {
		t.Fatalf("explicit delivery mode = %q, want image-volume", created.Spec.ToolsDeliveryMode)
	}

	p.cfg.DefaultToolsDeliveryMode = "image-volume"
	created, err = p.Create(ctx, CreateRequest{Name: "toolbox-off-delivery", AgentType: "opencode", Capabilities: map[string]json.RawMessage{"terminal": json.RawMessage(`{}`)}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !created.Spec.ToolboxDisabled || created.Spec.ToolsDeliveryMode != "image-volume" {
		t.Fatalf("toolbox-off default = disabled:%t mode:%q", created.Spec.ToolboxDisabled, created.Spec.ToolsDeliveryMode)
	}
}

func TestToolboxCatalogNameSurvivesCreateCheckAndCreate(t *testing.T) {
	ctx := role.With(context.Background(), "admin")
	p := newTestProvisionerWithVersion(t, "v1.31.0")
	req := CreateRequest{Name: "catalog-name", AgentType: "opencode", Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{"delivery":"copy","image":"Developer"}`)}}
	if _, err := p.CheckCreateAvailable(ctx, req); err != nil {
		t.Fatalf("check: %v", err)
	}
	if !strings.Contains(string(req.Capabilities["toolbox"]), `"image":"Developer"`) {
		t.Fatalf("check mutated template capability name: %s", req.Capabilities["toolbox"])
	}
	created, err := p.Create(ctx, req, false)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.Spec.FollowedToolboxImageID == "" {
		t.Fatal("created instance did not retain the followed catalog ID")
	}
	if !strings.Contains(string(req.Capabilities["toolbox"]), `"image":"Developer"`) {
		t.Fatalf("create mutated template capability name: %s", req.Capabilities["toolbox"])
	}
}

func TestCreatePreservesPreResolvedFollowedToolboxImage(t *testing.T) {
	ctx := role.With(context.Background(), "admin")
	p := newTestProvisionerWithVersion(t, "v1.31.0")
	if _, _, err := p.agentSettings.SetHarnessToolImages(ctx, []HarnessToolImage{{ID: "stable-id", Name: "Renamed", Repository: "repo/tools", Tag: "v2", IsDefault: true}}, nil); err != nil {
		t.Fatal(err)
	}
	created, err := p.Create(ctx, CreateRequest{
		Name: "restored-follow", AgentType: "opencode",
		Capabilities:         map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`)},
		ToolsImageRepository: "repo/tools", ToolsImageTag: "v2",
		FollowedToolboxImageID: "stable-id", FollowedToolboxImageName: "Renamed",
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if created.Spec.FollowedToolboxImageID != "stable-id" || created.Spec.FollowedToolboxImageName != "Renamed" {
		t.Fatalf("followed toolbox = %q / %q", created.Spec.FollowedToolboxImageID, created.Spec.FollowedToolboxImageName)
	}
}

func TestMetadataOnlyEditDoesNotApplyWaitingToolboxImage(t *testing.T) {
	ctx := role.With(context.Background(), "admin")
	p := newTestProvisionerWithVersion(t, "v1.31.0")
	if _, _, err := p.agentSettings.SetHarnessToolImages(ctx, []HarnessToolImage{{ID: "stable-id", Name: "Developer", Repository: "repo/tools", Tag: "v1", IsDefault: true}}, nil); err != nil {
		t.Fatal(err)
	}
	created, err := p.Create(ctx, CreateRequest{Name: "metadata-only", AgentType: "opencode", Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`)}}, false)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := p.store.GetByID(ctx, created.Spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored.Provisioning = false
	stored.ReconcileError = "test instance ready"
	if err := p.store.SaveSpec(ctx, *stored, ""); err != nil {
		t.Fatal(err)
	}
	if err := p.store.UpdateStatus(ctx, created.Spec.ID, func(status *v1alpha1.AgentInstanceStatus) { status.Provisioning = false }); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.agentSettings.SetHarnessToolImages(ctx, []HarnessToolImage{{ID: "stable-id", Name: "Developer", Repository: "repo/tools", Tag: "v2", IsDefault: true}}, nil); err != nil {
		t.Fatal(err)
	}
	updated, err := p.Update(ctx, created.Spec.ID, UpdateRequest{Tags: []string{"team:docs"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Spec.ToolsImageTag != "v1" || updated.Spec.RequestID != "" {
		t.Fatalf("metadata-only edit applied waiting image or rendered: tag=%q request=%q", updated.Spec.ToolsImageTag, updated.Spec.RequestID)
	}
}

func TestToolRequirementsRunOnCreateCheckAndUpdate(t *testing.T) {
	ctx := role.With(context.Background(), "admin")
	p := newTestProvisionerWithVersion(t, "v1.31.0")
	if _, _, err := p.agentSettings.SetHarnessToolImages(ctx, []HarnessToolImage{{Name: "Minimal", Repository: "repo/minimal", Tag: "v1", IsDefault: true, Tools: []string{"git", "jq"}}}, nil); err != nil {
		t.Fatal(err)
	}
	req := CreateRequest{AgentType: "opencode", Name: "tool-check", Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`), "buildkit": json.RawMessage(`{}`)}}
	if err := p.validateCreateCapabilities(ctx, req); err == nil || !strings.Contains(err.Error(), "needs buildctl") {
		t.Fatalf("create validation error = %v", err)
	}
	if _, err := p.CheckCreateAvailable(ctx, req); err == nil || !strings.Contains(err.Error(), "needs buildctl") {
		t.Fatalf("create precheck error = %v", err)
	}
	existing := &StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", ToolsImageRepository: "repo/custom", ToolsImageTag: "v1", Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`), "buildkit": json.RawMessage(`{}`)}}
	if err := p.validateUpdateCapabilities(ctx, existing, UpdateRequest{}); err != nil {
		t.Fatalf("unrelated update rejected: %v", err)
	}
	if err := p.validateUpdateCapabilities(ctx, existing, UpdateRequest{ToolsImageRepository: "repo/minimal", ToolsImageTag: "v1"}); err == nil || !strings.Contains(err.Error(), "needs buildctl") {
		t.Fatalf("toolbox image update error = %v", err)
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

// Create and Update must enforce requires.tools themselves: API clients don't
// have to call the pre-checks first.
func TestCreateAndUpdateEnforceToolRequirements(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	ctx, cancel := context.WithTimeout(role.With(context.Background(), "admin"), 20*time.Second)
	defer cancel()
	go fakeController(ctx, p.store)
	if _, _, err := p.agentSettings.SetHarnessToolImages(ctx, []HarnessToolImage{
		{Name: "Full", Repository: "repo/full", Tag: "v1", IsDefault: true, Tools: []string{"git", "buildctl"}},
		{Name: "Small", Repository: "repo/small", Tag: "v1", Tools: []string{"git"}},
	}, nil); err != nil {
		t.Fatal(err)
	}
	capabilities := func(image string) map[string]json.RawMessage {
		return map[string]json.RawMessage{"toolbox": json.RawMessage(`{"image":"` + image + `"}`), "buildkit": json.RawMessage(`{}`)}
	}
	if _, err := p.Create(ctx, CreateRequest{Name: "small", AgentType: "claude", Capabilities: capabilities("Small")}, true); err == nil || !strings.Contains(err.Error(), "needs buildctl") {
		t.Fatalf("create on the small image: err = %v, want missing buildctl", err)
	}
	inst, err := p.Create(ctx, CreateRequest{Name: "full", AgentType: "claude", Capabilities: capabilities("Full")}, true)
	if err != nil {
		t.Fatal(err)
	}
	if inst.Spec.ToolsImageRepository != "repo/full" || strings.Contains(string(inst.Spec.Capabilities["toolbox"]), "image") {
		t.Fatalf("stored toolbox = %s:%s %s", inst.Spec.ToolsImageRepository, inst.Spec.ToolsImageTag, inst.Spec.Capabilities["toolbox"])
	}
	for name, req := range map[string]UpdateRequest{
		"by name":       {Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{"image":"Small"}`)}},
		"by repository": {ToolsImageRepository: "repo/small", ToolsImageTag: "v1"},
	} {
		if _, err := p.Update(ctx, inst.Spec.ID, req, true); err == nil || !strings.Contains(err.Error(), "needs buildctl") {
			t.Errorf("switch to the small image %s: err = %v, want missing buildctl", name, err)
		}
	}
	// The entry loses the tool later: an unrelated edit still works.
	if _, _, err := p.agentSettings.SetHarnessToolImages(ctx, []HarnessToolImage{{Name: "Full", Repository: "repo/full", Tag: "v1", IsDefault: true, Tools: []string{"git"}}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Update(ctx, inst.Spec.ID, UpdateRequest{Tags: []string{"x"}}, true); err != nil {
		t.Fatalf("unrelated edit: %v", err)
	}
}
