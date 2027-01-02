package instances

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// TaskStatusFinished reports whether a persisted task status is terminal.
func TaskStatusFinished(status string) bool {
	switch status {
	case "Succeeded", "Failed", "Cancelled", "Canceled", "TimedOut":
		return true
	default:
		return false
	}
}

// computeStatus derives a live Phase (and a human-readable message) for one
// instance by reading its namespace and (depending on spec.Mode) either its
// StatefulSet or its task Job -- never cached, recomputed on every API call
// that needs it. Cheap enough at the scale this tool targets (an admin's
// dozens of instances, not a public self-service fleet); revisit if List
// ever needs to page.
//
// What the controller reports (issue #140) comes first: a deletion in
// progress, an unfinished create, and a change that failed to apply.
//
// The workload part comes from status.workloadPhase, which the controller
// keeps current by watching the StatefulSet / task Job (issue #141), and
// from the cluster directly only until it has observed the instance once.
func computeStatus(ctx context.Context, client kubernetes.Interface, spec StoredSpec) (Phase, string) {
	if spec.restoreHeld() && !spec.Deleting {
		// No workload of its own to look at (#994).
		return phaseFor(spec, "", "")
	}
	if spec.WorkloadPhase != "" || spec.Provisioning || spec.Deleting {
		phase, msg := phaseFor(spec, Phase(spec.WorkloadPhase), spec.WorkloadMessage)
		// While provisioning, show the clone hook's live progress if it exists.
		if phase == PhaseProvisioning {
			if progress := cloneHookProgress(ctx, client, spec); progress != "" {
				msg = "creating: " + progress
			}
		}
		return phase, msg
	}
	live, msg := computeLiveStatus(ctx, client, spec)
	return phaseFor(spec, live, msg)
}

// computeAgentReady reports whether the agent's own pod can serve interactive
// tabs. Capability workloads intentionally do not affect this value.
func computeAgentReady(ctx context.Context, client kubernetes.Interface, spec StoredSpec) bool {
	if client == nil || spec.Stopped || spec.Deleting || spec.restoreHeld() {
		return false
	}
	if spec.Mode == "task" {
		if spec.TaskStatus == "Succeeded" || spec.TaskStatus == "Failed" {
			return false
		}
		job, err := client.BatchV1().Jobs(spec.Namespace).Get(ctx, spec.taskJobName(), metav1.GetOptions{})
		if err != nil || job.Status.Active < 1 || job.Status.Succeeded > 0 || job.Status.Failed > 0 {
			return false
		}
		pod := workloadPod(ctx, client, spec)
		return pod != nil && agentPodReady(pod)
	}
	sts, err := client.AppsV1().StatefulSets(spec.Namespace).Get(ctx, spec.workloadName(), metav1.GetOptions{})
	if err != nil {
		return false
	}
	replicas := int32(1)
	if sts.Spec.Replicas != nil {
		replicas = *sts.Spec.Replicas
	}
	return replicas > 0 && sts.Status.ReadyReplicas > 0
}

func agentPodReady(pod *corev1.Pod) bool {
	if pod == nil || pod.Status.Phase != corev1.PodRunning {
		return false
	}
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}

// phaseFor combines the record's own state (being created, updated or
// deleted, a failed change) with the workload's phase. Shared by the API
// and the controller's status.phase, so both always agree.
func phaseFor(spec StoredSpec, workload Phase, workloadMsg string) (Phase, string) {
	switch {
	case spec.Deleting:
		if spec.ReconcileError != "" {
			if strings.HasPrefix(spec.ReconcileError, "waiting for namespace ") {
				return PhaseDeleting, spec.ReconcileError
			}
			return PhaseDeleting, "being deleted -- the last teardown attempt failed (retrying): " + spec.ReconcileError
		}
		return PhaseDeleting, "being deleted"
	case spec.notDeployed():
		return PhaseNotDeployed, notDeployedMessage
	case spec.onHold():
		for _, c := range spec.Conditions {
			if c.Type == restoredCondition && c.Status == metav1.ConditionFalse {
				return PhaseRestoring, "restored from a backup; not connected: " + c.Message
			}
		}
		return PhaseRestoring, "restored from a backup; waiting to be connected"
	case spec.Backup != nil && spec.Backup.Operation == BackupOpRestore:
		return PhaseRestoring, spec.Backup.Message()
	case spec.Backup != nil:
		return PhaseBackingUp, spec.Backup.Message()
	case spec.Provisioning && spec.ReconcileError != "":
		return PhaseFailed, "creating failed (retrying; edit the instance to fix it, or delete it): " + spec.ReconcileError
	case spec.Provisioning:
		return PhaseProvisioning, "being created"
	case spec.RequestID != spec.ObservedRequest:
		if spec.Stopped {
			return PhaseStopping, "shutting down"
		}
		if workload == PhaseStopped {
			return PhaseStarting, "starting"
		}
		return PhaseUpdating, "applying the latest change"
	case spec.Stopped:
		return PhaseStopped, "stopped"
	case workload == PhaseStopped:
		return PhaseStarting, "starting"
	}
	if condition := apiMeta.FindStatusCondition(spec.Conditions, buildCacheResetCondition); condition != nil && condition.Status == metav1.ConditionFalse {
		if condition.Reason == "Failed" {
			if workload != PhaseRunning {
				return PhaseDegraded, condition.Message
			}
		}
		if condition.Reason == "Resetting" {
			if time.Since(condition.LastTransitionTime.Time) > buildCacheResetInterruptedAfter {
				return workload, "the build cache reset was interrupted; reset the build cache again"
			}
			return PhaseUpdating, condition.Message
		}
	}
	if spec.ReconcileError != "" && (workload == PhaseRunning || workload == PhaseProvisioning || workload == PhaseDegraded) {
		return PhaseDegraded, "the last change failed to apply (retrying; edit again to fix it): " + spec.ReconcileError
	}
	if workload == "" {
		return PhaseUnknown, "not observed yet"
	}
	if workload == PhaseProvisioning && !spec.CreatedAt.IsZero() && spec.UpdatedAt.After(spec.CreatedAt) {
		return PhaseUpdating, workloadMsg
	}
	if workload == PhaseRunning && hasHostConflict(spec.Conditions) {
		return PhaseDegraded, conflictMessage(spec)
	}
	return workload, workloadMsg
}

func conflictMessage(spec StoredSpec) string {
	if len(spec.HostConflicts) == 0 {
		return "hostname conflict with another Ingress or HTTPRoute"
	}
	return formatHostConflicts(spec.HostConflicts)
}

type workloadKind struct {
	name       string
	namespace  string
	kind       string
	capability string
}

type workloadState struct {
	workloadKind
	replicas                int32
	generation              int64
	observedGeneration      int64
	updatedReplicas         int32
	readyReplicas           int32
	progressDeadlineMessage string
	createdAt               metav1.Time
	selector                map[string]string
}

// computeLiveStatus is computeStatus's view of the cluster itself.
func computeLiveStatus(ctx context.Context, clientset kubernetes.Interface, spec StoredSpec) (Phase, string) {
	ns, err := clientset.CoreV1().Namespaces().Get(ctx, spec.Namespace, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return PhaseUnknown, "namespace not found"
	}
	if err != nil {
		return PhaseUnknown, fmt.Sprintf("checking namespace: %v", err)
	}
	if ns.Status.Phase == corev1.NamespaceTerminating {
		return PhaseDeleting, "namespace is terminating"
	}
	if spec.Mode == "task" {
		return computeTaskStatus(ctx, clientset, spec)
	}
	return computePersistentWorkloadsReady(ctx, clientset, spec)
}

func baseWorkloads(spec StoredSpec) []workloadKind {
	workloads := []workloadKind{{name: spec.workloadName(), namespace: spec.Namespace, kind: "StatefulSet"}}
	if spec.BuildkitEnabled {
		workloads = append(workloads, workloadKind{name: spec.releaseName() + "-buildkitd", namespace: spec.buildNamespace(), kind: "Deployment"})
	}
	return workloads
}

func computePersistentWorkloadsReady(ctx context.Context, clientset kubernetes.Interface, spec StoredSpec) (Phase, string) {
	states := make([]workloadState, 0)
	for _, w := range baseWorkloads(spec) {
		state, err := getWorkloadState(ctx, clientset, w)
		if err != nil {
			if apierrors.IsNotFound(err) {
				if _, nsErr := clientset.CoreV1().Namespaces().Get(ctx, w.namespace, metav1.GetOptions{}); apierrors.IsNotFound(nsErr) {
					return PhaseProvisioning, fmt.Sprintf("starting: %s namespace not created yet", displayWorkloadName(w))
				}
				return PhaseProvisioning, fmt.Sprintf("starting: %s 0/1 ready", displayWorkloadName(w))
			}
			return PhaseUnknown, fmt.Sprintf("checking %s: %v", displayWorkloadName(w), err)
		}
		states = append(states, state)
	}
	return aggregateWorkloadStates(ctx, clientset, states)
}

func getWorkloadState(ctx context.Context, clientset kubernetes.Interface, w workloadKind) (workloadState, error) {
	switch w.kind {
	case "Deployment":
		dep, err := clientset.AppsV1().Deployments(w.namespace).Get(ctx, w.name, metav1.GetOptions{})
		if err != nil {
			return workloadState{}, err
		}
		replicas := int32(1)
		if dep.Spec.Replicas != nil {
			replicas = *dep.Spec.Replicas
		}
		selector := map[string]string{}
		if dep.Spec.Selector != nil {
			selector = dep.Spec.Selector.MatchLabels
		}
		return workloadState{workloadKind: w, replicas: replicas, generation: dep.Generation, observedGeneration: dep.Status.ObservedGeneration, updatedReplicas: dep.Status.UpdatedReplicas, readyReplicas: dep.Status.ReadyReplicas, progressDeadlineMessage: deploymentProgressDeadlineMessage(dep.Status.Conditions), createdAt: dep.CreationTimestamp, selector: selector}, nil
	case "StatefulSet":
		sts, err := clientset.AppsV1().StatefulSets(w.namespace).Get(ctx, w.name, metav1.GetOptions{})
		if err != nil {
			return workloadState{}, err
		}
		replicas := int32(1)
		if sts.Spec.Replicas != nil {
			replicas = *sts.Spec.Replicas
		}
		updatedReplicas := statefulSetUpdatedReplicas(sts, replicas)
		selector := map[string]string{}
		if sts.Spec.Selector != nil {
			selector = sts.Spec.Selector.MatchLabels
		}
		return workloadState{workloadKind: w, replicas: replicas, generation: sts.Generation, observedGeneration: sts.Status.ObservedGeneration, updatedReplicas: updatedReplicas, readyReplicas: sts.Status.ReadyReplicas, createdAt: sts.CreationTimestamp, selector: selector}, nil
	default:
		return workloadState{}, fmt.Errorf("unsupported workload kind %q", w.kind)
	}
}

func aggregateWorkloadStates(ctx context.Context, clientset kubernetes.Interface, states []workloadState) (Phase, string) {
	sort.Slice(states, func(i, j int) bool { return workloadLess(states[i].workloadKind, states[j].workloadKind) })
	for _, state := range states {
		phase, message := workloadStatePhase(ctx, clientset, state)
		if phase != PhaseRunning {
			return phase, message
		}
	}
	return PhaseRunning, ""
}

func workloadLess(a, b workloadKind) bool {
	order := func(w workloadKind) int {
		if w.capability == "" && w.kind == "StatefulSet" {
			return 0
		}
		if w.capability == "" && strings.HasSuffix(w.name, "-buildkitd") {
			return 1
		}
		return 2
	}
	if order(a) != order(b) {
		return order(a) < order(b)
	}
	if a.capability != b.capability {
		return a.capability < b.capability
	}
	if a.name != b.name {
		return a.name < b.name
	}
	return a.namespace < b.namespace
}

func workloadStatePhase(ctx context.Context, clientset kubernetes.Interface, state workloadState) (Phase, string) {
	name := displayWorkloadName(state.workloadKind)
	if state.replicas == 0 {
		return PhaseRunning, ""
	}
	if state.workloadKind.kind == "Deployment" && state.progressDeadlineMessage != "" {
		return PhaseDegraded, fmt.Sprintf("%s: %s", name, state.progressDeadlineMessage)
	}
	if state.observedGeneration >= state.generation && state.updatedReplicas == state.replicas && state.readyReplicas == state.replicas {
		return PhaseRunning, ""
	}
	pods, err := clientset.CoreV1().Pods(state.namespace).List(ctx, metav1.ListOptions{LabelSelector: labels.Set(state.selector).String()})
	if err != nil {
		return PhaseUnknown, fmt.Sprintf("checking %s pods: %v", name, err)
	}
	var firstReason string
	var podAge time.Duration
	rollout := state.observedGeneration < state.generation || state.updatedReplicas < state.replicas
	// StatefulSets have no ProgressDeadlineExceeded condition; they retain the pod age behavior below.
	var newestPod *corev1.Pod
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.DeletionTimestamp != nil {
			continue
		}
		if rollout {
			if newestPod == nil || pod.CreationTimestamp.After(newestPod.CreationTimestamp.Time) {
				newestPod = pod
			}
			continue
		}
		reason := podReason(pod)
		if reason != "" && !podStarting(pod, time.Now()) {
			return PhaseDegraded, fmt.Sprintf("%s: %s", name, reason)
		}
		if reason != "" && firstReason == "" {
			firstReason = reason
		}
		if age := time.Since(pod.CreationTimestamp.Time); age > podAge {
			podAge = age
		}
	}
	if rollout && newestPod != nil {
		podAge = time.Since(newestPod.CreationTimestamp.Time)
		if reason := podReason(newestPod); reason != "" {
			firstReason = reason
			if !podStarting(newestPod, time.Now()) {
				return PhaseDegraded, fmt.Sprintf("%s: %s", name, reason)
			}
		}
		if newestPod.Status.Phase == corev1.PodRunning && podReady(newestPod) {
			return PhaseProvisioning, fmt.Sprintf("starting: %s %d/%d ready", name, state.readyReplicas, state.replicas)
		}
		if podReason(newestPod) == "" && podAge <= podStartGrace {
			return PhaseProvisioning, fmt.Sprintf("starting: %s %d/%d ready", name, state.readyReplicas, state.replicas)
		}
	}
	if rollout && newestPod == nil {
		return PhaseProvisioning, fmt.Sprintf("starting: %s %d/%d ready", name, state.readyReplicas, state.replicas)
	}
	if len(pods.Items) == 0 {
		podAge = time.Since(state.createdAt.Time)
	}
	message := fmt.Sprintf("starting: %s %d/%d ready", name, state.readyReplicas, state.replicas)
	if firstReason != "" {
		message += " (" + firstReason + ")"
	}
	if podAge > podStartGrace {
		if firstReason != "" {
			return PhaseDegraded, fmt.Sprintf("%s: %s", name, firstReason)
		}
		return PhaseDegraded, fmt.Sprintf("%s: %d/%d replicas ready", name, state.readyReplicas, state.replicas)
	}
	return PhaseProvisioning, message
}

func deploymentProgressDeadlineMessage(conditions []appsv1.DeploymentCondition) string {
	for _, condition := range conditions {
		if condition.Type == appsv1.DeploymentProgressing && condition.Status == corev1.ConditionFalse && condition.Reason == "ProgressDeadlineExceeded" {
			return condition.Message
		}
	}
	return ""
}

func controllerPersistentWorkloads(ctx context.Context, p *Provisioner, spec StoredSpec) ([]workloadState, string, error) {
	states := make([]workloadState, 0)

	// Discover all namespaces to check: agent namespace, build namespace,
	// registry namespace, and extension capability namespaces.
	nsToCapability := map[string]string{}
	nsToCapability[spec.Namespace] = ""
	if spec.BuildkitEnabled {
		nsToCapability[spec.buildNamespace()] = ""
	}
	if spec.RegistryEnabled {
		nsToCapability[spec.Namespace+"-registry"] = "registry"
	}
	if p.extensionRenderer != nil {
		ids := make([]string, 0, len(spec.Capabilities))
		for id, raw := range spec.Capabilities {
			if raw != nil && string(raw) != "null" && !isHardcodedCatalogID(id) {
				ids = append(ids, id)
			}
		}
		sort.Strings(ids)
		for _, id := range ids {
			cap, err := p.extensionRenderer.GetCapabilityCR(ctx, id)
			if err != nil {
				return nil, "", fmt.Errorf("loading capability %s: %w", id, err)
			}
			if cap.Spec.Namespace != nil && cap.Spec.ShortName != "" {
				nsToCapability[capabilityNamespaceName(spec.Namespace, cap.Spec.ShortName)] = cap.Spec.ShortName
			}
		}
	}

	// Process each namespace.
	nsNames := make([]string, 0, len(nsToCapability))
	for ns := range nsToCapability {
		nsNames = append(nsNames, ns)
	}
	sort.Strings(nsNames)

	for _, namespace := range nsNames {
		capability := nsToCapability[namespace]

		// Check namespace exists using the uncached clientset. A cached Get
		// on a cluster-scoped kind starts a cluster-wide informer that needs
		// 'watch' on namespaces, and the chart's ClusterRole intentionally
		// grants only get/list on namespaces (#419).
		ns, nsErr := p.k8s.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
		if nsErr != nil {
			if apierrors.IsNotFound(nsErr) {
				// For base workloads, check if any workload in this namespace is expected.
				for _, w := range baseWorkloads(spec) {
					if w.namespace == namespace {
						return nil, fmt.Sprintf("starting: %s namespace not created yet", displayWorkloadName(w)), nil
					}
				}
				// For capability namespaces, check if we expect workloads there.
				if capability != "" {
					return nil, fmt.Sprintf("starting: %s namespace not created yet", capability), nil
				}
				continue
			}
			return nil, "", fmt.Errorf("checking namespace %s: %w", namespace, nsErr)
		}

		deployments := &appsv1.DeploymentList{}
		statefulSets := &appsv1.StatefulSetList{}
		if err := p.workloadClient.List(ctx, deployments, client.InNamespace(namespace)); err != nil {
			// The cached client may not know about a freshly-created
			// namespace yet; fall back to the clientset.
			if !strings.Contains(err.Error(), "unknown namespace for the cache") {
				return nil, "", fmt.Errorf("listing Deployments in %s: %w", namespace, err)
			}
			depList, csErr := p.k8s.AppsV1().Deployments(namespace).List(ctx, metav1.ListOptions{})
			if csErr != nil {
				return nil, "", fmt.Errorf("listing Deployments in %s: %w", namespace, csErr)
			}
			deployments = depList
		}
		if err := p.workloadClient.List(ctx, statefulSets, client.InNamespace(namespace)); err != nil {
			if !strings.Contains(err.Error(), "unknown namespace for the cache") {
				return nil, "", fmt.Errorf("listing StatefulSets in %s: %w", namespace, err)
			}
			stsList, csErr := p.k8s.AppsV1().StatefulSets(namespace).List(ctx, metav1.ListOptions{})
			if csErr != nil {
				return nil, "", fmt.Errorf("listing StatefulSets in %s: %w", namespace, csErr)
			}
			statefulSets = stsList
		}
		if capability != "" {
			p.labelCapabilityWorkloads(ctx, spec, ns, deployments.Items, statefulSets.Items)
		}

		// Process base workloads for this namespace.
		for _, w := range baseWorkloads(spec) {
			if w.namespace != namespace {
				continue
			}
			state, found := findWorkloadState(w, deployments, statefulSets)
			if found {
				states = append(states, state)
			} else {
				return nil, fmt.Sprintf("starting: %s 0/1 ready", displayWorkloadName(w)), nil
			}
		}

		// Process capability workloads (all Deployments/StatefulSets owned by
		// this instance in the capability namespace).
		if capability != "" {
			for i := range deployments.Items {
				dep := &deployments.Items[i]
				if dep.Labels[instanceIDLabel] != spec.ID || !isAgentInstalledCapabilityWorkload(namespace, dep.Annotations) {
					continue
				}
				replicas := int32(1)
				if dep.Spec.Replicas != nil {
					replicas = *dep.Spec.Replicas
				}
				selector := map[string]string{}
				if dep.Spec.Selector != nil {
					selector = dep.Spec.Selector.MatchLabels
				}
				states = append(states, workloadState{
					workloadKind:            workloadKind{name: dep.Name, namespace: namespace, kind: "Deployment", capability: capability},
					replicas:                replicas,
					generation:              dep.Generation,
					observedGeneration:      dep.Status.ObservedGeneration,
					updatedReplicas:         dep.Status.UpdatedReplicas,
					readyReplicas:           dep.Status.ReadyReplicas,
					progressDeadlineMessage: deploymentProgressDeadlineMessage(dep.Status.Conditions),
					createdAt:               dep.CreationTimestamp,
					selector:                selector,
				})
			}
			for i := range statefulSets.Items {
				sts := &statefulSets.Items[i]
				if sts.Labels[instanceIDLabel] != spec.ID || !isAgentInstalledCapabilityWorkload(namespace, sts.Annotations) {
					continue
				}
				replicas := int32(1)
				if sts.Spec.Replicas != nil {
					replicas = *sts.Spec.Replicas
				}
				updatedReplicas := statefulSetUpdatedReplicas(sts, replicas)
				selector := map[string]string{}
				if sts.Spec.Selector != nil {
					selector = sts.Spec.Selector.MatchLabels
				}
				states = append(states, workloadState{
					workloadKind:       workloadKind{name: sts.Name, namespace: namespace, kind: "StatefulSet", capability: capability},
					replicas:           replicas,
					generation:         sts.Generation,
					observedGeneration: sts.Status.ObservedGeneration,
					updatedReplicas:    updatedReplicas,
					readyReplicas:      sts.Status.ReadyReplicas,
					createdAt:          sts.CreationTimestamp,
					selector:           selector,
				})
			}
		}
	}

	return states, "", nil
}

// isAgentInstalledCapabilityWorkload accepts only objects in the Helm
// release AgentHive installs for this capability namespace. Capability
// namespaces are also writable by the agent, so the instance label alone
// does not establish ownership.
func isAgentInstalledCapabilityWorkload(namespace string, annotations map[string]string) bool {
	return annotations["meta.helm.sh/release-name"] == namespace &&
		annotations["meta.helm.sh/release-namespace"] == namespace
}

func findWorkloadState(w workloadKind, deployments *appsv1.DeploymentList, statefulSets *appsv1.StatefulSetList) (workloadState, bool) {
	switch w.kind {
	case "Deployment":
		for i := range deployments.Items {
			dep := &deployments.Items[i]
			if dep.Name == w.name {
				replicas := int32(1)
				if dep.Spec.Replicas != nil {
					replicas = *dep.Spec.Replicas
				}
				selector := map[string]string{}
				if dep.Spec.Selector != nil {
					selector = dep.Spec.Selector.MatchLabels
				}
				return workloadState{
					workloadKind:            w,
					replicas:                replicas,
					generation:              dep.Generation,
					observedGeneration:      dep.Status.ObservedGeneration,
					updatedReplicas:         dep.Status.UpdatedReplicas,
					readyReplicas:           dep.Status.ReadyReplicas,
					progressDeadlineMessage: deploymentProgressDeadlineMessage(dep.Status.Conditions),
					createdAt:               dep.CreationTimestamp,
					selector:                selector,
				}, true
			}
		}
	case "StatefulSet":
		for i := range statefulSets.Items {
			sts := &statefulSets.Items[i]
			if sts.Name == w.name {
				replicas := int32(1)
				if sts.Spec.Replicas != nil {
					replicas = *sts.Spec.Replicas
				}
				updatedReplicas := statefulSetUpdatedReplicas(sts, replicas)
				selector := map[string]string{}
				if sts.Spec.Selector != nil {
					selector = sts.Spec.Selector.MatchLabels
				}
				return workloadState{
					workloadKind:       w,
					replicas:           replicas,
					generation:         sts.Generation,
					observedGeneration: sts.Status.ObservedGeneration,
					updatedReplicas:    updatedReplicas,
					readyReplicas:      sts.Status.ReadyReplicas,
					createdAt:          sts.CreationTimestamp,
					selector:           selector,
				}, true
			}
		}
	}
	return workloadState{}, false
}

// labelCapabilityWorkloads back-fills the instance-ID label on capability
// workloads that lack it, so the controller's watches see them.
// Best-effort: errors are logged but never returned (#395).
func (p *Provisioner) labelCapabilityWorkloads(ctx context.Context, spec StoredSpec, ns *corev1.Namespace, deployments []appsv1.Deployment, statefulSets []appsv1.StatefulSet) {
	if ns.Labels[instanceIDLabel] != spec.ID {
		return
	}
	namespace := ns.Name
	patch := []byte(fmt.Sprintf(`{"metadata":{"labels":{%q:%q}}}`, instanceIDLabel, spec.ID))
	for i := range deployments {
		dep := &deployments[i]
		if dep.Labels[instanceIDLabel] == spec.ID || !isAgentInstalledCapabilityWorkload(namespace, dep.Annotations) {
			continue
		}
		if _, err := p.k8s.AppsV1().Deployments(namespace).Patch(ctx, dep.Name, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
			log.Printf("controller: instance %q: labelling capability Deployment %s/%s: %v", spec.Name, namespace, dep.Name, err)
		}
	}
	for i := range statefulSets {
		sts := &statefulSets[i]
		if sts.Labels[instanceIDLabel] == spec.ID || !isAgentInstalledCapabilityWorkload(namespace, sts.Annotations) {
			continue
		}
		if _, err := p.k8s.AppsV1().StatefulSets(namespace).Patch(ctx, sts.Name, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
			log.Printf("controller: instance %q: labelling capability StatefulSet %s/%s: %v", spec.Name, namespace, sts.Name, err)
		}
	}
}

func displayWorkloadName(w workloadKind) string {
	if w.kind == "StatefulSet" && w.capability == "" {
		return "agent"
	}
	if w.capability == "" && strings.HasSuffix(w.name, "-buildkitd") {
		return "buildkitd"
	}
	return w.name
}

func computePersistentWorkloadsReadyController(ctx context.Context, p *Provisioner, spec StoredSpec) (Phase, string) {
	if p.workloadClient == nil {
		return computePersistentWorkloadsReady(ctx, p.k8s, spec)
	}
	states, missing, err := controllerPersistentWorkloads(ctx, p, spec)
	if err != nil {
		return PhaseUnknown, fmt.Sprintf("checking workloads: %v", err)
	}
	if missing != "" {
		return PhaseProvisioning, missing
	}
	sort.Slice(states, func(i, j int) bool { return workloadLess(states[i].workloadKind, states[j].workloadKind) })
	for _, state := range states {
		phase, message := workloadStatePhase(ctx, p.k8s, state)
		if phase != PhaseRunning {
			return phase, message
		}
	}
	return PhaseRunning, ""
}

// findTaskPod locates a task Job's own pod via the "job-name" label --
// set automatically on every pod a Job creates, regardless of the Job's
// own name. With backoffLimit: 0 (see task-job.yaml) there's at most one
// pod per Job, so no ambiguity about which one to return. Shared by
// Provisioner.taskPodLog (taskresult.go), ResolveShellTarget
// (shell.go), and Provisioner.TaskLog (logs.go).
func findTaskPod(ctx context.Context, client kubernetes.Interface, spec StoredSpec) (*corev1.Pod, error) {
	job, jobErr := client.BatchV1().Jobs(spec.Namespace).Get(ctx, spec.taskJobName(), metav1.GetOptions{})
	pods, err := client.CoreV1().Pods(spec.Namespace).List(ctx, metav1.ListOptions{LabelSelector: "job-name=" + spec.taskJobName()})
	if err != nil {
		return nil, fmt.Errorf("listing task pod: %w", err)
	}
	if apierrors.IsNotFound(jobErr) {
		return nil, fmt.Errorf("no pod found for task Job %q", spec.taskJobName())
	}
	if jobErr != nil {
		return nil, fmt.Errorf("getting task Job: %w", jobErr)
	}
	jobRun := jobRunFromAnnotation(job)
	if jobRun == 0 {
		jobRun = 1
	}
	if jobRun != EffectiveTaskRun(spec.TaskRun) {
		return nil, fmt.Errorf("task Job %q belongs to run %d, not current run %d", spec.taskJobName(), jobRun, EffectiveTaskRun(spec.TaskRun))
	}
	for i := range pods.Items {
		if job.UID == "" {
			return &pods.Items[i], nil
		}
		for _, owner := range pods.Items[i].OwnerReferences {
			if owner.UID == job.UID {
				return &pods.Items[i], nil
			}
		}
	}
	return nil, fmt.Errorf("no pod found for task Job %q", spec.taskJobName())
}

// computeTaskStatus is computeStatus's task-mode branch. Once the controller
// has written a terminal spec.TaskStatus ("Succeeded"/"Failed"), that's
// returned directly with no live query -- it's the Store's own persisted
// result and won't change. While still "Running" per the Store (either the
// watcher hasn't ticked yet, or the Job genuinely isn't done), the Job
// itself is checked live, the same way the StatefulSet branch above checks
// ReadyReplicas -- this keeps Phase "live" for the only case where live
// state can still change, matching this package's "Phase can't go stale"
// convention for everything short of the one unavoidable exception
// (captured task output -- see StoredSpec.TaskOutput's doc comment).
func computeTaskStatus(ctx context.Context, client kubernetes.Interface, spec StoredSpec) (Phase, string) {
	switch spec.TaskStatus {
	case "Succeeded":
		return PhaseSucceeded, ""
	case "Failed":
		return PhaseFailed, spec.WorkloadMessage
	}
	job, err := client.BatchV1().Jobs(spec.Namespace).Get(ctx, spec.taskJobName(), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return PhaseProvisioning, "task Job not created yet"
	}
	if err != nil {
		return PhaseUnknown, fmt.Sprintf("checking task Job: %v", err)
	}
	switch {
	case job.Status.Succeeded >= 1:
		return PhaseSucceeded, "task finished -- waiting for output to be captured"
	case job.Status.Failed >= 1:
		return PhaseFailed, "task finished -- waiting for output to be captured"
	case job.Status.Active >= 1:
		return PhaseRunning, podReason(workloadPod(ctx, client, spec))
	default:
		return PhaseProvisioning, "pod not scheduled yet"
	}
}

// statefulSetUpdatedReplicas is the updatedReplicas value used for the
// readiness check. The agent StatefulSet uses the OnDelete strategy: its pod
// is only replaced when AgentHive restarts it, and a pending restart is
// reported separately (restartPending), not as "not ready". For OnDelete,
// updatedReplicas legitimately stays below replicas until that restart, so
// it doesn't gate readiness. RollingUpdate StatefulSets (capability charts)
// must have every replica updated.
func statefulSetUpdatedReplicas(sts *appsv1.StatefulSet, replicas int32) int32 {
	if sts.Spec.UpdateStrategy.Type == appsv1.OnDeleteStatefulSetStrategyType {
		return replicas
	}
	return sts.Status.UpdatedReplicas
}
