package instances

import (
	"context"
	"log"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

// Apply steps (issue #141, the progress half of #42): the controller
// records each apply as named steps in status.steps, so the UI and
// `kubectl describe agi` show how far a create or edit got, and which step
// failed.
const (
	stepCleanup              = "Clean up earlier attempt"
	stepNamespace            = "Namespace"
	stepBuildNS              = "Build namespace"
	stepBuildTLS             = "Buildkit TLS"
	stepCapabilityNamespaces = "Capability namespaces"
	stepAgentHiveKey         = "Issue AgentHive key"
	stepCapabilityCharts     = "Capability charts"
	stepPolicies             = "Quota and network policies"
	stepCredentials          = "Credentials"
	stepRestore              = "Restore saved config"
	stepRelease              = "Helm release"
	stepMigrateVolumes       = "Migrate volumes"
	stepResizeVolumes        = "Resize volumes"
	stepStuckPods            = "Replace stuck pods"
	stepSandboxOff           = "Remove sandbox access"
	stepBuildOff             = "Remove build namespace"
	stepPodReady             = "Workloads ready"
	stepTaskRunning          = "Task running"
)

// stepRecorder tracks one apply's steps and writes them to status as each
// one starts (and when one fails). A step that finishes is marked Done in
// memory and written with the next start, or with the apply's final
// status write -- one status write per step, not two.
type stepRecorder struct {
	p     *Provisioner
	id    string
	steps []v1alpha1.Step
}

// newSteps starts recording an apply with these steps, all Pending, and
// marks the instance as being created or updated.
func updateStepNames(mode string) []string {
	last := stepPodReady
	if mode == "task" {
		last = stepTaskRunning
	}
	return []string{stepAgentHiveKey, stepCapabilityNamespaces, stepCapabilityCharts, stepBuildNS, stepBuildTLS, stepCredentials, stepPolicies, stepMigrateVolumes, stepRelease, stepResizeVolumes, stepStuckPods, stepSandboxOff, stepBuildOff, last}
}

func (p *Provisioner) newSteps(ctx context.Context, id, request string, creating bool, names ...string) *stepRecorder {
	r := &stepRecorder{p: p, id: id}
	for _, n := range names {
		r.steps = append(r.steps, v1alpha1.Step{Name: n, State: v1alpha1.StepPending})
	}
	phase, msg := PhaseUpdating, "applying the latest change"
	if creating {
		phase, msg = PhaseProvisioning, "being created"
	}
	r.write(ctx, func(s *v1alpha1.AgentInstanceStatus) {
		s.Phase, s.Message, s.StepsRequest = string(phase), msg, request
	})
	return r
}

func (r *stepRecorder) find(name string) *v1alpha1.Step {
	for i := range r.steps {
		if r.steps[i].Name == name {
			return &r.steps[i]
		}
	}
	r.steps = append(r.steps, v1alpha1.Step{Name: name, State: v1alpha1.StepPending})
	return &r.steps[len(r.steps)-1]
}

// run runs fn as step name, recording its start, and its failure if fn
// returns an error (which run returns unchanged).
func (r *stepRecorder) run(ctx context.Context, name string, fn func() error) error {
	st := r.find(name)
	now := metav1.Now()
	st.State, st.StartedAt = v1alpha1.StepRunning, &now
	r.write(ctx, nil)
	err := fn()
	end := metav1.Now()
	st = r.find(name)
	st.FinishedAt = &end
	if err != nil {
		st.State, st.Error = v1alpha1.StepFailed, truncate(err.Error(), maxReconcileErrorLen)
		r.write(ctx, nil)
		return err
	}
	st.State = v1alpha1.StepDone
	return nil
}

// running marks a step that has started and goes on after this apply
// returns: the apply is retried until it's done.
func (r *stepRecorder) running(ctx context.Context, name string) {
	st := r.find(name)
	if st.StartedAt == nil {
		now := metav1.Now()
		st.StartedAt = &now
	}
	st.State = v1alpha1.StepRunning
	r.write(ctx, nil)
}

// skip marks a step that doesn't apply to this change.
func (r *stepRecorder) skip(name string) { r.find(name).State = v1alpha1.StepSkipped }

func (r *stepRecorder) write(ctx context.Context, also func(*v1alpha1.AgentInstanceStatus)) {
	steps := append([]v1alpha1.Step(nil), r.steps...)
	if err := r.p.store.UpdateStatus(ctx, r.id, func(s *v1alpha1.AgentInstanceStatus) {
		s.Steps = steps
		if also != nil {
			also(s)
		}
	}); err != nil {
		log.Printf("controller: instance %s: recording progress: %v", r.id, err)
	}
}

// failedStep says whether an apply's steps include a failed one.
func failedStep(steps []v1alpha1.Step) bool {
	for _, s := range steps {
		if s.State == v1alpha1.StepFailed {
			return true
		}
	}
	return false
}
