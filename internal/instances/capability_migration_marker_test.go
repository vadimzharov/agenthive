package instances

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	fake "k8s.io/client-go/kubernetes/fake"
)

func TestCapabilityMigrationMarkerWriteAndCheck(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	store := NewStore(client, newFakeDynamic(), "agenthive")
	if ok, err := HasCapabilityMigrationMarker(ctx, client.CoreV1().ConfigMaps("agenthive")); err != nil || ok {
		t.Fatalf("missing marker: ok=%v err=%v", ok, err)
	}
	if err := store.WriteCapabilityMigrationMarker(ctx, "test-build"); err != nil {
		t.Fatal(err)
	}
	if ok, err := HasCapabilityMigrationMarker(ctx, client.CoreV1().ConfigMaps("agenthive")); err != nil || !ok {
		t.Fatalf("written marker: ok=%v err=%v", ok, err)
	}
	cm, err := client.CoreV1().ConfigMaps("agenthive").Get(ctx, CapabilityMigrationMarkerName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cm.Data["buildVersion"] != "test-build" {
		t.Fatalf("buildVersion=%q", cm.Data["buildVersion"])
	}
	cm.Data[CapabilityMigrationMarkerKey] = "wrong"
	if _, err := client.CoreV1().ConfigMaps("agenthive").Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if ok, err := HasCapabilityMigrationMarker(ctx, client.CoreV1().ConfigMaps("agenthive")); err != nil || ok {
		t.Fatalf("wrong marker: ok=%v err=%v", ok, err)
	}
	if err := store.WriteCapabilityMigrationMarker(ctx, "test-build-2"); err != nil {
		t.Fatal(err)
	}
	updated, err := client.CoreV1().ConfigMaps("agenthive").Get(ctx, CapabilityMigrationMarkerName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Data[CapabilityMigrationMarkerKey] != CapabilityMigrationMarkerV1 || updated.Data["buildVersion"] != "test-build-2" {
		t.Fatalf("marker not updated: %+v", updated.Data)
	}
}

func TestCapabilityMigrationMarkerVersion(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: CapabilityMigrationMarkerName, Namespace: "agenthive"}, Data: map[string]string{CapabilityMigrationMarkerKey: CapabilityMigrationMarkerV1}})
	ok, err := HasCapabilityMigrationMarker(ctx, client.CoreV1().ConfigMaps("agenthive"))
	if err != nil || !ok {
		t.Fatalf("expected marker: ok=%v err=%v", ok, err)
	}
}
