package instances

import (
	"context"
	"fmt"
	"log"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// podSecurityFor returns the Pod Security Standard enforcement level and
// the reasons for it, based on the instance's capabilities. Buildkitd runs
// in a separate build namespace (hive-<id>-build) which always enforces
// "privileged" regardless of isolation mode. The agent namespace is never
// raised to "privileged" for buildkit. All capabilities including browser
// now run under "restricted" (non-root, read-only root filesystem, no
// added capabilities). This single function is used by both applyNamespace
// (for the namespace label) and the API response (podSecurityLevel field),
// so the two can never drift.
func podSecurityFor(spec StoredSpec) (level string, reasons []string) {
	return "restricted", nil
}

// ensureNamespace creates the instance's namespace if it doesn't exist yet,
// or patches its labels if it does (so flipping a capability on Update
// actually takes effect -- see podSecurityFor below). Every managed
// namespace gets:
//
//   - managedByLabel/instanceNameLabel, so `kubectl get ns -l ...` gives an
//     honest inventory of everything AgentHive owns, independent of its
//     own ConfigMap-backed store.
//   - Pod Security Standards labels. "restricted" enforcement is always
//     used: agent containers start as non-root (UID 1000), drop ALL
//     capabilities, and require no privileged operations. The browser
//     sidecar also runs under restricted (non-root, read-only root
//     filesystem, no added capabilities). Buildkitd runs in a separate
//     build namespace (hive-<id>-build) which always enforces "privileged";
//     the agent namespace is never raised for buildkit. "audit"/"warn"
//     stay at "restricted" regardless.
func (p *Provisioner) ensureNamespace(ctx context.Context, spec StoredSpec) error {
	return p.applyNamespace(ctx, spec, false)
}

// createNamespace is ensureNamespace for Create: it refuses to adopt a
// namespace that already exists (ErrNamespaceTaken). Create picks a fresh
// random hive-<id>, so an existing one is either an astronomically
// unlikely ID collision or something AgentHive must not take over.
func (p *Provisioner) createNamespace(ctx context.Context, spec StoredSpec) error {
	return p.applyNamespace(ctx, spec, true)
}

// ErrNamespaceTaken: see createNamespace.
var ErrNamespaceTaken = fmt.Errorf("the generated namespace for this instance already exists -- retry the create")

func (p *Provisioner) applyNamespace(ctx context.Context, spec StoredSpec, mustCreate bool) error {
	enforceLevel, _ := podSecurityFor(spec)
	labels := map[string]string{
		managedByLabel:                       managedByValue,
		instanceNameLabel:                    spec.Name,
		instanceIDLabel:                      spec.ID,
		liveLabelsLabel:                      "1",
		"pod-security.kubernetes.io/enforce": enforceLevel,
		"pod-security.kubernetes.io/audit":   "restricted",
		"pod-security.kubernetes.io/warn":    "restricted",
	}
	if (agenthiveAccessCapability{}).Enabled(spec) {
		labels["agenthive.io/agenthive-access"] = "true"
	}
	if (agenthiveDocsCapability{}).Enabled(spec) {
		labels["agenthive.io/agenthive-docs"] = "true"
	}
	if spec.ParentID != "" {
		labels["agenthive.io/parent"] = spec.ParentID
	}

	name := spec.Namespace
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels}}
	_, err := p.k8s.CoreV1().Namespaces().Create(ctx, ns, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		if mustCreate {
			return ErrNamespaceTaken
		}
		existing, getErr := p.k8s.CoreV1().Namespaces().Get(ctx, name, metav1.GetOptions{})
		if getErr != nil {
			return fmt.Errorf("fetching existing namespace: %w", getErr)
		}
		if existing.Labels[instanceIDLabel] != spec.ID {
			// Never relabel (and so adopt) a namespace that isn't this
			// instance's own.
			return fmt.Errorf("namespace %q exists but isn't labeled as instance %q's -- refusing to touch it", name, spec.ID)
		}
		if existing.Labels == nil {
			existing.Labels = map[string]string{}
		}
		for k, v := range labels {
			existing.Labels[k] = v
		}
		if !((agenthiveAccessCapability{}).Enabled(spec)) {
			delete(existing.Labels, "agenthive.io/agenthive-access")
		}
		if !(agenthiveDocsCapability{}).Enabled(spec) {
			delete(existing.Labels, "agenthive.io/agenthive-docs")
		}
		if spec.ParentID == "" {
			delete(existing.Labels, "agenthive.io/parent")
		}
		_, err = p.k8s.CoreV1().Namespaces().Update(ctx, existing, metav1.UpdateOptions{})
	}
	return err
}

// ensureQuota applies a ResourceQuota + LimitRange to the instance's
// namespace, so one runaway instance can't starve the node/cluster it
// shares with every other instance. Sizes are AgentHive-wide defaults
// (ProvisionerConfig), not currently exposed per-instance in the UI --
// deliberately simple for v1; a natural next step is letting an admin
// override these per instance the same way image/storage are overridden.
func (p *Provisioner) ensureQuota(ctx context.Context, spec StoredSpec) error {
	namespace := spec.Namespace
	minimum := resource.MustParse("100Gi")
	storage := minimum.DeepCopy()
	if p.cfg.QuotaStorageRequests != "" {
		configuredFloor := quantity(p.cfg.QuotaStorageRequests)
		if configuredFloor.Cmp(storage) > 0 {
			storage = configuredFloor
		}
	}
	if storage.Cmp(minimum) < 0 {
		storage = minimum
	}
	requested := resource.MustParse("0")
	addPVCSize := func(value string) {
		if value != "" {
			requested.Add(quantity(value))
		}
	}
	if spec.Mode == "task" {
		// Ephemeral workspace uses an emptyDir, not a PVC — don't count
		// it against the namespace storage quota.
		if spec.WorkspaceVolume != "ephemeral" {
			addPVCSize(spec.StorageWorkspaceSize)
		}
	} else {
		addPVCSize(spec.StorageConfigSize)
		addPVCSize(spec.StorageDataSize)
		addPVCSize(spec.StorageWorkspaceSize)
	}
	if spec.RestoredConfigFrom != "" || spec.RestoredConfigFromID != "" {
		// Restore replaces the StatefulSet config claim; the standalone PVC
		// uses the configured config size and still counts once.
		if spec.Mode == "task" {
			addPVCSize(spec.StorageConfigSize)
		}
	}
	requested.Add(resource.MustParse("20Gi"))
	if requested.Cmp(storage) > 0 {
		storage = requested
	}
	quota := &corev1.ResourceQuota{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "opencode-instance-quota",
			Namespace: namespace,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: corev1.ResourceQuotaSpec{
			Hard: corev1.ResourceList{
				corev1.ResourcePods:                   quantity(p.cfg.QuotaMaxPods),
				corev1.ResourceRequestsCPU:            quantity(p.cfg.QuotaCPURequests),
				corev1.ResourceRequestsMemory:         quantity(p.cfg.QuotaMemoryRequests),
				corev1.ResourceLimitsMemory:           quantity(p.cfg.QuotaMemoryLimits),
				corev1.ResourceRequestsStorage:        storage,
				corev1.ResourcePersistentVolumeClaims: quantity(p.cfg.QuotaMaxPVCs),
			},
		},
	}
	if err := upsert(ctx, func() error {
		_, err := p.k8s.CoreV1().ResourceQuotas(namespace).Create(ctx, quota, metav1.CreateOptions{})
		return err
	}, func() error {
		_, err := p.k8s.CoreV1().ResourceQuotas(namespace).Update(ctx, quota, metav1.UpdateOptions{})
		return err
	}); err != nil {
		return fmt.Errorf("applying ResourceQuota: %w", err)
	}

	limitRange := &corev1.LimitRange{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "opencode-instance-limits",
			Namespace: namespace,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: corev1.LimitRangeSpec{
			Limits: []corev1.LimitRangeItem{{
				Type: corev1.LimitTypeContainer,
				DefaultRequest: corev1.ResourceList{
					corev1.ResourceCPU:    quantity(p.cfg.DefaultResourceRequestsCPU),
					corev1.ResourceMemory: quantity(p.cfg.DefaultResourceRequestsMemory),
				},
				Default: corev1.ResourceList{
					corev1.ResourceMemory: quantity(p.cfg.DefaultResourceLimitsMemory),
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
		return fmt.Errorf("applying LimitRange: %w", err)
	}
	return nil
}

// ensureNetworkPolicies is defined in networkpolicy_multiuser.go.
// This comment block is kept here for context: the function delegates
// to ensureNetworkPoliciesOpen (auth.mode=none / exposedPorts=open) or
// ensureNetworkPoliciesRestricted (auth.mode=local/proxy, exposedPorts=restricted).

func ptrIntOrString(v intstr.IntOrString) *intstr.IntOrString { return &v }

// agentServiceAccountName is the ServiceAccount every instance's agent
// container runs as (charts/agenthive-instance/templates/
// agent-serviceaccount.yaml, wired via the StatefulSet's
// serviceAccountName) -- never buildkitd/registry, which stay on this
// namespace's generic "default" SA.
const agentServiceAccountName = "agent-sa"

// ErrSandboxNamespaceExists means this instance's derived sandbox
// namespace (hive-<id>-sandbox) already exists but doesn't belong to this
// instance -- never adopted. The API handler maps this to 409.
var ErrSandboxNamespaceExists = fmt.Errorf("this instance's sandbox namespace already exists and belongs to something else")

// sandboxTerminatingWait bounds how long the controller waits for a
// previous incarnation of the sandbox namespace to finish deleting.
const sandboxTerminatingWait = 2 * time.Minute

// ErrSandboxNamespaceTerminating: the previous sandbox namespace is still
// being deleted after sandboxTerminatingWait. Mapped to 409.
var ErrSandboxNamespaceTerminating = fmt.Errorf("this instance's previous sandbox namespace is still being deleted -- try again in a minute")

// waitForNamespaceNotTerminating returns once name either doesn't exist or
// isn't Terminating, polling up to timeout.
func (p *Provisioner) waitForNamespaceNotTerminating(ctx context.Context, name string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		ns, err := p.k8s.CoreV1().Namespaces().Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("checking namespace: %w", err)
		}
		if ns.Status.Phase != corev1.NamespaceTerminating {
			return nil
		}
		if time.Now().After(deadline) {
			return ErrSandboxNamespaceTerminating
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// MigrateLegacySandboxBindings deletes the legacy agent-sa-admin
// RoleBinding (→ ClusterRole admin) from every AgentHive-labelled
// hive-<id>-sandbox namespace. This is a startup migration: on older
// AgentHive versions the sandbox was bound to the admin ClusterRole,
// which gave the agent far more permissions than the agenthive-sandbox
// ClusterRole it should have. The migration is idempotent and never
// touches a foreign namespace.
func (p *Provisioner) MigrateLegacySandboxBindings(ctx context.Context) {
	instances, err := p.store.List(ctx)
	if err != nil {
		log.Printf("legacy sandbox bindings migration: listing instances: %v", err)
		return
	}
	for _, spec := range skipRestored(instances) {
		if !spec.K8sSandboxEnabled {
			continue
		}
		sandboxNS := spec.sandboxNamespace()
		ns, err := p.k8s.CoreV1().Namespaces().Get(ctx, sandboxNS, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			log.Printf("legacy sandbox bindings migration: instance %q: getting namespace %s: %v", spec.Name, sandboxNS, err)
			continue
		}
		if ns.Labels[managedByLabel] != managedByValue {
			continue
		}
		if err := p.k8s.RbacV1().RoleBindings(sandboxNS).Delete(ctx, "agent-sa-admin", metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			log.Printf("legacy sandbox bindings migration: instance %q: deleting old admin binding: %v", spec.Name, err)
		} else if apierrors.IsNotFound(err) {
			continue
		}
		log.Printf("legacy sandbox bindings migration: instance %q: deleted agent-sa-admin from %s", spec.Name, sandboxNS)
	}
}

// buildNamespacePSA returns the PSA enforcement level for the build
// namespace given the current isolation setting. Plan v2: always
// "privileged" (rootless needs seccomp/AppArmor Unconfined which
// baseline forbids).
func buildNamespacePSA(isolation string) string {
	return "privileged"
}

// ensureBuildNamespace creates the hive-<id>-build namespace with PSA
// labels, a ResourceQuota, and a LimitRange. The namespace holds only
// buildkitd, isolated from the agent namespace.
func (p *Provisioner) ensureBuildNamespace(ctx context.Context, spec StoredSpec, isolation string) error {
	buildNS := spec.buildNamespace()
	if err := p.waitForNamespaceNotTerminating(ctx, buildNS, sandboxTerminatingWait); err != nil {
		return err
	}

	psaEnforce := buildNamespacePSA(isolation)
	labels := map[string]string{
		managedByLabel:                       managedByValue,
		instanceNameLabel:                    spec.Name,
		instanceIDLabel:                      spec.ID,
		"pod-security.kubernetes.io/enforce": psaEnforce,
		"pod-security.kubernetes.io/audit":   "restricted",
		"pod-security.kubernetes.io/warn":    "restricted",
	}
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: buildNS, Labels: labels}}
	if err := upsert(ctx, func() error {
		_, err := p.k8s.CoreV1().Namespaces().Create(ctx, ns, metav1.CreateOptions{})
		return err
	}, func() error {
		existing, err := p.k8s.CoreV1().Namespaces().Get(ctx, buildNS, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if existing.Labels[instanceIDLabel] != spec.ID {
			return fmt.Errorf("build namespace %q exists but isn't labeled as instance %q's", buildNS, spec.ID)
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
		return fmt.Errorf("creating build namespace: %w", err)
	}

	// ResourceQuota for the build namespace — same generous defaults as
	// the sandbox namespace.
	rq := &corev1.ResourceQuota{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "buildkit-quota",
			Namespace: buildNS,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: corev1.ResourceQuotaSpec{
			Hard: corev1.ResourceList{
				corev1.ResourcePods:                   quantity("10"),
				corev1.ResourceRequestsCPU:            quantity("4"),
				corev1.ResourceRequestsMemory:         quantity("8Gi"),
				corev1.ResourceLimitsMemory:           quantity("16Gi"),
				corev1.ResourceRequestsStorage:        quantity("50Gi"),
				corev1.ResourcePersistentVolumeClaims: quantity("10"),
			},
		},
	}
	if err := upsert(ctx, func() error {
		_, err := p.k8s.CoreV1().ResourceQuotas(buildNS).Create(ctx, rq, metav1.CreateOptions{})
		return err
	}, func() error {
		_, err := p.k8s.CoreV1().ResourceQuotas(buildNS).Update(ctx, rq, metav1.UpdateOptions{})
		return err
	}); err != nil {
		return fmt.Errorf("applying build ResourceQuota: %w", err)
	}

	// LimitRange with defaults so buildkitd pod can omit resources.
	limitRange := &corev1.LimitRange{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "buildkit-limits",
			Namespace: buildNS,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: corev1.LimitRangeSpec{
			Limits: []corev1.LimitRangeItem{{
				Type: corev1.LimitTypeContainer,
				DefaultRequest: corev1.ResourceList{
					corev1.ResourceCPU:    quantity(p.cfg.DefaultResourceRequestsCPU),
					corev1.ResourceMemory: quantity(p.cfg.DefaultResourceRequestsMemory),
				},
				Default: corev1.ResourceList{
					corev1.ResourceMemory: quantity(p.cfg.DefaultResourceLimitsMemory),
				},
			}},
		},
	}
	if err := upsert(ctx, func() error {
		_, err := p.k8s.CoreV1().LimitRanges(buildNS).Create(ctx, limitRange, metav1.CreateOptions{})
		return err
	}, func() error {
		_, err := p.k8s.CoreV1().LimitRanges(buildNS).Update(ctx, limitRange, metav1.UpdateOptions{})
		return err
	}); err != nil {
		return fmt.Errorf("applying build LimitRange: %w", err)
	}

	return nil
}

// teardownBuildNamespace deletes the hive-<id>-build namespace and
// everything in it. Best-effort: NotFound is not an error.
func (p *Provisioner) teardownBuildNamespace(ctx context.Context, buildNamespace string) error {
	if err := p.k8s.CoreV1().Namespaces().Delete(ctx, buildNamespace, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("deleting build namespace: %w", err)
	}
	return nil
}
