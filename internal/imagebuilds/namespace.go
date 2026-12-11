package imagebuilds

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const BuildNamespace = "agenthive-builds"

const buildManagedLabel = "app.kubernetes.io/managed-by"

// EnsureBuildNamespace idempotently creates the isolated namespace and its
// per-build resource ceilings. Only namespaces carrying our ownership label
// are adopted or updated.
func EnsureBuildNamespace(ctx context.Context, client kubernetes.Interface) error {
	labels := map[string]string{
		buildManagedLabel:                    "agenthive",
		"pod-security.kubernetes.io/enforce": "privileged",
		"pod-security.kubernetes.io/audit":   "privileged",
		"pod-security.kubernetes.io/warn":    "privileged",
	}
	namespaces := client.CoreV1().Namespaces()
	ns, err := namespaces.Get(ctx, BuildNamespace, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = namespaces.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: BuildNamespace, Labels: labels}}, metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			return EnsureBuildNamespace(ctx, client)
		}
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else {
		if ns.Labels[buildManagedLabel] != "agenthive" {
			return fmt.Errorf("namespace %q exists but is not managed by AgentHive", BuildNamespace)
		}
		for key, value := range labels {
			ns.Labels[key] = value
		}
		if _, err := namespaces.Update(ctx, ns, metav1.UpdateOptions{}); err != nil {
			return err
		}
	}
	if err := ensureBuildQuota(ctx, client); err != nil {
		return err
	}
	if err := ensureBuildLimitRange(ctx, client); err != nil {
		return err
	}
	if err := ensureBuildSubIDConfig(ctx, client); err != nil {
		return err
	}
	return ensureBuildNetworkPolicy(ctx, client)
}

func ensureBuildSubIDConfig(ctx context.Context, client kubernetes.Interface) error {
	config := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: BuildSubIDConfigMap, Namespace: BuildNamespace}, Data: map[string]string{"subuid": "user:1:999\nuser:1001:64535\n", "subgid": "user:1:999\nuser:1001:64535\n"}}
	configs := client.CoreV1().ConfigMaps(BuildNamespace)
	old, err := configs.Get(ctx, config.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = configs.Create(ctx, config, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	old.Data = config.Data
	_, err = configs.Update(ctx, old, metav1.UpdateOptions{})
	return err
}

func ensureBuildQuota(ctx context.Context, client kubernetes.Interface) error {
	quota := &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-builds", Namespace: BuildNamespace}, Spec: corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{
		corev1.ResourceRequestsCPU: resource.MustParse("500m"), corev1.ResourceRequestsMemory: resource.MustParse("1Gi"), corev1.ResourceRequestsStorage: resource.MustParse("5Gi"), corev1.ResourceRequestsEphemeralStorage: resource.MustParse("5Gi"),
		corev1.ResourceLimitsCPU: resource.MustParse("2"), corev1.ResourceLimitsMemory: resource.MustParse("4Gi"), corev1.ResourceLimitsEphemeralStorage: resource.MustParse("20Gi"),
		corev1.ResourceName("count/jobs.batch"): resource.MustParse("50"),
	}}}
	quotas := client.CoreV1().ResourceQuotas(BuildNamespace)
	old, err := quotas.Get(ctx, quota.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = quotas.Create(ctx, quota, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	old.Spec = quota.Spec
	_, err = quotas.Update(ctx, old, metav1.UpdateOptions{})
	return err
}

func ensureBuildNetworkPolicy(ctx context.Context, client kubernetes.Interface) error {
	policy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "default-deny-ingress", Namespace: BuildNamespace}, Spec: networkingv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{}, PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}}}
	policies := client.NetworkingV1().NetworkPolicies(BuildNamespace)
	old, err := policies.Get(ctx, policy.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = policies.Create(ctx, policy, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	old.Spec = policy.Spec
	_, err = policies.Update(ctx, old, metav1.UpdateOptions{})
	return err
}

func ensureBuildLimitRange(ctx context.Context, client kubernetes.Interface) error {
	min := corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m"), corev1.ResourceMemory: resource.MustParse("1Gi"), corev1.ResourceEphemeralStorage: resource.MustParse("5Gi")}
	max := corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2"), corev1.ResourceMemory: resource.MustParse("4Gi"), corev1.ResourceEphemeralStorage: resource.MustParse("20Gi")}
	limitRange := &corev1.LimitRange{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-builds", Namespace: BuildNamespace}, Spec: corev1.LimitRangeSpec{Limits: []corev1.LimitRangeItem{{Type: corev1.LimitTypeContainer, Min: min, Max: max, DefaultRequest: min, Default: max}}}}
	ranges := client.CoreV1().LimitRanges(BuildNamespace)
	old, err := ranges.Get(ctx, limitRange.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = ranges.Create(ctx, limitRange, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	old.Spec = limitRange.Spec
	_, err = ranges.Update(ctx, old, metav1.UpdateOptions{})
	return err
}
