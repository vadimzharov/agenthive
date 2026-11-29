package instances

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
	k8syaml "sigs.k8s.io/yaml"
)

func newCapabilityTestProvisioner(t *testing.T, objects ...metav1.Object) (*Provisioner, *k8sfake.Clientset) {
	t.Helper()
	client := k8sfake.NewSimpleClientset()
	for _, o := range objects {
		switch obj := o.(type) {
		case *corev1.Namespace:
			if _, err := client.CoreV1().Namespaces().Create(context.Background(), obj, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
				t.Fatal(err)
			}
		case *rbacv1.RoleBinding:
			if _, err := client.RbacV1().RoleBindings(obj.Namespace).Create(context.Background(), obj, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
		case *networkingv1.NetworkPolicy:
			if _, err := client.NetworkingV1().NetworkPolicies(obj.Namespace).Create(context.Background(), obj, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	store := NewStore(client, newFakeDynamic(), "agenthive")
	settings := NewAgentSettingsStore(client, "agenthive")
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	p := &Provisioner{
		k8s:           client,
		store:         store,
		agentSettings: settings,
		cfg:           DefaultConfig(),
	}
	return p, client
}

func sandboxCapability() *v1alpha1.AgentCapability {
	return &v1alpha1.AgentCapability{
		ObjectMeta: metav1.ObjectMeta{Name: "k8s-sandbox"},
		Spec: v1alpha1.AgentCapabilitySpec{
			ShortName: "sandbox",
			Namespace: &v1alpha1.CapabilityNamespaceSpec{
				PodSecurity:           "restricted",
				ReachAgent:            true,
				IngressFromFleetPeers: true,
			},
			Agent: &v1alpha1.AgentSpec{
				Role: &v1alpha1.RoleSpec{
					ClusterRole: "agenthive-sandbox",
				},
				ServiceAccountToken: true,
				Env: []v1alpha1.EnvEntry{
					{Name: "K8S_SANDBOX_NAMESPACE", Value: "{{ .namespace }}"},
				},
				Access: []v1alpha1.AccessEntry{
					{From: []string{"agent"}},
				},
			},
		},
	}
}

// TestCapabilityNamespaceCreated: ensureCapabilityNamespace creates the
// namespace with PSA labels, ResourceQuota, LimitRange, and default-deny
// NetworkPolicy.
func TestCapabilityNamespaceCreated(t *testing.T) {
	p, client := newCapabilityTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{
		Name:      "test-agent",
		ID:        "aaaaaaaa",
		Namespace: "hive-aaaaaaaa",
	}
	cap := sandboxCapability()
	quota := defaultK8sSandboxSettings

	err := p.ensureCapabilityNamespace(ctx, spec, cap, "sandbox", "hive-aaaaaaaa-sandbox", quota, nil, true, defaultCapabilityNamespaceDefaults)
	if err != nil {
		t.Fatal(err)
	}

	// Check namespace.
	ns, err := client.CoreV1().Namespaces().Get(ctx, "hive-aaaaaaaa-sandbox", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ns.Labels["pod-security.kubernetes.io/enforce"] != "restricted" {
		t.Fatalf("PSA enforce = %q, want restricted", ns.Labels["pod-security.kubernetes.io/enforce"])
	}
	if ns.Labels["pod-security.kubernetes.io/audit"] != "restricted" {
		t.Fatalf("PSA audit = %q, want restricted", ns.Labels["pod-security.kubernetes.io/audit"])
	}
	if ns.Labels["pod-security.kubernetes.io/warn"] != "restricted" {
		t.Fatalf("PSA warn = %q, want restricted", ns.Labels["pod-security.kubernetes.io/warn"])
	}
	if ns.Labels[instanceIDLabel] != "aaaaaaaa" {
		t.Fatalf("instance ID label = %q", ns.Labels[instanceIDLabel])
	}
	if ns.Labels["agenthive.io/capability"] != "k8s-sandbox" {
		t.Fatalf("capability label = %q", ns.Labels["agenthive.io/capability"])
	}

	// Check ResourceQuota.
	rq, err := client.CoreV1().ResourceQuotas("hive-aaaaaaaa-sandbox").Get(ctx, "agent-sandbox-quota", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if rq.Labels[managedByLabel] != managedByValue {
		t.Fatalf("quota label = %q", rq.Labels[managedByLabel])
	}

	// Check LimitRange.
	lr, err := client.CoreV1().LimitRanges("hive-aaaaaaaa-sandbox").Get(ctx, "agent-sandbox-limits", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if lr.Labels[managedByLabel] != managedByValue {
		t.Fatalf("limitRange label = %q", lr.Labels[managedByLabel])
	}

	// Check default-deny NetworkPolicy.
	np, err := client.NetworkingV1().NetworkPolicies("hive-aaaaaaaa-sandbox").Get(ctx, "default-deny-ingress", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if np.Labels[managedByLabel] != managedByValue {
		t.Fatalf("NP label = %q", np.Labels[managedByLabel])
	}
	if len(np.Spec.PolicyTypes) != 1 || np.Spec.PolicyTypes[0] != networkingv1.PolicyTypeIngress {
		t.Fatalf("unexpected policy types: %v", np.Spec.PolicyTypes)
	}
	if len(np.Spec.Ingress) != 0 {
		t.Fatal("default-deny should have no ingress rules")
	}
}

// TestCapabilityNamespaceOwnershipCollision: namespace exists with a
// different instance ID -> ErrCapabilityNamespaceExists.
func TestCapabilityNamespaceOwnershipCollision(t *testing.T) {
	foreignNS := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:   "hive-aaaaaaaa-sandbox",
			Labels: map[string]string{instanceIDLabel: "bbbbbbbb"},
		},
	}
	p, client := newCapabilityTestProvisioner(t, foreignNS)
	ctx := context.Background()
	spec := StoredSpec{
		Name:      "test-agent",
		ID:        "aaaaaaaa",
		Namespace: "hive-aaaaaaaa",
	}
	cap := sandboxCapability()
	quota := defaultK8sSandboxSettings

	// requireAbsent=true -> checkCapabilityNamespaceFree is called.
	err := p.ensureCapabilityNamespace(ctx, spec, cap, "sandbox", "hive-aaaaaaaa-sandbox", quota, nil, true, defaultCapabilityNamespaceDefaults)
	if !errors.Is(err, ErrCapabilityNamespaceExists) {
		t.Fatalf("error = %v, want ErrCapabilityNamespaceExists", err)
	}

	// Namespace should be unchanged.
	ns, err := client.CoreV1().Namespaces().Get(ctx, "hive-aaaaaaaa-sandbox", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ns.Labels[instanceIDLabel] != "bbbbbbbb" {
		t.Fatal("foreign namespace was modified")
	}
}

// TestCapabilityNamespaceOwnLeftover: namespace exists with same instance
// ID (leftover from a previous run) -> updated in place.
func TestCapabilityNamespaceOwnLeftover(t *testing.T) {
	ownNS := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:   "hive-aaaaaaaa-sandbox",
			Labels: map[string]string{instanceIDLabel: "aaaaaaaa"},
		},
	}
	p, client := newCapabilityTestProvisioner(t, ownNS)
	ctx := context.Background()
	spec := StoredSpec{
		Name:      "test-agent",
		ID:        "aaaaaaaa",
		Namespace: "hive-aaaaaaaa",
	}
	cap := sandboxCapability()
	quota := defaultK8sSandboxSettings

	err := p.ensureCapabilityNamespace(ctx, spec, cap, "sandbox", "hive-aaaaaaaa-sandbox", quota, nil, true, defaultCapabilityNamespaceDefaults)
	if err != nil {
		t.Fatal(err)
	}

	ns, err := client.CoreV1().Namespaces().Get(ctx, "hive-aaaaaaaa-sandbox", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ns.Labels["pod-security.kubernetes.io/enforce"] != "restricted" {
		t.Fatal("PSA labels not applied to own leftover namespace")
	}
}

// TestCapabilityNamespaceTeardownDelete: delete policy removes namespace.
func TestCapabilityNamespaceTeardownDelete(t *testing.T) {
	ns := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:   "hive-aaaaaaaa-sandbox",
			Labels: map[string]string{instanceIDLabel: "aaaaaaaa"},
		},
	}
	p, client := newCapabilityTestProvisioner(t, ns)
	ctx := context.Background()

	err := p.teardownCapabilityNamespace(ctx, "hive-aaaaaaaa-sandbox", "delete")
	if err != nil {
		t.Fatal(err)
	}

	_, err = client.CoreV1().Namespaces().Get(ctx, "hive-aaaaaaaa-sandbox", metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Fatal("namespace should be deleted")
	}
}

// TestCapabilityNamespaceTeardownRetain: retain policy keeps namespace
// but removes RoleBinding and NetworkPolicies.
func TestCapabilityNamespaceTeardownRetain(t *testing.T) {
	ns := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:   "hive-aaaaaaaa-sandbox",
			Labels: map[string]string{instanceIDLabel: "aaaaaaaa"},
		},
	}
	rb := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "agent-sa-sandbox",
			Namespace: "hive-aaaaaaaa-sandbox",
		},
	}
	np := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "default-deny-ingress",
			Namespace: "hive-aaaaaaaa-sandbox",
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
	}
	p, client := newCapabilityTestProvisioner(t, ns, rb, np)
	ctx := context.Background()

	err := p.teardownCapabilityNamespace(ctx, "hive-aaaaaaaa-sandbox", "retain")
	if err != nil {
		t.Fatal(err)
	}

	// Namespace should still exist.
	nsOut, err := client.CoreV1().Namespaces().Get(ctx, "hive-aaaaaaaa-sandbox", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if nsOut.Name != "hive-aaaaaaaa-sandbox" {
		t.Fatal("namespace deleted but policy is retain")
	}

	// RoleBinding should be gone.
	_, err = client.RbacV1().RoleBindings("hive-aaaaaaaa-sandbox").Get(ctx, "agent-sa-sandbox", metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Fatal("RoleBinding should be removed on retain")
	}

	// NetworkPolicy should be gone.
	_, err = client.NetworkingV1().NetworkPolicies("hive-aaaaaaaa-sandbox").Get(ctx, "default-deny-ingress", metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Fatal("NetworkPolicy should be removed on retain")
	}
}

// TestResolveAccessPeer tests resolveAccessPeer for each peer type.
func TestResolveAccessPeer(t *testing.T) {
	cap := &v1alpha1.AgentCapability{}

	t.Run("agent peer", func(t *testing.T) {
		peer, err := resolveAccessPeer("agent", "hive-aaaaaaaa", cap)
		if err != nil {
			t.Fatal(err)
		}
		if peer.NamespaceSelector == nil {
			t.Fatal("expected namespace selector")
		}
		if peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "hive-aaaaaaaa" {
			t.Fatalf("unexpected namespace label: %v", peer.NamespaceSelector.MatchLabels)
		}
	})

	t.Run("buildkit peer", func(t *testing.T) {
		peer, err := resolveAccessPeer("buildkit", "hive-aaaaaaaa", cap)
		if err != nil {
			t.Fatal(err)
		}
		if peer.NamespaceSelector == nil {
			t.Fatal("expected namespace selector for buildkit")
		}
		if peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "hive-aaaaaaaa-build" {
			t.Fatalf("unexpected buildkit namespace: %v", peer.NamespaceSelector.MatchLabels)
		}
		// buildkit also has a pod selector.
		if peer.PodSelector == nil {
			t.Fatal("expected pod selector for buildkit")
		}
	})

	t.Run("extension peer", func(t *testing.T) {
		peer, err := resolveAccessPeer("registry", "hive-aaaaaaaa", cap)
		if err != nil {
			t.Fatal(err)
		}
		if peer.NamespaceSelector == nil {
			t.Fatal("expected namespace selector")
		}
		if peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "hive-aaaaaaaa-registry" {
			t.Fatalf("unexpected extension namespace: %v", peer.NamespaceSelector.MatchLabels)
		}
	})
}

// TestEnsureCapabilityAccessPolicies creates the correct NetworkPolicies.
func TestEnsureCapabilityAccessPolicies(t *testing.T) {
	p, client := newCapabilityTestProvisioner(t, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "hive-aaaaaaaa-sandbox"},
	})
	ctx := context.Background()
	cap := sandboxCapability()

	err := p.ensureCapabilityAccessPolicies(ctx, "hive-aaaaaaaa", cap, "hive-aaaaaaaa-sandbox")
	if err != nil {
		t.Fatal(err)
	}

	// Check same-namespace policy.
	np, err := client.NetworkingV1().NetworkPolicies("hive-aaaaaaaa-sandbox").Get(ctx, "allow-same-namespace", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(np.Spec.Ingress) != 1 {
		t.Fatalf("expected 1 ingress rule, got %d", len(np.Spec.Ingress))
	}
	if np.Spec.Ingress[0].From[0].PodSelector == nil {
		t.Fatal("expected pod selector for same-namespace")
	}

	// Check allow-sandbox-from-agent policy.
	np, err = client.NetworkingV1().NetworkPolicies("hive-aaaaaaaa-sandbox").Get(ctx, "allow-sandbox-from-agent", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(np.Spec.Ingress) != 1 {
		t.Fatalf("expected 1 ingress rule, got %d", len(np.Spec.Ingress))
	}
	rule := np.Spec.Ingress[0]
	if len(rule.From) != 1 {
		t.Fatalf("expected 1 from peer, got %d", len(rule.From))
	}
	if rule.From[0].NamespaceSelector == nil {
		t.Fatal("expected namespace selector")
	}
	if rule.From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "hive-aaaaaaaa" {
		t.Fatalf("unexpected agent namespace: %v", rule.From[0].NamespaceSelector.MatchLabels)
	}
	// No port specified (sandbox uses all ports).
	if len(rule.Ports) != 0 {
		t.Fatalf("expected no ports, got %d", len(rule.Ports))
	}
}

// TestEnsureCapabilityAccessPoliciesWithPort creates a policy with a port.
func TestEnsureCapabilityAccessPoliciesWithPort(t *testing.T) {
	cap := &v1alpha1.AgentCapability{
		Spec: v1alpha1.AgentCapabilitySpec{
			ShortName: "registry",
			Agent: &v1alpha1.AgentSpec{
				Access: []v1alpha1.AccessEntry{
					{Port: 5000, From: []string{"agent", "buildkit"}},
				},
			},
		},
	}
	p, client := newCapabilityTestProvisioner(t, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "hive-aaaaaaaa-registry"},
	})
	ctx := context.Background()

	err := p.ensureCapabilityAccessPolicies(ctx, "hive-aaaaaaaa", cap, "hive-aaaaaaaa-registry")
	if err != nil {
		t.Fatal(err)
	}

	// Check agent policy has port.
	np1, err := client.NetworkingV1().NetworkPolicies("hive-aaaaaaaa-registry").Get(ctx, "allow-registry-from-agent", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(np1.Spec.Ingress[0].Ports) != 1 {
		t.Fatal("expected 1 port")
	}
	port := np1.Spec.Ingress[0].Ports[0].Port.IntVal
	if port != 5000 {
		t.Fatalf("port = %d, want 5000", port)
	}

	// Check buildkit policy exists.
	np2, err := client.NetworkingV1().NetworkPolicies("hive-aaaaaaaa-registry").Get(ctx, "allow-registry-from-buildkit", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if np2.Spec.Ingress[0].From[0].PodSelector == nil {
		t.Fatal("buildkit peer should have pod selector")
	}
}

// TestEnsureCapabilityRBAC creates a RoleBinding for the allowed ClusterRole.
func TestEnsureCapabilityRBAC(t *testing.T) {
	spec := StoredSpec{
		Name:      "test-agent",
		ID:        "aaaaaaaa",
		Namespace: "hive-aaaaaaaa",
	}
	p, client := newCapabilityTestProvisioner(t, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "hive-aaaaaaaa-sandbox"},
	})
	ctx := context.Background()
	cap := sandboxCapability()

	err := p.ensureCapabilityRBAC(ctx, spec, cap, "hive-aaaaaaaa-sandbox")
	if err != nil {
		t.Fatal(err)
	}

	rb, err := client.RbacV1().RoleBindings("hive-aaaaaaaa-sandbox").Get(ctx, "agent-sa-sandbox", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if rb.RoleRef.Name != "agenthive-sandbox" {
		t.Fatalf("RoleBinding references %q, want agenthive-sandbox", rb.RoleRef.Name)
	}
	if rb.RoleRef.Kind != "ClusterRole" {
		t.Fatalf("RoleRef.Kind = %q, want ClusterRole", rb.RoleRef.Kind)
	}
	if len(rb.Subjects) != 1 {
		t.Fatalf("expected 1 subject, got %d", len(rb.Subjects))
	}
	if rb.Subjects[0].Name != agentServiceAccountName {
		t.Fatalf("Subject.Name = %q, want agent-sa", rb.Subjects[0].Name)
	}
	if rb.Subjects[0].Namespace != "hive-aaaaaaaa" {
		t.Fatalf("Subject.Namespace = %q, want hive-aaaaaaaa", rb.Subjects[0].Namespace)
	}
}

// TestEnsureCapabilityRBACDisallowedClusterRole rejects unknown ClusterRole.
func TestEnsureCapabilityRBACDisallowedClusterRole(t *testing.T) {
	spec := StoredSpec{
		Name:      "test-agent",
		ID:        "aaaaaaaa",
		Namespace: "hive-aaaaaaaa",
	}
	p, _ := newCapabilityTestProvisioner(t, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "hive-aaaaaaaa-sandbox"},
	})
	ctx := context.Background()
	cap := &v1alpha1.AgentCapability{
		ObjectMeta: metav1.ObjectMeta{Name: "bad-cap"},
		Spec: v1alpha1.AgentCapabilitySpec{
			ShortName: "sandbox",
			Agent: &v1alpha1.AgentSpec{
				Role: &v1alpha1.RoleSpec{
					ClusterRole: "cluster-admin",
				},
			},
		},
	}

	err := p.ensureCapabilityRBAC(ctx, spec, cap, "hive-aaaaaaaa-sandbox")
	if err == nil {
		t.Fatal("expected error for disallowed ClusterRole")
	}
	if !strings.Contains(err.Error(), "not in the allowed list") {
		t.Fatalf("error = %v, want 'not in the allowed list'", err)
	}
}

// TestEnsureCapabilityRBACInlineRules rejects inline rules.
func TestEnsureCapabilityRBACInlineRules(t *testing.T) {
	spec := StoredSpec{
		Name:      "test-agent",
		ID:        "aaaaaaaa",
		Namespace: "hive-aaaaaaaa",
	}
	p, _ := newCapabilityTestProvisioner(t, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "hive-aaaaaaaa-sandbox"},
	})
	ctx := context.Background()
	cap := &v1alpha1.AgentCapability{
		ObjectMeta: metav1.ObjectMeta{Name: "bad-cap"},
		Spec: v1alpha1.AgentCapabilitySpec{
			ShortName: "sandbox",
			Agent: &v1alpha1.AgentSpec{
				Role: &v1alpha1.RoleSpec{
					Rules: []v1alpha1.RoleRuleSpec{
						{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get"}},
					},
				},
			},
		},
	}

	err := p.ensureCapabilityRBAC(ctx, spec, cap, "hive-aaaaaaaa-sandbox")
	if err == nil {
		t.Fatal("expected error for inline rules")
	}
}

// TestEnsureCapabilityRBACNoRole skips when no role is defined.
func TestEnsureCapabilityRBACNoRole(t *testing.T) {
	spec := StoredSpec{
		Name:      "test-agent",
		ID:        "aaaaaaaa",
		Namespace: "hive-aaaaaaaa",
	}
	p, client := newCapabilityTestProvisioner(t, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "hive-aaaaaaaa-sandbox"},
	})
	ctx := context.Background()
	cap := &v1alpha1.AgentCapability{
		ObjectMeta: metav1.ObjectMeta{Name: "k8s-awareness"},
		Spec: v1alpha1.AgentCapabilitySpec{
			ShortName: "sandbox",
			Agent:     &v1alpha1.AgentSpec{},
		},
	}

	err := p.ensureCapabilityRBAC(ctx, spec, cap, "hive-aaaaaaaa-sandbox")
	if err != nil {
		t.Fatal(err)
	}

	// No RoleBinding should be created.
	_, err = client.RbacV1().RoleBindings("hive-aaaaaaaa-sandbox").Get(ctx, "agent-sa-sandbox", metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Fatal("RoleBinding should not exist when no role is defined")
	}
}

// TestTeardownCapabilityRBAC removes the RoleBinding.
func TestTeardownCapabilityRBAC(t *testing.T) {
	ns := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "hive-aaaaaaaa-sandbox"},
	}
	rb := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "agent-sa-sandbox",
			Namespace: "hive-aaaaaaaa-sandbox",
		},
	}
	p, client := newCapabilityTestProvisioner(t, ns, rb)
	ctx := context.Background()

	err := p.teardownCapabilityRBAC(ctx, "hive-aaaaaaaa-sandbox")
	if err != nil {
		t.Fatal(err)
	}

	_, err = client.RbacV1().RoleBindings("hive-aaaaaaaa-sandbox").Get(ctx, "agent-sa-sandbox", metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Fatal("RoleBinding should be deleted")
	}
}

// TestCapabilityNamespaceName verifies the namespace naming convention.
func TestCapabilityNamespaceName(t *testing.T) {
	name := capabilityNamespaceName("hive-aaaaaaaa", "sandbox")
	if name != "hive-aaaaaaaa-sandbox" {
		t.Fatalf("capabilityNamespaceName = %q, want hive-aaaaaaaa-sandbox", name)
	}
}

// TestCheckCapabilityNamespaceFree tests the ownership check.
func TestCheckCapabilityNamespaceFree(t *testing.T) {
	ctx := context.Background()

	t.Run("namespace does not exist", func(t *testing.T) {
		p, _ := newCapabilityTestProvisioner(t)
		err := p.checkCapabilityNamespaceFree(ctx, "aaaaaaaa", "hive-aaaaaaaa-sandbox")
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("namespace belongs to same instance", func(t *testing.T) {
		ns := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name:   "hive-aaaaaaaa-sandbox",
				Labels: map[string]string{instanceIDLabel: "aaaaaaaa"},
			},
		}
		p, _ := newCapabilityTestProvisioner(t, ns)
		err := p.checkCapabilityNamespaceFree(ctx, "aaaaaaaa", "hive-aaaaaaaa-sandbox")
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("namespace belongs to different instance", func(t *testing.T) {
		ns := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name:   "hive-aaaaaaaa-sandbox",
				Labels: map[string]string{instanceIDLabel: "bbbbbbbb"},
			},
		}
		p, _ := newCapabilityTestProvisioner(t, ns)
		err := p.checkCapabilityNamespaceFree(ctx, "aaaaaaaa", "hive-aaaaaaaa-sandbox")
		if !errors.Is(err, ErrCapabilityNamespaceExists) {
			t.Fatalf("error = %v, want ErrCapabilityNamespaceExists", err)
		}
	})
}

// TestAccessPolicyPortZero verifies that a port of 0 means all ports.
func TestAccessPolicyPortZero(t *testing.T) {
	cap := &v1alpha1.AgentCapability{
		Spec: v1alpha1.AgentCapabilitySpec{
			ShortName: "sandbox",
			Agent: &v1alpha1.AgentSpec{
				Access: []v1alpha1.AccessEntry{
					{From: []string{"agent"}}, // no port = all ports
				},
			},
		},
	}
	p, client := newCapabilityTestProvisioner(t, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "hive-aaaaaaaa-sandbox"},
	})
	ctx := context.Background()

	err := p.ensureCapabilityAccessPolicies(ctx, "hive-aaaaaaaa", cap, "hive-aaaaaaaa-sandbox")
	if err != nil {
		t.Fatal(err)
	}

	np, err := client.NetworkingV1().NetworkPolicies("hive-aaaaaaaa-sandbox").Get(ctx, "allow-sandbox-from-agent", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// No ports should mean all ports are allowed.
	if len(np.Spec.Ingress[0].Ports) != 0 {
		t.Fatalf("expected no ports (all ports), got %d", len(np.Spec.Ingress[0].Ports))
	}
}

// TestAccessPolicyWithPort verifies that a non-zero port restricts access.
func TestAccessPolicyWithPort(t *testing.T) {
	cap := &v1alpha1.AgentCapability{
		Spec: v1alpha1.AgentCapabilitySpec{
			ShortName: "registry",
			Agent: &v1alpha1.AgentSpec{
				Access: []v1alpha1.AccessEntry{
					{Port: 5000, From: []string{"agent"}},
				},
			},
		},
	}
	p, client := newCapabilityTestProvisioner(t, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "hive-aaaaaaaa-registry"},
	})
	ctx := context.Background()

	err := p.ensureCapabilityAccessPolicies(ctx, "hive-aaaaaaaa", cap, "hive-aaaaaaaa-registry")
	if err != nil {
		t.Fatal(err)
	}

	np, err := client.NetworkingV1().NetworkPolicies("hive-aaaaaaaa-registry").Get(ctx, "allow-registry-from-agent", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(np.Spec.Ingress[0].Ports) != 1 {
		t.Fatalf("expected 1 port, got %d", len(np.Spec.Ingress[0].Ports))
	}
	if np.Spec.Ingress[0].Ports[0].Port.IntVal != 5000 {
		t.Fatalf("port = %d, want 5000", np.Spec.Ingress[0].Ports[0].Port.IntVal)
	}
}

// TestCleanupCapabilityAccessPolicies removes the access policies.
func TestCleanupCapabilityAccessPolicies(t *testing.T) {
	cap := sandboxCapability()
	ns := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "hive-aaaaaaaa-sandbox"},
	}
	np := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "allow-sandbox-from-agent",
			Namespace: "hive-aaaaaaaa-sandbox",
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
	}
	p, client := newCapabilityTestProvisioner(t, ns, np)
	ctx := context.Background()

	p.cleanupCapabilityAccessPolicies(ctx, "hive-aaaaaaaa-sandbox", cap)

	_, err := client.NetworkingV1().NetworkPolicies("hive-aaaaaaaa-sandbox").Get(ctx, "allow-sandbox-from-agent", metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Fatal("access policy should be removed")
	}
}

// TestEnsureCapabilityReachAgentPolicy is a no-op placeholder.
func TestEnsureCapabilityReachAgentPolicy(t *testing.T) {
	cap := sandboxCapability()
	p, _ := newCapabilityTestProvisioner(t)
	ctx := context.Background()

	err := p.ensureCapabilityReachAgentPolicy(ctx, "hive-aaaaaaaa", cap, "hive-aaaaaaaa-sandbox")
	if err != nil {
		t.Fatal(err)
	}
}

// TestStepCapabilityNamespaces verifies the step name constant.
func TestStepCapabilityNamespaces(t *testing.T) {
	if stepCapabilityNamespaces != "Capability namespaces" {
		t.Fatalf("stepCapabilityNamespaces = %q, want 'Capability namespaces'", stepCapabilityNamespaces)
	}
}

// TestCapabilityNamespacePSABaseline tests that baseline PSA is applied
// when the capability definition specifies it.
func TestCapabilityNamespacePSABaseline(t *testing.T) {
	cap := &v1alpha1.AgentCapability{
		ObjectMeta: metav1.ObjectMeta{Name: "test-cap"},
		Spec: v1alpha1.AgentCapabilitySpec{
			ShortName: "test",
			Namespace: &v1alpha1.CapabilityNamespaceSpec{
				PodSecurity: "baseline",
			},
		},
	}
	p, client := newCapabilityTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{
		Name:      "test-agent",
		ID:        "aaaaaaaa",
		Namespace: "hive-aaaaaaaa",
	}
	quota := defaultK8sSandboxSettings

	err := p.ensureCapabilityNamespace(ctx, spec, cap, "test", "hive-aaaaaaaa-test", quota, nil, true, defaultCapabilityNamespaceDefaults)
	if err != nil {
		t.Fatal(err)
	}

	ns, err := client.CoreV1().Namespaces().Get(ctx, "hive-aaaaaaaa-test", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ns.Labels["pod-security.kubernetes.io/enforce"] != "baseline" {
		t.Fatalf("PSA enforce = %q, want baseline", ns.Labels["pod-security.kubernetes.io/enforce"])
	}
}

// TestSandboxEquivalence: for the same spec, the new generic path produces
// the same namespace labels, quota/limits names and specs, NetworkPolicies
// (after migration), RoleBinding, and env vars as main's ensureK8sSandbox
// did. This is the equivalence test from round A5 point 3.
func TestSandboxEquivalence(t *testing.T) {
	p, client := newCapabilityTestProvisioner(t)
	ctx := context.Background()

	spec := StoredSpec{
		Name:      "test-agent",
		ID:        "aaaaaaaa",
		Namespace: "hive-aaaaaaaa",
	}
	sandboxNS := "hive-aaaaaaaa-sandbox"
	cap := sandboxCapability()
	quota := defaultK8sSandboxSettings

	// Run the new generic path.
	if err := p.ensureCapabilityNamespace(ctx, spec, cap, "sandbox", sandboxNS, quota, nil, true, defaultCapabilityNamespaceDefaults); err != nil {
		t.Fatal(err)
	}
	if err := p.ensureCapabilityAccessPolicies(ctx, spec.Namespace, cap, sandboxNS); err != nil {
		t.Fatal(err)
	}
	if err := p.ensureCapabilityRBAC(ctx, spec, cap, sandboxNS); err != nil {
		t.Fatal(err)
	}

	// --- Namespace labels ---
	ns, err := client.CoreV1().Namespaces().Get(ctx, sandboxNS, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// main's ensureK8sSandbox sets these labels:
	expectedLabels := map[string]string{
		managedByLabel:                       managedByValue,
		instanceNameLabel:                    "test-agent",
		instanceIDLabel:                      "aaaaaaaa",
		"pod-security.kubernetes.io/enforce": "restricted",
		"pod-security.kubernetes.io/audit":   "restricted",
		"pod-security.kubernetes.io/warn":    "restricted",
	}
	// The new path also sets agenthive.io/capability, which main did not.
	// The core labels must match.
	for k, v := range expectedLabels {
		if ns.Labels[k] != v {
			t.Errorf("namespace label %s = %q, want %q", k, ns.Labels[k], v)
		}
	}

	// --- Quota name and spec ---
	rq, err := client.CoreV1().ResourceQuotas(sandboxNS).Get(ctx, "agent-sandbox-quota", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Compare quota hard values (resource.Quantity.Cmp has a pointer receiver,
	// so compare an addressable copy).
	expectedHard := corev1.ResourceList{
		corev1.ResourcePods:                   quantity(quota.QuotaMaxPods),
		corev1.ResourceRequestsCPU:            quantity(quota.QuotaCPURequests),
		corev1.ResourceRequestsMemory:         quantity(quota.QuotaMemoryRequests),
		corev1.ResourceLimitsMemory:           quantity(quota.QuotaMemoryLimits),
		corev1.ResourceRequestsStorage:        quantity(quota.QuotaStorageRequests),
		corev1.ResourcePersistentVolumeClaims: quantity(quota.QuotaMaxPVCs),
	}
	for k, want := range expectedHard {
		got, ok := rq.Spec.Hard[k]
		if !ok {
			t.Errorf("quota missing key %s", string(k))
			continue
		}
		// resource.Quantity.Cmp has a pointer receiver.
		if cmp := got.Cmp(want); cmp != 0 {
			t.Errorf("quota[%s] = %v, want %v", string(k), got, want)
		}
	}

	// --- LimitRange name and spec ---
	lr, err := client.CoreV1().LimitRanges(sandboxNS).Get(ctx, "agent-sandbox-limits", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(lr.Spec.Limits) != 1 || lr.Spec.Limits[0].Type != corev1.LimitTypeContainer {
		t.Errorf("LimitRange spec = %+v, want single container limit", lr.Spec.Limits)
	}

	// --- NetworkPolicies ---
	// main's ensureSandboxNetworkPolicies creates:
	//   default-deny-ingress + allow-sandbox-ingress (agent ns + same ns + fleet peers)
	// The new path creates:
	//   default-deny-ingress + allow-same-namespace + allow-sandbox-from-agent
	//   (+ allow-sandbox-from-fleet-peers if fleet peers configured)
	//   and deletes allow-sandbox-ingress (migration)
	// The effective rules are equivalent:
	//   - default-deny-ingress: same
	//   - allow from agent namespace: allow-sandbox-from-agent (same peer, split from monolithic policy)
	//   - allow same namespace: allow-same-namespace (same peer, split from monolithic policy)
	//   - allow fleet peers: allow-sandbox-from-fleet-peers (same peers, split policy)

	nps, err := client.NetworkingV1().NetworkPolicies(sandboxNS).List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	npNames := make(map[string]bool)
	for _, np := range nps.Items {
		npNames[np.Name] = true
	}
	// Core policies must exist.
	for _, name := range []string{"default-deny-ingress", "allow-same-namespace", "allow-sandbox-from-agent"} {
		if !npNames[name] {
			t.Errorf("missing NetworkPolicy %q; got: %v", name, npNames)
		}
	}
	// The old monolithic policy must NOT exist (migration deletes it).
	if npNames["allow-sandbox-ingress"] {
		t.Error("old allow-sandbox-ingress NetworkPolicy still exists")
	}

	// Verify allow-sandbox-from-agent has the correct peer (agent namespace).
	agentNP, err := client.NetworkingV1().NetworkPolicies(sandboxNS).Get(ctx, "allow-sandbox-from-agent", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(agentNP.Spec.Ingress) != 1 || len(agentNP.Spec.Ingress[0].From) != 1 {
		t.Fatalf("allow-sandbox-from-agent has unexpected structure: %+v", agentNP.Spec.Ingress)
	}
	peer := agentNP.Spec.Ingress[0].From[0]
	if peer.NamespaceSelector == nil {
		t.Fatal("allow-sandbox-from-agent peer has no NamespaceSelector")
	}
	if peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "hive-aaaaaaaa" {
		t.Errorf("allow-sandbox-from-agent peer namespace = %q, want hive-aaaaaaaa", peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"])
	}

	// Verify allow-same-namespace allows same-namespace traffic.
	sameNP, err := client.NetworkingV1().NetworkPolicies(sandboxNS).Get(ctx, "allow-same-namespace", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(sameNP.Spec.Ingress) != 1 || len(sameNP.Spec.Ingress[0].From) != 1 {
		t.Fatalf("allow-same-namespace has unexpected structure: %+v", sameNP.Spec.Ingress)
	}
	samePeer := sameNP.Spec.Ingress[0].From[0]
	if samePeer.PodSelector == nil {
		t.Fatal("allow-same-namespace peer has no PodSelector")
	}

	// --- RoleBinding ---
	rb, err := client.RbacV1().RoleBindings(sandboxNS).Get(ctx, "agent-sa-sandbox", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// main's ensureK8sSandbox creates the same RoleBinding.
	if rb.RoleRef.Kind != "ClusterRole" || rb.RoleRef.Name != "agenthive-sandbox" {
		t.Errorf("RoleBinding roleRef = %+v, want ClusterRole/agenthive-sandbox", rb.RoleRef)
	}
	if len(rb.Subjects) != 1 || rb.Subjects[0].Name != "agent-sa" || rb.Subjects[0].Namespace != "hive-aaaaaaaa" {
		t.Errorf("RoleBinding subjects = %+v, want agent-sa in hive-aaaaaaaa", rb.Subjects)
	}

	// --- K8S_SANDBOX_NAMESPACE env var ---
	// The sandbox capability definition sets env K8S_SANDBOX_NAMESPACE = "{{ .namespace }}".
	// This is verified by the seed definition (internal/capabilityseeds/seeds/k8s-sandbox.yaml)
	// and the extension renderer in buildExtensionAdditions. The env var is added to the
	// agent container by the post-renderer, not by the namespace/RBAC code.
	// We verify the capability definition has the correct env entry.
	if cap.Spec.Agent == nil || len(cap.Spec.Agent.Env) != 1 {
		t.Fatalf("capability Agent env = %+v, want 1 entry", cap.Spec.Agent)
	}
	if cap.Spec.Agent.Env[0].Name != "K8S_SANDBOX_NAMESPACE" {
		t.Errorf("env[0].name = %q, want K8S_SANDBOX_NAMESPACE", cap.Spec.Agent.Env[0].Name)
	}

	// --- Token mount ---
	// The sandbox capability definition sets serviceAccountToken: true.
	// This is verified by the post-renderer tests (postrenderer_test.go)
	// which ensure the token volume is mounted only on the agent container.
	if !cap.Spec.Agent.ServiceAccountToken {
		t.Error("capability Agent.ServiceAccountToken = false, want true")
	}
}

// TestCapabilityNamespaceDefaultsUsedForExtension: extension capability
// namespaces get quota and LimitRange from CapabilityNamespaceDefaults,
// while the sandbox namespace uses K8sSandboxSettings.
func TestCapabilityNamespaceDefaultsUsedForExtension(t *testing.T) {
	p, client := newCapabilityTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{
		Name:      "test-agent",
		ID:        "aaaaaaaa",
		Namespace: "hive-aaaaaaaa",
	}

	// Custom defaults for extension namespaces.
	customDefaults := CapabilityNamespaceDefaults{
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

	// Extension capability (not k8s-sandbox).
	extCap := &v1alpha1.AgentCapability{
		ObjectMeta: metav1.ObjectMeta{Name: "registry"},
		Spec: v1alpha1.AgentCapabilitySpec{
			ShortName: "registry",
			Namespace: &v1alpha1.CapabilityNamespaceSpec{
				PodSecurity: "restricted",
			},
		},
	}

	// Use sandbox quota for extension (it should still apply the passed quota,
	// since the caller converts CapabilityNamespaceDefaults → K8sSandboxSettings).
	extQuota := K8sSandboxSettings{
		QuotaMaxPods:         "20",
		QuotaCPURequests:     "8",
		QuotaMemoryRequests:  "16Gi",
		QuotaMemoryLimits:    "32Gi",
		QuotaStorageRequests: "100Gi",
		QuotaMaxPVCs:         "20",
	}

	err := p.ensureCapabilityNamespace(ctx, spec, extCap, "registry", "hive-aaaaaaaa-registry", extQuota, nil, true, customDefaults)
	if err != nil {
		t.Fatal(err)
	}

	// Check ResourceQuota has the extension defaults.
	rq, err := client.CoreV1().ResourceQuotas("hive-aaaaaaaa-registry").Get(ctx, "agent-registry-quota", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	podsQuota := rq.Spec.Hard[corev1.ResourcePods]
	if podsQuota.String() != "20" {
		t.Errorf("pods quota = %s, want 20", podsQuota.String())
	}

	// Check LimitRange has the custom defaults.
	lr, err := client.CoreV1().LimitRanges("hive-aaaaaaaa-registry").Get(ctx, "agent-registry-limits", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(lr.Spec.Limits) != 1 {
		t.Fatalf("expected 1 limit range item, got %d", len(lr.Spec.Limits))
	}
	item := lr.Spec.Limits[0]
	if item.DefaultRequest.Cpu().String() != "500m" {
		t.Errorf("defaultRequestCpu = %s, want 500m", item.DefaultRequest.Cpu().String())
	}
	if item.DefaultRequest.Memory().String() != "1Gi" {
		t.Errorf("defaultRequestMemory = %s, want 1Gi", item.DefaultRequest.Memory().String())
	}
	if item.Default.Memory().String() != "4Gi" {
		t.Errorf("defaultLimitMemory = %s, want 4Gi", item.Default.Memory().String())
	}

	// Now verify the sandbox namespace still gets sandbox quota.
	sandboxCap := sandboxCapability()
	sandboxQuota := defaultK8sSandboxSettings
	err = p.ensureCapabilityNamespace(ctx, spec, sandboxCap, "sandbox", "hive-aaaaaaaa-sandbox", sandboxQuota, nil, true, customDefaults)
	if err != nil {
		t.Fatal(err)
	}

	rq2, err := client.CoreV1().ResourceQuotas("hive-aaaaaaaa-sandbox").Get(ctx, "agent-sandbox-quota", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Sandbox uses sandbox quota (10 pods), not extension defaults (20).
	sandboxPodsQuota := rq2.Spec.Hard[corev1.ResourcePods]
	if sandboxPodsQuota.String() != "10" {
		t.Errorf("sandbox pods quota = %s, want 10", sandboxPodsQuota.String())
	}
}

// TestApplyCapabilityNamespacesUsesDefaults: applyCapabilityNamespaces
// wires the CapabilityNamespaceDefaults for extension capabilities and
// K8sSandboxSettings for the sandbox, using the real seeded definitions.
func TestApplyCapabilityNamespacesUsesDefaults(t *testing.T) {
	ctx := context.Background()

	// Build controller-runtime fake client with seeded definitions.
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	seeds := capabilityseeds.Seeds()
	objects := make([]client.Object, 0, len(seeds))
	for _, seed := range seeds {
		var cap v1alpha1.AgentCapability
		if err := k8syaml.Unmarshal([]byte(seed.YAML), &cap); err != nil {
			t.Fatalf("unmarshal %s: %v", seed.ID, err)
		}
		// Mark all seeded capabilities as Valid so isCapabilityValid passes.
		cap.Status.Conditions = []metav1.Condition{{
			Type:   "Valid",
			Status: metav1.ConditionTrue,
			Reason: "Valid",
		}}
		objects = append(objects, &cap)
	}
	ctrlClient := ctrlfake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()

	// Build k8s fake client for namespace/quota/limitrange operations.
	k8sClient := k8sfake.NewSimpleClientset()
	settings := NewAgentSettingsStore(k8sClient, "agenthive")
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")

	// Set custom capability namespace defaults.
	customDefaults := CapabilityNamespaceDefaults{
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
	if err := settings.SetCapabilityNamespaceDefaults(ctx, customDefaults); err != nil {
		t.Fatal(err)
	}

	store := NewStore(k8sClient, newFakeDynamic(), "agenthive")
	renderer := NewExtensionRenderer(ctrlClient, "agenthive")
	p := &Provisioner{
		k8s:               k8sClient,
		store:             store,
		agentSettings:     settings,
		cfg:               DefaultConfig(),
		extensionRenderer: renderer,
	}

	spec := StoredSpec{
		Name:              "test-agent",
		ID:                "aaaaaaaa",
		Namespace:         "hive-aaaaaaaa",
		K8sSandboxEnabled: true,
		Capabilities: map[string]json.RawMessage{
			"k8s-sandbox":   json.RawMessage("{}"),
			"k8s-awareness": json.RawMessage("{}"),
		},
	}

	if err := p.applyCapabilityNamespaces(ctx, spec, true); err != nil {
		t.Fatal(err)
	}

	// Verify sandbox namespace got sandbox quota (10 pods).
	rq, err := k8sClient.CoreV1().ResourceQuotas("hive-aaaaaaaa-sandbox").Get(ctx, "agent-sandbox-quota", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	podsQuota := rq.Spec.Hard[corev1.ResourcePods]
	if podsQuota.String() != "10" {
		t.Errorf("sandbox pods quota = %s, want 10", podsQuota.String())
	}

	// Verify sandbox LimitRange uses defaults (250m cpu request).
	lr, err := k8sClient.CoreV1().LimitRanges("hive-aaaaaaaa-sandbox").Get(ctx, "agent-sandbox-limits", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cpuReq := lr.Spec.Limits[0].DefaultRequest.Cpu()
	if cpuReq.String() != "250m" {
		t.Errorf("sandbox LimitRange defaultRequestCpu = %s, want 250m", cpuReq.String())
	}
}

// TestRegistryEquivalence: the registry capability namespace gets the
// correct NetworkPolicies: default-deny, allow-registry-from-agent,
// allow-registry-from-buildkit (TCP 5000), and nothing broader. The
// agent namespace has no allow-registry-from-same-namespace policy.
func TestRegistryEquivalence(t *testing.T) {
	ctx := context.Background()

	// Build controller-runtime fake client with the real registry seed.
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	var regCap v1alpha1.AgentCapability
	for _, seed := range capabilityseeds.Seeds() {
		if seed.ID == "registry" {
			if err := k8syaml.Unmarshal([]byte(seed.YAML), &regCap); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	regCap.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid"}}
	ctrlClient := ctrlfake.NewClientBuilder().WithScheme(scheme).WithObjects(&regCap).Build()

	// Build k8s fake client for namespace/NP operations.
	k8sClient := k8sfake.NewSimpleClientset()
	settings := NewAgentSettingsStore(k8sClient, "agenthive")
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")

	store := NewStore(k8sClient, newFakeDynamic(), "agenthive")
	renderer := NewExtensionRenderer(ctrlClient, "agenthive")
	p := &Provisioner{
		k8s:               k8sClient,
		store:             store,
		agentSettings:     settings,
		cfg:               DefaultConfig(),
		extensionRenderer: renderer,
	}

	spec := StoredSpec{
		Name:      "test-agent",
		ID:        "aaaaaaaa",
		Namespace: "hive-aaaaaaaa",
		Capabilities: map[string]json.RawMessage{
			"registry": json.RawMessage(`{}`),
		},
	}

	if err := p.applyCapabilityNamespaces(ctx, spec, true); err != nil {
		t.Fatal(err)
	}

	regNS := "hive-aaaaaaaa-registry"

	// --- Registry namespace NetworkPolicies ---
	nps, err := k8sClient.NetworkingV1().NetworkPolicies(regNS).List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	npNames := make(map[string]bool)
	for _, np := range nps.Items {
		npNames[np.Name] = true
	}

	// Core policies must exist.
	for _, name := range []string{"default-deny-ingress", "allow-same-namespace", "allow-registry-from-agent", "allow-registry-from-buildkit"} {
		if !npNames[name] {
			t.Errorf("missing NetworkPolicy %q in %s; got: %v", name, regNS, npNames)
		}
	}

	// No allow-registry-from-same-namespace in the agent namespace.
	agentNPs, err := k8sClient.NetworkingV1().NetworkPolicies("hive-aaaaaaaa").List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, np := range agentNPs.Items {
		if np.Name == "allow-registry-from-same-namespace" {
			t.Error("agent namespace must not have allow-registry-from-same-namespace")
		}
	}

	// --- allow-registry-from-agent: agent namespace peer ---
	np, err := k8sClient.NetworkingV1().NetworkPolicies(regNS).Get(ctx, "allow-registry-from-agent", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(np.Spec.Ingress) != 1 || len(np.Spec.Ingress[0].From) != 1 {
		t.Fatalf("allow-registry-from-agent has unexpected structure: %+v", np.Spec.Ingress)
	}
	peer := np.Spec.Ingress[0].From[0]
	if peer.NamespaceSelector == nil {
		t.Fatal("allow-registry-from-agent peer has no NamespaceSelector")
	}
	if peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "hive-aaaaaaaa" {
		t.Errorf("allow-registry-from-agent peer namespace = %q, want hive-aaaaaaaa", peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"])
	}
	// Port 5000.
	if len(np.Spec.Ingress[0].Ports) != 1 {
		t.Fatalf("expected 1 port, got %d", len(np.Spec.Ingress[0].Ports))
	}
	if np.Spec.Ingress[0].Ports[0].Port.IntVal != 5000 {
		t.Errorf("allow-registry-from-agent port = %d, want 5000", np.Spec.Ingress[0].Ports[0].Port.IntVal)
	}

	// --- allow-registry-from-buildkit: build namespace + pod selector ---
	np2, err := k8sClient.NetworkingV1().NetworkPolicies(regNS).Get(ctx, "allow-registry-from-buildkit", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(np2.Spec.Ingress) != 1 || len(np2.Spec.Ingress[0].From) != 1 {
		t.Fatalf("allow-registry-from-buildkit has unexpected structure: %+v", np2.Spec.Ingress)
	}
	peer2 := np2.Spec.Ingress[0].From[0]
	if peer2.NamespaceSelector == nil {
		t.Fatal("allow-registry-from-buildkit peer has no NamespaceSelector")
	}
	if peer2.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "hive-aaaaaaaa-build" {
		t.Errorf("allow-registry-from-buildkit peer namespace = %q, want hive-aaaaaaaa-build", peer2.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"])
	}
	if peer2.PodSelector == nil {
		t.Fatal("allow-registry-from-buildkit peer has no PodSelector")
	}
	if peer2.PodSelector.MatchLabels["app"] != "hive-aaaaaaaa-buildkitd" {
		t.Errorf("allow-registry-from-buildkit peer pod label = %q, want hive-aaaaaaaa-buildkitd", peer2.PodSelector.MatchLabels["app"])
	}
	// Port 5000.
	if len(np2.Spec.Ingress[0].Ports) != 1 || np2.Spec.Ingress[0].Ports[0].Port.IntVal != 5000 {
		t.Errorf("allow-registry-from-buildkit port = %+v, want 5000", np2.Spec.Ingress[0].Ports)
	}

	// --- Second instance's build namespace is NOT a peer ---
	// The buildkit peer is scoped to this instance's build namespace only.
	// Verify by checking that the namespace selector matches hive-aaaaaaaa-build,
	// not hive-bbbbbbbb-build.
	if peer2.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] == "hive-bbbbbbbb-build" {
		t.Error("second instance's build namespace must not be a peer")
	}
}

func TestMergeQuota(t *testing.T) {
	defaults := CapabilityNamespaceDefaults{
		QuotaMaxPods:         "10",
		QuotaCPURequests:     "4",
		QuotaMemoryRequests:  "8Gi",
		QuotaMemoryLimits:    "16Gi",
		QuotaStorageRequests: "20Gi",
		QuotaMaxPVCs:         "5",
	}

	t.Run("defaults only", func(t *testing.T) {
		got := mergeQuota(nil, defaults, nil)
		if got[string(corev1.ResourcePods)] != "10" || got[string(corev1.ResourceRequestsCPU)] != "4" || got[string(corev1.ResourceRequestsMemory)] != "8Gi" || got[string(corev1.ResourceLimitsMemory)] != "16Gi" || got[string(corev1.ResourceRequestsStorage)] != "20Gi" || got[string(corev1.ResourcePersistentVolumeClaims)] != "5" {
			t.Fatalf("unexpected defaults: %#v", got)
		}
	})

	t.Run("short key overrides canonical default", func(t *testing.T) {
		got := mergeQuota(map[string]string{"cpu": "2"}, defaults, nil)
		if got[string(corev1.ResourceRequestsCPU)] != "2" {
			t.Fatalf("requests.cpu = %q, want 2", got[string(corev1.ResourceRequestsCPU)])
		}
	})

	t.Run("canonical key overrides default", func(t *testing.T) {
		got := mergeQuota(map[string]string{"limits.memory": "4Gi"}, defaults, nil)
		if got[string(corev1.ResourceLimitsMemory)] != "4Gi" {
			t.Fatalf("limits.memory = %q, want 4Gi", got[string(corev1.ResourceLimitsMemory)])
		}
	})

	t.Run("fleet template resolves", func(t *testing.T) {
		got := mergeQuota(map[string]string{"cpu": "{{ .fleet.cpu }}"}, defaults, map[string]interface{}{"cpu": "6"})
		if got[string(corev1.ResourceRequestsCPU)] != "6" {
			t.Fatalf("requests.cpu = %q, want 6", got[string(corev1.ResourceRequestsCPU)])
		}
	})
}

func TestQuotaToResourceListInvalidQuantity(t *testing.T) {
	_, err := quotaToResourceList(map[string]string{"requests.cpu": "lots"})
	if err == nil || !strings.Contains(err.Error(), "namespace.quota[requests.cpu]") {
		t.Fatalf("error = %v, want invalid quantity error naming requests.cpu", err)
	}
}

func TestNamespaceHashForCapability(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	var regCap v1alpha1.AgentCapability
	for _, seed := range capabilityseeds.Seeds() {
		if seed.ID == "registry" {
			if err := k8syaml.Unmarshal([]byte(seed.YAML), &regCap); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	regCap.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid"}}
	ctrlClient := ctrlfake.NewClientBuilder().WithScheme(scheme).WithObjects(&regCap).Build()
	k8sClient := k8sfake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "agenthive"}})
	settings := NewAgentSettingsStore(k8sClient, "agenthive")
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	p := &Provisioner{k8s: k8sClient, agentSettings: settings, cfg: DefaultConfig(), extensionRenderer: NewExtensionRenderer(ctrlClient, "agenthive")}

	spec := StoredSpec{
		ID:        "aaaaaaaa",
		Name:      "agent",
		Namespace: "hive-aaaaaaaa",
		AgentType: AgentOpenCode,
		Mode:      "persistent",
		Capabilities: map[string]json.RawMessage{
			"toolbox":  json.RawMessage(`{"delivery":"copy"}`),
			"registry": json.RawMessage(`{}`),
		},
	}

	// Baseline: no custom defaults set — hash should not include nsDefaults.
	hashes := p.computeCapabilityHashes(ctx, spec)
	if hashes["registry"] == "" {
		t.Fatal("registry hash empty")
	}
	baselineHash := hashes["registry"]

	// Set custom defaults different from built-in.
	customDefaults := CapabilityNamespaceDefaults{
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
	if err := settings.SetCapabilityNamespaceDefaults(ctx, customDefaults); err != nil {
		t.Fatal(err)
	}

	// Hash should change when defaults differ from built-in.
	hashes2 := p.computeCapabilityHashes(ctx, spec)
	if hashes2["registry"] == baselineHash {
		t.Error("hash should change when custom defaults are set")
	}

	// A quota change alone flags the registry (its definition sets no quota
	// of its own, so the defaults are its quota).
	quotaOnly := defaultCapabilityNamespaceDefaults
	quotaOnly.QuotaMaxPods = "20"
	if err := settings.SetCapabilityNamespaceDefaults(ctx, quotaOnly); err != nil {
		t.Fatal(err)
	}
	if h := p.computeCapabilityHashes(ctx, spec)["registry"]; h == baselineHash {
		t.Error("hash should change when only the quota defaults change")
	}

	// A LimitRange change alone flags it too.
	lrOnly := defaultCapabilityNamespaceDefaults
	lrOnly.DefaultLimitMemory = "4Gi"
	if err := settings.SetCapabilityNamespaceDefaults(ctx, lrOnly); err != nil {
		t.Fatal(err)
	}
	if h := p.computeCapabilityHashes(ctx, spec)["registry"]; h == baselineHash {
		t.Error("hash should change when only the LimitRange defaults change")
	}

	// Empty strings mean "default": same hash as no setting.
	if err := settings.SetCapabilityNamespaceDefaults(ctx, CapabilityNamespaceDefaults{}); err != nil {
		t.Fatal(err)
	}
	if h := p.computeCapabilityHashes(ctx, spec)["registry"]; h != baselineHash {
		t.Error("empty defaults should hash like no setting")
	}

	// Reset to built-in defaults — hash should return to baseline.
	if err := settings.SetCapabilityNamespaceDefaults(ctx, defaultCapabilityNamespaceDefaults); err != nil {
		t.Fatal(err)
	}
	hashes3 := p.computeCapabilityHashes(ctx, spec)
	if hashes3["registry"] != baselineHash {
		t.Error("hash should return to baseline with built-in defaults")
	}

	// Agent without namespace capability (code-server only) should be unaffected.
	noNS := StoredSpec{
		ID:        "bbbbbbbb",
		Name:      "agent2",
		Namespace: "hive-bbbbbbbb",
		AgentType: AgentOpenCode,
		Mode:      "persistent",
		Capabilities: map[string]json.RawMessage{
			"toolbox": json.RawMessage(`{"delivery":"copy"}`),
		},
	}
	hashesNoNS := p.computeCapabilityHashes(ctx, noNS)
	if len(hashesNoNS) != 0 {
		t.Fatalf("agent without namespace capability should have no hashes: %v", hashesNoNS)
	}
}

// A definition that sets its own quota for every resource isn't affected by
// a quota-default change; a definition that sets only some still is.
func TestNamespaceHashForCapabilityDefinitionQuota(t *testing.T) {
	custom := defaultCapabilityNamespaceDefaults
	custom.QuotaMaxPods = "30"
	full := &v1alpha1.AgentCapability{Spec: v1alpha1.AgentCapabilitySpec{Namespace: &v1alpha1.CapabilityNamespaceSpec{Quota: map[string]string{
		"pods": "5", "cpu": "1", "memory": "1Gi", "limits.memory": "2Gi", "storage": "5Gi", "pvcs": "2",
	}}}}
	if got := namespaceHashForCapability(full, custom, defaultCapabilityNamespaceDefaults, nil); got != nil {
		t.Errorf("a definition setting every quota key should ignore quota defaults, got %v", got)
	}
	partial := &v1alpha1.AgentCapability{Spec: v1alpha1.AgentCapabilitySpec{Namespace: &v1alpha1.CapabilityNamespaceSpec{Quota: map[string]string{"cpu": "1"}}}}
	if got := namespaceHashForCapability(partial, custom, defaultCapabilityNamespaceDefaults, nil); got == nil {
		t.Error("a definition setting only cpu should still follow the pods default")
	}
	if got := namespaceHashForCapability(partial, defaultCapabilityNamespaceDefaults, defaultCapabilityNamespaceDefaults, nil); got != nil {
		t.Errorf("built-in defaults should give nil, got %v", got)
	}
}

// TestCapabilityNamespacePSANoStoredSettings: when the k8s-sandbox has no
// stored pod-security settings and the definition's PodSecurity is a
// fleet template, the namespace should default to "restricted".
func TestCapabilityNamespacePSANoStoredSettings(t *testing.T) {
	cap := &v1alpha1.AgentCapability{
		ObjectMeta: metav1.ObjectMeta{Name: "k8s-sandbox"},
		Spec: v1alpha1.AgentCapabilitySpec{
			ShortName: "sandbox",
			Namespace: &v1alpha1.CapabilityNamespaceSpec{
				PodSecurity: "{{ .fleet.podSecurity }}",
			},
			FleetSettings: []v1alpha1.SettingSpec{
				{Key: "podSecurity", Type: "enum", Default: apiextensionsv1.JSON{Raw: json.RawMessage(`"restricted"`)}},
			},
		},
	}
	p, client := newCapabilityTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{
		Name:      "test-agent",
		ID:        "aaaaaaaa",
		Namespace: "hive-aaaaaaaa",
	}
	quota := defaultK8sSandboxSettings

	err := p.ensureCapabilityNamespace(ctx, spec, cap, "sandbox", "hive-aaaaaaaa-sandbox", quota, nil, true, defaultCapabilityNamespaceDefaults)
	if err != nil {
		t.Fatal(err)
	}

	ns, err := client.CoreV1().Namespaces().Get(ctx, "hive-aaaaaaaa-sandbox", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ns.Labels["pod-security.kubernetes.io/enforce"] != "restricted" {
		t.Fatalf("PSA enforce = %q, want restricted", ns.Labels["pod-security.kubernetes.io/enforce"])
	}
}

// TestCapabilityNamespacePSAWithQuotaNoPodSecurity: when fleet values only
// store a quota key but no pod-security level, the namespace should still
// default to "restricted".
func TestCapabilityNamespacePSAWithQuotaNoPodSecurity(t *testing.T) {
	cap := &v1alpha1.AgentCapability{
		ObjectMeta: metav1.ObjectMeta{Name: "k8s-sandbox"},
		Spec: v1alpha1.AgentCapabilitySpec{
			ShortName: "sandbox",
			Namespace: &v1alpha1.CapabilityNamespaceSpec{
				PodSecurity: "{{ .fleet.podSecurity }}",
			},
			FleetSettings: []v1alpha1.SettingSpec{
				{Key: "podSecurity", Type: "enum", Default: apiextensionsv1.JSON{Raw: json.RawMessage(`"restricted"`)}},
			},
		},
	}
	p, client := newCapabilityTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{
		Name:      "test-agent",
		ID:        "aaaaaaaa",
		Namespace: "hive-aaaaaaaa",
	}
	quota := defaultK8sSandboxSettings
	// Only quota is set in fleet values, no podSecurity key.
	fleetValues := map[string]interface{}{"quota": map[string]interface{}{"cpu": "2"}}

	err := p.ensureCapabilityNamespace(ctx, spec, cap, "sandbox", "hive-aaaaaaaa-sandbox", quota, fleetValues, true, defaultCapabilityNamespaceDefaults)
	if err != nil {
		t.Fatal(err)
	}

	ns, err := client.CoreV1().Namespaces().Get(ctx, "hive-aaaaaaaa-sandbox", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ns.Labels["pod-security.kubernetes.io/enforce"] != "restricted" {
		t.Fatalf("PSA enforce = %q, want restricted", ns.Labels["pod-security.kubernetes.io/enforce"])
	}
}

// TestCapabilityNamespacePSAStoredBaseline: when a stored "baseline" value
// exists under the fleet key, the namespace should use it.
func TestCapabilityNamespacePSAStoredBaseline(t *testing.T) {
	cap := &v1alpha1.AgentCapability{
		ObjectMeta: metav1.ObjectMeta{Name: "k8s-sandbox"},
		Spec: v1alpha1.AgentCapabilitySpec{
			ShortName: "sandbox",
			Namespace: &v1alpha1.CapabilityNamespaceSpec{
				PodSecurity: "{{ .fleet.podSecurity }}",
			},
			FleetSettings: []v1alpha1.SettingSpec{
				{Key: "podSecurity", Type: "enum", Default: apiextensionsv1.JSON{Raw: json.RawMessage(`"restricted"`)}},
			},
		},
	}
	p, client := newCapabilityTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{
		Name:      "test-agent",
		ID:        "aaaaaaaa",
		Namespace: "hive-aaaaaaaa",
	}
	quota := defaultK8sSandboxSettings
	fleetValues := map[string]interface{}{"podSecurity": "baseline"}

	err := p.ensureCapabilityNamespace(ctx, spec, cap, "sandbox", "hive-aaaaaaaa-sandbox", quota, fleetValues, true, defaultCapabilityNamespaceDefaults)
	if err != nil {
		t.Fatal(err)
	}

	ns, err := client.CoreV1().Namespaces().Get(ctx, "hive-aaaaaaaa-sandbox", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ns.Labels["pod-security.kubernetes.io/enforce"] != "baseline" {
		t.Fatalf("PSA enforce = %q, want baseline", ns.Labels["pod-security.kubernetes.io/enforce"])
	}
}

// TestCapabilityNamespacePSAInvalidValue: when the resolved pod security
// level is invalid, it falls back to the K8sSandboxSettings value
// (for k8s-sandbox) or "restricted" (for other capabilities).
func TestCapabilityNamespacePSAInvalidValue(t *testing.T) {
	cap := &v1alpha1.AgentCapability{
		ObjectMeta: metav1.ObjectMeta{Name: "k8s-sandbox"},
		Spec: v1alpha1.AgentCapabilitySpec{
			ShortName: "sandbox",
			Namespace: &v1alpha1.CapabilityNamespaceSpec{
				PodSecurity: "{{ .fleet.podSecurity }}",
			},
			FleetSettings: []v1alpha1.SettingSpec{
				{Key: "podSecurity", Type: "enum", Default: apiextensionsv1.JSON{Raw: json.RawMessage(`"restricted"`)}},
			},
		},
	}
	p, client := newCapabilityTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{
		Name:      "test-agent",
		ID:        "aaaaaaaa",
		Namespace: "hive-aaaaaaaa",
	}
	quota := defaultK8sSandboxSettings
	fleetValues := map[string]interface{}{"podSecurity": "foo"}

	err := p.ensureCapabilityNamespace(ctx, spec, cap, "sandbox", "hive-aaaaaaaa-sandbox", quota, fleetValues, true, defaultCapabilityNamespaceDefaults)
	if err != nil {
		t.Fatal(err)
	}

	ns, err := client.CoreV1().Namespaces().Get(ctx, "hive-aaaaaaaa-sandbox", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ns.Labels["pod-security.kubernetes.io/enforce"] != "restricted" {
		t.Fatalf("PSA enforce = %q, want restricted (fallback from invalid)", ns.Labels["pod-security.kubernetes.io/enforce"])
	}
}

// TestResolveFleetTemplateMissingKey: resolveFleetTemplate with a missing
// key should return "" (not "<no value>").
func TestResolveFleetTemplateMissingKey(t *testing.T) {
	got := resolveFleetTemplate("{{ .fleet.podSecurity }}", map[string]interface{}{"otherKey": "value"})
	if got != "" {
		t.Fatalf("resolveFleetTemplate with missing key = %q, want empty string", got)
	}
}

// TestMergeQuotaTemplatedMissingKey: mergeQuota with a templated value
// whose key is missing in fleetValues should skip the key and keep the
// default.
func TestMergeQuotaTemplatedMissingKey(t *testing.T) {
	defaults := CapabilityNamespaceDefaults{
		QuotaMaxPods:         "10",
		QuotaCPURequests:     "4",
		QuotaMemoryRequests:  "8Gi",
		QuotaMemoryLimits:    "16Gi",
		QuotaStorageRequests: "20Gi",
		QuotaMaxPVCs:         "5",
	}
	got := mergeQuota(map[string]string{"cpu": "{{ .fleet.cpu }}"}, defaults, map[string]interface{}{"otherKey": "value"})
	if got[string(corev1.ResourceRequestsCPU)] != "4" {
		t.Fatalf("requests.cpu = %q, want 4 (default)", got[string(corev1.ResourceRequestsCPU)])
	}
}

// TestCapabilityDeletePolicyResolved: the capabilityDeletePolicy helper
// resolves the template with fleet values before comparing.
func TestCapabilityDeletePolicyResolved(t *testing.T) {
	cap := &v1alpha1.AgentCapability{
		ObjectMeta: metav1.ObjectMeta{Name: "k8s-sandbox"},
		Spec: v1alpha1.AgentCapabilitySpec{
			Namespace: &v1alpha1.CapabilityNamespaceSpec{
				DeletePolicy: "{{ .fleet.deletePolicy }}",
			},
			FleetSettings: []v1alpha1.SettingSpec{
				{
					Key:     "deletePolicy",
					Type:    "enum",
					Default: apiextensionsv1.JSON{Raw: json.RawMessage(`"delete"`)},
				},
			},
		},
	}
	p, _ := newCapabilityTestProvisioner(t)
	ctx := context.Background()

	// No stored fleet value → default from FleetSettings → "delete"
	got := p.capabilityDeletePolicy(ctx, "k8s-sandbox", cap, "retain")
	if got != "delete" {
		t.Fatalf("deletePolicy with no stored value = %q, want delete", got)
	}

	// Stored "retain" → "retain"
	p.agentSettings.SetExtensionFleetSettings(ctx, "k8s-sandbox", map[string]string{"deletePolicy": "retain"})
	got = p.capabilityDeletePolicy(ctx, "k8s-sandbox", cap, "delete")
	if got != "retain" {
		t.Fatalf("deletePolicy with stored retain = %q, want retain", got)
	}
}

// TestSandboxDeletePolicyLegacyAutoDeleteNamespace: when the legacy
// k8sSandbox.autoDeleteNamespace is false, sandboxDeletePolicy returns
// "retain" regardless of the fleet setting.
func TestSandboxDeletePolicyLegacyAutoDeleteNamespace(t *testing.T) {
	cap := &v1alpha1.AgentCapability{
		ObjectMeta: metav1.ObjectMeta{Name: "k8s-sandbox"},
		Spec: v1alpha1.AgentCapabilitySpec{
			Namespace: &v1alpha1.CapabilityNamespaceSpec{
				DeletePolicy: "{{ .fleet.deletePolicy }}",
			},
			FleetSettings: []v1alpha1.SettingSpec{
				{Key: "deletePolicy", Type: "enum", Default: apiextensionsv1.JSON{Raw: json.RawMessage(`"delete"`)}},
			},
		},
	}
	p, _ := newCapabilityTestProvisioner(t)
	ctx := context.Background()

	// Legacy autoDeleteNamespace=false → retain
	p.agentSettings.SetK8sSandboxSettings(ctx, K8sSandboxSettings{AutoDeleteNamespace: false, PodSecurityLevel: "restricted"})
	got := p.sandboxDeletePolicy(ctx, cap)
	if got != "retain" {
		t.Fatalf("sandboxDeletePolicy with legacy autoDeleteNamespace=false = %q, want retain", got)
	}

	// Legacy autoDeleteNamespace=true, stored deletePolicy=retain → retain
	p.agentSettings.SetK8sSandboxSettings(ctx, K8sSandboxSettings{AutoDeleteNamespace: true, PodSecurityLevel: "restricted"})
	p.agentSettings.SetExtensionFleetSettings(ctx, "k8s-sandbox", map[string]string{"deletePolicy": "retain"})
	got = p.sandboxDeletePolicy(ctx, cap)
	if got != "retain" {
		t.Fatalf("sandboxDeletePolicy with stored retain = %q, want retain", got)
	}

	// Both delete → delete
	p.agentSettings.SetK8sSandboxSettings(ctx, K8sSandboxSettings{AutoDeleteNamespace: true, PodSecurityLevel: "restricted"})
	p.agentSettings.SetExtensionFleetSettings(ctx, "k8s-sandbox", map[string]string{"deletePolicy": "delete"})
	got = p.sandboxDeletePolicy(ctx, cap)
	if got != "delete" {
		t.Fatalf("sandboxDeletePolicy with both delete = %q, want delete", got)
	}
}

// TestCapabilityDeletePolicyRawRetain: the raw comparison (without
// template resolution) never matches a template string.
func TestCapabilityDeletePolicyRawRetain(t *testing.T) {
	cap := &v1alpha1.AgentCapability{
		ObjectMeta: metav1.ObjectMeta{Name: "k8s-sandbox"},
		Spec: v1alpha1.AgentCapabilitySpec{
			Namespace: &v1alpha1.CapabilityNamespaceSpec{
				DeletePolicy: "{{ .fleet.deletePolicy }}",
			},
		},
	}
	// Raw comparison (old code path) would never match "retain".
	if cap.Spec.Namespace.DeletePolicy == "retain" {
		t.Fatal("raw template string should not equal retain")
	}
}

// TestCapabilityNamespacePSAWithFleetDefaults: when the capability
// definition has fleet defaults, the namespace path picks them up even
// when no stored fleet settings exist.
func TestCapabilityNamespacePSAWithFleetDefaults(t *testing.T) {
	cap := &v1alpha1.AgentCapability{
		ObjectMeta: metav1.ObjectMeta{Name: "k8s-sandbox"},
		Spec: v1alpha1.AgentCapabilitySpec{
			ShortName: "sandbox",
			Namespace: &v1alpha1.CapabilityNamespaceSpec{
				PodSecurity: "{{ .fleet.podSecurity }}",
			},
			FleetSettings: []v1alpha1.SettingSpec{
				{Key: "podSecurity", Type: "enum", Default: apiextensionsv1.JSON{Raw: json.RawMessage(`"restricted"`)}},
			},
		},
	}
	p, _ := newCapabilityTestProvisioner(t)
	ctx := context.Background()
	// capabilityFleetValues with no stored settings should still return
	// the definition defaults.
	fleet := p.capabilityFleetValues(ctx, "k8s-sandbox", cap)
	ps, ok := fleet["podSecurity"]
	if !ok || ps.(string) != "restricted" {
		t.Fatalf("fleet defaults = %#v, want podSecurity=restricted", fleet)
	}
}

// TestSandboxPSAWithFleetValues: the sandbox path now uses
// capabilityFleetValues which includes definition defaults, so the
// template resolves correctly even with no stored settings.
func TestSandboxPSAWithFleetValues(t *testing.T) {
	cap := &v1alpha1.AgentCapability{
		ObjectMeta: metav1.ObjectMeta{Name: "k8s-sandbox"},
		Spec: v1alpha1.AgentCapabilitySpec{
			ShortName: "sandbox",
			Namespace: &v1alpha1.CapabilityNamespaceSpec{
				PodSecurity: "{{ .fleet.podSecurity }}",
			},
			FleetSettings: []v1alpha1.SettingSpec{
				{Key: "podSecurity", Type: "enum", Default: apiextensionsv1.JSON{Raw: json.RawMessage(`"restricted"`)}},
			},
		},
	}
	p, client := newCapabilityTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{
		Name:      "test-agent",
		ID:        "aaaaaaaa",
		Namespace: "hive-aaaaaaaa",
	}
	quota := defaultK8sSandboxSettings
	// Pass fleet values with defaults from the definition.
	fleetValues := p.capabilityFleetValues(ctx, "k8s-sandbox", cap)

	err := p.ensureCapabilityNamespace(ctx, spec, cap, "sandbox", "hive-aaaaaaaa-sandbox", quota, fleetValues, true, defaultCapabilityNamespaceDefaults)
	if err != nil {
		t.Fatal(err)
	}

	ns, err := client.CoreV1().Namespaces().Get(ctx, "hive-aaaaaaaa-sandbox", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ns.Labels["pod-security.kubernetes.io/enforce"] != "restricted" {
		t.Fatalf("PSA enforce = %q, want restricted", ns.Labels["pod-security.kubernetes.io/enforce"])
	}
}
