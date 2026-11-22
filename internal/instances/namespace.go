package instances

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// ensureNamespace creates the instance's namespace if it doesn't exist yet,
// or patches its labels if it does (so flipping buildkitEnabled on Update
// actually takes effect -- see enforceLevel below). Every managed namespace
// gets:
//
//   - managedByLabel/instanceNameLabel, so `kubectl get ns -l ...` gives an
//     honest inventory of everything AgentHive owns, independent of its
//     own ConfigMap-backed store.
//   - Pod Security Standards labels. "baseline" enforcement is the normal
//     case: this chart's main StatefulSet starts as root (to chown
//     freshly-provisioned PVCs) and adds CHOWN/FOWNER/SETUID/SETGID/
//     DAC_OVERRIDE -- all within baseline's allowed-capabilities list --
//     but it can't run under "restricted" (which requires
//     runAsNonRoot: true at the pod level). When buildkitEnabled is true,
//     enforcement instead goes all the way to "privileged": buildkitd's
//     bundled qemu-binfmt initContainer and the buildkitd container itself
//     need hostPID + privileged containers to do what they do (register
//     binfmt_misc handlers on the node, run containerd/runc builds) --
//     exactly the same requirement as upstream BuildKit's own recommended
//     k8s manifests, and the same thing opencode-docker's chart already
//     requires of whatever namespace *it* runs in (which applies no PSS
//     restriction of its own at all). There's no PSS level in between
//     that allows privileged containers while still restricting
//     everything else baseline does -- that granularity would need a
//     policy engine (OPA/Gatekeeper, Kyverno), not the built-in Pod
//     Security Standards admission controller. The blast radius is still
//     contained to this one instance's own namespace, not cluster-wide.
//     "audit"/"warn" stay at "restricted" regardless, purely so a
//     `kubectl describe`/apply against this namespace surfaces a warning
//     for anything beyond what's actually enforced, without blocking it.
func (p *Provisioner) ensureNamespace(ctx context.Context, spec StoredSpec, buildkitEnabled bool) error {
	return p.applyNamespace(ctx, spec, buildkitEnabled, false)
}

// createNamespace is ensureNamespace for Create: it refuses to adopt a
// namespace that already exists (ErrNamespaceTaken). Create picks a fresh
// random hive-<id>, so an existing one is either an astronomically
// unlikely ID collision or something AgentHive must not take over.
func (p *Provisioner) createNamespace(ctx context.Context, spec StoredSpec, buildkitEnabled bool) error {
	return p.applyNamespace(ctx, spec, buildkitEnabled, true)
}

// ErrNamespaceTaken: see createNamespace.
var ErrNamespaceTaken = fmt.Errorf("the generated namespace for this instance already exists -- retry the create")

func (p *Provisioner) applyNamespace(ctx context.Context, spec StoredSpec, buildkitEnabled, mustCreate bool) error {
	enforceLevel := "baseline"
	if buildkitEnabled {
		enforceLevel = "privileged"
	}
	labels := map[string]string{
		managedByLabel:                       managedByValue,
		instanceNameLabel:                    spec.Name,
		instanceIDLabel:                      spec.ID,
		"pod-security.kubernetes.io/enforce": enforceLevel,
		"pod-security.kubernetes.io/audit":   "restricted",
		"pod-security.kubernetes.io/warn":    "restricted",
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
func (p *Provisioner) ensureQuota(ctx context.Context, namespace string) error {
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
				corev1.ResourceRequestsStorage:        quantity(p.cfg.QuotaStorageRequests),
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

// ErrSandboxNamespaceExists means this instance's derived sandbox
// namespace (hive-<id>-sandbox) already exists but doesn't belong to this
// instance -- never adopted: granting `admin` access to a namespace
// AgentHive didn't create for this instance would break the per-instance
// isolation everything else here is built around. A namespace left behind
// by this same instance (sandbox disabled with auto-delete off, then
// re-enabled) carries its instance-id label and IS re-used. The API
// handler maps this to 409.
var ErrSandboxNamespaceExists = fmt.Errorf("this instance's sandbox namespace already exists and belongs to something else")

// agentServiceAccountName is the ServiceAccount every instance's agent
// container runs as (charts/agenthive-instance/templates/
// agent-serviceaccount.yaml, wired via the StatefulSet's
// serviceAccountName) -- never buildkitd/registry, which stay on this
// namespace's generic "default" SA. ensureK8sSandbox grants exactly this
// identity access, nothing broader.
const agentServiceAccountName = "agent-sa"

// k8sSandboxRoleBindingName is fixed, not instance-prefixed: a sandbox
// namespace belongs to exactly one instance at a time (ensureK8sSandbox
// refuses to adopt one that isn't this instance's own), so there's never a second
// RoleBinding in the same namespace to collide with.
const k8sSandboxRoleBindingName = "agent-sa-sandbox"

// checkSandboxNamespaceFree returns ErrSandboxNamespaceExists if
// spec's sandbox namespace exists and isn't labeled as this instance's own.
func (p *Provisioner) checkSandboxNamespaceFree(ctx context.Context, spec StoredSpec) error {
	ns, err := p.k8s.CoreV1().Namespaces().Get(ctx, spec.sandboxNamespace(), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("checking for existing sandbox namespace: %w", err)
	}
	if ns.Labels[instanceIDLabel] != spec.ID {
		return ErrSandboxNamespaceExists
	}
	return nil
}

// ensureK8sSandbox grants instanceNamespace's own agent-sa ServiceAccount
// access to sandboxNamespace via the `agenthive-sandbox` ClusterRole
// (charts/agenthive/templates/clusterrole-sandbox.yaml) -- scoped to the
// resources an agent needs for ordinary Kubernetes workflows, confined to
// exactly this one namespace via a RoleBinding. Creates sandboxNamespace
// with Pod Security Standard enforcement from quota.PodSecurityLevel
// ("restricted" by default, or "baseline" if the admin relaxes it) and a
// ResourceQuota+LimitRange, so one sandbox can't starve the cluster any
// more than an instance's own namespace can.
//
// requireAbsent distinguishes first-time setup (true: refuse with
// ErrSandboxNamespaceExists if the sandbox namespace exists and isn't
// this instance's own -- see checkSandboxNamespaceFree) from a later
// idempotent re-apply (false: used on every Update while
// K8sSandboxEnabled is already true, so a fleet-wide quota change in
// Settings actually reaches an already-enabled sandbox without erroring
// on the namespace AgentHive itself already created).
func (p *Provisioner) ensureK8sSandbox(ctx context.Context, spec StoredSpec, quota K8sSandboxSettings, requireAbsent bool) error {
	sandboxNamespace := spec.sandboxNamespace()
	instanceNamespace := spec.Namespace
	// The sandbox name is fixed per instance, so re-enabling right after
	// disabling (with auto-delete on) finds the old namespace still
	// Terminating -- wait for it instead of failing on "being terminated".
	if err := p.waitForNamespaceNotTerminating(ctx, sandboxNamespace, sandboxTerminatingWait); err != nil {
		return err
	}
	if requireAbsent {
		if err := p.checkSandboxNamespaceFree(ctx, spec); err != nil {
			return err
		}
	}

	psaEnforce := quota.PodSecurityLevel
	if psaEnforce == "" {
		psaEnforce = "restricted"
	}
	labels := map[string]string{
		managedByLabel:                       managedByValue,
		instanceNameLabel:                    spec.Name,
		instanceIDLabel:                      spec.ID,
		"pod-security.kubernetes.io/enforce": psaEnforce,
		"pod-security.kubernetes.io/audit":   "restricted",
		"pod-security.kubernetes.io/warn":    "restricted",
	}
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: sandboxNamespace, Labels: labels}}
	if err := upsert(ctx, func() error {
		_, err := p.k8s.CoreV1().Namespaces().Create(ctx, ns, metav1.CreateOptions{})
		return err
	}, func() error {
		existing, err := p.k8s.CoreV1().Namespaces().Get(ctx, sandboxNamespace, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if existing.Labels[instanceIDLabel] != spec.ID {
			return ErrSandboxNamespaceExists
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
		return fmt.Errorf("creating sandbox namespace: %w", err)
	}

	rq := &corev1.ResourceQuota{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "agent-sandbox-quota",
			Namespace: sandboxNamespace,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: corev1.ResourceQuotaSpec{
			Hard: corev1.ResourceList{
				corev1.ResourcePods:                   quantity(quota.QuotaMaxPods),
				corev1.ResourceRequestsCPU:            quantity(quota.QuotaCPURequests),
				corev1.ResourceRequestsMemory:         quantity(quota.QuotaMemoryRequests),
				corev1.ResourceLimitsMemory:           quantity(quota.QuotaMemoryLimits),
				corev1.ResourceRequestsStorage:        quantity(quota.QuotaStorageRequests),
				corev1.ResourcePersistentVolumeClaims: quantity(quota.QuotaMaxPVCs),
			},
		},
	}
	if err := upsert(ctx, func() error {
		_, err := p.k8s.CoreV1().ResourceQuotas(sandboxNamespace).Create(ctx, rq, metav1.CreateOptions{})
		return err
	}, func() error {
		_, err := p.k8s.CoreV1().ResourceQuotas(sandboxNamespace).Update(ctx, rq, metav1.UpdateOptions{})
		return err
	}); err != nil {
		return fmt.Errorf("applying sandbox ResourceQuota: %w", err)
	}

	// Once a ResourceQuota constrains cpu/memory, Kubernetes requires
	// every Pod to declare requests/limits explicitly -- confirmed the
	// hard way against a real cluster: a plain `kubectl run` with no
	// resources specified was rejected ("failed quota: ... must specify
	// limits.memory/requests.cpu/requests.memory"). A LimitRange with
	// defaults (same values this instance's own namespace uses, see
	// ensureQuota) avoids that friction for the common case of a Pod
	// that doesn't bother setting them.
	limitRange := &corev1.LimitRange{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "agent-sandbox-limits",
			Namespace: sandboxNamespace,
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
		_, err := p.k8s.CoreV1().LimitRanges(sandboxNamespace).Create(ctx, limitRange, metav1.CreateOptions{})
		return err
	}, func() error {
		_, err := p.k8s.CoreV1().LimitRanges(sandboxNamespace).Update(ctx, limitRange, metav1.UpdateOptions{})
		return err
	}); err != nil {
		return fmt.Errorf("applying sandbox LimitRange: %w", err)
	}

	// Delete the old agent-sa-admin RoleBinding if it exists (left behind
	// by a previous version that bound to the `admin` ClusterRole).
	if err := p.k8s.RbacV1().RoleBindings(sandboxNamespace).Delete(ctx, "agent-sa-admin", metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("deleting old agent-sa-admin RoleBinding: %w", err)
	}

	rb := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{
			Name:      k8sSandboxRoleBindingName,
			Namespace: sandboxNamespace,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		RoleRef: rbacv1.RoleRef{
			APIGroup: "rbac.authorization.k8s.io",
			Kind:     "ClusterRole",
			Name:     "agenthive-sandbox",
		},
		Subjects: []rbacv1.Subject{{
			Kind:      "ServiceAccount",
			Name:      agentServiceAccountName,
			Namespace: instanceNamespace,
		}},
	}
	if err := upsert(ctx, func() error {
		_, err := p.k8s.RbacV1().RoleBindings(sandboxNamespace).Create(ctx, rb, metav1.CreateOptions{})
		return err
	}, func() error {
		_, err := p.k8s.RbacV1().RoleBindings(sandboxNamespace).Update(ctx, rb, metav1.UpdateOptions{})
		return err
	}); err != nil {
		return fmt.Errorf("granting sandbox access: %w", err)
	}
	return nil
}

// sandboxTerminatingWait bounds how long ensureK8sSandbox waits for a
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
			return fmt.Errorf("checking namespace %q: %w", name, err)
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

// teardownK8sSandbox revokes instanceNamespace's access to
// sandboxNamespace -- deleting sandboxNamespace entirely (and everything
// the agent deployed into it) when deleteNamespace is true, or just the
// RoleBinding otherwise, leaving the namespace and its contents for the
// admin to deal with. Best-effort: a NotFound on either is not an error,
// since this runs on both disabling the feature and on instance Delete,
// where the sandbox may already be gone.
func (p *Provisioner) teardownK8sSandbox(ctx context.Context, sandboxNamespace string, deleteNamespace bool) error {
	if deleteNamespace {
		if err := p.k8s.CoreV1().Namespaces().Delete(ctx, sandboxNamespace, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("deleting sandbox namespace: %w", err)
		}
		return nil
	}
	if err := p.k8s.RbacV1().RoleBindings(sandboxNamespace).Delete(ctx, k8sSandboxRoleBindingName, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("revoking sandbox access: %w", err)
	}
	return nil
}

// RelabelSandboxNamespaces finds every sandbox namespace AgentHive manages
// (labeled with managedBy + ends in -sandbox) and updates its PSA enforce
// label to match the given level. Returns an error listing any namespaces
// that failed to update.
func (p *Provisioner) RelabelSandboxNamespaces(ctx context.Context, psaLevel string) error {
	nsList, err := p.k8s.CoreV1().Namespaces().List(ctx, metav1.ListOptions{
		LabelSelector: managedByLabel + "=" + managedByValue,
	})
	if err != nil {
		return fmt.Errorf("listing sandbox namespaces: %w", err)
	}
	var failures []string
	for i := range nsList.Items {
		ns := &nsList.Items[i]
		if !strings.HasSuffix(ns.Name, "-sandbox") {
			continue
		}
		if ns.Labels["pod-security.kubernetes.io/enforce"] == psaLevel {
			continue
		}
		if ns.Labels == nil {
			ns.Labels = map[string]string{}
		}
		ns.Labels["pod-security.kubernetes.io/enforce"] = psaLevel
		_, err := p.k8s.CoreV1().Namespaces().Update(ctx, ns, metav1.UpdateOptions{})
		if err != nil {
			failures = append(failures, ns.Name+": "+err.Error())
			continue
		}
		log.Printf("sandbox namespace %q PSA enforce -> %q", ns.Name, psaLevel)
	}
	if len(failures) > 0 {
		return fmt.Errorf("failed to re-label %d sandbox namespace(s): %s", len(failures), strings.Join(failures, "; "))
	}
	return nil
}

func (p *Provisioner) ReconcileSandboxes(ctx context.Context) {
	instances, err := p.store.List(ctx)
	if err != nil {
		log.Printf("sandbox reconcile: listing instances: %v", err)
		return
	}

	settings, err := p.agentSettings.GetK8sSandboxSettings(ctx)
	if err != nil {
		log.Printf("sandbox reconcile: getting settings: %v", err)
		return
	}
	psaLevel := settings.PodSecurityLevel
	if psaLevel == "" {
		psaLevel = "restricted"
	}

	for _, spec := range instances {
		if !spec.K8sSandboxEnabled && spec.K8sSandboxNamespace == "" {
			continue
		}
		sandboxNS := spec.sandboxNamespace()

		// Check the sandbox namespace exists.
		ns, err := p.k8s.CoreV1().Namespaces().Get(ctx, sandboxNS, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			log.Printf("sandbox reconcile: instance %q: getting namespace %s: %v", spec.Name, sandboxNS, err)
			continue
		}

		// Only touch namespaces we own.
		if ns.Labels[managedByLabel] != managedByValue {
			continue
		}

		// Delete old admin binding.
		if delErr := p.k8s.RbacV1().RoleBindings(sandboxNS).Delete(ctx, "agent-sa-admin", metav1.DeleteOptions{}); delErr != nil && !apierrors.IsNotFound(delErr) {
			log.Printf("sandbox reconcile: instance %q: deleting old admin binding: %v", spec.Name, delErr)
		}

		// Upsert sandbox binding.
		rb := &rbacv1.RoleBinding{
			ObjectMeta: metav1.ObjectMeta{
				Name:      k8sSandboxRoleBindingName,
				Namespace: sandboxNS,
				Labels:    map[string]string{managedByLabel: managedByValue},
			},
			RoleRef: rbacv1.RoleRef{
				APIGroup: "rbac.authorization.k8s.io",
				Kind:     "ClusterRole",
				Name:     "agenthive-sandbox",
			},
			Subjects: []rbacv1.Subject{{
				Kind:      "ServiceAccount",
				Name:      agentServiceAccountName,
				Namespace: spec.Namespace,
			}},
		}
		if _, err := p.k8s.RbacV1().RoleBindings(sandboxNS).Create(ctx, rb, metav1.CreateOptions{}); apierrors.IsAlreadyExists(err) {
			if _, updErr := p.k8s.RbacV1().RoleBindings(sandboxNS).Update(ctx, rb, metav1.UpdateOptions{}); updErr != nil {
				log.Printf("sandbox reconcile: instance %q: updating binding: %v", spec.Name, updErr)
			}
		} else if err != nil {
			log.Printf("sandbox reconcile: instance %q: creating binding: %v", spec.Name, err)
		}

		// Set PSA enforce label.
		if ns.Labels["pod-security.kubernetes.io/enforce"] != psaLevel {
			if ns.Labels == nil {
				ns.Labels = map[string]string{}
			}
			ns.Labels["pod-security.kubernetes.io/enforce"] = psaLevel
			if _, updErr := p.k8s.CoreV1().Namespaces().Update(ctx, ns, metav1.UpdateOptions{}); updErr != nil {
				log.Printf("sandbox reconcile: instance %q: updating PSA label: %v", spec.Name, updErr)
			}
		}

		log.Printf("sandbox reconcile: instance %q namespace %s → agenthive-sandbox, PSA %s", spec.Name, sandboxNS, psaLevel)
	}
}
