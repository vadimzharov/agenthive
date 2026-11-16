package instances

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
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

// ensureNetworkPolicies isolates each instance's namespace from every other
// one: default-deny all ingress, then explicitly re-allow traffic on just
// the two ports anything actually needs to reach from outside the pod --
// opencode's own UI (4096) and code-server's (8080) -- from ANY source,
// not scoped to a particular ingress-controller namespace. That's a
// deliberate choice, not an oversight: Gateway API implementations (this
// repo's own deployment uses Cilium's, see ProvisionerConfig.
// GatewayParentRefs) don't necessarily proxy through an identifiable
// "ingress controller pod in its own namespace" the way ingress-nginx
// does -- Cilium can terminate Gateway API traffic at the node/eBPF level,
// where a NamespaceSelector-based allow rule either doesn't match at all
// (silently breaking every exposed instance) or depends on
// implementation-specific Cilium identities that aren't portable across
// Gateway API implementations anyway. The ports themselves are opencode's
// and code-server's own UIs, meant to be reached from outside the cluster
// by design -- the thing this NetworkPolicy actually needs to prevent is
// lateral movement between instance namespaces on OTHER ports/paths, which
// default-deny-ingress plus this narrow two-port allowlist still does.
// A third rule (allowBuildkitd below) permits the buildkitd sidecar's own
// port, scoped to same-namespace traffic only, since otherwise opencode's
// own `buildctl` calls to it would be caught by the same default-deny. A
// fourth (allowRegistry) does the same for the bundled registry's port,
// for the same reason.
//
// Egress is deliberately left unrestricted -- opencode needs to reach git
// remotes, package registries, and whatever LLM API opencode.json points
// at, and enumerating a safe egress allowlist for that is cluster/
// provider-specific. If your threat model requires locking that down too
// (e.g. these agents shouldn't reach your internal network), add an egress
// NetworkPolicy here scoped to your environment.
func (p *Provisioner) ensureNetworkPolicies(ctx context.Context, namespace, workloadName string) error {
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

	allowIngress := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "allow-exposed-ports",
			Namespace: namespace,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": workloadName}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{{
				// No `From` -- an omitted (not empty-list) selector means
				// "any source", which is what makes this safe to leave
				// un-scoped to a specific namespace/identity: see the
				// func doc comment above for why.
				Ports: []networkingv1.NetworkPolicyPort{
					{Port: ptrIntOrString(intstr.FromInt32(4096))}, // opencode's own web UI
					{Port: ptrIntOrString(intstr.FromInt32(7681))}, // claude agentType's ttyd terminal
					{Port: ptrIntOrString(intstr.FromInt32(8080))}, // codeServer sidecar, either agent type
					{Port: ptrIntOrString(intstr.FromInt32(5800))}, // browser sidecar's web UI -- NOT its CDP port (9222), which stays pod-internal on purpose
				},
			}},
		},
	}

	// buildkitd (templates/buildkitd-deployment.yaml, labeled
	// `app: <release>-buildkitd` -- release name == namespace name,
	// see StoredSpec.releaseName) is also caught by denyAll above, since
	// that policy's empty PodSelector matches every pod in the namespace,
	// not just the opencode one. Without this, opencode's own `buildctl`
	// calls to it over the Service ClusterIP would time out -- confirmed
	// the hard way against a real cluster. From is scoped to "any pod in
	// this same namespace" (a PodSelector with no NamespaceSelector means
	// exactly that), not opened to the world like allowIngress above:
	// buildkitd's build socket has no auth of its own, so it shouldn't be
	// reachable cross-namespace or from outside the cluster at all.
	allowBuildkitd := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "allow-buildkitd-from-same-namespace",
			Namespace: namespace,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": namespace + "-buildkitd"}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{{
				From: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}},
				Ports: []networkingv1.NetworkPolicyPort{
					{Port: ptrIntOrString(intstr.FromInt32(1234))},
				},
			}},
		},
	}

	// Bundled registry (templates/registry-deployment.yaml, labeled
	// `app: <release>-registry`) -- same reasoning as allowBuildkitd
	// above: it's a push/pull target for buildctl calls from the same
	// namespace, has no auth of its own (plain HTTP), so same-namespace
	// only, never opened to the world.
	allowRegistry := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "allow-registry-from-same-namespace",
			Namespace: namespace,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": namespace + "-registry"}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{{
				From: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}},
				Ports: []networkingv1.NetworkPolicyPort{
					{Port: ptrIntOrString(intstr.FromInt32(5000))},
				},
			}},
		},
	}

	for _, np := range []*networkingv1.NetworkPolicy{denyAll, allowIngress, allowBuildkitd, allowRegistry} {
		np := np
		if err := upsert(ctx, func() error {
			_, err := p.k8s.NetworkingV1().NetworkPolicies(namespace).Create(ctx, np, metav1.CreateOptions{})
			return err
		}, func() error {
			_, err := p.k8s.NetworkingV1().NetworkPolicies(namespace).Update(ctx, np, metav1.UpdateOptions{})
			return err
		}); err != nil {
			return fmt.Errorf("applying NetworkPolicy %q: %w", np.Name, err)
		}
	}
	return nil
}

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
const k8sSandboxRoleBindingName = "agent-sa-admin"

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
// `admin` ClusterRole access to sandboxNamespace -- admin-level, but
// confined to exactly this one namespace (see this func's RoleBinding
// below; `admin` itself has no cluster-wide reach, and granting it via a
// RoleBinding rather than a ClusterRoleBinding is what keeps it that
// way). Creates sandboxNamespace with Pod Security Standard "baseline"
// enforcement (not "privileged", unlike this instance's own namespace
// when buildkitEnabled -- this is a separate namespace the agent deploys
// arbitrary workloads into itself, and "privileged" there would let it
// trivially escape via a hostPath/hostNetwork/privileged Pod of its own
// making) and a ResourceQuota+LimitRange from quota, so one sandbox can't
// starve the cluster any more than an instance's own namespace can.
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

	labels := map[string]string{
		managedByLabel:                       managedByValue,
		instanceNameLabel:                    spec.Name,
		instanceIDLabel:                      spec.ID,
		"pod-security.kubernetes.io/enforce": "baseline",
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

	rb := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{
			Name:      k8sSandboxRoleBindingName,
			Namespace: sandboxNamespace,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		RoleRef: rbacv1.RoleRef{
			APIGroup: "rbac.authorization.k8s.io",
			Kind:     "ClusterRole",
			Name:     "admin",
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
