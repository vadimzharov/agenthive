package main

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestRestoreBlocks(t *testing.T) {
	ctx := context.Background()
	kube := fake.NewSimpleClientset()
	if restoreBlocks(ctx, kube, "agenthive", "test") {
		t.Fatal("blocked without a restore")
	}
	for state, want := range map[string]bool{`{"phase":"connecting"}`: true, `{"phase":"done"}`: false, `garbage`: true} {
		_ = kube.CoreV1().ConfigMaps("agenthive").Delete(ctx, "agenthive-restore", metav1.DeleteOptions{})
		_, _ = kube.CoreV1().ConfigMaps("agenthive").Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-restore", Namespace: "agenthive"}, Data: map[string]string{"state.json": state}}, metav1.CreateOptions{})
		if got := restoreBlocks(ctx, kube, "agenthive", "test"); got != want {
			t.Errorf("state %s: blocks = %v, want %v", state, got, want)
		}
	}
}
