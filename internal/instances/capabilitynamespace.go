package instances

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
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
	tmpl, err := template.New("fleet").Option("missingkey=error").Parse(raw)
	if err != nil {
		slog.Debug("resolveFleetTemplate: parse error", "raw", raw, "err", err)
		return ""
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, map[string]interface{}{
		"fleet": fleetValues,
	}); err != nil {
		slog.Debug("resolveFleetTemplate: execute error", "raw", raw, "err", err)
		return ""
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
	}
	if !validPodSecurityLevel(psaEnforce) {
		fallback := "restricted"
		if cap.Name == "k8s-sandbox" && validPodSecurityLevel(quota.PodSecurityLevel) {
			fallback = quota.PodSecurityLevel
		}
		slog.Info("invalid capability pod security level; using fallback", "capability", cap.Name, "level", psaEnforce, "fallback", fallback)
		psaEnforce = fallback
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
		var err error
		quotaHard, err = quotaToResourceList(mergeQuota(cap.Spec.Namespace.Quota, defaults, fleetValues))
		if err != nil {
			return fmt.Errorf("capability %s: %w", cap.Name, err)
		}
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
		resolved := resolveFleetTemplate(v, fleetValues)
		if resolved == "" {
			continue
		}
		out[canonical] = resolved
	}
	return out
}

// quotaToResourceList converts a merged quota map to a corev1.ResourceList.
func quotaToResourceList(quota map[string]string) (corev1.ResourceList, error) {
	rl := make(corev1.ResourceList, len(quota))
	for k, v := range quota {
		if v == "" {
			continue
		}
		qty, err := resource.ParseQuantity(v)
		if err != nil {
			return nil, fmt.Errorf("namespace.quota[%s]: %w", k, err)
		}
		rl[corev1.ResourceName(k)] = qty
	}
	return rl, nil
}
