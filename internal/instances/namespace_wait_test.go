package instances

import (
	"context"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestNamespaceTerminatingReason(t *testing.T) {
	ctx := context.Background()
	now := metav1.Now()

	t.Run("all gone returns empty", func(t *testing.T) {
		client := fake.NewSimpleClientset()
		p := &Provisioner{k8s: client}
		stuck, reason, err := p.namespaceTerminatingReason(ctx, []string{"hive-aaa", "hive-bbb"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if stuck != "" {
			t.Fatalf("stuck = %q, want empty", stuck)
		}
		if reason != "" {
			t.Fatalf("reason = %q, want empty", reason)
		}
	})

	t.Run("terminating namespace returns reason", func(t *testing.T) {
		ns := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "hive-aaa",
				DeletionTimestamp: &now,
			},
			Status: corev1.NamespaceStatus{
				Phase: corev1.NamespaceTerminating,
				Conditions: []corev1.NamespaceCondition{
					{
						Type:    "NamespaceFinalizersRemaining",
						Status:  corev1.ConditionTrue,
						Reason:  "NamespaceFinalizersRemaining",
						Message: "Some content in the namespace has finalizers remaining: example.com/hold in 1 resource instances",
					},
				},
			},
		}
		client := fake.NewSimpleClientset(ns)
		p := &Provisioner{k8s: client}
		stuck, reason, err := p.namespaceTerminatingReason(ctx, []string{"hive-aaa"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if stuck != "hive-aaa" {
			t.Fatalf("stuck = %q, want hive-aaa", stuck)
		}
		if !strings.Contains(reason, "example.com/hold") {
			t.Fatalf("reason = %q, want to contain example.com/hold", reason)
		}
	})

	t.Run("skips non-terminating namespace", func(t *testing.T) {
		ns := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{Name: "hive-aaa"},
			Status:     corev1.NamespaceStatus{Phase: corev1.NamespaceActive},
		}
		client := fake.NewSimpleClientset(ns)
		p := &Provisioner{k8s: client}
		stuck, reason, err := p.namespaceTerminatingReason(ctx, []string{"hive-aaa"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if stuck != "" {
			t.Fatalf("stuck = %q, want empty (namespace is Active)", stuck)
		}
		if reason != "" {
			t.Fatalf("reason = %q, want empty", reason)
		}
	})

	t.Run("skips not-found namespace", func(t *testing.T) {
		client := fake.NewSimpleClientset()
		p := &Provisioner{k8s: client}
		stuck, reason, err := p.namespaceTerminatingReason(ctx, []string{"hive-missing"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if stuck != "" {
			t.Fatalf("stuck = %q, want empty (namespace not found)", stuck)
		}
		if reason != "" {
			t.Fatalf("reason = %q, want empty", reason)
		}
	})

	t.Run("generic reason when no conditions", func(t *testing.T) {
		ns := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "hive-aaa",
				DeletionTimestamp: &now,
			},
			Status: corev1.NamespaceStatus{
				Phase: corev1.NamespaceTerminating,
			},
		}
		client := fake.NewSimpleClientset(ns)
		p := &Provisioner{k8s: client}
		stuck, reason, err := p.namespaceTerminatingReason(ctx, []string{"hive-aaa"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if stuck != "hive-aaa" {
			t.Fatalf("stuck = %q, want hive-aaa", stuck)
		}
		if !strings.Contains(reason, "namespace is terminating") {
			t.Fatalf("reason = %q, want generic message", reason)
		}
	})

	t.Run("already-terminating capability namespace is tracked", func(t *testing.T) {
		// Simulates a capability namespace that was already in Terminating
		// when teardown ran (DeletionTimestamp != nil path in
		// teardownOrphanCapabilityNamespaces). The namespace still needs to
		// be waited for by finalize.
		ns := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "hive-aaa-sandbox",
				DeletionTimestamp: &now,
				Labels:            map[string]string{instanceIDLabel: "aaa", "agenthive.io/capability": "k8s-sandbox"},
			},
			Status: corev1.NamespaceStatus{
				Phase: corev1.NamespaceTerminating,
				Conditions: []corev1.NamespaceCondition{
					{
						Type:    "NamespaceFinalizersRemaining",
						Status:  corev1.ConditionTrue,
						Reason:  "NamespaceFinalizersRemaining",
						Message: "Some content in the namespace has finalizers remaining: example.com/hold in 1 resource configmaps",
					},
				},
			},
		}
		client := fake.NewSimpleClientset(ns)
		p := &Provisioner{k8s: client}
		stuck, reason, err := p.namespaceTerminatingReason(ctx, []string{"hive-aaa-sandbox"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if stuck != "hive-aaa-sandbox" {
			t.Fatalf("stuck = %q, want hive-aaa-sandbox", stuck)
		}
		if !strings.Contains(reason, "example.com/hold") {
			t.Fatalf("reason = %q, want to contain example.com/hold", reason)
		}
	})
}

func TestTeardownCapabilityNamespacesReturnsDeleted(t *testing.T) {
	ctx := context.Background()

	sandboxNS := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:   "hive-aaaaaaaa-sandbox",
			Labels: map[string]string{instanceIDLabel: "aaaaaaaa", "agenthive.io/capability": "k8s-sandbox"},
		},
		Status: corev1.NamespaceStatus{Phase: corev1.NamespaceActive},
	}
	client := fake.NewSimpleClientset(sandboxNS)

	store := NewStore(client, newFakeDynamic(), storeTestNS)
	settings := NewAgentSettingsStore(client, storeTestNS)
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	settings.SetK8sSandboxSettings(ctx, K8sSandboxSettings{AutoDeleteNamespace: true})
	p := &Provisioner{k8s: client, store: store, agentSettings: settings, cfg: DefaultConfig()}

	spec := StoredSpec{
		ID:                "aaaaaaaa",
		Namespace:         "hive-aaaaaaaa",
		K8sSandboxEnabled: true,
	}

	deleted, err := p.teardownCapabilityNamespaces(ctx, spec)
	if err != nil {
		t.Fatalf("teardownCapabilityNamespaces: %v", err)
	}

	found := false
	for _, ns := range deleted {
		if ns == "hive-aaaaaaaa-sandbox" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("deleted namespaces %v should contain hive-aaaaaaaa-sandbox", deleted)
	}
}

func TestTeardownCapabilityNamespacesRetainPolicyNotReturned(t *testing.T) {
	ctx := context.Background()

	sandboxNS := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:   "hive-bbbbbbbb-sandbox",
			Labels: map[string]string{instanceIDLabel: "bbbbbbbb", "agenthive.io/capability": "k8s-sandbox"},
		},
		Status: corev1.NamespaceStatus{Phase: corev1.NamespaceActive},
	}
	client := fake.NewSimpleClientset(sandboxNS)

	store := NewStore(client, newFakeDynamic(), storeTestNS)
	settings := NewAgentSettingsStore(client, storeTestNS)
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	settings.SetK8sSandboxSettings(ctx, K8sSandboxSettings{AutoDeleteNamespace: false, PodSecurityLevel: "restricted"})
	p := &Provisioner{k8s: client, store: store, agentSettings: settings, cfg: DefaultConfig()}
	// extensionRenderer is nil → getSandboxCapability uses the synthetic
	// capability with DeletePolicy: "delete" (not a template).

	spec := StoredSpec{
		ID:                "bbbbbbbb",
		Namespace:         "hive-bbbbbbbb",
		K8sSandboxEnabled: true,
	}

	deleted, err := p.teardownCapabilityNamespaces(ctx, spec)
	if err != nil {
		t.Fatalf("teardownCapabilityNamespaces: %v", err)
	}

	for _, ns := range deleted {
		if ns == "hive-bbbbbbbb-sandbox" {
			t.Fatalf("deleted namespaces %v should NOT contain retained sandbox", deleted)
		}
	}
}

func TestNsConditionReason(t *testing.T) {
	now := metav1.Now()

	t.Run("finalizers remaining", func(t *testing.T) {
		ns := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "hive-aaa",
				DeletionTimestamp: &now,
			},
			Status: corev1.NamespaceStatus{
				Phase: corev1.NamespaceTerminating,
				Conditions: []corev1.NamespaceCondition{
					{
						Type:    "NamespaceFinalizersRemaining",
						Status:  corev1.ConditionTrue,
						Reason:  "NamespaceFinalizersRemaining",
						Message: "Some content in the namespace has finalizers remaining: foo.com/bar in 2 resources deployments",
					},
				},
			},
		}
		reason := nsConditionReason(ns)
		if !strings.Contains(reason, "foo.com/bar") {
			t.Fatalf("reason = %q, want to contain foo.com/bar", reason)
		}
	})

	t.Run("content remaining", func(t *testing.T) {
		ns := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "hive-bbb",
				DeletionTimestamp: &now,
			},
			Status: corev1.NamespaceStatus{
				Phase: corev1.NamespaceTerminating,
				Conditions: []corev1.NamespaceCondition{
					{
						Type:    "NamespaceContentRemaining",
						Status:  corev1.ConditionTrue,
						Reason:  "NamespaceContentRemaining",
						Message: "Some content in the namespace has finalizers remaining: example.com/finalizer",
					},
				},
			},
		}
		reason := nsConditionReason(ns)
		if !strings.Contains(reason, "example.com/finalizer") {
			t.Fatalf("reason = %q, want to contain example.com/finalizer", reason)
		}
	})

	t.Run("no conditions", func(t *testing.T) {
		ns := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "hive-ccc",
				DeletionTimestamp: &now,
			},
			Status: corev1.NamespaceStatus{
				Phase: corev1.NamespaceTerminating,
			},
		}
		reason := nsConditionReason(ns)
		if reason != "namespace is terminating" {
			t.Fatalf("reason = %q, want generic message", reason)
		}
	})

	t.Run("condition with empty message uses reason", func(t *testing.T) {
		ns := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "hive-ddd",
				DeletionTimestamp: &now,
			},
			Status: corev1.NamespaceStatus{
				Phase: corev1.NamespaceTerminating,
				Conditions: []corev1.NamespaceCondition{
					{
						Type:   "NamespaceFinalizersRemaining",
						Status: corev1.ConditionTrue,
						Reason: "NamespaceFinalizersRemaining",
					},
				},
			},
		}
		reason := nsConditionReason(ns)
		if reason != "NamespaceFinalizersRemaining" {
			t.Fatalf("reason = %q, want NamespaceFinalizersRemaining", reason)
		}
	})
}
