package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/podadditions"
)

// "Restart pending" (issue #48, extended by #56). Editing an instance
// rewrites the Secrets and ConfigMaps its pods consume (env/ssh/registry
// credentials via applyCredentials, passwords and configs via Helm), and
// may also change the pod template (first credential attached, skills
// added/removed, sidecars toggled, image/runtime changes). A pod only
// references those by name, so the template may change but the pod keeps
// running. AgentHive deliberately doesn't roll the pod on save (that
// would kill a live tmux session mid-work); instead it reports the
// instance as restart-pending and lets the admin restart it when
// convenient (Provisioner.Restart).
//
// The agent StatefulSet uses updateStrategy OnDelete
// (charts/agenthive-instance/templates/statefulset.yaml, issue #56) so
// Helm upgrades never roll the pod by themselves. Pending is derived
// live, never stored: a container is stale when any Secret/ConfigMap it
// consumes was last written after the container started, or when the
// pod's controller-revision-hash doesn't match the StatefulSet's
// updateRevision. That needs no bookkeeping that could drift -- it stays
// right across edits made straight through the API, AgentHive restarts,
// and pod rollouts that happened for some other reason. It relies on
// writes only happening when content actually changes -- see
// replaceSecret's no-op check; Helm already skips unchanged objects.

// controllerRevisionHashLabel is the label Kubernetes sets on pods to
// track which ControllerRevision they were created from.
const controllerRevisionHashLabel = "controller-revision-hash"

// restartedAtAnnotation is the same pod-template annotation `kubectl
// rollout restart` sets. Helm's three-way merge leaves it alone on later
// upgrades, since neither the old nor the new chart manifest mentions it.
const restartedAtAnnotation = "kubectl.kubernetes.io/restartedAt"

// podConfigChanged is the pending reason for an OnDelete StatefulSet
// whose pod template has changed but hasn't been applied yet.
const podConfigChanged = "Agent pod configuration changed"

const egressProxySettingChanged = "Egress proxy setting changed"
const egressProxyNoProxyChanged = "Names that skip the proxy changed"

// RestartState is the restart-related part of an Instance.
type RestartState struct {
	// RestartPending: at least one running container predates a change
	// to a Secret/ConfigMap it consumes, or the pod template has
	// changed (OnDelete StatefulSet) and hasn't been applied yet.
	RestartPending bool `json:"restartPending"`
	// PendingReasons says what changed, e.g. "Env credentials changed",
	// "Agent pod configuration changed". Names only, never values.
	PendingReasons    []string `json:"pendingReasons,omitempty"`
	currentAgentImage string
	// Restarting: a rollout of one of this instance's workloads is in
	// progress (typically one Restart started).
	Restarting bool `json:"restarting"`
}

// workloadRestartState is one StatefulSet/Deployment's share of it.
type workloadRestartState struct {
	kind       string // "StatefulSet" or "Deployment"
	name       string
	pending    bool
	reasons    []string
	restarting bool
	// onDelete is true when this StatefulSet uses OnDelete update strategy.
	onDelete bool
	// selector is the pod label selector for StatefulSets (nil for Deployments).
	selector *metav1.LabelSelector
}

// objectRef is one Secret or ConfigMap a container consumes.
type objectRef struct {
	kind string // "Secret" or "ConfigMap"
	name string
}

// computeRestartState reports restart state for a persistent instance.
// Task-mode instances are one-shot Jobs with nothing to restart. Errors
// listing things just mean "can't tell" -- returned as not pending, so a
// transient API error never shows a false badge.
func (p *Provisioner) computeRestartState(ctx context.Context, spec StoredSpec) RestartState {
	return p.computeRestartStateUsing(ctx, spec, p.k8s)
}

func (p *Provisioner) computeRestartStateUsing(ctx context.Context, spec StoredSpec, k8s kubernetes.Interface) RestartState {
	var pvcs *corev1.PersistentVolumeClaimList
	if spec.Mode != "task" {
		pvcs, _ = k8s.CoreV1().PersistentVolumeClaims(spec.Namespace).List(ctx, metav1.ListOptions{})
	}
	return p.computeRestartStateWithPVCsUsing(ctx, spec, pvcs, k8s)
}

func (p *Provisioner) computeRestartStateWithPVCs(ctx context.Context, spec StoredSpec, pvcs *corev1.PersistentVolumeClaimList) RestartState {
	return p.computeRestartStateWithPVCsUsing(ctx, spec, pvcs, p.k8s)
}

func (p *Provisioner) computeRestartStateWithPVCsUsing(ctx context.Context, spec StoredSpec, pvcs *corev1.PersistentVolumeClaimList, k8s kubernetes.Interface) RestartState {
	var state RestartState
	if spec.Mode == "task" {
		return state
	}
	if setting := p.networkPolicySetting.Load(); setting != nil && EffectiveEgressProxy(setting.EgressProxyMode, spec.EgressProxy) != spec.EgressProxyApplied {
		state.RestartPending = true
		state.PendingReasons = append(state.PendingReasons, egressProxySettingChanged)
	}
	noProxyChanged, noProxyErr := p.proxyNoProxyTemplateChanged(ctx, spec, k8s)
	if noProxyErr == nil && noProxyChanged {
		state.RestartPending = true
		state.PendingReasons = append(state.PendingReasons, egressProxyNoProxyChanged)
	}
	workloads, currentAgentImage, err := p.workloadRestartStatesUsing(ctx, spec, k8s)
	if err != nil {
		return state
	}
	state.currentAgentImage = currentAgentImage
	seen := map[string]bool{}
	for _, w := range workloads {
		if w.restarting {
			state.Restarting = true
		}
		if !w.pending {
			continue
		}
		state.RestartPending = true
		for _, r := range w.reasons {
			if !seen[r] {
				seen[r] = true
				state.PendingReasons = append(state.PendingReasons, r)
			}
		}
	}
	if pvcs == nil {
		return state
	}
	claims := map[string]bool{volumeClaimName(spec, "config"): true, volumeClaimName(spec, "data"): true, volumeClaimName(spec, "workspace"): true}
	for i := range pvcs.Items {
		pvc := &pvcs.Items[i]
		if !claims[pvc.Name] {
			continue
		}
		for _, condition := range pvc.Status.Conditions {
			if condition.Type == corev1.PersistentVolumeClaimFileSystemResizePending {
				state.RestartPending = true
				if !seen["Volume resize finishes on restart"] {
					state.PendingReasons = append(state.PendingReasons, "Volume resize finishes on restart")
					seen["Volume resize finishes on restart"] = true
				}
			}
		}
	}
	return state
}

func (p *Provisioner) proxyNoProxyTemplateChanged(ctx context.Context, spec StoredSpec, k8s kubernetes.Interface) (bool, error) {
	if !spec.EgressProxyApplied {
		return false, nil
	}
	sts, err := k8s.AppsV1().StatefulSets(spec.Namespace).Get(ctx, spec.workloadName(), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var actual []string
	for _, container := range sts.Spec.Template.Spec.Containers {
		if container.Name != "agent" {
			continue
		}
		for _, env := range container.Env {
			if env.Name == "NO_PROXY" {
				actual = strings.Split(env.Value, ",")
				break
			}
		}
		break
	}
	expected, err := p.EffectiveNoProxy(ctx, spec)
	if err != nil {
		return false, err
	}
	return strings.Join(actual, ",") != strings.Join(expected, ","), nil
}

// workloadRestartStates covers every StatefulSet and Deployment in the
// instance's namespace -- the agent itself plus capability workloads
// like buildkitd and the registry. The namespace holds nothing but this
// instance, so listing it is the full set without a per-capability list
// to keep in sync.
func (p *Provisioner) workloadRestartStates(ctx context.Context, spec StoredSpec) ([]workloadRestartState, error) {
	workloads, _, err := p.workloadRestartStatesUsing(ctx, spec, p.k8s)
	return workloads, err
}

func (p *Provisioner) workloadRestartStatesUsing(ctx context.Context, spec StoredSpec, k8s kubernetes.Interface) ([]workloadRestartState, string, error) {
	ns := spec.Namespace
	changed := map[objectRef]time.Time{}
	var out []workloadRestartState

	// Process the instance namespace.
	stsList, err := k8s.AppsV1().StatefulSets(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, "", fmt.Errorf("listing StatefulSets: %w", err)
	}
	deployList, err := k8s.AppsV1().Deployments(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, "", fmt.Errorf("listing Deployments: %w", err)
	}
	pods, err := k8s.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, "", fmt.Errorf("listing pods: %w", err)
	}
	lastChanged := lastChangedForNS(ctx, k8s, ns, changed)
	out = appendWorkloads(out, stsList.Items, deployList.Items, pods.Items, spec, lastChanged)
	currentAgentImage := currentAgentContainerImage(spec, stsList.Items, pods.Items)

	// Also process the build namespace when buildkit is enabled, so
	// buildkitd's consumed Secrets (e.g. docker-config) are tracked.
	if spec.BuildkitEnabled {
		buildNS := spec.buildNamespace()
		buildSTS, err := k8s.AppsV1().StatefulSets(buildNS).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, "", fmt.Errorf("listing StatefulSets in build namespace: %w", err)
		}
		buildDeploys, err := k8s.AppsV1().Deployments(buildNS).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, "", fmt.Errorf("listing Deployments in build namespace: %w", err)
		}
		buildPods, err := k8s.CoreV1().Pods(buildNS).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, "", fmt.Errorf("listing pods in build namespace: %w", err)
		}
		buildLastChanged := lastChangedForNS(ctx, k8s, buildNS, changed)
		out = appendWorkloads(out, buildSTS.Items, buildDeploys.Items, buildPods.Items, spec, buildLastChanged)
	}

	return out, currentAgentImage, nil
}

func currentAgentContainerImage(spec StoredSpec, statefulSets []appsv1.StatefulSet, pods []corev1.Pod) string {
	workload := spec.workloadName()
	var templateImage string
	for i := range statefulSets {
		sts := &statefulSets[i]
		if sts.Name != workload {
			continue
		}
		for _, container := range sts.Spec.Template.Spec.Containers {
			if container.Name == "agent" {
				templateImage = container.Image
				break
			}
		}
	}
	podName := workload + "-0"
	for i := range pods {
		pod := &pods[i]
		if pod.Name != podName || pod.DeletionTimestamp != nil {
			continue
		}
		for _, container := range pod.Spec.Containers {
			if container.Name == "agent" && container.Image != "" {
				return container.Image
			}
		}
	}
	return templateImage
}

// lastChangedForNS returns a closure that looks up the last modification
// time of a Secret or ConfigMap in the given namespace, caching results
// in the shared `changed` map.
func (p *Provisioner) lastChangedForNS(ctx context.Context, ns string, changed map[objectRef]time.Time) func(objectRef) (time.Time, bool) {
	return lastChangedForNS(ctx, p.k8s, ns, changed)
}

func lastChangedForNS(ctx context.Context, k8s kubernetes.Interface, ns string, changed map[objectRef]time.Time) func(objectRef) (time.Time, bool) {
	return func(ref objectRef) (time.Time, bool) {
		if t, ok := changed[ref]; ok {
			return t, !t.IsZero()
		}
		var meta metav1.ObjectMeta
		var err error
		if ref.kind == "Secret" {
			var s *corev1.Secret
			if s, err = k8s.CoreV1().Secrets(ns).Get(ctx, ref.name, metav1.GetOptions{}); err == nil {
				meta = s.ObjectMeta
			}
		} else {
			var c *corev1.ConfigMap
			if c, err = k8s.CoreV1().ConfigMaps(ns).Get(ctx, ref.name, metav1.GetOptions{}); err == nil {
				meta = c.ObjectMeta
			}
		}
		if err != nil {
			changed[ref] = time.Time{}
			return time.Time{}, false
		}
		t := lastWriteTime(meta)
		changed[ref] = t
		return t, true
	}
}

// appendWorkloads processes StatefulSets and Deployments, appending their
// restart state to `out`.
func appendWorkloads(out []workloadRestartState, stsItems []appsv1.StatefulSet, deployItems []appsv1.Deployment, pods []corev1.Pod, spec StoredSpec, lastChanged func(objectRef) (time.Time, bool)) []workloadRestartState {
	for i := range stsItems {
		sts := &stsItems[i]
		onDelete := sts.Spec.UpdateStrategy.Type == appsv1.OnDeleteStatefulSetStrategyType
		w := workloadRestartState{kind: "StatefulSet", name: sts.Name, onDelete: onDelete, selector: sts.Spec.Selector}
		if onDelete {
			w.pending, w.reasons, w.restarting = statefulSetOnDeleteState(sts, pods, spec)
		} else {
			w.restarting = statefulSetRollingOut(sts)
		}
		pFillPending(&w, spec, sts.Spec.Selector, sts.Spec.Template.Spec, pods, lastChanged)
		out = append(out, w)
	}
	for i := range deployItems {
		d := &deployItems[i]
		w := workloadRestartState{kind: "Deployment", name: d.Name, restarting: deploymentRollingOut(d)}
		pFillPending(&w, spec, d.Spec.Selector, d.Spec.Template.Spec, pods, lastChanged)
		out = append(out, w)
	}
	return out
}

// pFillPending is fillPending extracted to a package-level function so
// appendWorkloads can call it without a *Provisioner receiver.
func pFillPending(w *workloadRestartState, spec StoredSpec, selector *metav1.LabelSelector, podSpec corev1.PodSpec, pods []corev1.Pod, lastChanged func(objectRef) (time.Time, bool)) {
	sel, err := metav1.LabelSelectorAsSelector(selector)
	if err != nil || sel.Empty() {
		return
	}
	refs := containerRefs(podSpec)
	release := spec.releaseName()
	skillPrefix := release + "-skill-"
	seen := map[string]bool{}
	for i := range pods {
		pod := &pods[i]
		if pod.DeletionTimestamp != nil || ownedByJob(pod) || !sel.Matches(labels.Set(pod.Labels)) {
			continue
		}
		for container, started := range containerStartTimes(pod) {
			for _, ref := range refs[container] {
				if ref.kind == "Secret" && ref.name == fileSecretName(release) {
					continue
				}
				t, ok := lastChanged(ref)
				if !ok || !t.After(started) {
					continue
				}
				// Skill ConfigMap content changes do NOT require a restart:
				// (a) Kubernetes refreshes whole-directory ConfigMap mounts
				// in place (~30 s), and (b) all three agent CLIs hot-reload
				// skill files. A newly attached or removed skill DOES change
				// the pod template (a new volume), and the updateRevision
				// check in statefulSetOnDeleteState already flags that.
				if ref.kind == "ConfigMap" && strings.HasPrefix(ref.name, skillPrefix) {
					continue
				}
				w.pending = true
				reason := pendingReason(ref, spec, w.name)
				if !seen[reason] {
					seen[reason] = true
					w.reasons = append(w.reasons, reason)
				}
			}
		}
	}
}

// statefulSetOnDeleteState computes pending and restarting for an
// OnDelete StatefulSet based on per-pod controller-revision-hash labels
// and the StatefulSet's status. Rules (issue #56):
//
//	pending  = any non-terminating pod has hash != updateRevision, OR
//	           observedGeneration < generation (controller hasn't processed the new spec yet)
//	restarting = any pod has DeletionTimestamp, OR fewer non-terminating
//	             pods than spec.replicas, OR a non-terminating pod has
//	             hash == updateRevision but is not Ready.
func statefulSetOnDeleteState(sts *appsv1.StatefulSet, pods []corev1.Pod, spec StoredSpec) (pending bool, reasons []string, restarting bool) {
	replicas := int32(1)
	if sts.Spec.Replicas != nil {
		replicas = *sts.Spec.Replicas
	}
	updateRev := sts.Status.UpdateRevision
	sel, err := metav1.LabelSelectorAsSelector(sts.Spec.Selector)
	if err != nil || sel.Empty() {
		return
	}

	// observedGeneration < generation: controller hasn't processed the
	// new template yet; updateRevision hasn't been advanced, so pod
	// hashes still match. Treat as pending, not restarting.
	if sts.Status.ObservedGeneration < sts.Generation {
		pending = true
		reasons = append(reasons, podConfigChanged)
	}

	nonTerminating := 0
	for i := range pods {
		pod := &pods[i]
		if ownedByJob(pod) || !sel.Matches(labels.Set(pod.Labels)) {
			continue
		}
		if pod.DeletionTimestamp != nil {
			restarting = true
			continue
		}
		nonTerminating++

		podHash := pod.Labels[controllerRevisionHashLabel]
		if !pending && updateRev != "" && podHash != updateRev {
			pending = true
			reasons = append(reasons, podConfigChanged)
		} else if podHash == updateRev && !podReady(pod) {
			// Pod is on the correct revision but not ready —
			// it's in the middle of a restart.
			restarting = true
		}
	}

	if nonTerminating < int(replicas) {
		restarting = true
	}

	return
}

// podReady checks if the pod's Ready condition is True.
func podReady(pod *corev1.Pod) bool {
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue {
			return true
		}
	}
	return false
}

// containerRefs maps each container (init containers included) to the
// Secrets/ConfigMaps it consumes: envFrom, env valueFrom, and mounted
// secret/configMap/projected volumes.
func containerRefs(podSpec corev1.PodSpec) map[string][]objectRef {
	volumeRefs := map[string][]objectRef{}
	for _, v := range podSpec.Volumes {
		switch {
		case v.Secret != nil:
			volumeRefs[v.Name] = append(volumeRefs[v.Name], objectRef{"Secret", v.Secret.SecretName})
		case v.ConfigMap != nil:
			volumeRefs[v.Name] = append(volumeRefs[v.Name], objectRef{"ConfigMap", v.ConfigMap.Name})
		case v.Projected != nil:
			for _, src := range v.Projected.Sources {
				if src.Secret != nil {
					volumeRefs[v.Name] = append(volumeRefs[v.Name], objectRef{"Secret", src.Secret.Name})
				}
				// kube-root-ca.crt is the cluster's own CA bundle in the
				// service-account token projection, not instance config.
				if src.ConfigMap != nil && src.ConfigMap.Name != "kube-root-ca.crt" {
					volumeRefs[v.Name] = append(volumeRefs[v.Name], objectRef{"ConfigMap", src.ConfigMap.Name})
				}
			}
		}
	}

	out := map[string][]objectRef{}
	containers := append(append([]corev1.Container{}, podSpec.InitContainers...), podSpec.Containers...)
	for _, c := range containers {
		var refs []objectRef
		for _, ef := range c.EnvFrom {
			if ef.SecretRef != nil {
				refs = append(refs, objectRef{"Secret", ef.SecretRef.Name})
			}
			if ef.ConfigMapRef != nil {
				refs = append(refs, objectRef{"ConfigMap", ef.ConfigMapRef.Name})
			}
		}
		for _, e := range c.Env {
			if e.ValueFrom == nil {
				continue
			}
			if e.ValueFrom.SecretKeyRef != nil {
				refs = append(refs, objectRef{"Secret", e.ValueFrom.SecretKeyRef.Name})
			}
			if e.ValueFrom.ConfigMapKeyRef != nil {
				refs = append(refs, objectRef{"ConfigMap", e.ValueFrom.ConfigMapKeyRef.Name})
			}
		}
		for _, m := range c.VolumeMounts {
			refs = append(refs, volumeRefs[m.Name]...)
		}
		out[c.Name] = refs
	}
	return out
}

// containerStartTimes is when each container in pod last started --
// running or (for init containers) already finished. A container still
// waiting to start will pick up current values when it does, so it's
// never stale and isn't listed.
func containerStartTimes(pod *corev1.Pod) map[string]time.Time {
	out := map[string]time.Time{}
	statuses := append(append([]corev1.ContainerStatus{}, pod.Status.InitContainerStatuses...), pod.Status.ContainerStatuses...)
	for _, cs := range statuses {
		switch {
		case cs.State.Running != nil:
			out[cs.Name] = cs.State.Running.StartedAt.Time
		case cs.State.Terminated != nil:
			out[cs.Name] = cs.State.Terminated.StartedAt.Time
		}
	}
	return out
}

// lastWriteTime is the newest managedFields entry -- every create/update/
// patch stamps the writing manager's entry, so its max is when the
// object last actually changed. Falls back to creation time for objects
// without managedFields.
func lastWriteTime(meta metav1.ObjectMeta) time.Time {
	t := meta.CreationTimestamp.Time
	for _, mf := range meta.ManagedFields {
		if mf.Time != nil && mf.Time.After(t) {
			t = mf.Time.Time
		}
	}
	return t
}

func ownedByJob(pod *corev1.Pod) bool {
	for _, o := range pod.OwnerReferences {
		if o.Kind == "Job" {
			return true
		}
	}
	return false
}

// pendingReason is the admin-facing label for a changed object -- known
// AgentHive/chart objects by role, anything else by kind and name.
// Workloads other than the agent's own StatefulSet get a suffix, e.g.
// "(buildkitd)".
func pendingReason(ref objectRef, spec StoredSpec, workload string) string {
	release := spec.releaseName()
	var what string
	switch {
	case ref.kind == "Secret" && ref.name == envSecretName(release):
		what = "Env credentials"
	case ref.kind == "Secret" && ref.name == sshSecretName(release):
		what = "SSH credential"
	case ref.kind == "Secret" && ref.name == dockerConfigSecretName(release):
		what = "Registry credentials"
	case ref.kind == "Secret" && ref.name == spec.serverAuthSecretName():
		what = "Agent password"
	case ref.kind == "Secret" && ref.name == "browser-auth":
		what = "Browser password"
	case ref.kind == "ConfigMap" && ref.name == release+"-agent-entrypoint":
		what = "Agent entrypoint scripts"
	case ref.kind == "ConfigMap" && ref.name == release+"-agent-files":
		what = "agent files"
	case ref.kind == "ConfigMap" && strings.HasPrefix(ref.name, release+"-skill-"):
		what = "Skill " + strings.TrimPrefix(ref.name, release+"-skill-")
	default:
		what = ref.kind + " " + ref.name
	}
	reason := what + " changed"
	if workload != spec.workloadName() {
		reason += " (" + strings.TrimPrefix(workload, release+"-") + ")"
	}
	return reason
}

// statefulSetRollingOut: the controller hasn't caught up with the latest
// spec yet, or some replicas still run the previous revision.
func statefulSetRollingOut(sts *appsv1.StatefulSet) bool {
	replicas := int32(1)
	if sts.Spec.Replicas != nil {
		replicas = *sts.Spec.Replicas
	}
	return sts.Status.ObservedGeneration < sts.Generation ||
		(sts.Status.UpdateRevision != "" && sts.Status.CurrentRevision != sts.Status.UpdateRevision) ||
		sts.Status.UpdatedReplicas < replicas
}

// deploymentRollingOut follows `kubectl rollout status`: done once every
// replica is updated and available -- or once the rollout has given up
// (ProgressDeadlineExceeded), so a pod that never comes up reads as
// Degraded rather than restarting forever.
func deploymentRollingOut(d *appsv1.Deployment) bool {
	for _, c := range d.Status.Conditions {
		if c.Type == appsv1.DeploymentProgressing && c.Reason == "ProgressDeadlineExceeded" {
			return false
		}
	}
	replicas := int32(1)
	if d.Spec.Replicas != nil {
		replicas = *d.Spec.Replicas
	}
	return d.Status.ObservedGeneration < d.Generation ||
		d.Status.UpdatedReplicas < replicas ||
		d.Status.Replicas > d.Status.UpdatedReplicas ||
		d.Status.AvailableReplicas < d.Status.UpdatedReplicas
}

// ErrRestartTaskMode: task-mode instances run a one-shot Job.
var ErrRestartTaskMode = fmt.Errorf("task-mode instances can't be restarted")

// ErrInstanceStopped: the instance is shut down.
var ErrInstanceStopped = fmt.Errorf("instance is stopped; start it first")

// Restart rolls this instance's workloads so they pick up current
// Secret/ConfigMap contents. With a restart pending, it restarts exactly
// the workloads that are stale (the agent, buildkitd, ...); with nothing
// pending, it restarts the agent itself.
//
// For OnDelete StatefulSets (agent pod, issue #56): deletes the live
// pod(s) directly instead of patching the template annotation. The
// controller recreates them from the current template, picking up all
// current Secrets/ConfigMaps.
//
// For Deployments (buildkitd, registry): patches the restartedAt
// annotation as before, triggering a normal rolling replacement.
func (p *Provisioner) Restart(ctx context.Context, id string) (*Instance, error) {
	defer p.invalidateInstanceList()
	releaseProxySwitchLock, err := p.lockAgentProxySwitch(ctx, id)
	if err != nil {
		return nil, err
	}
	defer releaseProxySwitchLock()
	spec, err := p.store.GetByID(ctx, id)
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, fmt.Errorf("loading instance: %w", err)
	}
	if spec.onHold() {
		return nil, ErrRestoreHold
	}
	if spec.notDeployed() {
		return nil, ErrNotDeployed
	}
	if spec.Mode == "task" {
		return nil, ErrRestartTaskMode
	}
	if spec.Provisioning {
		return nil, ErrProvisioning
	}
	if spec.Stopped {
		return nil, ErrInstanceStopped
	}
	desiredProxy, err := p.effectiveEgressProxy(ctx, *spec)
	if err != nil {
		return nil, fmt.Errorf("resolving egress proxy setting: %w", err)
	}
	proxyChanged := desiredProxy != spec.EgressProxyApplied
	var noProxyChanged bool
	if !proxyChanged {
		noProxyChanged, err = p.proxyNoProxyTemplateChanged(ctx, *spec, p.k8s)
		if err != nil {
			return nil, fmt.Errorf("checking proxy bypass list: %w", err)
		}
	}
	if proxyChanged || noProxyChanged {
		cancel := func() (func(), error) {
			release, err := p.lockAgentTaskState(ctx, id)
			if err != nil {
				return nil, err
			}
			if err := p.cancelActiveTaskUnlocked(ctx, id, "cancelled: agent restarted by "+firstNonEmpty(ActorFrom(ctx), "user")); err != nil {
				release()
				return nil, fmt.Errorf("cancelling agent task before proxy switch: %w", err)
			}
			return release, nil
		}
		if err := p.applyEgressProxySwitchAfterRender(ctx, *spec, desiredProxy, cancel); err != nil {
			return nil, err
		}
		spec, err = p.store.GetByID(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("loading instance after egress proxy switch: %w", err)
		}
	}
	if spec.EgressProxyApplied || desiredProxy {
		cr, err := p.store.GetCR(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("loading last proxy reconciliation request: %w", err)
		}
		if requestID := cr.Annotations[requestAnnotation]; requestID != "" {
			if _, err := p.store.WaitForRequest(ctx, id, requestID); err != nil {
				return nil, fmt.Errorf("waiting for the last proxy reconciliation: %w", err)
			}
		}
		if err := p.ensureNetworkPoliciesForSpec(ctx, *spec); err != nil {
			return nil, fmt.Errorf("applying egress proxy policies before restart: %w", err)
		}
	}
	releaseTaskLock, err := p.lockAgentTaskState(ctx, id)
	if err != nil {
		return nil, err
	}
	defer releaseTaskLock()
	if err := p.cancelActiveTaskUnlocked(ctx, id, "cancelled: agent restarted by "+firstNonEmpty(ActorFrom(ctx), "user")); err != nil {
		return nil, fmt.Errorf("cancelling agent task before restart: %w", err)
	}

	workloads, err := p.workloadRestartStates(ctx, *spec)
	if err != nil {
		return nil, err
	}
	var targets []workloadRestartState
	for _, w := range workloads {
		if w.pending {
			targets = append(targets, w)
		}
	}
	if len(targets) == 0 {
		// Nothing pending — restart the agent directly. Need to look up
		// the StatefulSet to know if it's OnDelete and get its selector.
		sts, getErr := p.k8s.AppsV1().StatefulSets(spec.Namespace).Get(ctx, spec.workloadName(), metav1.GetOptions{})
		if getErr != nil && !apierrors.IsNotFound(getErr) {
			return nil, fmt.Errorf("looking up agent StatefulSet: %w", getErr)
		}
		onDelete := getErr == nil && sts.Spec.UpdateStrategy.Type == appsv1.OnDeleteStatefulSetStrategyType
		var sel *metav1.LabelSelector
		if getErr == nil {
			sel = sts.Spec.Selector
		}
		targets = []workloadRestartState{{kind: "StatefulSet", name: spec.workloadName(), onDelete: onDelete, selector: sel}}
	}
	// Annotation patch for Deployments and any RollingUpdate StatefulSet;
	// OnDelete StatefulSets are restarted by deleting their pods instead.
	patch, err := json.Marshal(map[string]interface{}{
		"spec": map[string]interface{}{
			"template": map[string]interface{}{
				"metadata": map[string]interface{}{
					"annotations": map[string]string{
						restartedAtAnnotation: time.Now().Format(time.RFC3339),
					},
				},
			},
		},
	})
	if err != nil {
		return nil, err
	}

	for _, w := range targets {
		if w.kind == "StatefulSet" && w.onDelete {
			// OnDelete StatefulSet: delete the live pod(s) directly.
			// The controller recreates them from the current template.
			sel := w.selector
			if sel == nil {
				// Fallback path: look up the selector from the StatefulSet.
				sts, getErr := p.k8s.AppsV1().StatefulSets(spec.Namespace).Get(ctx, w.name, metav1.GetOptions{})
				if getErr != nil {
					return nil, fmt.Errorf("getting StatefulSet %s: %w", w.name, getErr)
				}
				sel = sts.Spec.Selector
			}
			selParsed, err := metav1.LabelSelectorAsSelector(sel)
			if err != nil {
				return nil, fmt.Errorf("parsing StatefulSet %s selector: %w", w.name, err)
			}
			if err := p.deleteAgentPods(ctx, spec.Namespace, selParsed); err != nil {
				return nil, fmt.Errorf("deleting agent pods: %w", err)
			}
		} else if w.kind == "StatefulSet" {
			// RollingUpdate StatefulSet: patch annotation.
			_, err = p.k8s.AppsV1().StatefulSets(spec.Namespace).Patch(ctx, w.name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
			if err != nil {
				return nil, fmt.Errorf("restarting StatefulSet %s: %w", w.name, err)
			}
		} else {
			// Deployment: patch annotation.
			_, err = p.k8s.AppsV1().Deployments(spec.Namespace).Patch(ctx, w.name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
			if err != nil {
				return nil, fmt.Errorf("restarting Deployment %s: %w", w.name, err)
			}
		}
	}
	return p.toInstance(ctx, *spec), nil
}

func (p *Provisioner) applyEgressProxySwitch(ctx context.Context, current StoredSpec, enabled bool) error {
	return p.applyEgressProxySwitchAfterRender(ctx, current, enabled, nil)
}

func (p *Provisioner) applyEgressProxySwitchAfterRender(ctx context.Context, current StoredSpec, enabled bool, afterRender func() (func(), error)) error {
	if p.helm == nil {
		return fmt.Errorf("rendering egress proxy switch: Helm installer is unavailable")
	}
	next := current
	next.EgressProxyApplied = enabled
	shared, err := p.loadRenderInputs(ctx)
	if err != nil {
		return fmt.Errorf("loading chart settings for egress proxy switch: %w", err)
	}
	inputs := p.specRenderInputs(ctx, next, shared, p.credentialMetadata(ctx))
	pending, err := p.store.ReadPendingCredentials(ctx, next.ID)
	if err != nil {
		return err
	}
	serverPassword, err := p.resolvePassword(ctx, pending.Server, func(ctx context.Context, _ string) (string, bool) {
		return p.existingServerPassword(ctx, next)
	}, next.Namespace)
	if err != nil {
		return err
	}
	browserPassword, err := p.resolvePassword(ctx, pending.Browser, p.existingBrowserPassword, next.Namespace)
	if err != nil {
		return err
	}
	skills, err := p.resolveCustomSkills(ctx, next.CustomSkills)
	if err != nil {
		return err
	}
	values, err := p.buildValues(ctx, next, inputs, serverPassword, browserPassword, skills)
	if err != nil {
		return err
	}
	psaLevel, _ := podSecurityFor(next)
	extAdditions, extSkills, _, extErrors := p.buildExtensionAdditions(ctx, next)
	if len(extErrors) > 0 {
		return fmt.Errorf("extension capability error: %s", extErrors[0])
	}
	if len(extSkills) > 0 {
		if skillsMap, ok := values["skills"].(map[string]interface{}); ok {
			for name, content := range extSkills {
				skillsMap[name] = map[string]interface{}{"enabled": true, "content": content}
			}
		}
	}
	renderer := configureEgressProxyRenderer(podadditions.NewPostRenderer(next.Namespace, psaLevel, extAdditions, p.k8s), values)
	if _, err := p.helm.Render(ctx, next.Namespace, next.releaseName(), values, renderer); err != nil {
		return fmt.Errorf("rendering egress proxy switch: %w", err)
	}
	var releaseAfterRender func()
	if afterRender != nil {
		releaseAfterRender, err = afterRender()
		if err != nil {
			return fmt.Errorf("cancelling agent task before proxy switch: %w", err)
		}
	}
	reqID, err := newRequestID()
	if err != nil {
		if releaseAfterRender != nil {
			releaseAfterRender()
		}
		return err
	}
	if err := p.store.UpdateStatus(ctx, next.ID, func(status *v1alpha1.AgentInstanceStatus) {
		status.EgressProxyApplied = enabled
	}); err != nil {
		if releaseAfterRender != nil {
			releaseAfterRender()
		}
		return fmt.Errorf("saving applied egress proxy setting: %w", err)
	}
	if err := p.store.SaveSpec(ctx, current, reqID); err != nil {
		if releaseAfterRender != nil {
			releaseAfterRender()
		}
		return fmt.Errorf("requesting egress proxy reconciliation: %w", err)
	}
	if releaseAfterRender != nil {
		releaseAfterRender()
	}
	rollback := func(cause error) error {
		rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		idErr := p.store.UpdateStatus(rollbackCtx, current.ID, func(status *v1alpha1.AgentInstanceStatus) {
			status.EgressProxyApplied = current.EgressProxyApplied
		})
		policyErr := p.ensureNetworkPoliciesForSpec(rollbackCtx, current)
		requestErr := error(nil)
		if idErr == nil && policyErr == nil {
			rollbackID, newErr := newRequestID()
			if newErr == nil {
				newErr = p.store.SaveSpec(rollbackCtx, current, rollbackID)
			}
			requestErr = newErr
		}
		if idErr != nil || policyErr != nil || requestErr != nil {
			return fmt.Errorf("%w (rollback applied state: save=%v, policies=%v, request=%v)", cause, idErr, policyErr, requestErr)
		}
		return cause
	}
	if err := p.ensureNetworkPoliciesForSpec(ctx, next); err != nil {
		return rollback(fmt.Errorf("applying egress proxy network policies: %w", err))
	}
	if _, err := p.finishRequest(ctx, next, reqID, true); err != nil {
		return rollback(fmt.Errorf("applying egress proxy chart settings: %w", err))
	}
	return nil
}

// RefreshInstanceAccessKey restarts the workload after rotating the
// Secret-backed environment value. Task workloads are owned by Jobs, so
// deleting their pods lets the Job controller recreate them with the new
// Secret; persistent workloads use the standard restart path.
func (p *Provisioner) RefreshInstanceAccessKey(ctx context.Context, id string) error {
	spec, err := p.GetStoredSpecByID(ctx, id)
	if err != nil {
		return err
	}
	if spec.Mode != "task" {
		_, err := p.Restart(ctx, id)
		return err
	}
	pods, err := p.k8s.CoreV1().Pods(spec.Namespace).List(ctx, metav1.ListOptions{LabelSelector: instanceIDLabel + "=" + spec.ID})
	if err != nil {
		return fmt.Errorf("listing task pods for key refresh: %w", err)
	}
	for i := range pods.Items {
		if err := p.k8s.CoreV1().Pods(spec.Namespace).Delete(ctx, pods.Items[i].Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("restarting task pod %q after key rotation: %w", pods.Items[i].Name, err)
		}
	}
	return nil
}

// deleteAgentPods deletes all non-Job pods in ns matching sel, so the
// OnDelete StatefulSet controller recreates them from the current
// template. Uses a normal delete (graceful) so the kubelet can confirm
// containers stopped before the controller creates a replacement —
// preserving the RWO PVC exclusivity guarantee.
func (p *Provisioner) deleteAgentPods(ctx context.Context, ns string, sel labels.Selector) error {
	pods, err := p.k8s.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: sel.String()})
	if err != nil {
		return fmt.Errorf("listing agent pods: %w", err)
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		if ownedByJob(pod) {
			continue
		}
		if err := p.k8s.CoreV1().Pods(ns).Delete(ctx, pod.Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("deleting pod %s: %w", pod.Name, err)
		}
	}
	return nil
}
