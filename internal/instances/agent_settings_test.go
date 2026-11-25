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

func TestCodeServerFleetSettingsMigration(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "ns"},
		Data: map[string]string{
			harnessCodeServerRepositoryKey:     "myrepo/code-server",
			harnessCodeServerTagKey:            "4.99.0",
			harnessCodeServerRequestsCPUKey:    "200m",
			harnessCodeServerRequestsMemoryKey: "512Mi",
			harnessCodeServerLimitsMemoryKey:   "2Gi",
			harnessCodeServerLabelKey:          "EDT",
		},
	})
	s := NewAgentSettingsStore(client, "ns")
	if err := s.MigrateCodeServerFleetSettings(ctx); err != nil {
		t.Fatal(err)
	}
	// New keys should exist.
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
	// Idempotent: running again should not error.
	if err := s.MigrateCodeServerFleetSettings(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestCodeServerDualWrite(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "ns"},
		Data:       map[string]string{},
	})
	s := NewAgentSettingsStore(client, "ns")
	if err := s.SetHarnessCapabilityImages(ctx, HarnessCapabilityImages{
		CodeServerRepository: "newrepo/code-server",
		CodeServerTag:        "4.99.0",
	}); err != nil {
		t.Fatal(err)
	}
	cm, err := client.CoreV1().ConfigMaps("ns").Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cm.Data[harnessCodeServerRepositoryKey] != "newrepo/code-server" {
		t.Error("old key not written")
	}
	if cm.Data["capability.code-server.image.repository"] != "newrepo/code-server" {
		t.Error("new key not written")
	}
}
