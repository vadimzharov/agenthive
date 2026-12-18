package agenthivetls

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
	kubeFake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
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
	candidate.Data["tls.crt"] = []byte("external leaf")
	if _, err := client.CoreV1().Secrets("control").Create(ctx, candidate, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	certificate := &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "cert-manager.io/v1", "kind": "Certificate", "metadata": map[string]interface{}{"name": "agenthive-internal-tls", "namespace": "control"}, "status": map[string]interface{}{"conditions": []interface{}{map[string]interface{}{"type": "Ready", "status": "True"}}}}}
	dyn := fake.NewSimpleDynamicClient(runtime.NewScheme(), certificate)
	now := time.Now().UTC()
	newController := func(certManager bool) Controller {
		return Controller{Client: client, Dynamic: dyn, Namespace: "control", Service: "agenthive", ClusterDomain: "cluster.local", Enabled: true, CertManagerEnabled: certManager, GracePeriod: time.Minute, RetireAfter: time.Hour, Now: func() time.Time { return now }}
	}
	c := newController(true)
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
	if err := c.PublishNamespace(ctx, "late-agent"); err != nil {
		t.Fatal(err)
	}
	late, err := client.CoreV1().ConfigMaps("late-agent").Get(ctx, CAConfigMapName, metav1.GetOptions{})
	if err != nil || !strings.Contains(late.Data["ca.crt"], string(externalCA)) || !strings.Contains(late.Data["ca.crt"], string(builtin.Data["ca.crt"])) {
		t.Fatalf("namespace during overlap did not receive both CAs: %v", err)
	}
	// A fresh controller instance resumes from persisted overlap state.
	now = now.Add(time.Minute)
	c = newController(true)
	if err := c.reconcileActive(ctx, builtin); err != nil {
		t.Fatal(err)
	}
	active, _ := client.CoreV1().Secrets("control").Get(ctx, ActiveSecretName, metav1.GetOptions{})
	if string(active.Data["tls.crt"]) != string(candidate.Data["tls.crt"]) {
		t.Fatal("cert-manager leaf was not activated")
	}
	state, err = client.CoreV1().ConfigMaps("control").Get(ctx, switchStateName, metav1.GetOptions{})
	if err != nil || state.Data["phase"] != string(SwitchRetiring) {
		t.Fatalf("retiring phase was not persisted for restart: %v", err)
	}
	// Revert using another fresh controller and the same persisted state.
	c = newController(false)
	if err := c.reconcileActive(ctx, builtin); err != nil {
		t.Fatal(err)
	}
	state, _ = client.CoreV1().ConfigMaps("control").Get(ctx, switchStateName, metav1.GetOptions{})
	if state.Data["phase"] != string(SwitchOverlap) || !strings.Contains(state.Data["oldCA"], "external-ca") {
		t.Fatalf("reverse overlap lost current source CA: %#v", state.Data)
	}
	now = now.Add(time.Minute)
	c = newController(false)
	if err := c.reconcileActive(ctx, builtin); err != nil {
		t.Fatal(err)
	}
	active, _ = client.CoreV1().Secrets("control").Get(ctx, ActiveSecretName, metav1.GetOptions{})
	if string(active.Data["tls.crt"]) != string(builtin.Data["tls.crt"]) {
		t.Fatal("built-in leaf was not restored")
	}
}

func TestReconcileActivePublishFailureDoesNotStartGrace(t *testing.T) {
	ctx := context.Background()
	client := kubeFake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "agents", Labels: map[string]string{ManagedByLabel: ManagedByValue}}})
	builtin, _ := Generate("agenthive", "control", "cluster.local", time.Now())
	builtin.Namespace = "control"
	client.CoreV1().Secrets("control").Create(ctx, builtin, metav1.CreateOptions{})
	candidate := builtin.DeepCopy()
	candidate.Name = CertManagerSecretName
	candidate.Data["ca.crt"] = []byte("next-ca")
	candidate.Data["tls.crt"] = []byte("external leaf")
	client.CoreV1().Secrets("control").Create(ctx, candidate, metav1.CreateOptions{})
	cert := &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "cert-manager.io/v1", "kind": "Certificate", "metadata": map[string]interface{}{"name": "agenthive-internal-tls", "namespace": "control"}, "status": map[string]interface{}{"conditions": []interface{}{map[string]interface{}{"type": "Ready", "status": "True"}}}}}
	dyn := fake.NewSimpleDynamicClient(runtime.NewScheme(), cert)
	now := time.Date(2026, 1, 1, 0, 2, 0, 0, time.UTC)
	c := Controller{Client: client, Dynamic: dyn, Namespace: "control", Enabled: true, CertManagerEnabled: true, GracePeriod: time.Minute, Now: func() time.Time { return now }}
	if err := c.saveSwitchState(ctx, SwitchState{Phase: SwitchOverlap, ActiveSource: "builtin", TargetSource: "cert-manager", OldCA: NormalizeBundle(builtin.Data["ca.crt"]), NewCA: NormalizeBundle(candidate.Data["ca.crt"]), StartedAt: now.Add(-2 * time.Minute), PublishedAt: now.Add(-2 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	client.PrependReactor("create", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.GetNamespace() == "agents" {
			return true, nil, context.DeadlineExceeded
		}
		return false, nil, nil
	})
	if err := c.reconcileActive(ctx, builtin); err == nil {
		t.Fatal("expected injected publish failure")
	}
	state, err := client.CoreV1().ConfigMaps("control").Get(ctx, switchStateName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if state.Data["phase"] != string(SwitchOverlap) || state.Data["publishedAt"] != "" {
		t.Fatal("publish failure started grace clock")
	}
	active, err := client.CoreV1().Secrets("control").Get(ctx, ActiveSecretName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if string(active.Data["tls.crt"]) != string(builtin.Data["tls.crt"]) {
		t.Fatal("publish failure activated target certificate")
	}
}

func TestReconcileActiveMissingCAFromKeepsBuiltinAndReportsReason(t *testing.T) {
	ctx := context.Background()
	client := kubeFake.NewSimpleClientset()
	builtin, err := Generate("agenthive", "control", "cluster.local", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	builtin.Namespace = "control"
	client.CoreV1().Secrets("control").Create(ctx, builtin, metav1.CreateOptions{})
	candidate := builtin.DeepCopy()
	candidate.Name = CertManagerSecretName
	candidate.Data["ca.crt"] = nil
	client.CoreV1().Secrets("control").Create(ctx, candidate, metav1.CreateOptions{})
	cert := &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "cert-manager.io/v1", "kind": "Certificate", "metadata": map[string]interface{}{"name": "agenthive-internal-tls", "namespace": "control"}, "status": map[string]interface{}{"conditions": []interface{}{map[string]interface{}{"type": "Ready", "status": "True"}}}}}
	dyn := fake.NewSimpleDynamicClient(runtime.NewScheme(), cert)
	c := Controller{Client: client, Dynamic: dyn, Namespace: "control", Enabled: true, CertManagerEnabled: true, CAConfigMap: "missing-bundle", CAKey: "ca.crt"}
	if err := c.reconcileActive(ctx, builtin); err != nil {
		t.Fatal(err)
	}
	active, err := client.CoreV1().Secrets("control").Get(ctx, ActiveSecretName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if string(active.Data["tls.crt"]) != string(builtin.Data["tls.crt"]) {
		t.Fatal("missing caFrom object changed the active certificate")
	}
	state, err := client.CoreV1().ConfigMaps("control").Get(ctx, switchStateName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(state.Data["reason"], "missing-bundle") {
		t.Fatalf("missing caFrom reason was not persisted: %q", state.Data["reason"])
	}
}

func TestReconcileActiveReadsUpdatedCAFromObjectEveryTime(t *testing.T) {
	ctx := context.Background()
	client := kubeFake.NewSimpleClientset()
	builtin, _ := Generate("agenthive", "control", "cluster.local", time.Now())
	builtin.Namespace = "control"
	client.CoreV1().Secrets("control").Create(ctx, builtin, metav1.CreateOptions{})
	candidate := builtin.DeepCopy()
	candidate.Name = CertManagerSecretName
	candidate.Data["ca.crt"] = nil
	candidate.Data["tls.crt"] = []byte("external leaf")
	client.CoreV1().Secrets("control").Create(ctx, candidate, metav1.CreateOptions{})
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "bundle", Namespace: "control"}, Data: map[string]string{"ca.crt": "external CA v1"}}
	client.CoreV1().ConfigMaps("control").Create(ctx, cm, metav1.CreateOptions{})
	cert := &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "cert-manager.io/v1", "kind": "Certificate", "metadata": map[string]interface{}{"name": "agenthive-internal-tls", "namespace": "control"}, "status": map[string]interface{}{"conditions": []interface{}{map[string]interface{}{"type": "Ready", "status": "True"}}}}}
	dyn := fake.NewSimpleDynamicClient(runtime.NewScheme(), cert)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := Controller{Client: client, Dynamic: dyn, Namespace: "control", Enabled: true, CertManagerEnabled: true, CAConfigMap: "bundle", CAKey: "ca.crt", Now: func() time.Time { return now }}
	if err := c.reconcileActive(ctx, builtin); err != nil {
		t.Fatal(err)
	}
	state, err := client.CoreV1().ConfigMaps("control").Get(ctx, switchStateName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(state.Data["newCA"], "external CA v1") {
		t.Fatalf("initial caFrom value not read: %q", state.Data["newCA"])
	}
	cm, err = client.CoreV1().ConfigMaps("control").Get(ctx, "bundle", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cm.Data["ca.crt"] = "external CA v2"
	client.CoreV1().ConfigMaps("control").Update(ctx, cm, metav1.UpdateOptions{})
	if err := c.reconcileActive(ctx, builtin); err != nil {
		t.Fatal(err)
	}
	state, err = client.CoreV1().ConfigMaps("control").Get(ctx, switchStateName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(state.Data["newCA"], "external CA v2") || state.Data["publishedAt"] == "" {
		t.Fatalf("updated caFrom value was not reconciled and published: %#v", state.Data)
	}
}

func TestUnreadyCertificateOrMissingCAKeepsBuiltinAndPersistsReason(t *testing.T) {
	cases := []struct {
		name        string
		certificate *unstructured.Unstructured
		ca          []byte
		want        string
	}{
		{"not ready", &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "cert-manager.io/v1", "kind": "Certificate", "metadata": map[string]interface{}{"name": "agenthive-internal-tls", "namespace": "control"}, "status": map[string]interface{}{"conditions": []interface{}{map[string]interface{}{"type": "Ready", "status": "False", "reason": "IssuerNotFound"}}}}}, []byte("external-ca"), "IssuerNotFound"},
		{"missing certificate", nil, []byte("external-ca"), "not found"},
		{"no CA", &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "cert-manager.io/v1", "kind": "Certificate", "metadata": map[string]interface{}{"name": "agenthive-internal-tls", "namespace": "control"}, "status": map[string]interface{}{"conditions": []interface{}{map[string]interface{}{"type": "Ready", "status": "True"}}}}}, nil, "no ca.crt or caFrom configured"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			client := kubeFake.NewSimpleClientset()
			builtin, _ := Generate("agenthive", "control", "cluster.local", time.Now())
			builtin.Namespace = "control"
			client.CoreV1().Secrets("control").Create(ctx, builtin, metav1.CreateOptions{})
			candidate := builtin.DeepCopy()
			candidate.Name = CertManagerSecretName
			candidate.Data["ca.crt"] = tc.ca
			candidate.Data["tls.crt"] = []byte("external leaf")
			client.CoreV1().Secrets("control").Create(ctx, candidate, metav1.CreateOptions{})
			objects := []runtime.Object{}
			if tc.certificate != nil {
				objects = append(objects, tc.certificate)
			}
			dyn := fake.NewSimpleDynamicClient(runtime.NewScheme(), objects...)
			c := Controller{Client: client, Dynamic: dyn, Namespace: "control", Enabled: true, CertManagerEnabled: true}
			if err := c.reconcileActive(ctx, builtin); err != nil {
				t.Fatal(err)
			}
			active, err := client.CoreV1().Secrets("control").Get(ctx, ActiveSecretName, metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if string(active.Data["tls.crt"]) != string(builtin.Data["tls.crt"]) {
				t.Fatal("unready source changed active certificate")
			}
			state, err := client.CoreV1().ConfigMaps("control").Get(ctx, switchStateName, metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(strings.ToLower(state.Data["reason"]), strings.ToLower(tc.want)) {
				t.Fatalf("reason %q does not contain %q", state.Data["reason"], tc.want)
			}
		})
	}
}

func TestReconcileActiveSameCABuiltinRenewalCopiesActiveLeaf(t *testing.T) {
	ctx := context.Background()
	client := kubeFake.NewSimpleClientset()
	builtin, _ := Generate("agenthive", "control", "cluster.local", time.Now())
	builtin.Namespace = "control"
	client.CoreV1().Secrets("control").Create(ctx, builtin, metav1.CreateOptions{})
	active, _ := EnsureActiveSecret(client, "control", builtin)
	active.Data["tls.crt"] = []byte("previous leaf")
	client.CoreV1().Secrets("control").Update(ctx, active, metav1.UpdateOptions{})
	c := Controller{Client: client, Namespace: "control", Enabled: true}
	if err := c.reconcileActive(ctx, builtin); err != nil {
		t.Fatal(err)
	}
	active, _ = client.CoreV1().Secrets("control").Get(ctx, ActiveSecretName, metav1.GetOptions{})
	if string(active.Data["tls.crt"]) != string(builtin.Data["tls.crt"]) {
		t.Fatal("same-CA renewal did not refresh active leaf")
	}
	state, _ := client.CoreV1().ConfigMaps("control").Get(ctx, switchStateName, metav1.GetOptions{})
	if state.Data["phase"] != string(SwitchStable) {
		t.Fatalf("same-CA renewal entered transition: %s", state.Data["phase"])
	}
}

func TestReconcileActiveSameCACertManagerRenewalCopiesActiveLeaf(t *testing.T) {
	ctx := context.Background()
	client := kubeFake.NewSimpleClientset()
	builtin, _ := Generate("agenthive", "control", "cluster.local", time.Now())
	builtin.Namespace = "control"
	client.CoreV1().Secrets("control").Create(ctx, builtin, metav1.CreateOptions{})
	candidate := builtin.DeepCopy()
	candidate.Name = CertManagerSecretName
	candidate.Data["ca.crt"] = []byte("external-ca")
	candidate.Data["tls.crt"] = []byte("renewed external leaf")
	client.CoreV1().Secrets("control").Create(ctx, candidate, metav1.CreateOptions{})
	cert := &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "cert-manager.io/v1", "kind": "Certificate", "metadata": map[string]interface{}{"name": "agenthive-internal-tls", "namespace": "control"}, "status": map[string]interface{}{"conditions": []interface{}{map[string]interface{}{"type": "Ready", "status": "True"}}}}}
	dyn := fake.NewSimpleDynamicClient(runtime.NewScheme(), cert)
	state := SwitchState{Phase: SwitchStable, ActiveSource: "cert-manager", NewCA: NormalizeBundle(candidate.Data["ca.crt"])}
	active, _ := EnsureActiveSecret(client, "control", builtin)
	active.Data["tls.crt"] = []byte("previous external leaf")
	client.CoreV1().Secrets("control").Update(ctx, active, metav1.UpdateOptions{})
	c := Controller{Client: client, Dynamic: dyn, Namespace: "control", Enabled: true, CertManagerEnabled: true}
	if err := c.saveSwitchState(ctx, state); err != nil {
		t.Fatal(err)
	}
	if err := c.reconcileActive(ctx, builtin); err != nil {
		t.Fatal(err)
	}
	active, _ = client.CoreV1().Secrets("control").Get(ctx, ActiveSecretName, metav1.GetOptions{})
	if string(active.Data["tls.crt"]) != string(candidate.Data["tls.crt"]) {
		t.Fatal("same-CA cert-manager renewal did not refresh active leaf")
	}
	stateCM, _ := client.CoreV1().ConfigMaps("control").Get(ctx, switchStateName, metav1.GetOptions{})
	if stateCM.Data["phase"] != string(SwitchStable) {
		t.Fatalf("same-CA renewal entered transition: %s", stateCM.Data["phase"])
	}
}

func TestReconcileActiveSameSourceCARotationWaitsForPublishedGrace(t *testing.T) {
	ctx := context.Background()
	client := kubeFake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "agents", Labels: map[string]string{ManagedByLabel: ManagedByValue}}})
	builtin, _ := Generate("agenthive", "control", "cluster.local", time.Now())
	builtin.Namespace = "control"
	client.CoreV1().Secrets("control").Create(ctx, builtin, metav1.CreateOptions{})
	oldCA, newCA := []byte("external-ca-v1\n"), []byte("external-ca-v2\n")
	candidate := builtin.DeepCopy()
	candidate.Name = CertManagerSecretName
	candidate.Data["ca.crt"] = newCA
	candidate.Data["tls.crt"] = []byte("leaf signed by external-ca-v2")
	client.CoreV1().Secrets("control").Create(ctx, candidate, metav1.CreateOptions{})
	cert := &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "cert-manager.io/v1", "kind": "Certificate", "metadata": map[string]interface{}{"name": "agenthive-internal-tls", "namespace": "control"}, "status": map[string]interface{}{"conditions": []interface{}{map[string]interface{}{"type": "Ready", "status": "True"}}}}}
	dyn := fake.NewSimpleDynamicClient(runtime.NewScheme(), cert)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	active, _ := EnsureActiveSecret(client, "control", builtin)
	active.Data["tls.crt"] = []byte("old leaf signed by external-ca-v1")
	client.CoreV1().Secrets("control").Update(ctx, active, metav1.UpdateOptions{})
	c := Controller{Client: client, Dynamic: dyn, Namespace: "control", Enabled: true, CertManagerEnabled: true, GracePeriod: time.Minute, RetireAfter: time.Hour, Now: func() time.Time { return now }}
	state := SwitchState{Phase: SwitchStable, ActiveSource: "cert-manager", NewCA: NormalizeBundle(oldCA)}
	if err := c.saveSwitchState(ctx, state); err != nil {
		t.Fatal(err)
	}
	if err := c.reconcileActive(ctx, builtin); err != nil {
		t.Fatal(err)
	}
	active, _ = client.CoreV1().Secrets("control").Get(ctx, ActiveSecretName, metav1.GetOptions{})
	if string(active.Data["tls.crt"]) != "old leaf signed by external-ca-v1" {
		t.Fatal("same-source CA rotation changed the active leaf before overlap")
	}
	stateCM, _ := client.CoreV1().ConfigMaps("control").Get(ctx, switchStateName, metav1.GetOptions{})
	if stateCM.Data["phase"] != string(SwitchOverlap) || stateCM.Data["publishedAt"] == "" {
		t.Fatalf("rotated CA was not published in overlap: %#v", stateCM.Data)
	}
	trust, err := client.CoreV1().ConfigMaps("agents").Get(ctx, CAConfigMapName, metav1.GetOptions{})
	if err != nil || !strings.Contains(trust.Data["ca.crt"], string(oldCA)) || !strings.Contains(trust.Data["ca.crt"], string(newCA)) {
		t.Fatalf("overlap bundle did not contain both CAs before serving change: %v", err)
	}
	now = now.Add(time.Minute)
	if err := c.reconcileActive(ctx, builtin); err != nil {
		t.Fatal(err)
	}
	active, _ = client.CoreV1().Secrets("control").Get(ctx, ActiveSecretName, metav1.GetOptions{})
	if string(active.Data["tls.crt"]) != string(candidate.Data["tls.crt"]) {
		t.Fatal("rotated leaf was not activated after published grace period")
	}
}

func TestLegacyInstallPublishesOnlyBuiltinCA(t *testing.T) {
	ctx := context.Background()
	client := kubeFake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "agent", Labels: map[string]string{ManagedByLabel: ManagedByValue}}})
	builtin, _ := Generate("agenthive", "control", "cluster.local", time.Now())
	builtin.Namespace = "control"
	client.CoreV1().Secrets("control").Create(ctx, builtin, metav1.CreateOptions{})
	c := Controller{Client: client, Namespace: "control", Enabled: true}
	if err := c.reconcileActive(ctx, builtin); err != nil {
		t.Fatal(err)
	}
	ca, err := client.CoreV1().ConfigMaps("agent").Get(ctx, CAConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ca.Data["ca.crt"] != string(builtin.Data["ca.crt"]) {
		t.Fatal("legacy install did not preserve the exact built-in CA")
	}
}

func TestStatusFingerprintsActiveCAWithoutReturningBundle(t *testing.T) {
	ctx := context.Background()
	client := kubeFake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: switchStateName, Namespace: "control"}, Data: map[string]string{"phase": "overlap", "activeSource": "builtin", "oldCA": "old PEM MATERIAL", "newCA": "new PEM MATERIAL", "startedAt": "2026-01-01T00:00:00Z", "publishedAt": "2026-01-01T00:01:00Z"}})
	status := Controller{Client: client, Namespace: "control", CertManagerEnabled: true}.Status(ctx)
	if status["activeCAFingerprint"] != BundleHash([]byte("old PEM MATERIAL")) {
		t.Fatalf("active fingerprint did not describe serving CA: %#v", status)
	}
	if status["newCAFingerprint"] != BundleHash([]byte("new PEM MATERIAL")) {
		t.Fatalf("pending fingerprint missing: %#v", status)
	}
	encoded := fmt.Sprint(status)
	if strings.Contains(encoded, "PEM MATERIAL") || strings.Contains(encoded, "PRIVATE KEY") {
		t.Fatalf("status exposed certificate material: %s", encoded)
	}
}

func TestRequestRotationStartsBuiltinSwitchAndRejectsConflicts(t *testing.T) {
	ctx := context.Background()
	client := kubeFake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "agents", Labels: map[string]string{ManagedByLabel: ManagedByValue}}})
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	builtin, err := Generate("agenthive", "control", "cluster.local", now)
	if err != nil {
		t.Fatal(err)
	}
	client.CoreV1().Secrets("control").Create(ctx, builtin, metav1.CreateOptions{})
	if _, err := EnsureActiveSecret(client, "control", builtin); err != nil {
		t.Fatal(err)
	}
	c := Controller{Client: client, Namespace: "control", Service: "agenthive", ClusterDomain: "cluster.local", Enabled: true, Now: func() time.Time { return now }}
	_, reason, err := c.RequestRotation(ctx)
	if err != nil || reason != "" {
		t.Fatalf("rotation request: reason=%q err=%v", reason, err)
	}
	state, err := client.CoreV1().ConfigMaps("control").Get(ctx, switchStateName, metav1.GetOptions{})
	if err != nil || state.Data["phase"] != string(SwitchOverlap) {
		t.Fatalf("rotation did not begin overlap: %v %#v", err, state)
	}
	c.reconcile(ctx) // publish the first overlap bundle
	trust, err := client.CoreV1().ConfigMaps("agents").Get(ctx, CAConfigMapName, metav1.GetOptions{})
	if err != nil || !strings.Contains(trust.Data["ca.crt"], string(builtin.Data["ca.crt"])) {
		t.Fatalf("manual rotation overlap omitted original CA: %v", err)
	}
	active, err := client.CoreV1().Secrets("control").Get(ctx, ActiveSecretName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if string(active.Data["tls.crt"]) != string(builtin.Data["tls.crt"]) {
		t.Fatal("active leaf changed before trust publication grace")
	}
	if _, reason, err = c.RequestRotation(ctx); err != nil || reason != "switch_in_progress" {
		t.Fatalf("second rotation = %q, %v", reason, err)
	}
	c.CertManagerEnabled = true
	if _, reason, err = c.RequestRotation(ctx); err != nil || reason != "cert_manager" {
		t.Fatalf("cert-manager rotation = %q, %v", reason, err)
	}
}

func TestRotationRequestRacingReconcileWritesOneReplacement(t *testing.T) {
	ctx := context.Background()
	client := kubeFake.NewSimpleClientset()
	now := time.Now().UTC()
	secret, err := Generate("agenthive", "control", "cluster.local", now)
	if err != nil {
		t.Fatal(err)
	}
	secret.Namespace = "control"
	if _, err := client.CoreV1().Secrets("control").Create(ctx, secret, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	var updates atomic.Int32
	client.PrependReactor("update", "secrets", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.(k8stesting.UpdateAction).GetObject().(*corev1.Secret).Name == SecretName {
			updates.Add(1)
		}
		return false, nil, nil
	})
	c := Controller{Client: client, Namespace: "control", Service: "agenthive", ClusterDomain: "cluster.local", Enabled: true, Now: func() time.Time { return now }}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); c.reconcile(ctx) }()
	go func() {
		defer wg.Done()
		if _, _, err := c.RequestRotation(ctx); err != nil {
			t.Errorf("RequestRotation: %v", err)
		}
	}()
	wg.Wait()
	if got := updates.Load(); got != 1 {
		t.Fatalf("replacement Secret updates = %d, want exactly one", got)
	}
}

func TestBuiltinRotationResumesAndCompletesAfterRestart(t *testing.T) {
	ctx := context.Background()
	client := kubeFake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "agents", Labels: map[string]string{ManagedByLabel: ManagedByValue}}})
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	old, err := Generate("agenthive", "control", "cluster.local", start)
	if err != nil {
		t.Fatal(err)
	}
	old.Namespace = "control"
	if _, err := client.CoreV1().Secrets("control").Create(ctx, old, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureActiveSecret(client, "control", old); err != nil {
		t.Fatal(err)
	}
	now := start
	newController := func() Controller {
		return Controller{Client: client, Namespace: "control", Service: "agenthive", ClusterDomain: "cluster.local", Enabled: true, GracePeriod: time.Minute, RetireAfter: time.Hour, Now: func() time.Time { return now }}
	}
	c := newController()
	if _, _, err := c.RequestRotation(ctx); err != nil {
		t.Fatal(err)
	}
	c.reconcile(ctx)
	state, err := client.CoreV1().ConfigMaps("control").Get(ctx, switchStateName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	startedAt, publishedAt := state.Data["startedAt"], state.Data["publishedAt"]
	if startedAt == "" || publishedAt == "" {
		t.Fatalf("overlap timestamps missing: %#v", state.Data)
	}
	// A fresh controller value resumes from persisted overlap without resetting either timestamp.
	c = newController()
	c.reconcile(ctx)
	state, err = client.CoreV1().ConfigMaps("control").Get(ctx, switchStateName, metav1.GetOptions{})
	if err != nil || state.Data["startedAt"] != startedAt || state.Data["publishedAt"] != publishedAt {
		t.Fatalf("restart changed overlap timestamps: %v %#v", err, state.Data)
	}
	active, _ := client.CoreV1().Secrets("control").Get(ctx, ActiveSecretName, metav1.GetOptions{})
	if string(active.Data["tls.crt"]) != string(old.Data["tls.crt"]) {
		t.Fatal("old serving leaf changed before grace elapsed")
	}
	now = now.Add(2 * time.Minute)
	c.reconcile(ctx)
	active, _ = client.CoreV1().Secrets("control").Get(ctx, ActiveSecretName, metav1.GetOptions{})
	if string(active.Data["tls.crt"]) == string(old.Data["tls.crt"]) {
		t.Fatal("new serving leaf was not activated after grace")
	}
	rotated, _ := client.CoreV1().Secrets("control").Get(ctx, SecretName, metav1.GetOptions{})
	newCA := BundleHash(rotated.Data["ca.crt"])
	now = now.Add(2 * time.Hour)
	c.reconcile(ctx)
	state, err = client.CoreV1().ConfigMaps("control").Get(ctx, switchStateName, metav1.GetOptions{})
	if err != nil || state.Data["phase"] != string(SwitchStable) {
		t.Fatalf("rotation did not reach stable: %v %#v", err, state)
	}
	trust, err := client.CoreV1().ConfigMaps("agents").Get(ctx, CAConfigMapName, metav1.GetOptions{})
	if err != nil || strings.Contains(trust.Data["ca.crt"], string(old.Data["ca.crt"])) || BundleHash([]byte(trust.Data["ca.crt"])) != newCA {
		t.Fatalf("retired CA remains in published bundle: %v", err)
	}
}

func TestAutomaticRotationDoesNotRepeatDuringSwitch(t *testing.T) {
	ctx := context.Background()
	client := kubeFake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "agents", Labels: map[string]string{ManagedByLabel: ManagedByValue}}})
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	old, err := GenerateWithCAValidity("agenthive", "control", "cluster.local", now.Add(-9*time.Minute), 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	old.Namespace = "control"
	client.CoreV1().Secrets("control").Create(ctx, old, metav1.CreateOptions{})
	if _, err := EnsureActiveSecret(client, "control", old); err != nil {
		t.Fatal(err)
	}
	c := Controller{Client: client, Namespace: "control", Service: "agenthive", ClusterDomain: "cluster.local", Enabled: true, CAValidity: 10 * time.Minute, RenewBefore: 10 * time.Minute, GracePeriod: time.Second, RetireAfter: time.Hour, Now: func() time.Time { return now }}
	c.reconcile(ctx)
	trust, err := client.CoreV1().ConfigMaps("agents").Get(ctx, CAConfigMapName, metav1.GetOptions{})
	if err != nil || !strings.Contains(trust.Data["ca.crt"], string(old.Data["ca.crt"])) {
		t.Fatalf("automatic rotation overlap omitted original CA: %v", err)
	}
	rotated, err := client.CoreV1().Secrets("control").Get(ctx, SecretName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	firstHash := BundleHash(rotated.Data["ca.crt"])
	state, err := client.CoreV1().ConfigMaps("control").Get(ctx, switchStateName, metav1.GetOptions{})
	if err != nil || state.Data["phase"] != string(SwitchOverlap) {
		t.Fatalf("expected overlap, got %v %#v", err, state)
	}
	now = now.Add(3 * time.Minute)
	c.reconcile(ctx)
	state, err = client.CoreV1().ConfigMaps("control").Get(ctx, switchStateName, metav1.GetOptions{})
	if err != nil || state.Data["phase"] != string(SwitchRetiring) {
		t.Fatalf("expected retirement phase, got %v %#v", err, state)
	}
	c.reconcile(ctx)
	rotated, _ = client.CoreV1().Secrets("control").Get(ctx, SecretName, metav1.GetOptions{})
	if got := BundleHash(rotated.Data["ca.crt"]); got != firstHash {
		t.Fatal("automatic CA rotation repeated while switch was in progress")
	}
}

func TestRequestRetireFromRetiringToStable(t *testing.T) {
	ctx := context.Background()
	client := kubeFake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "agents", Labels: map[string]string{ManagedByLabel: ManagedByValue}}})
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	builtin, err := Generate("agenthive", "control", "cluster.local", now)
	if err != nil {
		t.Fatal(err)
	}
	builtin.Namespace = "control"
	client.CoreV1().Secrets("control").Create(ctx, builtin, metav1.CreateOptions{})
	if _, err := EnsureActiveSecret(client, "control", builtin); err != nil {
		t.Fatal(err)
	}
	c := Controller{Client: client, Namespace: "control", Service: "agenthive", ClusterDomain: "cluster.local", Enabled: true, GracePeriod: time.Minute, RetireAfter: time.Hour, Now: func() time.Time { return now }}
	// Start a rotation.
	if _, _, err := c.RequestRotation(ctx); err != nil {
		t.Fatal(err)
	}
	c.reconcile(ctx)               // publish overlap bundle
	now = now.Add(2 * time.Minute) // grace + retire
	c.reconcile(ctx)               // advance to retiring
	state, err := client.CoreV1().ConfigMaps("control").Get(ctx, switchStateName, metav1.GetOptions{})
	if err != nil || state.Data["phase"] != string(SwitchRetiring) {
		t.Fatalf("not retiring: %v %#v", err, state.Data)
	}
	// Retire now.
	status, reason, err := c.RequestRetire(ctx)
	if err != nil || reason != "" {
		t.Fatalf("RequestRetire: reason=%q err=%v", reason, err)
	}
	if status["phase"] != string(SwitchStable) {
		t.Fatalf("status phase = %v", status["phase"])
	}
	state, err = client.CoreV1().ConfigMaps("control").Get(ctx, switchStateName, metav1.GetOptions{})
	if err != nil || state.Data["phase"] != string(SwitchStable) || state.Data["oldCA"] != "" {
		t.Fatalf("state not stable or old CA remains: %#v", state.Data)
	}
	trust, err := client.CoreV1().ConfigMaps("agents").Get(ctx, CAConfigMapName, metav1.GetOptions{})
	if err != nil || strings.Contains(trust.Data["ca.crt"], string(builtin.Data["ca.crt"])) {
		t.Fatalf("published bundle still contains old CA: %v", err)
	}
}

func TestRequestRetireRejectsStableAndOverlap(t *testing.T) {
	ctx := context.Background()
	client := kubeFake.NewSimpleClientset()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	builtin, err := Generate("agenthive", "control", "cluster.local", now)
	if err != nil {
		t.Fatal(err)
	}
	builtin.Namespace = "control"
	client.CoreV1().Secrets("control").Create(ctx, builtin, metav1.CreateOptions{})
	c := Controller{Client: client, Namespace: "control", Service: "agenthive", ClusterDomain: "cluster.local", Enabled: true, Now: func() time.Time { return now }}
	if _, reason, err := c.RequestRetire(ctx); err != nil || reason != "not_retiring" {
		t.Fatalf("stable: reason=%q err=%v", reason, err)
	}
	// Put in overlap.
	if err := c.saveSwitchState(ctx, SwitchState{Phase: SwitchOverlap, ActiveSource: "builtin", TargetSource: "builtin", OldCA: "old", NewCA: "new"}); err != nil {
		t.Fatal(err)
	}
	if _, reason, err := c.RequestRetire(ctx); err != nil || reason != "not_retiring" {
		t.Fatalf("overlap: reason=%q err=%v", reason, err)
	}
}

func TestRequestRetireRejectsCertManager(t *testing.T) {
	ctx := context.Background()
	client := kubeFake.NewSimpleClientset()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	builtin, err := Generate("agenthive", "control", "cluster.local", now)
	if err != nil {
		t.Fatal(err)
	}
	builtin.Namespace = "control"
	client.CoreV1().Secrets("control").Create(ctx, builtin, metav1.CreateOptions{})
	c := Controller{Client: client, Namespace: "control", CertManagerEnabled: true, Now: func() time.Time { return now }}
	if _, reason, err := c.RequestRetire(ctx); err != nil || reason != "cert_manager" {
		t.Fatalf("cert-manager: reason=%q err=%v", reason, err)
	}
}

func TestRequestRetireReconcileDoesNotRestoreOldCA(t *testing.T) {
	ctx := context.Background()
	client := kubeFake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "agents", Labels: map[string]string{ManagedByLabel: ManagedByValue}}})
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	builtin, err := Generate("agenthive", "control", "cluster.local", now)
	if err != nil {
		t.Fatal(err)
	}
	builtin.Namespace = "control"
	client.CoreV1().Secrets("control").Create(ctx, builtin, metav1.CreateOptions{})
	if _, err := EnsureActiveSecret(client, "control", builtin); err != nil {
		t.Fatal(err)
	}
	c := Controller{Client: client, Namespace: "control", Service: "agenthive", ClusterDomain: "cluster.local", Enabled: true, GracePeriod: time.Minute, RetireAfter: time.Hour, Now: func() time.Time { return now }}
	if _, _, err := c.RequestRotation(ctx); err != nil {
		t.Fatal(err)
	}
	c.reconcile(ctx)
	now = now.Add(2 * time.Minute)
	c.reconcile(ctx)
	// Retire now.
	if _, _, err := c.RequestRetire(ctx); err != nil {
		t.Fatal(err)
	}
	// A following reconcile must not bring the old CA back.
	c.reconcile(ctx)
	state, err := client.CoreV1().ConfigMaps("control").Get(ctx, switchStateName, metav1.GetOptions{})
	if err != nil || state.Data["phase"] != string(SwitchStable) || state.Data["oldCA"] != "" {
		t.Fatalf("reconcile after retire restored old CA: %#v", state.Data)
	}
	trust, err := client.CoreV1().ConfigMaps("agents").Get(ctx, CAConfigMapName, metav1.GetOptions{})
	if err != nil || strings.Contains(trust.Data["ca.crt"], string(builtin.Data["ca.crt"])) {
		t.Fatalf("published bundle contains old CA after reconcile: %v", err)
	}
}

func TestDeletedBuiltinSecretUsesPersistedCAOverlap(t *testing.T) {
	ctx := context.Background()
	client := kubeFake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "agents", Labels: map[string]string{ManagedByLabel: ManagedByValue}}})
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	old, err := Generate("agenthive", "control", "cluster.local", now)
	if err != nil {
		t.Fatal(err)
	}
	client.CoreV1().Secrets("control").Create(ctx, old, metav1.CreateOptions{})
	if _, err := EnsureActiveSecret(client, "control", old); err != nil {
		t.Fatal(err)
	}
	state := SwitchState{Phase: SwitchStable, ActiveSource: "builtin", NewCA: NormalizeBundle(old.Data["ca.crt"])}
	c := Controller{Client: client, Namespace: "control", Service: "agenthive", ClusterDomain: "cluster.local", Enabled: true, GracePeriod: time.Minute, Now: func() time.Time { return now }}
	if err := c.saveSwitchState(ctx, state); err != nil {
		t.Fatal(err)
	}
	if err := client.CoreV1().Secrets("control").Delete(ctx, SecretName, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	c.reconcile(ctx)
	stateCM, err := client.CoreV1().ConfigMaps("control").Get(ctx, switchStateName, metav1.GetOptions{})
	if err != nil || stateCM.Data["phase"] != string(SwitchOverlap) {
		t.Fatalf("deleted Secret did not begin overlap: %v %#v", err, stateCM)
	}
	trust, err := client.CoreV1().ConfigMaps("agents").Get(ctx, CAConfigMapName, metav1.GetOptions{})
	if err != nil || !strings.Contains(trust.Data["ca.crt"], string(old.Data["ca.crt"])) {
		t.Fatalf("old CA missing during recovery overlap: %v", err)
	}
	newSecret, err := client.CoreV1().Secrets("control").Get(ctx, SecretName, metav1.GetOptions{})
	if err != nil || BundleHash(newSecret.Data["ca.crt"]) == BundleHash(old.Data["ca.crt"]) {
		t.Fatal("deleted source Secret was not recreated with a new CA")
	}
}
