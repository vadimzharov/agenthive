package instances

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// computeStatus derives a live Phase (and a human-readable message) for one
// instance. The controller's observed status is authoritative once available;
// direct cluster reads are only a fallback before the first observation.
func computeStatus(ctx context.Context, client kubernetes.Interface, spec StoredSpec) (Phase, string) {
	if spec.WorkloadPhase != "" || spec.Provisioning || spec.Deleting {
		return phaseFor(spec, Phase(spec.WorkloadPhase), spec.WorkloadMessage)
	}
	live, msg := computeLiveStatus(ctx, client, spec)
	return phaseFor(spec, live, msg)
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
	case spec.Provisioning && spec.ReconcileError != "":
		return PhaseFailed, "creating failed (retrying; edit the instance to fix it, or delete it): " + spec.ReconcileError
	case spec.Provisioning:
		return PhaseProvisioning, "being created"
	case spec.RequestID != spec.ObservedRequest:
		return PhaseUpdating, "applying the latest change"
	}
	if spec.ReconcileError != "" && (workload == PhaseRunning || workload == PhaseProvisioning || workload == PhaseDegraded) {
		return PhaseDegraded, "the last change failed to apply (retrying; edit again to fix it): " + spec.ReconcileError
	}
	if workload == "" {
		return PhaseUnknown, "not observed yet"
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
	name      string
	namespace string
	kind      string
	capability string
}

type workloadState struct {
	workloadKind
	replicas          int32
	observedGeneration int64
	updatedReplicas   int32
	readyReplicas     int32
	selector          map[string]string
}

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

// computePersistentWorkloadsReady is the direct-client fallback used before
// the controller has recorded its first observation.
func computePersistentWorkloadsReady(ctx context.Context, clientset kubernetes.Interface, spec StoredSpec) (Phase, string) {
	workloads := baseWorkloads(spec)
	states := make([]workloadState, 0, len(workloads))
	for _, w := range workloads {
		state, err := getWorkloadState(ctx, clientset, w)
		if err != nil {
			if apierrors.IsNotFound(err) {
				if _, nsErr := clientset.CoreV1().Namespaces().Get(ctx, w.namespace, metav1.GetOptions{}); apierrors.IsNotFound(nsErr) {
					return PhaseProvisioning, fmt.Sprintf("starting: %s namespace not created yet", w.name)
				}
				return PhaseProvisioning, fmt.Sprintf("starting: %s 0/1 ready", w.name)
			}
			return PhaseUnknown, fmt.Sprintf("checking %s: %v", w.name, err)
		}
		states = append(states, state)
	}
	return aggregateWorkloadStates(ctx, clientset, states)
}

func baseWorkloads(spec StoredSpec) []workloadKind {
	workloads := []workloadKind{{name: spec.workloadName(), namespace: spec.Namespace, kind: "StatefulSet"}}
	if spec.BuildkitEnabled {
		workloads = append(workloads, workloadKind{name: spec.releaseName() + "-buildkitd", namespace: spec.buildNamespace(), kind: "Deployment"})
	}
	if spec.RegistryEnabled {
		workloads = append(workloads, workloadKind{name: "registry", namespace: spec.Namespace + "-registry", kind: "Deployment", capability: "registry"})
	}
	return workloads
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
		return workloadState{workloadKind: w, replicas: replicas, observedGeneration: dep.Status.ObservedGeneration, updatedReplicas: dep.Status.UpdatedReplicas, readyReplicas: dep.Status.ReadyReplicas, selector: dep.Spec.Selector.MatchLabels}, nil
	case "StatefulSet":
		sts, err := clientset.AppsV1().StatefulSets(w.namespace).Get(ctx, w.name, metav1.GetOptions{})
		if err != nil {
			return workloadState{}, err
		}
		replicas := int32(1)
		if sts.Spec.Replicas != nil {
			replicas = *sts.Spec.Replicas
		}
		return workloadState{workloadKind: w, replicas: replicas, observedGeneration: sts.Status.ObservedGeneration, updatedReplicas: sts.Status.UpdatedReplicas, readyReplicas: sts.Status.ReadyReplicas, selector: sts.Spec.Selector.MatchLabels}, nil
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
		if w.capability == "" && w.name != "" && strings.HasSuffix(w.name, "-buildkitd") {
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
	if state.replicas == 0 || (state.observedGeneration > 0 && state.observedGeneration >= 1 && state.updatedReplicas == state.replicas && state.readyReplicas == state.replicas) {
		return PhaseRunning, ""
	}
	name := state.name
	if state.observedGeneration == 0 || state.updatedReplicas < state.replicas || state.readyReplicas < state.replicas {
		pods, err := clientset.CoreV1().Pods(state.namespace).List(ctx, metav1.ListOptions{LabelSelector: labels.Set(state.selector).String()})
		if err != nil {
			return PhaseUnknown, fmt.Sprintf("checking %s pods: %v", name, err)
		}
		for i := range pods.Items {
			pod := &pods.Items[i]
			reason := podReason(pod)
			if !podStarting(pod, time.Now()) && reason != "" {
				return PhaseDegraded, fmt.Sprintf("%s: %s", name, reason)
			}
			if reason == "" && pod.Status.Phase != corev1.PodRunning {
				return PhaseProvisioning, fmt.Sprintf("starting: %s %d/%d ready", name, state.readyReplicas, state.replicas)
			}
		}
	}
	return PhaseProvisioning, fmt.Sprintf("starting: %s %d/%d ready", name, state.readyReplicas, state.replicas)
}

// controllerPersistentWorkloads lists Deployments and StatefulSets from the
// controller-runtime cache, one list per known workload namespace and kind.
func controllerPersistentWorkloads(ctx context.Context, p *Provisioner, spec StoredSpec) ([]workloadState, string, error) {
	workloads := baseWorkloads(spec)
	capabilities := make(map[string]string)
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
			if err == nil && cap.Spec.Namespace != nil && cap.Spec.ShortName != "" {
				namespace := capabilityNamespaceName(spec.Namespace, cap.Spec.ShortName)
				capabilities[namespace] = cap.Spec.ShortName
			}
		}
	}
	for namespace, capability := range capabilities {
		if capability == "registry" && spec.RegistryEnabled {
			continue
		}
		depList := &appsv1.DeploymentList{}
		stsList := &appsv1.StatefulSetList{}
		if p.workloadClient == nil {
			continue
		}
		if err := p.workloadClient.List(ctx, depList, client.InNamespace(namespace)); err != nil {
			return nil, "", fmt.Errorf("listing %s Deployments: %w", capability, err)
		}
		if err := p.workloadClient.List(ctx, stsList, client.InNamespace(namespace)); err != nil {
			return nil, "", fmt.Errorf("listing %s StatefulSets: %w", capability, err)
		}
		for i := range depList.Items {
			dep := &depList.Items[i]
			workloads = append(workloads, workloadKind{name: dep.Name, namespace: namespace, kind: "Deployment", capability: capability})
		}
		for i := range stsList.Items {
			sts := &stsList.Items[i]
			workloads = append(workloads, workloadKind{name: sts.Name, namespace: namespace, kind: "StatefulSet", capability: capability})
		}
	}

	states := make([]workloadState, 0, len(workloads))
	byNamespace := make(map[string]map[string]workloadState)
	for _, w := range workloads {
		if _, ok := byNamespace[w.namespace]; ok {
			continue
		}
		byNamespace[w.namespace] = make(map[string]workloadState)
		if p.workloadClient == nil {
			continue
		}
		switch w.kind {
		case "Deployment":
			list := &appsv1.DeploymentList{}
			if err := p.workloadClient.List(ctx, list, client.InNamespace(w.namespace)); err != nil {
				return nil, "", fmt.Errorf("listing Deployments in %s: %w", w.namespace, err)
			}
			for i := range list.Items {
				dep := &list.Items[i]
				replicas := int32(1)
				if dep.Spec.Replicas != nil {
					replicas = *dep.Spec.Replicas
				}
				byNamespace[w.namespace][dep.Name] = workloadState{workloadKind: workloadKind{name: dep.Name, namespace: dep.Namespace, kind: "Deployment", capability: w.capability}, replicas: replicas, observedGeneration: dep.Status.ObservedGeneration, updatedReplicas: dep.Status.UpdatedReplicas, readyReplicas: dep.Status.ReadyReplicas, selector: dep.Spec.Selector.MatchLabels}
			}
		case "StatefulSet":
			list := &appsv1.StatefulSetList{}
			if err := p.workloadClient.List(ctx, list, client.InNamespace(w.namespace)); err != nil {
				return nil, "", fmt.Errorf("listing StatefulSets in %s: %w", w.namespace, err)
			}
			for i := range list.Items {
				sts := &list.Items[i]
				replicas := int32(1)
				if sts.Spec.Replicas != nil {
					replicas = *sts.Spec.Replicas
				}
				byNamespace[w.namespace][sts.Name] = workloadState{workloadKind: workloadKind{name: sts.Name, namespace: sts.Namespace, kind: "StatefulSet", capability: w.capability}, replicas: replicas, observedGeneration: sts.Status.ObservedGeneration, updatedReplicas: sts.Status.UpdatedReplicas, readyReplicas: sts.Status.ReadyReplicas, selector: sts.Spec.Selector.MatchLabels}
			}
		}
	}
	for _, w := range workloads {
		state, ok := byNamespace[w.namespace][w.name]
		if !ok {
			if _, err := p.k8s.CoreV1().Namespaces().Get(ctx, w.namespace, metav1.GetOptions{}); apierrors.IsNotFound(err) {
				return nil, fmt.Sprintf("starting: %s namespace not created yet", displayWorkloadName(w)), nil
			}
			return nil, fmt.Sprintf("starting: %s 0/1 ready", displayWorkloadName(w)), nil
		}
		states = append(states, state)
	}
	return states, "", nil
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

func findTaskPod(ctx context.Context, client kubernetes.Interface, spec StoredSpec) (*corev1.Pod, error) {
	job, jobErr := client.BatchV1().Jobs(spec.Namespace).Get(ctx, spec.taskJobName(), metav1.GetOptions{})
	pods, err := client.CoreV1().Pods(spec.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "job-name=" + spec.taskJobName(),
	})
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

func computeTaskStatus(ctx context.Context, client kubernetes.Interface, spec StoredSpec) (Phase, string) {
	switch spec.TaskStatus {
	case "Succeeded":
		return PhaseSucceeded, ""
	case "Failed":
		return PhaseFailed, ""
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
