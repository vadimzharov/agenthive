package instances

import (
	"context"
	"testing"

	"github.com/vadimzharov/agenthive/internal/egresspolicy"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sfake "k8s.io/client-go/kubernetes/fake"
)

func TestSetSandboxEgressLocked(t *testing.T) {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-test-sandbox"}}
	kube := k8sfake.NewSimpleClientset(ns)
	p := NewProvisioner(kube, nil, nil, nil, nil, nil, nil, nil, ProvisionerConfig{}, nil)

	// Set locked label.
	if err := p.setSandboxEgressLocked(context.Background(), "hive-test-sandbox", true); err != nil {
		t.Fatal(err)
	}
	got, err := kube.CoreV1().Namespaces().Get(context.Background(), "hive-test-sandbox", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Labels[egresspolicy.EgressLockedLabel] != "true" {
		t.Fatalf("expected egress-locked=true, got %q", got.Labels[egresspolicy.EgressLockedLabel])
	}

	// Remove locked label.
	if err := p.setSandboxEgressLocked(context.Background(), "hive-test-sandbox", false); err != nil {
		t.Fatal(err)
	}
	got, err = kube.CoreV1().Namespaces().Get(context.Background(), "hive-test-sandbox", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.Labels[egresspolicy.EgressLockedLabel]; ok {
		t.Fatal("expected egress-locked label to be removed")
	}

	// Missing namespace is not an error.
	if err := p.setSandboxEgressLocked(context.Background(), "hive-missing-sandbox", true); err != nil {
		t.Fatal(err)
	}
}

func TestCleanupSandboxUnmanagedEgress(t *testing.T) {
	// Create a sandbox namespace with several NetworkPolicies.
	sandboxNS := "hive-test-sandbox"
	managed := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: sandboxNS, Name: "managed-policy", Labels: map[string]string{egresspolicy.ManagedLabel: egresspolicy.ManagedValue}},
		Spec: networkingv1.NetworkPolicySpec{
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
			Egress:      []networkingv1.NetworkPolicyEgressRule{{}},
		},
	}
	ingressOnly := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: sandboxNS, Name: "ingress-only"},
		Spec: networkingv1.NetworkPolicySpec{
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
		},
	}
	bothDirections := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: sandboxNS, Name: "both-directions"},
		Spec: networkingv1.NetworkPolicySpec{
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
			Ingress:     []networkingv1.NetworkPolicyIngressRule{{Ports: []networkingv1.NetworkPolicyPort{{Protocol: ptrProtocol(corev1.ProtocolTCP)}}}},
			Egress:      []networkingv1.NetworkPolicyEgressRule{{}},
		},
	}
	egressOnly := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: sandboxNS, Name: "egress-only"},
		Spec: networkingv1.NetworkPolicySpec{
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
			Egress:      []networkingv1.NetworkPolicyEgressRule{{}},
		},
	}

	kube := k8sfake.NewSimpleClientset(managed, ingressOnly, bothDirections, egressOnly)
	p := NewProvisioner(kube, nil, nil, nil, nil, nil, nil, nil, ProvisionerConfig{}, nil)

	if err := p.cleanupSandboxUnmanagedEgress(context.Background(), sandboxNS); err != nil {
		t.Fatal(err)
	}

	// Managed policy: untouched.
	got, err := kube.NetworkingV1().NetworkPolicies(sandboxNS).Get(context.Background(), "managed-policy", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("managed policy missing: %v", err)
	}
	if len(got.Spec.Egress) != 1 {
		t.Error("managed policy egress was modified")
	}

	// Ingress-only: untouched.
	got, err = kube.NetworkingV1().NetworkPolicies(sandboxNS).Get(context.Background(), "ingress-only", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("ingress-only missing: %v", err)
	}
	if len(got.Spec.PolicyTypes) != 1 || got.Spec.PolicyTypes[0] != networkingv1.PolicyTypeIngress {
		t.Error("ingress-only policy was modified")
	}

	// Both-directions: egress stripped, ingress kept.
	got, err = kube.NetworkingV1().NetworkPolicies(sandboxNS).Get(context.Background(), "both-directions", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("both-directions missing: %v", err)
	}
	if len(got.Spec.Egress) != 0 {
		t.Error("both-directions still has egress")
	}
	if len(got.Spec.PolicyTypes) != 1 || got.Spec.PolicyTypes[0] != networkingv1.PolicyTypeIngress {
		t.Errorf("both-directions policyTypes = %v, want [Ingress]", got.Spec.PolicyTypes)
	}
	if len(got.Spec.Ingress) != 1 {
		t.Error("both-directions ingress rules were removed")
	}

	// Egress-only: deleted.
	_, err = kube.NetworkingV1().NetworkPolicies(sandboxNS).Get(context.Background(), "egress-only", metav1.GetOptions{})
	if err == nil {
		t.Error("egress-only policy was not deleted")
	}
}

func TestCleanupSandboxUnmanagedEgressMissingNamespace(t *testing.T) {
	kube := k8sfake.NewSimpleClientset()
	p := NewProvisioner(kube, nil, nil, nil, nil, nil, nil, nil, ProvisionerConfig{}, nil)
	if err := p.cleanupSandboxUnmanagedEgress(context.Background(), "hive-missing-sandbox"); err != nil {
		t.Fatal(err)
	}
}

func TestCleanupSandboxUnmanagedEgressForgedLabels(t *testing.T) {
	// The cleanupSandboxUnmanagedEgress skips policies with the managed label
	// (agenthive.io/egress-policy: "true"). The admission policy prevents
	// agents from adding this label, so in practice only AgentHive's own
	// policies carry it.
	//
	// This test verifies:
	// 1. Policies with the managed label are skipped (survive cleanup).
	// 2. Policies without the managed label and with egress are cleaned up.
	// 3. AgentHive's own managed policies survive.
	sandboxNS := "hive-forged-sandbox"
	// Policy with forged managed label — skipped by cleanup.
	forgedManaged := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: sandboxNS, Name: "forged-managed", Labels: map[string]string{egresspolicy.ManagedLabel: egresspolicy.ManagedValue}},
		Spec: networkingv1.NetworkPolicySpec{
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
			Egress:      []networkingv1.NetworkPolicyEgressRule{{}},
		},
	}
	// Policy without the managed label — cleaned up (egress-only, deleted).
	unmanagedEgress := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: sandboxNS, Name: "unmanaged-egress"},
		Spec: networkingv1.NetworkPolicySpec{
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
			Egress:      []networkingv1.NetworkPolicyEgressRule{{}},
		},
	}
	// AgentHive's own managed policy — must survive.
	agentHiveManaged := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: sandboxNS, Name: "agenthive-managed", Labels: map[string]string{egresspolicy.ManagedLabel: egresspolicy.ManagedValue}},
		Spec: networkingv1.NetworkPolicySpec{
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
			Egress:      []networkingv1.NetworkPolicyEgressRule{{}},
		},
	}

	kube := k8sfake.NewSimpleClientset(forgedManaged, unmanagedEgress, agentHiveManaged)
	p := NewProvisioner(kube, nil, nil, nil, nil, nil, nil, nil, ProvisionerConfig{}, nil)

	if err := p.cleanupSandboxUnmanagedEgress(context.Background(), sandboxNS); err != nil {
		t.Fatal(err)
	}

	// The forged-managed policy survives (has managed label, skipped by cleanup).
	got, err := kube.NetworkingV1().NetworkPolicies(sandboxNS).Get(context.Background(), "forged-managed", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("forged-managed missing: %v", err)
	}
	if len(got.Spec.Egress) != 1 {
		t.Error("forged-managed egress was modified")
	}

	// The unmanaged egress policy does NOT have the managed label, so it IS
	// processed by cleanup. Since it's egress-only, it gets deleted.
	_, err = kube.NetworkingV1().NetworkPolicies(sandboxNS).Get(context.Background(), "unmanaged-egress", metav1.GetOptions{})
	if err == nil {
		t.Error("unmanaged-egress was not deleted (no managed label, egress-only)")
	}

	// AgentHive's managed policy survives.
	got, err = kube.NetworkingV1().NetworkPolicies(sandboxNS).Get(context.Background(), "agenthive-managed", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("agenthive-managed missing: %v", err)
	}
	if len(got.Spec.Egress) != 1 {
		t.Error("agenthive-managed egress was modified")
	}
}

func ptrProtocol(p corev1.Protocol) *corev1.Protocol { return &p }
