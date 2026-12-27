package instances

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/workqueue"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/backup"
	"github.com/vadimzharov/agenthive/internal/podadditions"
)

// ErrNamespaceTerminating is returned by finalize when a namespace is still
// terminating. The controller requeues; the record stays in Deleting phase
// until all namespaces are gone (#293).
var ErrNamespaceTerminating = errors.New("namespace is still terminating")

// The AgentInstance controller (issue #140, docs/design/operator.md).
//
// The API validates a change, writes it to the CR's spec with a request ID
// annotation, and waits; this controller applies it to the cluster and
// reports back in status. Because the intent is stored before any work
// starts, an AgentHive restart in the middle of a create, edit or delete
// no longer orphans anything: the controller resumes it (#108).
//
// It acts only on new work -- a request it hasn't handled, a spec
// generation it hasn't applied (a kubectl edit), an earlier failure, an
// unfinished create, or a deletion. There's no periodic re-render and no
// drift correction, so a restart or resync never quietly applies fleet
// settings or custom-skill content that today only reach an instance when
// it's edited.

const (
	// controllerRetryBase/Max bound the backoff between failed attempts.
	controllerRetryBase = 5 * time.Second
	controllerRetryMax  = 10 * time.Minute
	// namespaceGoneRequeue is how often a create waits for a namespace
	// from an earlier attempt to finish terminating.
	namespaceGoneRequeue = 5 * time.Second
	// uninitializedGrace is how long a new record may go without its
	// initial status before the controller writes it itself.
	uninitializedGrace = time.Minute
	// maxReconcileErrorLen keeps status small.
	maxReconcileErrorLen = 4096
)

// SetupController registers the AgentInstance controller with mgr.
func (p *Provisioner) SetupController(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		Named("agentinstance").
		For(&v1alpha1.AgentInstance{}, builder.WithPredicates(workChanged())).
		// The agents' workloads, by their instance-ID label (#141): every
		// change re-observes the instance's phase.
		Watches(&appsv1.StatefulSet{}, p.workloadToInstance()).
		Watches(&appsv1.Deployment{}, p.workloadToInstance()).
		Watches(&batchv1.Job{}, p.workloadToInstance()).
		WithOptions(controller.Options{
			MaxConcurrentReconciles: 4,
			RateLimiter:             workqueue.NewTypedItemExponentialFailureRateLimiter[reconcile.Request](controllerRetryBase, controllerRetryMax),
		}).
		Complete(&instanceReconciler{p: p})
}

// workChanged lets through only the updates that can mean new work. Status
// writes (the controller's own) don't, so a failing attempt doesn't
// re-trigger itself; retries go through the rate limiter instead.
func workChanged() predicate.Predicate {
	return predicate.Funcs{
		CreateFunc:  func(event.CreateEvent) bool { return true },
		DeleteFunc:  func(event.DeleteEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return true },
		UpdateFunc: func(e event.UpdateEvent) bool {
			o, n := e.ObjectOld, e.ObjectNew
			return o.GetGeneration() != n.GetGeneration() ||
				o.GetAnnotations()[requestAnnotation] != n.GetAnnotations()[requestAnnotation] ||
				(o.GetDeletionTimestamp() == nil) != (n.GetDeletionTimestamp() == nil) ||
				!slices.Equal(o.GetFinalizers(), n.GetFinalizers())
		},
	}
}

const agentRunWorkers = 8

const taskReadinessRequeue = 30 * time.Second

// SetupAgentRunController registers the independent task/run controller.
func (p *Provisioner) SetupAgentRunController(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		Named("agentrun").
		For(&v1alpha1.AgentInstance{}, builder.WithPredicates(taskWorkChanged())).
		Watches(&appsv1.StatefulSet{}, p.workloadToInstance()).
		WithOptions(controller.Options{
			MaxConcurrentReconciles: agentRunWorkers,
			RateLimiter:             workqueue.NewTypedItemExponentialFailureRateLimiter[reconcile.Request](time.Second, time.Minute),
		}).
		Complete(&agentRunReconciler{p: p})
}

func taskWorkChanged() predicate.Predicate {
	return predicate.Funcs{
		CreateFunc:  func(event.CreateEvent) bool { return true },
		DeleteFunc:  func(event.DeleteEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return true },
		UpdateFunc: func(e event.UpdateEvent) bool {
			oldCR, oldOK := e.ObjectOld.(*v1alpha1.AgentInstance)
			newCR, newOK := e.ObjectNew.(*v1alpha1.AgentInstance)
			if !oldOK || !newOK {
				return false
			}
			return oldCR.Annotations[taskNudgeAnnotation] != newCR.Annotations[taskNudgeAnnotation] ||
				(!tasksMayRun(oldCR) && tasksMayRun(newCR))
		},
	}
}

type agentRunReconciler struct{ p *Provisioner }

func (r *agentRunReconciler) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	if req.Namespace != r.p.store.namespace {
		return reconcile.Result{}, nil
	}
	release, ok := r.p.tryAgentReconcileLock(req.Name)
	if !ok {
		return reconcile.Result{RequeueAfter: taskTransitionRequeue}, nil
	}
	defer release()
	stateRelease, err := r.p.lockAgentTaskState(ctx, req.Name)
	if err != nil {
		return reconcile.Result{}, err
	}
	defer stateRelease()
	cr, err := r.p.store.GetCR(ctx, req.Name)
	if errors.Is(err, ErrNotFound) {
		return reconcile.Result{}, nil
	}
	if err != nil {
		return reconcile.Result{}, err
	}
	if !tasksMayRun(cr) {
		if tasksMayRetryReadiness(cr) {
			return reconcile.Result{RequeueAfter: taskReadinessRequeue}, nil
		}
		return reconcile.Result{}, nil
	}
	_, result, err := (&instanceReconciler{p: r.p}).reconcileTasks(ctx, cr)
	return result, err
}

func tasksMayRetryReadiness(cr *v1alpha1.AgentInstance) bool {
	return cr.DeletionTimestamp == nil && !cr.Spec.Stopped && cr.Annotations[backup.HoldAnnotation] == "" &&
		(cr.Status.CreatedAt == nil || cr.Status.Provisioning ||
			cr.Annotations[requestAnnotation] != cr.Status.ObservedRequest || cr.Generation != cr.Status.ObservedGeneration)
}

func tasksMayRun(cr *v1alpha1.AgentInstance) bool {
	return cr.DeletionTimestamp == nil && !cr.Spec.Stopped && cr.Annotations[backup.HoldAnnotation] == "" && slices.Contains(cr.Finalizers, teardownFinalizer) &&
		cr.Status.CreatedAt != nil && !cr.Status.Provisioning &&
		cr.Annotations[requestAnnotation] == cr.Status.ObservedRequest &&
		cr.Generation == cr.Status.ObservedGeneration && cr.Status.ReconcileError == ""
}

type instanceReconciler struct{ p *Provisioner }

func (r *instanceReconciler) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	p := r.p
	if req.Namespace != p.store.namespace {
		return reconcile.Result{}, nil
	}
	release, ok := p.tryAgentReconcileLock(req.Name)
	if !ok {
		return reconcile.Result{RequeueAfter: taskTransitionRequeue}, nil
	}
	defer release()
	// Read straight from the API server, not the cache: the API waits on
	// what this writes, and the cache can lag behind its own writes.
	cr, err := p.store.GetCR(ctx, req.Name)
	if errors.Is(err, ErrNotFound) {
		return reconcile.Result{}, nil
	}
	if err != nil {
		return reconcile.Result{}, err
	}
	if cr.DeletionTimestamp != nil {
		err := r.finalize(ctx, cr)
		if errors.Is(err, ErrNamespaceTerminating) {
			return reconcile.Result{RequeueAfter: namespaceGoneRequeue}, nil
		}
		return reconcile.Result{}, err
	}
	// A record restored from a backup (#994) is connected, or marked Not
	// deployed, before anything else: it has no finalizer yet and nothing
	// of it may be rendered.
	if handled, res, err := r.reconcileRestored(ctx, cr); handled {
		return res, err
	}
	if err := p.store.EnsureFinalizer(ctx, cr); err != nil {
		return reconcile.Result{}, err
	}

	request := cr.Annotations[requestAnnotation]
	st := cr.Status
	// The Store writes a new record's status (provisioning, createdAt) in
	// a second call right after creating it -- the API server ignores
	// status on create. Until then a new instance would look like an
	// existing one and get the update path, which skips create-only steps
	// such as restoring a saved config. So wait for it; if it never comes
	// (the API died between the two writes), write it here.
	if st.CreatedAt == nil && request != "" {
		if age := time.Since(cr.CreationTimestamp.Time); age < uninitializedGrace {
			return reconcile.Result{RequeueAfter: time.Second}, nil
		}
		// A restored record has no status, but its namespace may still hold
		// the agent created by the original record. Adopt only that namespace.
		ns, nsErr := p.k8s.CoreV1().Namespaces().Get(ctx, cr.Spec.Namespace, metav1.GetOptions{})
		if nsErr != nil && !apierrors.IsNotFound(nsErr) {
			return reconcile.Result{}, nsErr
		}
		if nsErr == nil && ns.DeletionTimestamp != nil {
			return reconcile.Result{RequeueAfter: namespaceGoneRequeue}, nil
		}
		if nsErr == nil && ns.Labels[instanceIDLabel] == cr.Name {
			log.Printf("controller: instance %q (%s): adopting the existing namespace of a re-created record", cr.Spec.Name, cr.Name)
			created := cr.CreationTimestamp
			sandboxNamespace := ""
			spec := crToSpec(cr)
			if spec.K8sSandboxEnabled {
				if sandbox, getErr := p.k8s.CoreV1().Namespaces().Get(ctx, spec.sandboxNamespace(), metav1.GetOptions{}); getErr == nil && sandbox.Labels[instanceIDLabel] == cr.Name && sandbox.Labels["agenthive.io/capability"] == "k8s-sandbox" {
					sandboxNamespace = sandbox.Name
				} else if getErr != nil && !apierrors.IsNotFound(getErr) {
					return reconcile.Result{}, getErr
				}
			}
			err := p.store.UpdateStatus(ctx, cr.Name, func(s *v1alpha1.AgentInstanceStatus) {
				s.Provisioning = false
				s.CreatedAt = &created
				s.SandboxNamespace = sandboxNamespace
				if cr.Spec.Mode == "task" {
					s.ObservedTaskRun = EffectiveTaskRun(crToSpec(cr).TaskRun)
				}
				apiMeta.SetStatusCondition(&s.Conditions, metav1.Condition{Type: "Adopted", Status: metav1.ConditionTrue, Reason: "ExistingNamespace", Message: "Adopted the existing agent namespace after the record was re-created", ObservedGeneration: cr.Generation})
			})
			return reconcile.Result{Requeue: true}, err
		}
		log.Printf("controller: instance %q (%s): its record was never initialized; initializing it as a create", cr.Spec.Name, cr.Name)
		created := cr.CreationTimestamp
		return reconcile.Result{Requeue: true}, p.store.UpdateStatus(ctx, cr.Name, func(s *v1alpha1.AgentInstanceStatus) {
			s.Provisioning = true
			s.CreatedAt = &created
			if cr.Spec.Mode == "task" && s.TaskStatus == "" {
				s.TaskStatus = "Running"
			}
		})
	}
	if err := p.recordLastRunAgentImage(ctx, cr); err != nil {
		return reconcile.Result{}, fmt.Errorf("recording last-run agent image: %w", err)
	}
	if !st.Provisioning && request == st.ObservedRequest && cr.Generation == st.ObservedGeneration && st.ReconcileError == "" {
		// Nothing to apply; a watched workload (or the CR) changed.
		observeResult, observeErr := p.observeResult(ctx, cr.Name)
		if observeErr != nil {
			return observeResult, observeErr
		}
		return observeResult, nil
	}

	spec := crToSpec(cr)
	var res applyResult
	if st.Provisioning {
		res, err = p.applyCreate(ctx, cr, spec)
	} else if spec.Mode == "task" && EffectiveTaskRun(spec.TaskRun) != EffectiveTaskRun(st.ObservedTaskRun) {
		res, err = p.applyRerun(ctx, cr, spec)
		if err == nil && res.requeueAfter > 0 {
			return reconcile.Result{RequeueAfter: res.requeueAfter}, nil
		}
	} else {
		res, err = p.applyUpdate(ctx, cr, spec)
	}
	if err == nil && res.requeueAfter > 0 {
		return reconcile.Result{RequeueAfter: res.requeueAfter}, nil
	}
	if err != nil {
		log.Printf("controller: instance %q (%s): applying the spec failed (will retry): %v", spec.Name, cr.Name, err)
		if serr := p.store.UpdateStatus(ctx, cr.Name, func(s *v1alpha1.AgentInstanceStatus) {
			s.ObservedRequest = request
			s.ReconcileError = truncate(err.Error(), maxReconcileErrorLen)
			s.ReplacedStuckPods = nil
		}); serr != nil {
			log.Printf("controller: instance %q: recording the failure: %v", spec.Name, serr)
		}
		if oerr := p.observe(ctx, cr.Name); oerr != nil {
			log.Printf("controller: instance %q: %v", spec.Name, oerr)
		}
		return reconcile.Result{}, err
	}

	now := metav1.Now()
	if err := p.store.UpdateStatus(ctx, cr.Name, func(s *v1alpha1.AgentInstanceStatus) {
		s.ObservedRequest = request
		s.ObservedGeneration = cr.Generation
		s.ReconcileError = ""
		s.ReplacedStuckPods = nil
		for _, rp := range res.replaced {
			s.ReplacedStuckPods = append(s.ReplacedStuckPods, v1alpha1.ReplacedPod{Pod: rp.Pod, Reason: rp.Reason})
		}
		s.AppliedCustomSkills = res.appliedSkills
		s.RenderedWith = res.renderedWith.toCR()
		if res.buildkitCertExpires != nil {
			t := metav1.Time{Time: *res.buildkitCertExpires}
			s.BuildkitCertExpires = &t
		}
		s.BuildkitIsolation = res.buildkitIsolation
		s.Steps = res.steps
		if s.Provisioning {
			s.Provisioning = false
			if spec.Mode == "task" {
				s.ObservedTaskRun = EffectiveTaskRun(spec.TaskRun)
			}
			if s.CreatedAt != nil {
				t := *s.CreatedAt
				s.UpdatedAt = &t
			}
		} else {
			s.UpdatedAt = &now
		}
	}); err != nil {
		return reconcile.Result{}, err
	}
	// Applied: the passwords now live in the instance's own Secrets.
	if err := p.store.DeletePendingCredentials(ctx, cr.Name); err != nil {
		log.Printf("controller: instance %q: removing applied pending credentials: %v", spec.Name, err)
	}
	return p.observeResult(ctx, cr.Name)
}

// recordLastRunAgentImage captures the image from a pod whose agent container
// has actually started before a requested render can replace or scale it down.
// A StatefulSet template alone is not evidence that its image ever ran.
func (p *Provisioner) recordLastRunAgentImage(ctx context.Context, cr *v1alpha1.AgentInstance) error {
	if cr.Spec.AgentType != string(AgentOpenCode) || firstNonEmpty(cr.Spec.Mode, "persistent") != "persistent" {
		return nil
	}
	podName := cr.Spec.WorkloadName + "-0"
	pod, err := p.k8s.CoreV1().Pods(cr.Spec.Namespace).Get(ctx, podName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	image := startedAgentContainerImage(pod)
	if image == "" || image == cr.Status.LastRunAgentImage {
		return nil
	}
	return p.store.UpdateStatus(ctx, cr.Name, func(status *v1alpha1.AgentInstanceStatus) {
		status.LastRunAgentImage = image
	})
}

func startedAgentContainerImage(pod *corev1.Pod) string {
	var image string
	for _, container := range pod.Spec.Containers {
		if container.Name == "agent" {
			image = container.Image
			break
		}
	}
	if image == "" {
		return ""
	}
	for _, status := range pod.Status.ContainerStatuses {
		if status.Name != "agent" {
			continue
		}
		if status.State.Running != nil && !status.State.Running.StartedAt.IsZero() {
			return image
		}
		if status.State.Terminated != nil && !status.State.Terminated.StartedAt.IsZero() {
			return image
		}
		if status.LastTerminationState.Terminated != nil && !status.LastTerminationState.Terminated.StartedAt.IsZero() {
			return image
		}
	}
	return ""
}

// finalize tears the instance down, waits for all namespaces to disappear,
// then releases the record. If a namespace is stuck (e.g. a finalizer on a
// resource inside it), the record stays in Deleting phase with a reason.
func (r *instanceReconciler) finalize(ctx context.Context, cr *v1alpha1.AgentInstance) error {
	p := r.p
	if !slices.Contains(cr.Finalizers, teardownFinalizer) {
		return nil
	}
	spec := crToSpec(cr)
	if err := p.cancelActiveTask(ctx, spec.ID, "cancelled: agent deleted by "+firstNonEmpty(cr.Annotations[updatedByAnnotation], "controller")); err != nil {
		log.Printf("controller: instance %q: cancelling task during finalize: %v", spec.Name, err)
	}
	if err := p.cancelQueuedTasks(ctx, spec.ID, "cancelled: agent deleted by "+firstNonEmpty(cr.Annotations[updatedByAnnotation], "controller")); err != nil {
		return err
	}
	// The sandbox exists if status recorded it, whatever spec now says.
	spec.K8sSandboxEnabled = spec.K8sSandboxEnabled || cr.Status.SandboxNamespace != ""
	// Retain PVs before teardown — only for a finished instance whose
	// policy says so (skip a create that never finished: Provisioning
	// still set; there's no user data to save there anyway).
	if spec.VolumeRetentionPolicy == "retain" && !cr.Status.Provisioning {
		if err := p.retainPersistentVolumes(ctx, spec); err != nil {
			log.Printf("controller: instance %q (%s): retaining PVs failed (will retry): %v", spec.Name, cr.Name, err)
			_ = p.store.UpdateStatus(ctx, cr.Name, func(s *v1alpha1.AgentInstanceStatus) {
				s.ObservedRequest = cr.Annotations[requestAnnotation]
				s.ReconcileError = truncate(err.Error(), maxReconcileErrorLen)
			})
			return err
		}
	}
	// A create that never finished has nothing in its sandbox worth
	// keeping.
	deletedNS, err := p.teardownInstance(ctx, spec, cr.Status.Provisioning)
	if err != nil {
		log.Printf("controller: instance %q (%s): teardown failed (will retry): %v", spec.Name, cr.Name, err)
		_ = p.store.UpdateStatus(ctx, cr.Name, func(s *v1alpha1.AgentInstanceStatus) {
			s.ObservedRequest = cr.Annotations[requestAnnotation]
			s.ReconcileError = truncate(err.Error(), maxReconcileErrorLen)
		})
		return err
	}
	// Wait for all deleted namespaces to disappear. If any is still
	// terminating, record the reason and requeue (#293).
	stuck, reason, err := p.namespaceTerminatingReason(ctx, deletedNS)
	if err != nil {
		return fmt.Errorf("checking namespaces after teardown: %w", err)
	}
	if stuck != "" {
		reasonStr := fmt.Sprintf("waiting for namespace %s to terminate (%s)", stuck, reason)
		// Compare what would be stored: a long reason is truncated, and
		// comparing the untruncated text would rewrite status every pass.
		if cr.Status.ReconcileError != truncate(reasonStr, maxReconcileErrorLen) {
			_ = p.store.UpdateStatus(ctx, cr.Name, func(s *v1alpha1.AgentInstanceStatus) {
				s.ObservedRequest = cr.Annotations[requestAnnotation]
				s.ReconcileError = truncate(reasonStr, maxReconcileErrorLen)
			})
		}
		return fmt.Errorf("%w: %s", ErrNamespaceTerminating, reasonStr)
	}
	// All namespaces gone — clear any stale reason and finalize.
	if cr.Status.ReconcileError != "" {
		_ = p.store.UpdateStatus(ctx, cr.Name, func(s *v1alpha1.AgentInstanceStatus) {
			s.ReconcileError = ""
		})
	}
	if err := p.store.FinalizeRecord(ctx, cr); err != nil {
		return fmt.Errorf("releasing the instance record: %w", err)
	}
	log.Printf("controller: instance %q (%s) deleted", spec.Name, cr.Name)
	return nil
}

// applyResult is what one successful apply reports back for status.
type applyResult struct {
	appliedSkills map[string]string
	steps         []v1alpha1.Step
	replaced      []StuckPodReplacement
	// renderedWith is the fingerprint captured at apply time, written to
	// status only on success (issue #240).
	renderedWith *RenderedWith
	// buildkitCertExpires is the server cert NotAfter, written to status
	// only on success when buildkit is enabled (#281).
	buildkitCertExpires *time.Time
	// buildkitIsolation is the isolation mode buildkitd was applied with
	// ("" when buildkit is off), written to status on success (#281).
	buildkitIsolation string
	// requeueAfter > 0 means "not done, come back then" (not a failure).
	requeueAfter time.Duration
}

// applyCreate provisions an instance whose create hasn't finished yet.
// A create is never resumed halfway: restoring a saved config and the
// clone hook (a Helm pre-install hook) only work on a fresh start, and a
// half-made create holds nothing worth keeping. So a namespace left by an
// earlier attempt is torn down first and the create starts over.
func (p *Provisioner) applyCreate(ctx context.Context, cr *v1alpha1.AgentInstance, spec StoredSpec) (applyResult, error) {
	ns, err := p.k8s.CoreV1().Namespaces().Get(ctx, spec.Namespace, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		// fresh start
	case err != nil:
		return applyResult{}, fmt.Errorf("checking namespace: %w", err)
	case ns.Labels[instanceIDLabel] != spec.ID:
		steps := p.newSteps(ctx, cr.Name, cr.Annotations[requestAnnotation], true, stepNamespace)
		return applyResult{}, steps.run(ctx, stepNamespace, func() error {
			return fmt.Errorf("%w: %s", ErrNamespaceTaken, spec.Namespace)
		})
	case ns.Status.Phase == "Terminating":
		return applyResult{requeueAfter: namespaceGoneRequeue}, nil
	default:
		log.Printf("controller: instance %q (%s): starting the create over, removing what an earlier attempt left", spec.Name, cr.Name)
		cleanup := func() error {
			leftover := spec
			leftover.K8sSandboxEnabled = spec.K8sSandboxEnabled || cr.Status.SandboxNamespace != ""
			if _, err := p.teardownInstance(ctx, leftover, true); err != nil {
				return fmt.Errorf("removing the earlier attempt: %w", err)
			}
			return p.recordSandbox(ctx, cr, "")
		}
		// After a failed attempt, its steps -- which one failed and why,
		// a failed clone's per-repo errors -- stay in status while the
		// cleanup runs, rather than being replaced by the cleanup step:
		// the namespace (and the evidence in it) is about to go (#42).
		if failedStep(cr.Status.Steps) {
			err = cleanup()
		} else {
			steps := p.newSteps(ctx, cr.Name, cr.Annotations[requestAnnotation], true, stepCleanup)
			err = steps.run(ctx, stepCleanup, cleanup)
		}
		if err != nil {
			return applyResult{}, err
		}
		return applyResult{requeueAfter: namespaceGoneRequeue}, nil
	}

	lastSteps := []string{stepPodReady}
	if spec.Mode == "task" {
		lastSteps = []string{stepPodStarting, stepTaskRunning}
	}
	restoreStep := stepRestore
	if spec.BackupFill != "" {
		restoreStep = stepRestoreBackup
	}
	stepNames := []string{stepNamespace, stepAgentHiveKey, stepCapabilityNamespaces, stepCapabilityCharts, stepBuildNS, stepBuildTLS, stepPolicies, stepCredentials, restoreStep, stepRelease}
	stepNames = append(stepNames, lastSteps...)
	steps := p.newSteps(ctx, cr.Name, cr.Annotations[requestAnnotation], true, stepNames...)
	if err := steps.run(ctx, stepNamespace, func() error {
		if err := p.createNamespace(ctx, spec); err != nil {
			return fmt.Errorf("creating namespace: %w", err)
		}
		if p.internalTLS != nil {
			if err := p.internalTLS.PublishNamespace(ctx, spec.Namespace); err != nil {
				log.Printf("warning: publishing AgentHive CA to %s: %v", spec.Namespace, err)
			}
		}
		return nil
	}); err != nil {
		return applyResult{}, err
	}
	if err := steps.run(ctx, stepAgentHiveKey, func() error {
		if p.instanceKeys != nil && (agenthiveAccessCapability{}).Enabled(spec) {
			return p.ensureAgentHiveInstanceKey(ctx, spec)
		}
		return nil
	}); err != nil {
		return applyResult{}, err
	}
	// Capability namespaces: sandbox + extension capabilities (#326).
	// applyCapabilityNamespaces now handles k8s-sandbox through the
	// generic path, so stepSandbox and stepCapabilityNamespaces are merged.
	if err := steps.run(ctx, stepCapabilityNamespaces, func() error {
		if err := p.applyCapabilityNamespaces(ctx, spec, true); err != nil {
			return err
		}
		if spec.K8sSandboxEnabled {
			return p.recordSandbox(ctx, cr, spec.sandboxNamespace())
		}
		return nil
	}); err != nil {
		return applyResult{}, err
	}
	inputs, err := p.loadRenderInputs(ctx)
	if err != nil {
		return applyResult{}, err
	}
	chartItems := capabilityChartItems(ctx, spec, p.extensionRenderer)
	if len(chartItems) == 0 {
		steps.skip(stepCapabilityCharts)
	} else if err := steps.run(ctx, stepCapabilityCharts, func() error {
		applyErr := p.applyCapabilityCharts(ctx, spec, inputs)
		steps.find(stepCapabilityCharts).Items = capabilityChartItemResults(chartItems, applyErr)
		return applyErr
	}); err != nil {
		return applyResult{}, err
	}
	var buildkitCertExpires time.Time
	var appliedIsolation string
	if spec.BuildkitEnabled {
		isolation, _ := p.getBuildkitIsolation(ctx)
		appliedIsolation = isolation
		if err := steps.run(ctx, stepBuildNS, func() error {
			return p.ensureBuildNamespace(ctx, spec, isolation)
		}); err != nil {
			return applyResult{}, err
		}
		if err := steps.run(ctx, stepBuildTLS, func() error {
			var err error
			buildkitCertExpires, err = p.ensureBuildkitTLS(ctx, spec)
			return err
		}); err != nil {
			return applyResult{}, err
		}
	} else {
		steps.skip(stepBuildNS)
		steps.skip(stepBuildTLS)
	}
	if err := steps.run(ctx, stepPolicies, func() error {
		if err := p.ensureQuota(ctx, spec); err != nil {
			return err
		}
		return p.ensureNetworkPoliciesForSpec(ctx, spec)
	}); err != nil {
		return applyResult{}, err
	}
	if err := steps.run(ctx, stepCredentials, func() error { return p.applyCredentials(ctx, spec) }); err != nil {
		return applyResult{}, err
	}
	// Before the Helm install: the chart's restoreConfig branch only
	// references the PVC this creates and fills.
	restoreConfigID := spec.RestoredConfigFromID
	if restoreConfigID == "" {
		restoreConfigID = spec.RestoredConfigFrom
	}
	if spec.BackupFill != "" {
		// The volumes are filled by the restore's upload (#1077), which
		// waits for this step; this step waits for the volumes. It
		// blocks: a create is never resumed, so a requeue would start
		// it over and remove the volumes being filled.
		if err := steps.run(ctx, stepRestoreBackup, func() error { return p.backupFillStep(ctx, spec) }); err != nil {
			return applyResult{}, err
		}
	} else if restoreConfigID != "" {
		if err := steps.run(ctx, stepRestore, func() error {
			if err := p.restoreConfig(ctx, spec, restoreConfigID); err != nil {
				return fmt.Errorf("restoring saved config %q: %w", restoreConfigID, err)
			}
			return nil
		}); err != nil {
			return applyResult{}, err
		}
	} else {
		steps.skip(stepRestore)
	}

	var skills map[string]string
	var renderedWith *RenderedWith
	if err := steps.run(ctx, stepRelease, func() error {
		if firstNonEmpty(spec.Mode, "persistent") == "persistent" && len(spec.cloneRepos()) > 0 {
			if err := p.ensureHelmAdoptablePVC(ctx, spec, "workspace", spec.StorageWorkspaceSize); err != nil {
				return err
			}
		}
		pending, err := p.store.ReadPendingCredentials(ctx, cr.Name)
		if err != nil {
			return err
		}
		serverPassword, err := firstNonEmptyOrRandom(pending.Server)
		if err != nil {
			return err
		}
		browserPassword, err := firstNonEmptyOrRandom(pending.Browser)
		if err != nil {
			return err
		}
		if skills, err = p.resolveCustomSkills(ctx, spec.CustomSkills); err != nil {
			return err
		}
		inputs = p.specRenderInputs(ctx, spec, inputs, p.credentialMetadata(ctx))
		values, err := p.buildValues(ctx, spec, inputs, serverPassword, browserPassword, skills)
		if err != nil {
			return err
		}
		// Compute capability definition hashes for update detection (#325).
		renderedWith = computeRenderedWith(spec, inputs)
		psaLevel, _ := podSecurityFor(spec)
		// Build extension additions from AgentCapability CRs (#325).
		extAdditions, extSkills, _, extErrors := p.buildExtensionAdditions(ctx, spec)
		if len(extErrors) > 0 {
			return fmt.Errorf("extension capability error: %s", extErrors[0])
		}
		// Merge extension skills into the chart values' skills map.
		if len(extSkills) > 0 {
			if skillsMap, ok := values["skills"].(map[string]interface{}); ok {
				for name, content := range extSkills {
					skillsMap[name] = map[string]interface{}{
						"enabled": true,
						"content": content,
					}
				}
			}
		}
		renderer := podadditions.NewPostRenderer(spec.Namespace, psaLevel, extAdditions, p.k8s)
		if err := p.runBeforeRenderHook(ctx, spec); err != nil {
			return fmt.Errorf("preparing routes before agent install: %w", err)
		}
		if _, err := p.helm.InstallOrUpgrade(ctx, spec.Namespace, spec.releaseName(), values, renderer); err != nil {
			// A clone that failed fails the install (it's a pre-install
			// hook); say which repository, with git's own error (#42).
			steps.find(stepRelease).Items = p.cloneItems(ctx, spec)
			stuck := p.cloneHookStatus(ctx, spec)
			return cloneInstallError(err, steps.find(stepRelease).Items, stuck)
		}
		if err := p.runAfterRenderHook(ctx, spec); err != nil {
			return fmt.Errorf("reconciling routes after agent install: %w", err)
		}
		steps.find(stepRelease).Items = clonedItems(spec)
		return nil
	}); err != nil {
		return applyResult{}, err
	}
	// The last step (pod ready / task running) is the workload's: observe
	// moves it on as the controller sees the StatefulSet or Job change.
	if spec.Mode == "task" {
		steps.find(stepPodStarting).State = v1alpha1.StepRunning
	} else {
		steps.find(stepPodReady).State = v1alpha1.StepRunning
	}
	return applyResult{appliedSkills: customSkillContentHashes(skills), steps: steps.steps, renderedWith: renderedWith, buildkitCertExpires: ptrTime(buildkitCertExpires), buildkitIsolation: appliedIsolation}, nil
}

// cloneHookPod returns the pre-install clone Job's pod, or nil when there is
// none. It reads pod status only (no logs, no Secrets).
func cloneHookPod(ctx context.Context, client kubernetes.Interface, spec StoredSpec) *corev1.Pod {
	pods, err := client.CoreV1().Pods(spec.Namespace).List(ctx, metav1.ListOptions{LabelSelector: "job-name=" + spec.cloneJobName()})
	if err != nil || len(pods.Items) == 0 {
		return nil
	}
	return &pods.Items[0]
}

// cloneHookProgress is the live message for an agent that is still being
// created: what its clone hook is doing right now (#834). It returns "" when
// there is nothing more useful to say than the generic message: no clone
// pod yet, or the clone already finished and the agent's own pod is next.
func cloneHookProgress(ctx context.Context, client kubernetes.Interface, spec StoredSpec) string {
	if len(spec.cloneRepos()) == 0 {
		return ""
	}
	pod := cloneHookPod(ctx, client, spec)
	if pod == nil || pod.Status.Phase == corev1.PodSucceeded {
		return ""
	}
	return cloneProgressText(pod)
}

// cloneProgressText words a clone pod's state for people watching a create:
// waiting for volumes, pulling images, cloning (with its running time), or
// the failure detail clonePodDetail gives.
func cloneProgressText(pod *corev1.Pod) string {
	if pod.Status.Phase == corev1.PodFailed {
		return clonePodDetail(pod)
	}
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse && strings.Contains(strings.ToLower(c.Message), "unbound immediate persistentvolumeclaims") {
			return "waiting for volumes"
		}
	}
	statuses := append(append([]corev1.ContainerStatus(nil), pod.Status.InitContainerStatuses...), pod.Status.ContainerStatuses...)
	for _, cs := range statuses {
		if cs.State.Waiting == nil {
			continue
		}
		switch reason := cs.State.Waiting.Reason; reason {
		case "ErrImagePull", "ImagePullBackOff":
			return "pulling images failed: " + reason + " (" + cs.Image + ")"
		case "ContainerCreating", "PodInitializing", "":
			return "pulling images"
		default:
			return clonePodDetail(pod)
		}
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Name == "clone" && cs.State.Running != nil {
			started := cs.State.Running.StartedAt.Time
			if started.IsZero() && pod.Status.StartTime != nil {
				started = pod.Status.StartTime.Time
			}
			if started.IsZero() {
				return "cloning repositories"
			}
			return "cloning repositories (" + time.Since(started).Round(time.Second).String() + ")"
		}
	}
	if pod.Status.Phase == corev1.PodPending {
		if len(statuses) == 0 {
			return "waiting for the clone pod to start"
		}
		return "pulling images"
	}
	return ""
}

// clonePodDetail extracts a progress or failure summary from a clone pod's
// status. It works directly from *corev1.Pod (no Provisioner needed), so
// it can be called from computeStatus as well as from the reconcile path.
func clonePodDetail(pod *corev1.Pod) string {
	detail := string(pod.Status.Phase)
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse && c.Message != "" {
			if pod.Status.Phase == corev1.PodPending && strings.Contains(strings.ToLower(c.Message), "unbound immediate persistentvolumeclaims") {
				detail = "pending: waiting for volumes (unbound PersistentVolumeClaims)"
			} else {
				detail += " (" + c.Message + ")"
			}
			break
		}
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
			detail = cs.State.Waiting.Reason
			if cs.State.Waiting.Reason == "ImagePullBackOff" || cs.State.Waiting.Reason == "ErrImagePull" {
				detail += " (" + cs.Image + ")"
			}
			break
		}
		if cs.State.Terminated != nil && cs.Name == "clone" && cs.State.Terminated.ExitCode != 0 {
			code := cs.State.Terminated.ExitCode
			if strings.Contains(cs.State.Terminated.Message, "git clone timed out after") {
				detail = strings.ReplaceAll(cs.State.Terminated.Message, "\037", " ")
			} else {
				detail = fmt.Sprintf("failed (exit %d)", code)
			}
			break
		}
		if cs.State.Running != nil && cs.Name == "clone" {
			started := cs.State.Running.StartedAt.Time
			if started.IsZero() && pod.Status.StartTime != nil {
				started = pod.Status.StartTime.Time
			}
			if !started.IsZero() {
				detail = "running for " + time.Since(started).Round(time.Second).String() + " (git clone still running)"
			} else {
				detail = "running (git clone still running)"
			}
		}
	}
	return detail
}

// cloneHookStatus summarizes the pre-install clone Job for create failures.
// It intentionally reads pod status only; it never reads logs or Secrets.
func (p *Provisioner) cloneHookStatus(ctx context.Context, spec StoredSpec) string {
	pod := cloneHookPod(ctx, p.k8s, spec)
	if pod == nil {
		return ""
	}
	return truncate("hook clone-repo: pod "+clonePodDetail(pod), 240)
}

// applyUpdate brings an existing instance in line with its spec -- what
// Update used to do inline. The sandbox follows spec: created and recorded
// in status as soon as it exists (so it's never unowned, #126), and
// revoked only after the release no longer renders it.
func (p *Provisioner) applyUpdate(ctx context.Context, cr *v1alpha1.AgentInstance, spec StoredSpec) (applyResult, error) {
	recorded := cr.Status.SandboxNamespace != ""
	steps := p.newSteps(ctx, cr.Name, cr.Annotations[requestAnnotation], false, updateStepNames(spec.Mode)...)
	if err := steps.run(ctx, stepAgentHiveKey, func() error {
		if p.instanceKeys == nil {
			return nil
		}
		if (agenthiveAccessCapability{}).Enabled(spec) {
			return p.ensureAgentHiveInstanceKey(ctx, spec)
		}
		return p.instanceKeys.RevokeInstanceKey(ctx, spec.ID, spec.Namespace)
	}); err != nil {
		return applyResult{}, err
	}

	// Capability namespaces: sandbox + extension capabilities (#326).
	// applyCapabilityNamespaces now handles k8s-sandbox through the
	// generic path, so stepSandbox and stepCapabilityNamespaces are merged.
	if err := steps.run(ctx, stepCapabilityNamespaces, func() error {
		if err := p.applyCapabilityNamespaces(ctx, spec, false); err != nil {
			return err
		}
		if spec.K8sSandboxEnabled && !recorded {
			return p.recordSandbox(ctx, cr, spec.sandboxNamespace())
		}
		return nil
	}); err != nil {
		return applyResult{}, err
	}
	inputs, err := p.loadRenderInputs(ctx)
	if err != nil {
		return applyResult{}, err
	}
	chartItems := capabilityChartItems(ctx, spec, p.extensionRenderer)
	if len(chartItems) == 0 {
		steps.skip(stepCapabilityCharts)
	} else if err := steps.run(ctx, stepCapabilityCharts, func() error {
		applyErr := p.applyCapabilityCharts(ctx, spec, inputs)
		steps.find(stepCapabilityCharts).Items = capabilityChartItemResults(chartItems, applyErr)
		return applyErr
	}); err != nil {
		return applyResult{}, err
	}
	// Build namespace: create when buildkit is enabled, tear down when
	// disabled. The namespace name is deterministic (hive-<id>-build),
	// so we don't need a separate status field to track it.
	var buildkitCertExpires time.Time
	var appliedIsolation string
	if spec.BuildkitEnabled {
		isolation, _ := p.getBuildkitIsolation(ctx)
		appliedIsolation = isolation
		if err := steps.run(ctx, stepBuildNS, func() error {
			return p.ensureBuildNamespace(ctx, spec, isolation)
		}); err != nil {
			return applyResult{}, err
		}
		if err := steps.run(ctx, stepBuildTLS, func() error {
			var err error
			buildkitCertExpires, err = p.ensureBuildkitTLS(ctx, spec)
			return err
		}); err != nil {
			return applyResult{}, err
		}
	} else {
		steps.skip(stepBuildNS)
		steps.skip(stepBuildTLS)
	}

	// Always re-applied: also how a credential rotated in the library
	// reaches the instance.
	if err := steps.run(ctx, stepCredentials, func() error { return p.applyCredentials(ctx, spec) }); err != nil {
		return applyResult{}, err
	}
	// Cheap and idempotent: how a buildkit toggle (namespace PSS level) or
	// new quota defaults reach an existing instance.
	if err := steps.run(ctx, stepPolicies, func() error {
		if err := p.ensureNamespace(ctx, spec); err != nil {
			return fmt.Errorf("updating namespace: %w", err)
		}
		if err := p.ensureQuota(ctx, spec); err != nil {
			return err
		}
		return p.ensureNetworkPoliciesForSpec(ctx, spec)
	}); err != nil {
		return applyResult{}, err
	}
	needsMigration, err := persistentClaimsNeedMigration(ctx, p, spec)
	if err != nil {
		return applyResult{}, fmt.Errorf("checking volume migration: %w", err)
	}
	if needsMigration {
		if err := steps.run(ctx, stepMigrateVolumes, func() error { return p.migratePersistentVolumes(ctx, cr, &spec) }); err != nil {
			return applyResult{}, err
		}
	} else {
		steps.skip(stepMigrateVolumes)
	}
	resizeNeeded, err := persistentVolumeGrowthPending(ctx, p, spec)
	if err != nil {
		return applyResult{}, err
	}

	var skills map[string]string
	var renderedWith *RenderedWith
	if err := steps.run(ctx, stepRelease, func() error {
		if firstNonEmpty(spec.Mode, "persistent") == "persistent" && len(spec.cloneRepos()) > 0 {
			if err := p.ensureHelmAdoptablePVC(ctx, spec, "workspace", spec.StorageWorkspaceSize); err != nil {
				return err
			}
		}
		pending, err := p.store.ReadPendingCredentials(ctx, cr.Name)
		if err != nil {
			return err
		}
		serverPassword, err := p.resolvePassword(ctx, pending.Server, func(ctx context.Context, _ string) (string, bool) {
			return p.existingServerPassword(ctx, spec)
		}, spec.Namespace)
		if err != nil {
			return err
		}
		browserPassword, err := p.resolvePassword(ctx, pending.Browser, p.existingBrowserPassword, spec.Namespace)
		if err != nil {
			return err
		}
		if skills, err = p.resolveCustomSkills(ctx, spec.CustomSkills); err != nil {
			return err
		}
		inputs = p.specRenderInputs(ctx, spec, inputs, p.credentialMetadata(ctx))
		values, err := p.buildValues(ctx, spec, inputs, serverPassword, browserPassword, skills)
		if err != nil {
			return err
		}
		// Compute capability definition hashes for update detection (#325).
		renderedWith = computeRenderedWith(spec, inputs)
		psaLevel, _ := podSecurityFor(spec)
		// Build extension additions from AgentCapability CRs (#325).
		extAdditions, extSkills, _, extErrors := p.buildExtensionAdditions(ctx, spec)
		if len(extErrors) > 0 {
			return fmt.Errorf("extension capability error: %s", extErrors[0])
		}
		// Merge extension skills into the chart values' skills map.
		if len(extSkills) > 0 {
			if skillsMap, ok := values["skills"].(map[string]interface{}); ok {
				for name, content := range extSkills {
					skillsMap[name] = map[string]interface{}{
						"enabled": true,
						"content": content,
					}
				}
			}
		}
		renderer := podadditions.NewPostRenderer(spec.Namespace, psaLevel, extAdditions, p.k8s)
		if err := p.runBeforeRenderHook(ctx, spec); err != nil {
			return fmt.Errorf("preparing routes before agent upgrade: %w", err)
		}
		if _, err := p.helm.InstallOrUpgrade(ctx, spec.Namespace, spec.releaseName(), values, renderer); err != nil {
			return fmt.Errorf("upgrading agenthive-instance release: %w", err)
		}
		if err := p.runAfterRenderHook(ctx, spec); err != nil {
			return fmt.Errorf("reconciling routes after agent upgrade: %w", err)
		}
		return nil
	}); err != nil {
		return applyResult{}, err
	}
	if spec.Mode == "task" || !resizeNeeded {
		steps.skip(stepResizeVolumes)
	} else if err := steps.run(ctx, stepResizeVolumes, func() error { return p.waitForVolumeResize(ctx, spec) }); err != nil {
		return applyResult{}, err
	}

	// So the restart-pending state is computed against the new revision
	// (issue #56), then replace a pod that never came up (issue #37).
	var replaced []StuckPodReplacement
	if spec.Mode == "task" {
		steps.skip(stepStuckPods)
	} else {
		_ = steps.run(ctx, stepStuckPods, func() error {
			p.waitForStatefulSetGeneration(ctx, spec)
			replaced = p.replaceStuckAgentPods(ctx, spec)
			return nil
		})
	}

	if !spec.K8sSandboxEnabled && recorded {
		if err := steps.run(ctx, stepSandboxOff, func() error {
			if err := p.uninstallCapabilityChart(ctx, spec.sandboxNamespace()); err != nil {
				return fmt.Errorf("uninstalling sandbox chart: %w", err)
			}
			cap, err := p.getSandboxCapability(ctx)
			if err != nil {
				return fmt.Errorf("resolving k8s-sandbox capability: %w", err)
			}
			deletePolicy := p.sandboxDeletePolicy(ctx, cap)
			if err := p.teardownCapabilityNamespace(ctx, spec.sandboxNamespace(), deletePolicy); err != nil {
				return err
			}
			return p.recordSandbox(ctx, cr, "")
		}); err != nil {
			return applyResult{}, err
		}
	} else {
		steps.skip(stepSandboxOff)
	}

	// Tear down build namespace when buildkit is disabled.
	if !spec.BuildkitEnabled {
		// Check if the build namespace exists before trying to tear it down.
		if _, err := p.k8s.CoreV1().Namespaces().Get(ctx, spec.buildNamespace(), metav1.GetOptions{}); err == nil {
			if err := steps.run(ctx, stepBuildOff, func() error {
				return p.teardownBuildNamespace(ctx, spec.buildNamespace())
			}); err != nil {
				return applyResult{}, err
			}
		} else {
			steps.skip(stepBuildOff)
		}
	} else {
		steps.skip(stepBuildOff)
	}
	if spec.Mode == "task" {
		steps.find(stepPodStarting).State = v1alpha1.StepRunning
	} else {
		steps.find(stepPodReady).State = v1alpha1.StepRunning
	}
	return applyResult{appliedSkills: customSkillContentHashes(skills), replaced: replaced, steps: steps.steps, renderedWith: renderedWith, buildkitCertExpires: ptrTime(buildkitCertExpires), buildkitIsolation: appliedIsolation}, nil
}

// applyRerun handles a task-mode rerun: delete the old Job, wait for pods
// to go, reset task status, then re-render the Job with the new run.
func (p *Provisioner) applyRerun(ctx context.Context, cr *v1alpha1.AgentInstance, spec StoredSpec) (applyResult, error) {
	// (a) Delete the old task Job with Foreground propagation so pods
	// terminate before the Job object disappears.
	foreground := metav1.DeletePropagationForeground
	if err := p.k8s.BatchV1().Jobs(spec.Namespace).Delete(ctx, spec.taskJobName(), metav1.DeleteOptions{PropagationPolicy: &foreground}); err != nil && !apierrors.IsNotFound(err) {
		return applyResult{}, fmt.Errorf("deleting old task Job: %w", err)
	}
	if _, err := p.k8s.BatchV1().Jobs(spec.Namespace).Get(ctx, spec.taskJobName(), metav1.GetOptions{}); err == nil {
		log.Printf("controller: instance %q (%s): old task Job is terminating; retrying rerun in 2s", spec.Name, cr.Name)
		return applyResult{requeueAfter: 2 * time.Second}, nil
	} else if !apierrors.IsNotFound(err) {
		return applyResult{}, fmt.Errorf("checking old task Job deletion: %w", err)
	}
	if err := checkPodsForJobGone(ctx, p.k8s, spec.Namespace, spec.taskJobName()); err != nil {
		if errors.Is(err, ErrNotZeroPods) {
			log.Printf("controller: instance %q (%s): old task pods still exist; retrying rerun in 2s", spec.Name, cr.Name)
			return applyResult{requeueAfter: 2 * time.Second}, nil
		}
		return applyResult{}, fmt.Errorf("waiting for task Job pods to disappear: %w", err)
	}

	// (b) One status write: reset task status and update observedTaskRun.
	if err := p.store.UpdateStatus(ctx, cr.Name, func(s *v1alpha1.AgentInstanceStatus) {
		s.TaskStatus = "Running"
		handoffState := TaskHandoffPending
		if !taskHandoffEnabled(spec.TaskHandoff) {
			handoffState = TaskHandoffDisabled
		}
		s.TaskHandoff = &v1alpha1.TaskHandoffSummary{Run: EffectiveTaskRun(spec.TaskRun), State: string(handoffState), Outcome: string(TaskHandoffUnspecified)}
		s.TaskStartedAt = nil
		s.TaskCompletedAt = nil
		s.TaskEndedBy = ""
		s.WorkloadMessage = ""
		s.ObservedTaskRun = EffectiveTaskRun(spec.TaskRun)
	}); err != nil {
		return applyResult{}, fmt.Errorf("resetting task status: %w", err)
	}

	// (c) Re-render the instance with current spec (new taskRun, possibly
	// new instructions). The Helm upgrade recreates the Job with the new
	// run annotation.
	return p.applyUpdate(ctx, cr, spec)
}

// ErrNotZeroPods is returned by checkPodsForJobGone while old task Job pods are still present.
var ErrNotZeroPods = fmt.Errorf("pods still present for job")

// checkPodsForJobGone returns nil when no pods for the given Job remain.
func checkPodsForJobGone(ctx context.Context, client kubernetes.Interface, namespace, jobName string) error {
	pods, err := client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "job-name=" + jobName,
	})
	if err != nil {
		return err
	}
	if len(pods.Items) > 0 {
		return ErrNotZeroPods
	}
	return nil
}

// recordSandbox writes the sandbox namespace (or "" once it's gone) to
// status right away, so a sandbox is never left without a record.
func (p *Provisioner) recordSandbox(ctx context.Context, cr *v1alpha1.AgentInstance, ns string) error {
	if err := p.store.UpdateStatus(ctx, cr.Name, func(s *v1alpha1.AgentInstanceStatus) { s.SandboxNamespace = ns }); err != nil {
		return fmt.Errorf("recording the sandbox: %w", err)
	}
	cr.Status.SandboxNamespace = ns
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func ptrTime(t time.Time) *time.Time { return &t }

// namespaceTerminatingReason checks each namespace in names and returns the
// first one that is still terminating, along with a human-readable reason
// from the namespace's status conditions. If all namespaces are gone, it
// returns ("", "", nil). NotFound is treated as "gone".
func (p *Provisioner) namespaceTerminatingReason(ctx context.Context, names []string) (string, string, error) {
	for _, nsName := range names {
		ns, err := p.k8s.CoreV1().Namespaces().Get(ctx, nsName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return "", "", err
		}
		if ns.DeletionTimestamp == nil && ns.Status.Phase != corev1.NamespaceTerminating {
			continue
		}
		// Namespace is terminating — extract the reason from conditions.
		reason := nsConditionReason(ns)
		age := ""
		if ns.DeletionTimestamp != nil {
			age = time.Since(ns.DeletionTimestamp.Time).Round(time.Minute).String()
		}
		if age != "" {
			return nsName, age + ": " + reason, nil
		}
		return nsName, reason, nil
	}
	return "", "", nil
}

// nsConditionReason extracts a human-readable reason from the namespace's
// termination conditions, or returns a generic message.
func nsConditionReason(ns *corev1.Namespace) string {
	// Prefer NamespaceFinalizersRemaining (most specific), then
	// NamespaceContentRemaining, then failure conditions.
	for _, c := range ns.Status.Conditions {
		if c.Status == corev1.ConditionTrue && c.Type == "NamespaceFinalizersRemaining" {
			msg := strings.TrimSpace(c.Message)
			if msg != "" {
				return msg
			}
			return c.Reason
		}
	}
	for _, c := range ns.Status.Conditions {
		if c.Status == corev1.ConditionTrue && (c.Type == "NamespaceContentRemaining" || c.Type == "NamespaceDeletionContentFailure" || c.Type == "NamespaceDeletionDiscoveryFailure") {
			msg := strings.TrimSpace(c.Message)
			if msg != "" {
				return msg
			}
			return c.Reason
		}
	}
	return "namespace is terminating"
}

func smallerRequeue(a, b reconcile.Result) reconcile.Result {
	if a.RequeueAfter == 0 {
		return b
	}
	if b.RequeueAfter == 0 || a.RequeueAfter < b.RequeueAfter {
		return a
	}
	return b
}
