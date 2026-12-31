package instances

import (
	"context"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestValidateStorageSizeUpdate(t *testing.T) {
	existing := &StoredSpec{StorageConfigSize: "10Gi", StorageDataSize: "40Gi", StorageWorkspaceSize: "40Gi"}
	if err := validateStorageSizeUpdate(UpdateRequest{StorageConfigSize: "10Gi"}, existing); err != nil {
		t.Fatalf("unchanged size rejected: %v", err)
	}
	if err := validateStorageSizeUpdate(UpdateRequest{StorageConfigSize: "10240Mi"}, existing); err != nil {
		t.Fatalf("equivalent quantity rejected: %v", err)
	}
	if err := validateStorageSizeUpdate(UpdateRequest{}, existing); err != nil {
		t.Fatalf("omitted sizes rejected: %v", err)
	}
	for _, req := range []UpdateRequest{{StorageConfigSize: "11Gi"}, {StorageDataSize: "41Gi"}, {StorageWorkspaceSize: "41Gi"}} {
		if err := validateStorageSizeUpdate(req, existing); err == nil {
			t.Errorf("changed size accepted: %#v", req)
		}
	}
}

func TestResolveCreateStorageSizes(t *testing.T) {
	defaults := defaultStorageDefaults
	cfg := DefaultConfig()
	got := resolveCreateStorageSizes(CreateRequest{}, defaults, cfg)
	if got.StorageConfigSize != defaults.StorageConfigSize || got.StorageDataSize != defaults.StorageDataSize || got.StorageWorkspaceSize != defaults.StorageWorkspaceSize || got.TemporaryWorkspaceSize != defaults.TemporaryWorkspaceSize {
		t.Fatalf("resolved defaults = %#v, want storage defaults %#v", got, defaults)
	}
	got = resolveCreateStorageSizes(CreateRequest{StorageDataSize: "75Gi"}, defaults, cfg)
	if got.StorageDataSize != "75Gi" || got.StorageConfigSize != "10Gi" {
		t.Fatalf("explicit override resolution = %#v", got)
	}
	// Task instances use the same workspace default; config/data are not
	// allocated unless config restore is requested.
	task := resolveCreateStorageSizes(CreateRequest{Mode: "task"}, defaults, cfg)
	if task.StorageWorkspaceSize != "40Gi" {
		t.Fatalf("task workspace size = %q", task.StorageWorkspaceSize)
	}
}

func TestValidateQuantitiesValid(t *testing.T) {
	tests := []struct {
		name   string
		fields map[string]string
	}{
		{"storage 1Gi", map[string]string{"storageDataSize": "1Gi"}},
		{"storage 500Mi", map[string]string{"storageDataSize": "500Mi"}},
		{"storage 20G", map[string]string{"storageWorkspaceSize": "20G"}},
		{"cpu 250m", map[string]string{"resourceRequestsCpu": "250m"}},
		{"cpu 1", map[string]string{"resourceRequestsCpu": "1"}},
		{"memory 2Gi", map[string]string{"resourceLimitsMemory": "2Gi"}},
		{"empty allowed when not required", map[string]string{"storageDataSize": ""}},
		{"all empty allowed when not required", map[string]string{
			"storageConfigSize":      "",
			"storageDataSize":        "",
			"storageWorkspaceSize":   "",
			"resourceRequestsCpu":    "",
			"resourceRequestsMemory": "",
			"resourceLimitsMemory":   "",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := validateQuantities(tt.fields); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestValidateMemoryRequestLimit(t *testing.T) {
	for _, tt := range []struct {
		request, limit string
		wantErr        bool
	}{
		{"512Mi", "1Gi", false}, {"1Gi", "1Gi", false}, {"2Gi", "1Gi", true}, {"", "1Gi", false}, {"2Gi", "", false},
		// The caller substitutes the agent type's effective default limit
		// when the request leaves resourceLimitsMemory empty.
		{"4Gi", defaultAgentLimitsMemory, true}, {"1Gi", defaultAgentLimitsMemory, false},
	} {
		err := validateMemoryRequestLimit(tt.request, tt.limit)
		if (err != nil) != tt.wantErr {
			t.Errorf("validateMemoryRequestLimit(%q,%q) = %v", tt.request, tt.limit, err)
		}
	}
}

func TestValidateQuantitiesInvalid(t *testing.T) {
	tests := []struct {
		name    string
		field   string
		value   string
		wantErr string
	}{
		{"invalid format", "storageDataSize", "app.example.com", "must be a Kubernetes quantity"},
		{"negative", "storageDataSize", "-1Gi", "must be greater than zero"},
		{"zero", "resourceLimitsMemory", "0", "must be greater than zero"},
		{"not a number", "resourceRequestsCpu", "1.2.3", "must be a Kubernetes quantity"},
		{"invalid format foo", "storageConfigSize", "foo", "must be a Kubernetes quantity"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fields := map[string]string{tt.field: tt.value}
			err := validateQuantities(fields)
			if err == nil {
				t.Fatalf("expected error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error %q does not contain %q", err.Error(), tt.wantErr)
			}
		})
	}
}

func TestValidateQuantitiesRequired(t *testing.T) {
	// Empty string is allowed when field is not in required list
	fields := map[string]string{"storageDataSize": ""}
	if err := validateQuantities(fields); err != nil {
		t.Fatalf("empty string should be allowed when not required: %v", err)
	}
	// But "0" is never allowed (must be > 0)
	fields = map[string]string{"storageDataSize": "0"}
	if err := validateQuantities(fields); err == nil {
		t.Fatalf("0 should not be allowed (must be > 0)")
	}
}

func TestCheckCreateAvailableRejectsInvalidQuantity(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	store := NewStore(k8s, dyn, storeTestNS)
	settings := NewAgentSettingsStore(k8s, storeTestNS)
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	settings.SetResourceDefaults(ctx, AgentOpenCode, "250m", "512Mi", "2Gi")
	p := &Provisioner{k8s: k8s, store: store, agentSettings: settings, cfg: DefaultConfig()}

	req := CreateRequest{
		Name:            "test-invalid",
		AgentType:       "opencode",
		StorageDataSize: "app.example.com",
	}
	_, err := p.CheckCreateAvailable(ctx, req)
	if err == nil {
		t.Fatal("expected error for invalid storageDataSize")
	}
	if !strings.Contains(err.Error(), "storageDataSize") {
		t.Fatalf("error %q does not name the field", err.Error())
	}
}

func TestCheckCreateAvailableRejectsZeroQuantity(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	store := NewStore(k8s, dyn, storeTestNS)
	settings := NewAgentSettingsStore(k8s, storeTestNS)
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	settings.SetResourceDefaults(ctx, AgentOpenCode, "250m", "512Mi", "2Gi")
	p := &Provisioner{k8s: k8s, store: store, agentSettings: settings, cfg: DefaultConfig()}

	req := CreateRequest{
		Name:                 "test-zero",
		AgentType:            "opencode",
		ResourceLimitsMemory: "0",
	}
	_, err := p.CheckCreateAvailable(ctx, req)
	if err == nil {
		t.Fatal("expected error for zero resourceLimitsMemory")
	}
	if !strings.Contains(err.Error(), "resourceLimitsMemory") {
		t.Fatalf("error %q does not name the field", err.Error())
	}
}

func TestCheckCreateAvailableAcceptsValidQuantity(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	store := NewStore(k8s, dyn, storeTestNS)
	settings := NewAgentSettingsStore(k8s, storeTestNS)
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	settings.SetResourceDefaults(ctx, AgentOpenCode, "250m", "512Mi", "2Gi")
	p := &Provisioner{k8s: k8s, store: store, agentSettings: settings, cfg: DefaultConfig()}

	req := CreateRequest{
		Name:                 "test-valid",
		AgentType:            "opencode",
		StorageDataSize:      "10Gi",
		ResourceLimitsMemory: "4Gi",
	}
	_, err := p.CheckCreateAvailable(ctx, req)
	if err != nil {
		t.Fatalf("unexpected error for valid quantities: %v", err)
	}
}

func TestCheckCreateAvailableAllowsEmptyQuantity(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	store := NewStore(k8s, dyn, storeTestNS)
	settings := NewAgentSettingsStore(k8s, storeTestNS)
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	settings.SetResourceDefaults(ctx, AgentOpenCode, "250m", "512Mi", "2Gi")
	p := &Provisioner{k8s: k8s, store: store, agentSettings: settings, cfg: DefaultConfig()}

	req := CreateRequest{
		Name:      "test-empty",
		AgentType: "opencode",
		// All quantity fields empty -- should be allowed (use defaults)
	}
	_, err := p.CheckCreateAvailable(ctx, req)
	if err != nil {
		t.Fatalf("unexpected error for empty quantities: %v", err)
	}
}

func TestCheckCreateAvailableRejectsMemoryRequestAboveLimit(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	store := NewStore(k8s, newFakeDynamic(), storeTestNS)
	settings := NewAgentSettingsStore(k8s, storeTestNS)
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	p := &Provisioner{k8s: k8s, store: store, agentSettings: settings, cfg: DefaultConfig()}
	_, err := p.CheckCreateAvailable(ctx, CreateRequest{
		Name: "test-memory-limit", AgentType: "opencode",
		ResourceRequestsMemory: "2Gi", ResourceLimitsMemory: "1Gi",
	})
	if err == nil || !strings.Contains(err.Error(), "resourceRequestsMemory") {
		t.Fatalf("CheckCreateAvailable error = %v, want memory request/limit validation", err)
	}
}

func TestCheckUpdateAvailableRejectsInvalidQuantity(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	store := NewStore(k8s, dyn, storeTestNS)
	settings := NewAgentSettingsStore(k8s, storeTestNS)
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	spec := StoredSpec{
		Name:            "test-update",
		ID:              "bcdfghjklmnp",
		Namespace:       "hive-bcdfghjklmnp",
		AgentType:       AgentOpenCode,
		Mode:            "persistent",
		Owner:           "local:alice",
		ImageRepository: "example.com/agent",
		ImageTag:        "v1",
		StorageDataSize: "5Gi",
	}
	if err := store.Reserve(ctx, spec, "req-1"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) {
		status.Provisioning = false
		status.ObservedRequest = "req-1"
		status.ObservedGeneration = 1
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := k8s.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: spec.Namespace}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	p := &Provisioner{k8s: k8s, store: store, agentSettings: settings, cfg: DefaultConfig()}
	p.hostCache = newHostnameCache(p.buildHostIndex)

	req := UpdateRequest{
		StorageWorkspaceSize: "foo",
	}
	_, err := p.CheckUpdateAvailable(ctx, spec.ID, req)
	if err == nil {
		t.Fatal("expected error for invalid storageWorkspaceSize")
	}
	if !strings.Contains(err.Error(), "storageWorkspaceSize") {
		t.Fatalf("error %q does not name the field", err.Error())
	}
}

func TestCheckUpdateAvailableValidatesMergedValue(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	store := NewStore(k8s, dyn, storeTestNS)
	settings := NewAgentSettingsStore(k8s, storeTestNS)
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	spec := StoredSpec{
		Name:            "test-merged",
		ID:              "bcdfghjklmnp",
		Namespace:       "hive-bcdfghjklmnp",
		AgentType:       AgentOpenCode,
		Mode:            "persistent",
		Owner:           "local:alice",
		ImageRepository: "example.com/agent",
		ImageTag:        "v1",
		StorageDataSize: "5Gi",
	}
	if err := store.Reserve(ctx, spec, "req-1"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) {
		status.Provisioning = false
		status.ObservedRequest = "req-1"
		status.ObservedGeneration = 1
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := k8s.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: spec.Namespace}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	p := &Provisioner{k8s: k8s, store: store, agentSettings: settings, cfg: DefaultConfig()}
	p.hostCache = newHostnameCache(p.buildHostIndex)

	// An unchanged size remains valid when clients echo full specs.
	req := UpdateRequest{
		StorageDataSize: "5Gi",
	}
	_, err := p.CheckUpdateAvailable(ctx, spec.ID, req)
	if err != nil {
		t.Fatalf("unexpected error for valid update: %v", err)
	}
}

func TestCheckUpdateAvailableRejectsMemoryRequestAboveLimit(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	store := NewStore(k8s, newFakeDynamic(), storeTestNS)
	settings := NewAgentSettingsStore(k8s, storeTestNS)
	spec := StoredSpec{
		Name: "test-memory-limit", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, Mode: "persistent", Owner: "local:alice",
		ResourceRequestsMemory: "512Mi", ResourceLimitsMemory: "1Gi",
	}
	if err := store.Reserve(ctx, spec, "req-1"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) {
		status.Provisioning = false
		status.ObservedRequest = "req-1"
		status.ObservedGeneration = 1
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := k8s.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: spec.Namespace}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{k8s: k8s, store: store, agentSettings: settings, cfg: DefaultConfig()}
	p.hostCache = newHostnameCache(p.buildHostIndex)
	_, err := p.CheckUpdateAvailable(ctx, spec.ID, UpdateRequest{ResourceRequestsMemory: "2Gi"})
	if err == nil || !strings.Contains(err.Error(), "resourceRequestsMemory") {
		t.Fatalf("CheckUpdateAvailable error = %v, want memory request/limit validation", err)
	}
}

func TestValidateSettingValueQuantity(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{"valid 5Gi", `"5Gi"`, false},
		{"valid 250m", `"250m"`, false},
		{"empty allowed", `""`, false},
		{"invalid foo", `"foo"`, true},
		{"zero", `"0"`, true},
		{"negative", `"-1Gi"`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			schema := SettingSchema{Type: "quantity"}
			err := validateSettingValue(schema, []byte(tt.raw))
			if tt.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestValidateQuantitiesDeterministicError(t *testing.T) {
	fields := map[string]string{
		"storageWorkspaceSize": "bad",
		"resourceLimitsMemory": "0",
		"storageDataSize":      "nope",
	}
	for i := 0; i < 50; i++ {
		err := validateQuantities(fields)
		if err == nil || !strings.HasPrefix(err.Error(), "resourceLimitsMemory ") {
			t.Fatalf("run %d: want the error for resourceLimitsMemory (first by name), got %v", i, err)
		}
	}
}

func TestHomeSizeQuantityValidation(t *testing.T) {
	if err := validateQuantities(createQuantityFields(CreateRequest{StorageHomeSize: "invalid"})); err == nil || !strings.Contains(err.Error(), "storageHomeSize") {
		t.Fatalf("create validation error = %v, want storageHomeSize", err)
	}
	existing := &StoredSpec{StorageHomeSize: "5Gi"}
	invalid := "0Gi"
	if err := validateQuantities(updateQuantityFields(UpdateRequest{StorageHomeSize: &invalid}, existing)); err == nil || !strings.Contains(err.Error(), "storageHomeSize") {
		t.Fatalf("update validation error = %v, want storageHomeSize", err)
	}
	cleared := ""
	if err := validateQuantities(updateQuantityFields(UpdateRequest{StorageHomeSize: &cleared}, existing)); err != nil {
		t.Fatalf("clearing home size should select the fleet default: %v", err)
	}
}

func TestEffectiveHomeSizeDoesNotPinFleetDefault(t *testing.T) {
	if got := effectiveHomeSize("", "10Gi"); got != "10Gi" {
		t.Fatalf("unset home size = %q, want fleet default", got)
	}
	if got := effectiveHomeSize("7Gi", "10Gi"); got != "7Gi" {
		t.Fatalf("explicit home size = %q, want agent value", got)
	}
}

func TestAddStorageQuantities(t *testing.T) {
	got, err := addStorageQuantities("40Gi", "10Gi")
	if err != nil || got != "50Gi" {
		t.Fatalf("sum = %q, %v; want 50Gi", got, err)
	}
	if _, err := addStorageQuantities("bad", "10Gi"); err == nil {
		t.Fatal("invalid workspace quantity was accepted")
	}
}
