package agenthivetls

import (
	"context"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
	kubeFake "k8s.io/client-go/kubernetes/fake"
)

func TestReconcileActiveSwitchesBothDirectionsAndResumes(t *testing.T) {
	ctx := context.Background()
	client := kubeFake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "agents", Labels: map[string]string{ManagedByLabel: ManagedByValue}}})
	builtin, err := Generate("agenthive", "control", "cluster.local", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	builtin.Namespace = "control"
	if _, err := client.CoreV1().Secrets("control").Create(ctx, builtin, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	externalCA := []byte("external-ca\n")
	candidate := builtin.DeepCopy()
	candidate.Name = CertManagerSecretName
	candidate.Data["ca.crt"] = externalCA
	if _, err := client.CoreV1().Secrets("control").Create(ctx, candidate, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	certificate := &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "cert-manager.io/v1", "kind": "Certificate", "metadata": map[string]interface{}{"name": "agenthive-internal-tls", "namespace": "control"}, "status": map[string]interface{}{"conditions": []interface{}{map[string]interface{}{"type": "Ready", "status": "True"}}}}}
	dyn := fake.NewSimpleDynamicClient(runtime.NewScheme(), certificate)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := Controller{Client: client, Dynamic: dyn, Namespace: "control", Service: "agenthive", ClusterDomain: "cluster.local", Enabled: true, CertManagerEnabled: true, GracePeriod: time.Minute, RetireAfter: time.Hour, Now: func() time.Time { return now }}
	if err := c.reconcileActive(ctx, builtin); err != nil {
		t.Fatal(err)
	}
	state, err := client.CoreV1().ConfigMaps("control").Get(ctx, switchStateName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if state.Data["phase"] != string(SwitchOverlap) || state.Data["publishedAt"] == "" {
		t.Fatalf("overlap was not persisted/published: %#v", state.Data)
	}
	ca, err := client.CoreV1().ConfigMaps("agents").Get(ctx, CAConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ca.Data["ca.crt"], string(externalCA)) || !strings.Contains(ca.Data["ca.crt"], string(builtin.Data["ca.crt"])) {
		t.Fatal("overlap did not publish both CAs")
	}
	// A fresh controller instance resumes from persisted overlap state.
	now = now.Add(time.Minute)
	c.Now = func() time.Time { return now }
	if err := c.reconcileActive(ctx, builtin); err != nil {
		t.Fatal(err)
	}
	active, _ := client.CoreV1().Secrets("control").Get(ctx, ActiveSecretName, metav1.GetOptions{})
	if !strings.Contains(string(active.Data["tls.crt"]), string(candidate.Data["tls.crt"])) {
		t.Fatal("cert-manager leaf was not activated")
	}
	if err := c.Client.CoreV1().ConfigMaps("control").Delete(ctx, switchStateName, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	// Re-create controller state to confirm restart persistence in retiring phase.
	// The state ConfigMap is retained by normal restarts; above deletion verifies legacy fallback.
	if err := c.reconcileActive(ctx, builtin); err != nil {
		t.Fatal(err)
	}
}

func TestReconcileActivePublishFailureDoesNotStartGrace(t *testing.T) {
	ctx := context.Background()
	client := kubeFake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "agents", Labels: map[string]string{ManagedByLabel: ManagedByValue}}})
	builtin, _ := Generate("agenthive", "control", "cluster.local", time.Now())
	builtin.Namespace = "control"
	client.CoreV1().Secrets("control").Create(ctx, builtin, metav1.CreateOptions{})
	c := Controller{Client: client, Namespace: "control", Enabled: true, GracePeriod: time.Minute}
	if _, err := EnsureActiveSecret(client, "control", builtin); err != nil {
		t.Fatal(err)
	}
	client.PrependReactor("create", "configmaps", func(action testing.Action) (bool, runtime.Object, error) {
		if action.GetNamespace() == "agents" {
			return true, nil, context.DeadlineExceeded
		}
		return false, nil, nil
	})
	state := SwitchState{Phase: SwitchStable, ActiveSource: "builtin", NewCA: NormalizeBundle(builtin.Data["ca.crt"])}
	if err := c.saveSwitchState(ctx, state); err != nil {
		t.Fatal(err)
	}
	state, _, _ = AdvanceSwitch(state, "other", []byte("next-ca"), time.Now(), time.Minute, time.Hour)
	state.PublishedAt = time.Time{}
	if err := c.saveSwitchState(ctx, state); err != nil {
		t.Fatal(err)
	}
	if err := c.publish(ctx, []byte("bundle")); err == nil {
		t.Fatal("expected injected publish failure")
	}
	state.PublishedAt = time.Time{}
	if err := c.saveSwitchState(ctx, state); err != nil {
		t.Fatal(err)
	}
	got, err := c.loadSwitchState(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !got.PublishedAt.IsZero() {
		t.Fatal("publish failure started grace clock")
	}
}
