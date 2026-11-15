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
)

// "Restart pending" (issue #48). Editing an instance rewrites the Secrets
// and ConfigMaps its pods consume (env/ssh/registry credentials via
// applyCredentials, passwords and configs via Helm), but a pod only
// references those by name -- the pod template doesn't change, so nothing
// rolls, and env vars from envFrom stay whatever they were when the
// container started. AgentHive deliberately doesn't roll the pod on save
// either (that would kill a live tmux session mid-work); instead it
// reports the instance as restart-pending and lets the admin restart it
// when convenient (Provisioner.Restart).
//
// "Pending" is derived live, never stored: a container is stale when any
// Secret/ConfigMap it consumes was last written after the container
// started. That needs no bookkeeping that could drift -- it stays right
// across edits made straight through the API, AgentHive restarts, and
// pod rollouts that happened for some other reason (an image change, a
// crashed container that came back with fresh env). It relies on writes
// only happening when content actually changes -- see replaceSecret's
// no-op check; Helm already skips unchanged objects.

// restartedAtAnnotation is the same pod-template annotation `kubectl
// rollout restart` sets. Helm's three-way merge leaves it alone on later
// upgrades, since neither the old nor the new chart manifest mentions it.
const restartedAtAnnotation = "kubectl.kubernetes.io/restartedAt"

// RestartState is the restart-related part of an Instance.
type RestartState struct {
	// RestartPending: at least one running container predates a change
	// to a Secret/ConfigMap it consumes.
	RestartPending bool `json:"restartPending"`
	// PendingReasons says what changed, e.g. "Env credentials changed",
	// "Registry credentials changed (buildkitd)". Names only, never values.
	PendingReasons []string `json:"pendingReasons,omitempty"`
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
	var state RestartState
	if spec.Mode == "task" {
		return state
	}
	workloads, err := p.workloadRestartStates(ctx, spec)
	if err != nil {
		return state
	}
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
	return state
}

// workloadRestartStates covers every StatefulSet and Deployment in the
// instance's namespace -- the agent itself plus capability workloads
// like buildkitd and the registry. The namespace holds nothing but this
// instance, so listing it is the full set without a per-capability list
// to keep in sync.
func (p *Provisioner) workloadRestartStates(ctx context.Context, spec StoredSpec) ([]workloadRestartState, error) {
	ns := spec.Name
	stsList, err := p.k8s.AppsV1().StatefulSets(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("listing StatefulSets: %w", err)
	}
	deployList, err := p.k8s.AppsV1().Deployments(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("listing Deployments: %w", err)
	}
	pods, err := p.k8s.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("listing pods: %w", err)
	}

	// Last-change times of every consumed object, fetched once per
	// object across all workloads. Individual Gets rather than a List:
	// listing Secrets would also pull every Helm release-history blob.
	changed := map[objectRef]time.Time{}
	lastChanged := func(ref objectRef) (time.Time, bool) {
		if t, ok := changed[ref]; ok {
			return t, !t.IsZero()
		}
		var meta metav1.ObjectMeta
		var err error
		if ref.kind == "Secret" {
			var s *corev1.Secret
			if s, err = p.k8s.CoreV1().Secrets(ns).Get(ctx, ref.name, metav1.GetOptions{}); err == nil {
				meta = s.ObjectMeta
			}
		} else {
			var c *corev1.ConfigMap
			if c, err = p.k8s.CoreV1().ConfigMaps(ns).Get(ctx, ref.name, metav1.GetOptions{}); err == nil {
				meta = c.ObjectMeta
			}
		}
		if err != nil {
			// Missing (an optional ref) or unreadable: nothing to compare.
			changed[ref] = time.Time{}
			return time.Time{}, false
		}
		t := lastWriteTime(meta)
		changed[ref] = t
		return t, true
	}

	var out []workloadRestartState
	for i := range stsList.Items {
		sts := &stsList.Items[i]
		w := workloadRestartState{kind: "StatefulSet", name: sts.Name, restarting: statefulSetRollingOut(sts)}
		p.fillPending(&w, spec, sts.Spec.Selector, sts.Spec.Template.Spec, pods.Items, lastChanged)
		out = append(out, w)
	}
	for i := range deployList.Items {
		d := &deployList.Items[i]
		w := workloadRestartState{kind: "Deployment", name: d.Name, restarting: deploymentRollingOut(d)}
		p.fillPending(&w, spec, d.Spec.Selector, d.Spec.Template.Spec, pods.Items, lastChanged)
		out = append(out, w)
	}
	return out, nil
}

// fillPending checks each live pod of one workload, container by
// container: a container is stale when an object *it* consumes changed
// after *it* started. Per container rather than per pod, so a sidecar
// that restarted on its own doesn't hide a stale agent container (or
// the other way around).
func (p *Provisioner) fillPending(w *workloadRestartState, spec StoredSpec, selector *metav1.LabelSelector, podSpec corev1.PodSpec, pods []corev1.Pod, lastChanged func(objectRef) (time.Time, bool)) {
	sel, err := metav1.LabelSelectorAsSelector(selector)
	if err != nil || sel.Empty() {
		return
	}
	refs := containerRefs(podSpec)
	seen := map[string]bool{}
	for i := range pods {
		pod := &pods[i]
		if pod.DeletionTimestamp != nil || ownedByJob(pod) || !sel.Matches(labels.Set(pod.Labels)) {
			continue
		}
		for container, started := range containerStartTimes(pod) {
			for _, ref := range refs[container] {
				t, ok := lastChanged(ref)
				// Strictly after: Create writes Secrets and starts pods
				// within the same second, and timestamps are whole
				// seconds.
				if !ok || !t.After(started) {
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
	release := spec.Name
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
	case ref.kind == "Secret" && ref.name == "code-server-auth":
		what = "code-server password"
	case ref.kind == "Secret" && ref.name == "browser-auth":
		what = "Browser password"
	case ref.kind == "ConfigMap" && ref.name == release+"-agent-entrypoint":
		what = "Agent entrypoint scripts"
	case ref.kind == "ConfigMap" && ref.name == release+"-opencode-config":
		what = "opencode config"
	case ref.kind == "ConfigMap" && ref.name == release+"-codex-config":
		what = "Codex config"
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

// Restart rolls this instance's workloads so they pick up current
// Secret/ConfigMap contents. With a restart pending, it restarts exactly
// the workloads that are stale (the agent, buildkitd, ...); with nothing
// pending, it restarts the agent itself. The rollout is the same one
// `kubectl rollout restart` triggers: a new pod-template annotation, so
// the StatefulSet/Deployment controller replaces pods normally.
func (p *Provisioner) Restart(ctx context.Context, name string) (*Instance, error) {
	spec, err := p.store.Get(ctx, name)
	if apierrors.IsNotFound(err) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, fmt.Errorf("loading instance: %w", err)
	}
	if spec.Mode == "task" {
		return nil, ErrRestartTaskMode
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
		targets = []workloadRestartState{{kind: "StatefulSet", name: spec.workloadName()}}
	}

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
		if w.kind == "StatefulSet" {
			_, err = p.k8s.AppsV1().StatefulSets(name).Patch(ctx, w.name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
		} else {
			_, err = p.k8s.AppsV1().Deployments(name).Patch(ctx, w.name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
		}
		if err != nil {
			return nil, fmt.Errorf("restarting %s %s: %w", w.kind, w.name, err)
		}
	}
	return p.toInstance(ctx, *spec), nil
}
