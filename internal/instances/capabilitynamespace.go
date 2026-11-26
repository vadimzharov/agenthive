package instances

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"
	"text/template"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ErrCapabilityNamespaceExists means the capability namespace already
// exists but belongs to another instance.
var ErrCapabilityNamespaceExists = fmt.Errorf("capability namespace already exists and belongs to another instance")

// ErrCapabilityNamespaceTerminating means the previous capability
// namespace is still being deleted.
var ErrCapabilityNamespaceTerminating = fmt.Errorf("previous capability namespace is still being deleted -- try again in a minute")

// capabilityNamespaceName returns the namespace name for a capability:
// hive-<id>-<shortName>.
func capabilityNamespaceName(instanceNS, shortName string) string {
	return instanceNS + "-" + shortName
}

// resolveFleetTemplate resolves a Go template string against fleet values.
// Handles simple "{{ .fleet.key }}" patterns. Returns the raw string if
// the template doesn't use .fleet.* references.
func resolveFleetTemplate(raw string, fleetValues map[string]interface{}) string {
	if fleetValues == nil {
		return raw
	}
	tmpl, err := template.New("fleet").Parse(raw)
	if err != nil {
		return raw
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, map[string]interface{}{
		"fleet": fleetValues,
	}); err != nil {
		return raw
	}
	return buf.String()
}

// ensureCapabilityNamespace creates or updates the capability namespace
// with PSA labels, labels, ResourceQuota, LimitRange, and a default-deny
// NetworkPolicy. This is the generic replacement for the bespoke logic in
// ensureK8sSandbox and ensureBuildNamespace.
func (p *Provisioner) ensureCapabilityNamespace(ctx context.Context, spec StoredSpec, cap *v1alpha1.AgentCapability, shortName, namespace string, quota K8sSandboxSettings, fleetValues map[string]interface{}, requireAbsent bool, lrDefaults CapabilityNamespaceDefaults) error {
	// Wait for a previous incarnation to finish terminating.
	if err := p.waitForNamespaceNotTerminating(ctx, namespace, sandboxTerminatingWait); err != nil {
		return err
	}

	// Ownership check.
	if requireAbsent {
		if err := p.checkCapabilityNamespaceFree(ctx, spec.ID, namespace); err != nil {
			return err
		}
	}

	// PSA level from the definition, defaulting to restricted.
	// Resolves fleet templates like "{{ .fleet.podSecurity }}".
	psaEnforce := "restricted"
	if cap.Spec.Namespace != nil && cap.Spec.Namespace.PodSecurity != "" {
		psaEnforce = resolveFleetTemplate(cap.Spec.Namespace.PodSecurity, fleetValues)
		if psaEnforce == "" {
			psaEnforce = "restricted"
		}
	}

	labels := map[string]string{
		managedByLabel:                       managedByValue,
		instanceNameLabel:                    spec.Name,
		instanceIDLabel:                      spec.ID,
		"agenthive.io/capability":            cap.Name,
		"pod-security.kubernetes.io/enforce": psaEnforce,
		"pod-security.kubernetes.io/audit":   "restricted",
		"pod-security.kubernetes.io/warn":    "restricted",
	}

	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace, Labels: labels}}
	if err := upsert(ctx, func() error {
		_, err := p.k8s.CoreV1().Namespaces().Create(ctx, ns, metav1.CreateOptions{})
		return err
	}, func() error {
		existing, err := p.k8s.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if existing.Labels[instanceIDLabel] != spec.ID {
			return ErrCapabilityNamespaceExists
		}
		if existing.Labels == nil {
			existing.Labels = map[string]string{}
		}
		for k, v := range labels {
			existing.Labels[k] = v
		}
		_, err = p.k8s.CoreV1().Namespaces().Update(ctx, existing, metav1.UpdateOptions{})
		return err
	}); err != nil {
		return fmt.Errorf("creating capability namespace %s: %w", namespace, err)
	}

	quotaHard := corev1.ResourceList{
		corev1.ResourcePods:                   quantity(quota.QuotaMaxPods),
		corev1.ResourceRequestsCPU:            quantity(quota.QuotaCPURequests),
		corev1.ResourceRequestsMemory:         quantity(quota.QuotaMemoryRequests),
		corev1.ResourceLimitsMemory:           quantity(quota.QuotaMemoryLimits),
		corev1.ResourceRequestsStorage:        quantity(quota.QuotaStorageRequests),
		corev1.ResourcePersistentVolumeClaims: quantity(quota.QuotaMaxPVCs),
	}
	if cap.Name != "k8s-sandbox" && cap.Spec.Namespace != nil && len(cap.Spec.Namespace.Quota) > 0 {
		defaults := CapabilityNamespaceDefaults{
			QuotaMaxPods:         quota.QuotaMaxPods,
			QuotaCPURequests:     quota.QuotaCPURequests,
			QuotaMemoryRequests:  quota.QuotaMemoryRequests,
			QuotaMemoryLimits:    quota.QuotaMemoryLimits,
			QuotaStorageRequests: quota.QuotaStorageRequests,
			QuotaMaxPVCs:         quota.QuotaMaxPVCs,
		}
		quotaHard = quotaToResourceList(mergeQuota(cap.Spec.Namespace.Quota, defaults, fleetValues))
	}
	// ResourceQuota from definition or defaults.
	// Name is agent-<shortName>-quota so the sandbox's quota is
	// agent-sandbox-quota, matching today's ensureK8sSandbox names
	// and allowing existing agents to update in place.
	rq := &corev1.ResourceQuota{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "agent-" + shortName + "-quota",
			Namespace: namespace,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: corev1.ResourceQuotaSpec{
			Hard: quotaHard,
		},
	}
	if err := upsert(ctx, func() error {
		_, err := p.k8s.CoreV1().ResourceQuotas(namespace).Create(ctx, rq, metav1.CreateOptions{})
		return err
	}, func() error {
		_, err := p.k8s.CoreV1().ResourceQuotas(namespace).Update(ctx, rq, metav1.UpdateOptions{})
		return err
	}); err != nil {
		return fmt.Errorf("applying capability ResourceQuota %s: %w", namespace, err)
	}

	// LimitRange with defaults.
	limitRange := &corev1.LimitRange{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "agent-" + shortName + "-limits",
			Namespace: namespace,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: corev1.LimitRangeSpec{
			Limits: []corev1.LimitRangeItem{{
				Type: corev1.LimitTypeContainer,
				DefaultRequest: corev1.ResourceList{
					corev1.ResourceCPU:    quantity(lrDefaults.DefaultRequestCPU),
					corev1.ResourceMemory: quantity(lrDefaults.DefaultRequestMemory),
				},
				Default: corev1.ResourceList{
					corev1.ResourceMemory: quantity(lrDefaults.DefaultLimitMemory),
				},
			}},
		},
	}
	if err := upsert(ctx, func() error {
		_, err := p.k8s.CoreV1().LimitRanges(namespace).Create(ctx, limitRange, metav1.CreateOptions{})
		return err
	}, func() error {
		_, err := p.k8s.CoreV1().LimitRanges(namespace).Update(ctx, limitRange, metav1.UpdateOptions{})
		return err
	}); err != nil {
		return fmt.Errorf("applying capability LimitRange %s: %w", namespace, err)
	}

	// Default-deny ingress NetworkPolicy.
	denyAll := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "default-deny-ingress",
			Namespace: namespace,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
		},
	}
	if err := upsert(ctx, func() error {
		_, err := p.k8s.NetworkingV1().NetworkPolicies(namespace).Create(ctx, denyAll, metav1.CreateOptions{})
		return err
	}, func() error {
		_, err := p.k8s.NetworkingV1().NetworkPolicies(namespace).Update(ctx, denyAll, metav1.UpdateOptions{})
		return err
	}); err != nil {
		return fmt.Errorf("applying capability default-deny NetworkPolicy %s: %w", namespace, err)
	}

	return nil
}

// checkCapabilityNamespaceFree returns ErrCapabilityNamespaceExists if the
// namespace exists and isn't labeled as this instance's own.
func (p *Provisioner) checkCapabilityNamespaceFree(ctx context.Context, instanceID, namespace string) error {
	ns, err := p.k8s.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("checking for existing capability namespace: %w", err)
	}
	if ns.Labels[instanceIDLabel] != instanceID {
		return ErrCapabilityNamespaceExists
	}
	return nil
}

// teardownCapabilityNamespace removes the capability namespace (delete) or
// just AgentHive's objects (retain). For retain: removes the RoleBinding
// and NetworkPolicies AgentHive added, but keeps the namespace itself.
func (p *Provisioner) teardownCapabilityNamespace(ctx context.Context, namespace string, deletePolicy string) error {
	if deletePolicy == "retain" {
		// Remove AgentHive's RoleBinding and NetworkPolicies.
		if err := p.k8s.RbacV1().RoleBindings(namespace).Delete(ctx, "agent-sa-sandbox", metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("removing capability RoleBinding %s: %w", namespace, err)
		}
		for _, name := range []string{"default-deny-ingress", "allow-same-namespace"} {
			if err := p.deleteAgentHivePolicy(ctx, namespace, name); err != nil {
				return fmt.Errorf("removing capability NetworkPolicy %s: %w", namespace, err)
			}
		}
		return nil
	}
	// delete: remove the namespace.
	if err := p.k8s.CoreV1().Namespaces().Delete(ctx, namespace, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("deleting capability namespace %s: %w", namespace, err)
	}
	return nil
}

// capabilityTerminatingWait bounds how long ensureCapabilityNamespace waits.
var capabilityTerminatingWait = 2 * time.Minute

// quotaShortToCanonical maps the short-form quota keys used in the design
// note to the canonical ResourceQuota resource names.
var quotaShortToCanonical = map[string]string{
	"cpu":     string(corev1.ResourceRequestsCPU),
	"memory":  string(corev1.ResourceRequestsMemory),
	"storage": string(corev1.ResourceRequestsStorage),
	"pvcs":    string(corev1.ResourcePersistentVolumeClaims),
}

// validQuotaKeys is the set of allowed quota resource names (canonical).
var validQuotaKeys = map[string]bool{
	string(corev1.ResourcePods):                   true,
	string(corev1.ResourceRequestsCPU):            true,
	string(corev1.ResourceRequestsMemory):         true,
	string(corev1.ResourceLimitsMemory):           true,
	string(corev1.ResourceRequestsStorage):        true,
	string(corev1.ResourcePersistentVolumeClaims): true,
}

// mergeQuota merges the definition's namespace.quota on top of the defaults.
// The defaults form the base; each key the definition sets overrides that
// resource. Short-form keys (cpu, memory, storage, pvcs) are expanded to
// canonical names before merging. Values may be templated; fleetValues is
// used to resolve them. Returns the merged map.
func mergeQuota(defQuota map[string]string, defaults CapabilityNamespaceDefaults, fleetValues map[string]interface{}) map[string]string {
	out := map[string]string{
		string(corev1.ResourcePods):                   defaults.QuotaMaxPods,
		string(corev1.ResourceRequestsCPU):            defaults.QuotaCPURequests,
		string(corev1.ResourceRequestsMemory):         defaults.QuotaMemoryRequests,
		string(corev1.ResourceLimitsMemory):           defaults.QuotaMemoryLimits,
		string(corev1.ResourceRequestsStorage):        defaults.QuotaStorageRequests,
		string(corev1.ResourcePersistentVolumeClaims): defaults.QuotaMaxPVCs,
	}
	if defQuota == nil {
		return out
	}
	for k, v := range defQuota {
		canonical := quotaShortToCanonical[k]
		if canonical == "" {
			canonical = k
		}
		if !validQuotaKeys[canonical] {
			continue
		}
		out[canonical] = resolveFleetTemplate(v, fleetValues)
	}
	return out
}

// quotaToResourceList converts a merged quota map to a corev1.ResourceList.
func quotaToResourceList(quota map[string]string) corev1.ResourceList {
	rl := make(corev1.ResourceList, len(quota))
	for k, v := range quota {
		if v == "" {
			continue
		}
		qty, err := resource.ParseQuantity(v)
		if err != nil {
			qty = resource.MustParse("0")
		}
		rl[corev1.ResourceName(k)] = qty
	}
	return rl
}

// effectiveQuotaForCapability returns the effective quota map for a capability.
// For k8s-sandbox, returns nil (uses K8sSandboxSettings directly).
// For other extensions, merges definition quota on top of defaults.
func effectiveQuotaForCapability(cap *v1alpha1.AgentCapability, defaults CapabilityNamespaceDefaults, fleetValues map[string]interface{}) map[string]string {
	if cap.Name == "k8s-sandbox" {
		return nil
	}
	if cap.Spec.Namespace == nil || cap.Spec.Namespace.Quota == nil {
		return mergeQuota(nil, defaults, fleetValues)
	}
	return mergeQuota(cap.Spec.Namespace.Quota, defaults, fleetValues)
}

// effectiveLimitRangeDefaults returns the effective LimitRange defaults for a
// capability. Currently always the passed-in defaults (no per-definition
// override for LimitRange yet).
func effectiveLimitRangeDefaults(defaults CapabilityNamespaceDefaults) CapabilityNamespaceDefaults {
	return defaults
}

// quotaMapForHash returns a sorted, deterministic map of the effective quota
// for hashing purposes. Returns nil if the quota equals the defaults (so that
// agents with default settings don't show Update available on upgrade).
func quotaMapForHash(cap *v1alpha1.AgentCapability, defaults, builtinDefaults CapabilityNamespaceDefaults, fleetValues map[string]interface{}) map[string]string {
	if cap.Name == "k8s-sandbox" || cap.Spec.Namespace == nil || cap.Spec.Namespace.Quota == nil {
		return nil
	}
	merged := mergeQuota(cap.Spec.Namespace.Quota, defaults, fleetValues)
	// Compare against builtin defaults to see if anything differs.
	for k, v := range merged {
		if v != builtinDefaults.QuotaMaxPods && k == string(corev1.ResourcePods) {
			return merged
		}
		if v != builtinDefaults.QuotaCPURequests && k == string(corev1.ResourceRequestsCPU) {
			return merged
		}
		if v != builtinDefaults.QuotaMemoryRequests && k == string(corev1.ResourceRequestsMemory) {
			return merged
		}
		if v != builtinDefaults.QuotaMemoryLimits && k == string(corev1.ResourceLimitsMemory) {
			return merged
		}
		if v != builtinDefaults.QuotaStorageRequests && k == string(corev1.ResourceRequestsStorage) {
			return merged
		}
		if v != builtinDefaults.QuotaMaxPVCs && k == string(corev1.ResourcePersistentVolumeClaims) {
			return merged
		}
	}
	return nil
}

// limitRangeMapForHash returns the effective LimitRange defaults for hashing,
// but only when they differ from the builtin defaults.
func limitRangeMapForHash(defaults, builtinDefaults CapabilityNamespaceDefaults) map[string]string {
	if defaults.DefaultRequestCPU == builtinDefaults.DefaultRequestCPU &&
		defaults.DefaultRequestMemory == builtinDefaults.DefaultRequestMemory &&
		defaults.DefaultLimitMemory == builtinDefaults.DefaultLimitMemory {
		return nil
	}
	return map[string]string{
		"defaultRequestCpu":    defaults.DefaultRequestCPU,
		"defaultRequestMemory": defaults.DefaultRequestMemory,
		"defaultLimitMemory":   defaults.DefaultLimitMemory,
	}
}

// validateQuotaKeys validates that all keys in a quota map are known
// ResourceQuota resource names (including short forms), and that values
// parse as Kubernetes quantities. Returns error messages.
func validateQuotaKeys(quota map[string]string) []string {
	if quota == nil {
		return nil
	}
	var errs []string
	keys := make([]string, 0, len(quota))
	for k := range quota {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		canonical := quotaShortToCanonical[k]
		if canonical == "" {
			canonical = k
		}
		if !validQuotaKeys[canonical] {
			errs = append(errs, fmt.Sprintf("namespace.quota: unknown key %q", k))
			continue
		}
		v := quota[k]
		if v == "" {
			continue
		}
		// Try to parse as a quantity; templates like "{{ .fleet.x }}" are
		// allowed (they'll validate at apply time).
		if !strings.Contains(v, "{{") {
			if _, err := resource.ParseQuantity(v); err != nil {
				errs = append(errs, fmt.Sprintf("namespace.quota[%s]: %v", k, err))
			}
		}
	}
	return errs
}
