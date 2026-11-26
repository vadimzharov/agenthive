package instances

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// A terminal label customized before issue #34 (stored under the legacy
// opencode-only key) must survive the rename, and the first save under
// the new key must retire the legacy one.
func TestAPIKeyExpirySettingsValidateBounds(t *testing.T) {
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	for _, tc := range []struct{ defaultDays, maxDays int }{{0, 1}, {1, 0}, {2, 1}} {
		if err := s.SetAPIKeyExpirySettings(context.Background(), tc.defaultDays, tc.maxDays); err == nil {
			t.Errorf("SetAPIKeyExpirySettings(%d, %d) unexpectedly succeeded", tc.defaultDays, tc.maxDays)
		}
	}
	if err := s.SetAPIKeyExpirySettings(context.Background(), 1, 1); err != nil {
		t.Fatalf("SetAPIKeyExpirySettings(1, 1): %v", err)
	}
}

func TestTerminalLabelLegacyMigration(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "ns"},
		Data:       map[string]string{harnessLegacyOpencodeTerminalLabelKey: "SHELL"},
	})
	s := NewAgentSettingsStore(client, "ns")

	got, err := s.GetHarnessCapabilityLabels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.TerminalLabel != "SHELL" {
		t.Fatalf("legacy label not carried forward: got %q, want SHELL", got.TerminalLabel)
	}

	got.TerminalLabel = "TERM"
	if err := s.SetHarnessCapabilityLabels(ctx, got); err != nil {
		t.Fatal(err)
	}
	cm, err := client.CoreV1().ConfigMaps("ns").Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cm.Data[harnessLegacyOpencodeTerminalLabelKey]; ok {
		t.Fatalf("legacy key still present after save: %v", cm.Data)
	}
	if got, _ := s.GetHarnessCapabilityLabels(ctx); got.TerminalLabel != "TERM" {
		t.Fatalf("after save: got %q, want TERM", got.TerminalLabel)
	}

	// Clearing the field means "default", not "fall back to legacy".
	got.TerminalLabel = ""
	if err := s.SetHarnessCapabilityLabels(ctx, got); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetHarnessCapabilityLabels(ctx); got.TerminalLabel != defaultTerminalLabel {
		t.Fatalf("after clearing: got %q, want %q", got.TerminalLabel, defaultTerminalLabel)
	}
}

func TestCodeServerFleetSettingsNewKeysOnly(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "ns"},
		Data:       map[string]string{},
	})
	s := NewAgentSettingsStore(client, "ns")
	// Write code-server fleet settings.
	if err := s.SetHarnessCapabilityImages(ctx, HarnessCapabilityImages{
		CodeServerRepository: "myrepo/code-server",
		CodeServerTag:        "4.99.0",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHarnessCapabilityResources(ctx, HarnessCapabilityResources{
		CodeServerRequestsCPU:    "200m",
		CodeServerRequestsMemory: "512Mi",
		CodeServerLimitsMemory:   "2Gi",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHarnessCapabilityLabels(ctx, HarnessCapabilityLabels{
		CodeServerLabel: "EDT",
	}); err != nil {
		t.Fatal(err)
	}
	// Verify values are read back correctly.
	img, _ := s.GetHarnessCapabilityImages(ctx)
	if img.CodeServerRepository != "myrepo/code-server" {
		t.Errorf("repo = %q, want myrepo/code-server", img.CodeServerRepository)
	}
	if img.CodeServerTag != "4.99.0" {
		t.Errorf("tag = %q, want 4.99.0", img.CodeServerTag)
	}
	res, _ := s.GetHarnessCapabilityResources(ctx)
	if res.CodeServerRequestsCPU != "200m" {
		t.Errorf("cpu = %q, want 200m", res.CodeServerRequestsCPU)
	}
	lab, _ := s.GetHarnessCapabilityLabels(ctx)
	if lab.CodeServerLabel != "EDT" {
		t.Errorf("label = %q, want EDT", lab.CodeServerLabel)
	}
	// Verify only new keys are written (no dual-write to old keys).
	cm, err := client.CoreV1().ConfigMaps("ns").Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cm.Data[harnessCodeServerRepositoryKey]; ok {
		t.Error("old harness.codeServer.repository key should not be written")
	}
	if cm.Data["capability.code-server.image.repository"] != "myrepo/code-server" {
		t.Error("new key not written")
	}
}

func TestCapabilityNamespaceDefaultsDefaults(t *testing.T) {
	ctx := context.Background()
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	got, err := s.GetCapabilityNamespaceDefaults(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.QuotaMaxPods != "10" {
		t.Errorf("quotaMaxPods = %q, want 10", got.QuotaMaxPods)
	}
	if got.QuotaCPURequests != "4" {
		t.Errorf("quotaCpuRequests = %q, want 4", got.QuotaCPURequests)
	}
	if got.DefaultRequestCPU != "250m" {
		t.Errorf("defaultRequestCpu = %q, want 250m", got.DefaultRequestCPU)
	}
	if got.DefaultRequestMemory != "512Mi" {
		t.Errorf("defaultRequestMemory = %q, want 512Mi", got.DefaultRequestMemory)
	}
	if got.DefaultLimitMemory != "2Gi" {
		t.Errorf("defaultLimitMemory = %q, want 2Gi", got.DefaultLimitMemory)
	}
}

func TestCapabilityNamespaceDefaultsRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	in := CapabilityNamespaceDefaults{
		QuotaMaxPods:         "20",
		QuotaCPURequests:     "8",
		QuotaMemoryRequests:  "16Gi",
		QuotaMemoryLimits:    "32Gi",
		QuotaStorageRequests: "100Gi",
		QuotaMaxPVCs:         "20",
		DefaultRequestCPU:    "500m",
		DefaultRequestMemory: "1Gi",
		DefaultLimitMemory:   "4Gi",
	}
	if err := s.SetCapabilityNamespaceDefaults(ctx, in); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got, err := s.GetCapabilityNamespaceDefaults(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got != in {
		t.Errorf("round trip mismatch:\ngot  %+v\nwant %+v", got, in)
	}
}

func TestCapabilityNamespaceDefaultsInvalidValue(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "ns"},
		Data:       map[string]string{},
	})
	s := NewAgentSettingsStore(client, "ns")

	// Invalid quota value
	if err := s.SetCapabilityNamespaceDefaults(ctx, CapabilityNamespaceDefaults{
		QuotaMaxPods: "abc",
	}); err == nil {
		t.Fatal("expected error for invalid quotaMaxPods")
	}

	// Negative pods
	if err := s.SetCapabilityNamespaceDefaults(ctx, CapabilityNamespaceDefaults{
		QuotaMaxPods: "-1",
	}); err == nil {
		t.Fatal("expected error for negative quotaMaxPods")
	}

	// Non-integer pods
	if err := s.SetCapabilityNamespaceDefaults(ctx, CapabilityNamespaceDefaults{
		QuotaMaxPods: "1.5",
	}); err == nil {
		t.Fatal("expected error for non-integer quotaMaxPods")
	}

	// Invalid limitRange value
	if err := s.SetCapabilityNamespaceDefaults(ctx, CapabilityNamespaceDefaults{
		DefaultRequestCPU: "abc",
	}); err == nil {
		t.Fatal("expected error for invalid defaultRequestCpu")
	}

	// Nothing written to ConfigMap on failure
	cm, err := client.CoreV1().ConfigMaps("ns").Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cm.Data[capNSQuotaMaxPodsKey]; ok {
		t.Error("ConfigMap should not have been modified after validation failure")
	}
}
