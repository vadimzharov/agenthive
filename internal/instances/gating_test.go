package instances

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/vadimzharov/agenthive/internal/role"
)

func newGatingTestProvisioner(t *testing.T, settings UserFieldGatingSettings) *Provisioner {
	t.Helper()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "agenthive"},
	})
	agentSettings := NewAgentSettingsStore(client, "agenthive")
	ctx := context.Background()
	if err := agentSettings.SetUserFieldGatingSettings(ctx, settings); err != nil {
		t.Fatalf("set gating settings: %v", err)
	}
	// Seed agent defaults so Get() works.
	for _, at := range AllAgentTypes() {
		profile := agentProfiles[at]
		if err := agentSettings.Set(ctx, at, profile.DefaultImageRepository, profile.DefaultImageTag); err != nil {
			t.Fatalf("set agent defaults %s: %v", at, err)
		}
	}
	// Seed tools image.
	agentSettings.SetDefaultToolsImage("ghcr.io/vadimzharov/agent-tools", "v1.0.0")
	// Seed harness catalog.
	if err := agentSettings.SetHarnessToolImages(ctx, []HarnessToolImage{
		{Name: "tools-1", Repository: "ghcr.io/vadimzharov/agent-tools", Tag: "v1.0.0", IsDefault: true},
		{Name: "tools-2", Repository: "ghcr.io/vadimzharov/agent-tools", Tag: "v2.0.0"},
	}); err != nil {
		t.Fatalf("set harness tool images: %v", err)
	}
	store := NewStore(client, newFakeDynamic(), "agenthive")
	return NewProvisioner(client, nil, nil, nil, store, nil, agentSettings, nil, ProvisionerConfig{}, nil)
}

func userCtx() context.Context {
	return role.With(context.Background(), "user")
}

func adminCtx() context.Context {
	return role.With(context.Background(), "admin")
}

func containsField(fields []string, name string) bool {
	for _, f := range fields {
		if f == name {
			return true
		}
	}
	return false
}

// ---------- Create gating tests ----------

func TestValidateCreateGatingAdminNeverGated(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	ctx := adminCtx()
	trueVal := true
	host := "custom.example.com"
	req := CreateRequest{
		Name:                 "test",
		IngressHost:          &host,
		BuildkitEnabled:      &trueVal,
		K8sSandboxEnabled:    &trueVal,
		RuntimeClassName:     "gvisor",
		ImageRepository:      "custom-repo",
		ImageTag:             "custom-tag",
		ToolsImageRepository: "custom-tools",
		ToolsImageTag:        "custom-tools-tag",
	}
	if err := prov.validateCreateGating(ctx, req); err != nil {
		t.Fatalf("admin should never be gated: %v", err)
	}
}

func TestValidateCreateGatingNoSettingsStore(t *testing.T) {
	client := fake.NewSimpleClientset()
	store := NewStore(client, newFakeDynamic(), "agenthive")
	prov := NewProvisioner(client, nil, nil, nil, store, nil, nil, nil, ProvisionerConfig{}, nil)
	ctx := userCtx()
	trueVal := true
	host := "custom.example.com"
	req := CreateRequest{
		Name:            "test",
		IngressHost:     &host,
		BuildkitEnabled: &trueVal,
	}
	if err := prov.validateCreateGating(ctx, req); err != nil {
		t.Fatalf("no agentSettings should skip gating: %v", err)
	}
}

func TestValidateCreateGatingHostnames(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	ctx := userCtx()
	host := "custom.example.com"

	req := CreateRequest{
		Name:           "test",
		IngressHost:    &host,
		CodeServerHost: &host,
		BrowserHost:    &host,
	}
	err := prov.validateCreateGating(ctx, req)
	var fgErr *FieldGatedError
	if !errors.As(err, &fgErr) {
		t.Fatalf("expected FieldGatedError, got %v", err)
	}
	for _, want := range []string{"ingressHost", "codeServerHost", "browserHost"} {
		if !containsField(fgErr.Fields, want) {
			t.Errorf("missing field %q in %v", want, fgErr.Fields)
		}
	}

	// With allowHostnameOverrides, should pass.
	prov2 := newGatingTestProvisioner(t, UserFieldGatingSettings{AllowHostnameOverrides: true})
	if err := prov2.validateCreateGating(ctx, req); err != nil {
		t.Fatalf("should pass with AllowHostnameOverrides: %v", err)
	}
}

func TestValidateCreateGatingHostnamesEmptyAllowed(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	ctx := userCtx()
	emptyHost := ""
	req := CreateRequest{
		Name:        "test",
		IngressHost: &emptyHost, // empty string is allowed
	}
	if err := prov.validateCreateGating(ctx, req); err != nil {
		t.Fatalf("empty hostname should be allowed: %v", err)
	}
}

func TestValidateCreateGatingBuildkit(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	ctx := userCtx()
	trueVal := true
	falseVal := false

	// Enable buildkit — should be gated.
	req := CreateRequest{Name: "test", BuildkitEnabled: &trueVal}
	err := prov.validateCreateGating(ctx, req)
	var fgErr *FieldGatedError
	if !errors.As(err, &fgErr) {
		t.Fatalf("expected FieldGatedError, got %v", err)
	}
	if !containsField(fgErr.Fields, "capabilities.buildkit") {
		t.Errorf("missing capabilities.buildkit in %v", fgErr.Fields)
	}

	// Disable buildkit — should be allowed (de-escalation).
	req2 := CreateRequest{Name: "test", BuildkitEnabled: &falseVal}
	if err := prov.validateCreateGating(ctx, req2); err != nil {
		t.Fatalf("disabling buildkit should be allowed: %v", err)
	}

	// With AllowBuildkit, should pass.
	prov2 := newGatingTestProvisioner(t, UserFieldGatingSettings{AllowBuildkit: true})
	if err := prov2.validateCreateGating(ctx, req); err != nil {
		t.Fatalf("should pass with AllowBuildkit: %v", err)
	}
}

func TestValidateCreateGatingK8sSandbox(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	ctx := userCtx()
	trueVal := true
	falseVal := false

	req := CreateRequest{Name: "test", K8sSandboxEnabled: &trueVal}
	err := prov.validateCreateGating(ctx, req)
	var fgErr *FieldGatedError
	if !errors.As(err, &fgErr) {
		t.Fatalf("expected FieldGatedError, got %v", err)
	}
	if !containsField(fgErr.Fields, "capabilities.k8s-sandbox") {
		t.Errorf("missing capabilities.k8s-sandbox in %v", fgErr.Fields)
	}

	req2 := CreateRequest{Name: "test", K8sSandboxEnabled: &falseVal}
	if err := prov.validateCreateGating(ctx, req2); err != nil {
		t.Fatalf("disabling sandbox should be allowed: %v", err)
	}

	prov2 := newGatingTestProvisioner(t, UserFieldGatingSettings{AllowK8sSandbox: true})
	if err := prov2.validateCreateGating(ctx, req); err != nil {
		t.Fatalf("should pass with AllowK8sSandbox: %v", err)
	}
}

func TestValidateCreateGatingRuntimeClass(t *testing.T) {
	ctx := userCtx()

	// Empty allowlist + empty default: only cluster default (empty string) allowed.
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	req := CreateRequest{Name: "test", RuntimeClassName: "gvisor"}
	err := prov.validateCreateGating(ctx, req)
	var fgErr *FieldGatedError
	if !errors.As(err, &fgErr) {
		t.Fatalf("expected FieldGatedError, got %v", err)
	}
	if !containsField(fgErr.Fields, "runtimeClassName") {
		t.Errorf("missing runtimeClassName in %v", fgErr.Fields)
	}
	if fgErr.Detail == "" {
		t.Error("expected runtime class detail")
	}

	// Empty runtimeClassName should pass.
	req2 := CreateRequest{Name: "test"}
	if err := prov.validateCreateGating(ctx, req2); err != nil {
		t.Fatalf("empty runtimeClassName should pass: %v", err)
	}

	// With gVisor in allowlist, should pass.
	prov2 := newGatingTestProvisioner(t, UserFieldGatingSettings{
		AllowedRuntimeClasses: []string{"gvisor"},
	})
	if err := prov2.validateCreateGating(ctx, req); err != nil {
		t.Fatalf("should pass with allowed runtime class: %v", err)
	}

	// With defaultRuntimeClass set, should pass for that value.
	prov3 := newGatingTestProvisioner(t, UserFieldGatingSettings{
		DefaultRuntimeClass: "gvisor",
	})
	if err := prov3.validateCreateGating(ctx, req); err != nil {
		t.Fatalf("should pass for defaultRuntimeClass: %v", err)
	}
}

func TestValidateCreateGatingAgentImage(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	ctx := userCtx()

	// Default image should pass.
	req := CreateRequest{
		Name:            "test",
		AgentType:       "opencode",
		ImageRepository: "ghcr.io/anomalyco/opencode",
		ImageTag:        "latest",
	}
	if err := prov.validateCreateGating(ctx, req); err != nil {
		t.Fatalf("default image should pass: %v", err)
	}

	// Custom image should be gated.
	req2 := CreateRequest{
		Name:            "test",
		AgentType:       "opencode",
		ImageRepository: "custom-repo",
		ImageTag:        "custom-tag",
	}
	err := prov.validateCreateGating(ctx, req2)
	var fgErr *FieldGatedError
	if !errors.As(err, &fgErr) {
		t.Fatalf("expected FieldGatedError, got %v", err)
	}
	if !containsField(fgErr.Fields, "imageRepository") || !containsField(fgErr.Fields, "imageTag") {
		t.Errorf("missing image fields in %v", fgErr.Fields)
	}

	// No image override should pass.
	req3 := CreateRequest{Name: "test", AgentType: "opencode"}
	if err := prov.validateCreateGating(ctx, req3); err != nil {
		t.Fatalf("no image override should pass: %v", err)
	}
}

func TestValidateCreateGatingUnknownAgentType(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	ctx := userCtx()
	host := "custom.example.com"

	// Unknown agentType + custom image + hostname override:
	// hostname should still be gated; image check should be skipped.
	req := CreateRequest{
		Name:            "test",
		AgentType:       "unknown-agent",
		ImageRepository: "custom-repo",
		ImageTag:        "custom-tag",
		IngressHost:     &host,
	}
	err := prov.validateCreateGating(ctx, req)
	var fgErr *FieldGatedError
	if !errors.As(err, &fgErr) {
		t.Fatalf("expected FieldGatedError, got %v", err)
	}
	if !containsField(fgErr.Fields, "ingressHost") {
		t.Errorf("missing ingressHost in %v", fgErr.Fields)
	}
	// Image fields should NOT be present (skipped for unknown agentType).
	if containsField(fgErr.Fields, "imageRepository") {
		t.Error("imageRepository should not be gated for unknown agentType")
	}
}

func TestValidateCreateGatingToolsImage(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	ctx := userCtx()

	// Default tools image should pass.
	req := CreateRequest{
		Name:                 "test",
		ToolsImageRepository: "ghcr.io/vadimzharov/agent-tools",
		ToolsImageTag:        "v1.0.0",
	}
	if err := prov.validateCreateGating(ctx, req); err != nil {
		t.Fatalf("default tools image should pass: %v", err)
	}

	// Catalog entry should pass.
	req2 := CreateRequest{
		Name:                 "test",
		ToolsImageRepository: "ghcr.io/vadimzharov/agent-tools",
		ToolsImageTag:        "v2.0.0",
	}
	if err := prov.validateCreateGating(ctx, req2); err != nil {
		t.Fatalf("catalog tools image should pass: %v", err)
	}

	// Not-in-catalog should be gated.
	req3 := CreateRequest{
		Name:                 "test",
		ToolsImageRepository: "custom-tools",
		ToolsImageTag:        "custom-tag",
	}
	err := prov.validateCreateGating(ctx, req3)
	var fgErr *FieldGatedError
	if !errors.As(err, &fgErr) {
		t.Fatalf("expected FieldGatedError, got %v", err)
	}
	if !containsField(fgErr.Fields, "toolsImageRepository") || !containsField(fgErr.Fields, "toolsImageTag") {
		t.Errorf("missing tools image fields in %v", fgErr.Fields)
	}

	// No override should pass.
	req4 := CreateRequest{Name: "test"}
	if err := prov.validateCreateGating(ctx, req4); err != nil {
		t.Fatalf("no tools image override should pass: %v", err)
	}
}

func TestValidateCreateGatingNoImageSettingsNeeded(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	ctx := userCtx()
	trueVal := true

	// Buildkit + sandbox only, no image override — should not need agent defaults.
	req := CreateRequest{
		Name:            "test",
		BuildkitEnabled: &trueVal,
	}
	err := prov.validateCreateGating(ctx, req)
	var fgErr *FieldGatedError
	if !errors.As(err, &fgErr) {
		t.Fatalf("expected FieldGatedError, got %v", err)
	}
	if !containsField(fgErr.Fields, "capabilities.buildkit") {
		t.Errorf("missing capabilities.buildkit in %v", fgErr.Fields)
	}
}

// ---------- Update gating tests ----------

func TestValidateUpdateGatingAdminNeverGated(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	ctx := adminCtx()
	existing := &StoredSpec{
		Name:            "test",
		AgentType:       AgentOpenCode,
		ImageRepository: "ghcr.io/anomalyco/opencode",
		ImageTag:        "latest",
	}
	h := "custom.example.com"
	req := UpdateRequest{
		RuntimeClassName:  "gvisor",
		ImageRepository:   "custom-repo",
		ImageTag:          "custom-tag",
		IngressHost:       &h,
		BuildkitEnabled:   boolPtr(true),
		K8sSandboxEnabled: boolPtr(true),
	}
	if err := prov.validateUpdateGating(ctx, req, existing); err != nil {
		t.Fatalf("admin should never be gated: %v", err)
	}
}

func TestValidateUpdateGatingSameValueNotGated(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	ctx := userCtx()
	existing := &StoredSpec{
		Name:            "test",
		AgentType:       AgentOpenCode,
		IngressHost:     "custom.example.com",
		BuildkitEnabled: true,
		ImageRepository: "custom-repo",
		ImageTag:        "custom-tag",
	}
	// Sending the same values back should not be gated.
	h := "custom.example.com"
	req := UpdateRequest{
		IngressHost:     &h,
		BuildkitEnabled: boolPtr(true),
	}
	if err := prov.validateUpdateGating(ctx, req, existing); err != nil {
		t.Fatalf("same value should not be gated: %v", err)
	}
}

func TestValidateUpdateGatingDeescalationAllowed(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	ctx := userCtx()
	existing := &StoredSpec{
		Name:              "test",
		AgentType:         AgentOpenCode,
		BuildkitEnabled:   true,
		K8sSandboxEnabled: true,
	}
	req := UpdateRequest{
		BuildkitEnabled:   boolPtr(false),
		K8sSandboxEnabled: boolPtr(false),
	}
	if err := prov.validateUpdateGating(ctx, req, existing); err != nil {
		t.Fatalf("de-escalation should be allowed: %v", err)
	}
}

func TestValidateUpdateGatingEscalationGated(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	ctx := userCtx()
	existing := &StoredSpec{
		Name:              "test",
		AgentType:         AgentOpenCode,
		BuildkitEnabled:   false,
		K8sSandboxEnabled: false,
	}
	req := UpdateRequest{
		BuildkitEnabled:   boolPtr(true),
		K8sSandboxEnabled: boolPtr(true),
	}
	err := prov.validateUpdateGating(ctx, req, existing)
	var fgErr *FieldGatedError
	if !errors.As(err, &fgErr) {
		t.Fatalf("expected FieldGatedError, got %v", err)
	}
	for _, want := range []string{"capabilities.buildkit", "capabilities.k8s-sandbox"} {
		if !containsField(fgErr.Fields, want) {
			t.Errorf("missing %q in %v", want, fgErr.Fields)
		}
	}
}

func TestValidateUpdateGatingHostnameRemovalAllowed(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	ctx := userCtx()
	existing := &StoredSpec{
		Name:                 "test",
		AgentType:            AgentOpenCode,
		IngressHost:          "ingress.example.com",
		CodeServerHost:       "code.example.com",
		BrowserHost:          "browser.example.com",
		OpencodeTerminalHost: "terminal.example.com",
	}
	req := UpdateRequest{
		IngressHost:          strp(""),
		CodeServerHost:       strp(""),
		BrowserHost:          strp(""),
		OpencodeTerminalHost: strp(""),
	}
	if err := prov.validateUpdateGating(ctx, req, existing); err != nil {
		t.Fatalf("removing hostnames should not be gated: %v", err)
	}
}

func TestValidateUpdateGatingHostnameChangeGated(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	ctx := userCtx()
	existing := &StoredSpec{
		Name:        "test",
		AgentType:   AgentOpenCode,
		IngressHost: "old.example.com",
	}
	newHost := "new.example.com"
	req := UpdateRequest{IngressHost: &newHost}
	err := prov.validateUpdateGating(ctx, req, existing)
	var fgErr *FieldGatedError
	if !errors.As(err, &fgErr) {
		t.Fatalf("expected FieldGatedError, got %v", err)
	}
	if !containsField(fgErr.Fields, "ingressHost") {
		t.Errorf("missing ingressHost in %v", fgErr.Fields)
	}
}

func TestValidateUpdateGatingRuntimeClass(t *testing.T) {
	ctx := userCtx()

	// gVisor → runc (empty) should be allowed (de-escalation to default).
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	existing := &StoredSpec{
		Name:             "test",
		AgentType:        AgentOpenCode,
		RuntimeClassName: "gvisor",
	}
	req := UpdateRequest{RuntimeClassName: ""}
	if err := prov.validateUpdateGating(ctx, req, existing); err != nil {
		t.Fatalf("gVisor → cluster default should be allowed: %v", err)
	}

	// gVisor → kata should be refused (not in allowlist).
	req2 := UpdateRequest{RuntimeClassName: "kata"}
	err := prov.validateUpdateGating(ctx, req2, existing)
	var fgErr *FieldGatedError
	if !errors.As(err, &fgErr) {
		t.Fatalf("expected FieldGatedError, got %v", err)
	}
	if !containsField(fgErr.Fields, "runtimeClassName") {
		t.Errorf("missing runtimeClassName in %v", fgErr.Fields)
	}
}

func TestValidateUpdateGatingRuntimeClassGVisorToRuncRefused(t *testing.T) {
	ctx := userCtx()
	// gVisor → runc is refused when runc is not in the allowed set.
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{
		AllowedRuntimeClasses: []string{"gvisor"},
	})
	existing := &StoredSpec{
		Name:             "test",
		AgentType:        AgentOpenCode,
		RuntimeClassName: "gvisor",
	}
	req := UpdateRequest{RuntimeClassName: "runc"}
	err := prov.validateUpdateGating(ctx, req, existing)
	var fgErr *FieldGatedError
	if !errors.As(err, &fgErr) {
		t.Fatalf("expected FieldGatedError, got %v", err)
	}
	if !containsField(fgErr.Fields, "runtimeClassName") {
		t.Errorf("missing runtimeClassName in %v", fgErr.Fields)
	}
}

func TestValidateUpdateGatingImageExistingValueAllowed(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	ctx := userCtx()
	existing := &StoredSpec{
		Name:            "test",
		AgentType:       AgentOpenCode,
		ImageRepository: "custom-repo",
		ImageTag:        "custom-tag",
	}
	// Sending the existing value back should be allowed.
	req := UpdateRequest{
		ImageRepository: "custom-repo",
		ImageTag:        "custom-tag",
	}
	if err := prov.validateUpdateGating(ctx, req, existing); err != nil {
		t.Fatalf("existing image value should be allowed: %v", err)
	}
}

func TestValidateUpdateGatingImageToDefaultAllowed(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	ctx := userCtx()
	existing := &StoredSpec{
		Name:            "test",
		AgentType:       AgentOpenCode,
		ImageRepository: "custom-repo",
		ImageTag:        "custom-tag",
	}
	req := UpdateRequest{
		ImageRepository: "ghcr.io/anomalyco/opencode",
		ImageTag:        "latest",
	}
	if err := prov.validateUpdateGating(ctx, req, existing); err != nil {
		t.Fatalf("changing to default image should be allowed: %v", err)
	}
}

func TestValidateUpdateGatingToolsImageExistingValueAllowed(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	ctx := userCtx()
	existing := &StoredSpec{
		Name:                 "test",
		AgentType:            AgentOpenCode,
		ToolsImageRepository: "custom-tools",
		ToolsImageTag:        "custom-tag",
	}
	req := UpdateRequest{
		ToolsImageRepository: "custom-tools",
		ToolsImageTag:        "custom-tag",
	}
	if err := prov.validateUpdateGating(ctx, req, existing); err != nil {
		t.Fatalf("existing tools image should be allowed: %v", err)
	}
}

func TestValidateUpdateGatingToolsImageToCatalogAllowed(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	ctx := userCtx()
	existing := &StoredSpec{
		Name:                 "test",
		AgentType:            AgentOpenCode,
		ToolsImageRepository: "custom-tools",
		ToolsImageTag:        "custom-tag",
	}
	req := UpdateRequest{
		ToolsImageRepository: "ghcr.io/vadimzharov/agent-tools",
		ToolsImageTag:        "v2.0.0",
	}
	if err := prov.validateUpdateGating(ctx, req, existing); err != nil {
		t.Fatalf("changing to catalog tools image should be allowed: %v", err)
	}
}

func TestValidateUpdateGatingToolsImageNotInCatalogRefused(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	ctx := userCtx()
	existing := &StoredSpec{
		Name:                 "test",
		AgentType:            AgentOpenCode,
		ToolsImageRepository: "old-tools",
		ToolsImageTag:        "old-tag",
	}
	req := UpdateRequest{
		ToolsImageRepository: "new-custom-tools",
		ToolsImageTag:        "new-custom-tag",
	}
	err := prov.validateUpdateGating(ctx, req, existing)
	var fgErr *FieldGatedError
	if !errors.As(err, &fgErr) {
		t.Fatalf("expected FieldGatedError, got %v", err)
	}
	if !containsField(fgErr.Fields, "toolsImageRepository") || !containsField(fgErr.Fields, "toolsImageTag") {
		t.Errorf("missing tools image fields in %v", fgErr.Fields)
	}
}

// ---------- Runtime-class default on create ----------

func TestCreateApplysDefaultRuntimeClass(t *testing.T) {
	settings := UserFieldGatingSettings{DefaultRuntimeClass: "gvisor"}
	prov := newGatingTestProvisioner(t, settings)
	ctx := userCtx()

	req := CreateRequest{Name: "test", AgentType: "opencode"}
	// validateCreateGating should pass (empty runtimeClassName = default).
	if err := prov.validateCreateGating(ctx, req); err != nil {
		t.Fatalf("empty runtimeClassName should pass: %v", err)
	}
	// The default is applied in Create(), not in validateCreateGating.
	// We verify the gating logic allows it here.
}

// ---------- FieldGatedError.Error() ----------

func TestFieldGatedErrorErrorFormat(t *testing.T) {
	t.Run("without detail", func(t *testing.T) {
		e := &FieldGatedError{Fields: []string{"ingressHost", "capabilities.buildkit"}}
		got := e.Error()
		want := "not allowed for your role: ingressHost, capabilities.buildkit"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("with detail", func(t *testing.T) {
		e := &FieldGatedError{
			Fields: []string{"runtimeClassName"},
			Detail: "allowed runtime classes: gvisor, (cluster default)",
		}
		got := e.Error()
		want := "not allowed for your role: runtimeClassName; allowed runtime classes: gvisor, (cluster default)"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}

// ---------- isValidRuntimeClass ----------

func TestIsValidRuntimeClass(t *testing.T) {
	t.Run("default only", func(t *testing.T) {
		settings := UserFieldGatingSettings{DefaultRuntimeClass: "gvisor"}
		if !isValidRuntimeClass("gvisor", settings) {
			t.Error("default should be valid")
		}
		if isValidRuntimeClass("kata", settings) {
			t.Error("non-default should not be valid")
		}
	})

	t.Run("allowlist", func(t *testing.T) {
		settings := UserFieldGatingSettings{AllowedRuntimeClasses: []string{"gvisor", "kata"}}
		if !isValidRuntimeClass("gvisor", settings) {
			t.Error("gvisor should be valid")
		}
		if !isValidRuntimeClass("kata", settings) {
			t.Error("kata should be valid")
		}
		if isValidRuntimeClass("runc", settings) {
			t.Error("runc should not be valid")
		}
	})

	t.Run("empty allowlist empty default", func(t *testing.T) {
		settings := UserFieldGatingSettings{}
		if isValidRuntimeClass("gvisor", settings) {
			t.Error("nothing should be valid with empty settings")
		}
		if !isValidRuntimeClass("", settings) {
			t.Error("empty string (cluster default) should be valid")
		}
	})
}

// ---------- allowedRuntimeClassNames ----------

func TestAllowedRuntimeClassNames(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		names := allowedRuntimeClassNames(UserFieldGatingSettings{})
		if len(names) != 1 || names[0] != "(cluster default)" {
			t.Errorf("got %v", names)
		}
	})

	t.Run("default only", func(t *testing.T) {
		names := allowedRuntimeClassNames(UserFieldGatingSettings{DefaultRuntimeClass: "gvisor"})
		if len(names) != 1 || names[0] != "gvisor" {
			t.Errorf("got %v", names)
		}
	})

	t.Run("default + allowlist", func(t *testing.T) {
		names := allowedRuntimeClassNames(UserFieldGatingSettings{
			DefaultRuntimeClass:   "gvisor",
			AllowedRuntimeClasses: []string{"kata"},
		})
		if len(names) != 2 || names[0] != "gvisor" || names[1] != "kata" {
			t.Errorf("got %v", names)
		}
	})

	t.Run("default already in allowlist", func(t *testing.T) {
		names := allowedRuntimeClassNames(UserFieldGatingSettings{
			DefaultRuntimeClass:   "gvisor",
			AllowedRuntimeClasses: []string{"gvisor", "kata"},
		})
		if len(names) != 2 || names[0] != "gvisor" || names[1] != "kata" {
			t.Errorf("got %v", names)
		}
	})
}

// ---------- isValidToolsImage ----------

func TestIsValidToolsImage(t *testing.T) {
	catalog := []HarnessToolImage{
		{Name: "t1", Repository: "repo1", Tag: "tag1"},
		{Name: "t2", Repository: "repo2", Tag: "tag2"},
	}

	// Default is valid.
	if !isValidToolsImage("default-repo", "default-tag", "default-repo", "default-tag", catalog) {
		t.Error("default should be valid")
	}

	// Catalog entry is valid.
	if !isValidToolsImage("repo1", "tag1", "default-repo", "default-tag", catalog) {
		t.Error("catalog entry should be valid")
	}

	// Not in catalog, not default — invalid.
	if isValidToolsImage("other", "other", "default-repo", "default-tag", catalog) {
		t.Error("non-catalog non-default should be invalid")
	}
}

// ---------- UserFieldGatingSettings serialization ----------

func TestUserFieldGatingSettingsJSON(t *testing.T) {
	orig := UserFieldGatingSettings{
		AllowHostnameOverrides: true,
		AllowBuildkit:          false,
		AllowK8sSandbox:        true,
		AllowedRuntimeClasses:  []string{"gvisor"},
		DefaultRuntimeClass:    "gvisor",
	}
	data, err := json.Marshal(orig)
	if err != nil {
		t.Fatal(err)
	}
	var got UserFieldGatingSettings
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.AllowHostnameOverrides != orig.AllowHostnameOverrides ||
		got.AllowBuildkit != orig.AllowBuildkit ||
		got.AllowK8sSandbox != orig.AllowK8sSandbox ||
		got.DefaultRuntimeClass != orig.DefaultRuntimeClass ||
		len(got.AllowedRuntimeClasses) != len(orig.AllowedRuntimeClasses) {
		t.Errorf("round-trip mismatch: %+v != %+v", got, orig)
	}
}

// ---------- auth.mode=none bypass ----------
// In auth.mode=none, roleFor returns "admin" for all callers.
// The gating functions check role.IsAdmin first and return nil.
// This is verified with adminCtx above and in the apiserver tests.
