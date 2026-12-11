package imagebuilds

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestEnsureBuildNamespaceIdempotentlyCreatesIsolationAndLimits(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	for i := 0; i < 2; i++ {
		if err := EnsureBuildNamespace(ctx, client); err != nil {
			t.Fatal(err)
		}
	}
	ns, err := client.CoreV1().Namespaces().Get(ctx, BuildNamespace, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ns.Labels[buildManagedLabel] != "agenthive" || ns.Labels["pod-security.kubernetes.io/enforce"] != "privileged" {
		t.Fatalf("namespace labels = %#v", ns.Labels)
	}
	quota, err := client.CoreV1().ResourceQuotas(BuildNamespace).Get(ctx, "agenthive-builds", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[corev1.ResourceName]string{corev1.ResourceRequestsCPU: "500m", corev1.ResourceRequestsMemory: "1Gi", corev1.ResourceRequestsEphemeralStorage: "5Gi", corev1.ResourceLimitsCPU: "2", corev1.ResourceLimitsMemory: "4Gi", corev1.ResourceLimitsEphemeralStorage: "20Gi"} {
		quantity := quota.Spec.Hard[name]
		if got := quantity.String(); got != want {
			t.Errorf("quota %s = %s, want %s", name, got, want)
		}
	}
	if _, err := client.CoreV1().LimitRanges(BuildNamespace).Get(ctx, "agenthive-builds", metav1.GetOptions{}); err != nil {
		t.Fatal(err)
	}
	policy, err := client.NetworkingV1().NetworkPolicies(BuildNamespace).Get(ctx, "default-deny-ingress", metav1.GetOptions{})
	if err != nil || len(policy.Spec.Ingress) != 0 {
		t.Fatalf("default-deny policy = %#v, err %v", policy, err)
	}
}

func TestEnsureBuildNamespaceRefusesUnmanagedNamespace(t *testing.T) {
	client := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: BuildNamespace}})
	if err := EnsureBuildNamespace(context.Background(), client); err == nil {
		t.Fatal("expected unmanaged namespace to be refused")
	}
}
