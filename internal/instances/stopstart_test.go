package instances

import (
	"context"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

func newTestProvisioner(t *testing.T, k8s *fake.Clientset) *Provisioner {
	t.Helper()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVR: "AgentInstanceList"})
	store := NewStore(k8s, dyn, "agenthive")
	p := &Provisioner{
		k8s:   k8s,
		store: store,
	}
	p.agentSettings = NewAgentSettingsStore(k8s, "agenthive")
	if err := p.agentSettings.SetNetworkPolicySetting(context.Background(), NetworkPolicySetting{Mode: "open", AgentEgress: "open", EgressProxyMode: "off"}); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestStopTaskMode(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	p := newTestProvisioner(t, k8s)
	spec := StoredSpec{
		Name: "task", ID: "abc123", Namespace: "hive-abc123",
		AgentType: AgentOpenCode, Mode: "task",
	}
	if err := p.store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatalf("Reserve: %v", err)
	}

	_, err := p.Stop(ctx, spec.ID)
	if err != ErrStopTaskMode {
		t.Errorf("Stop task-mode: err = %v, want ErrStopTaskMode", err)
	}
}

func TestStopProvisioning(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	p := newTestProvisioner(t, k8s)

	spec := StoredSpec{
		Name: "dev", ID: "abc123", Namespace: "hive-abc123",
		AgentType:    AgentOpenCode,
		Provisioning: true,
	}
	if err := p.store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatalf("Reserve: %v", err)
	}

	_, err := p.Stop(ctx, spec.ID)
	if err != ErrStopProvisioning {
		t.Errorf("Stop provisioning: err = %v, want ErrStopProvisioning", err)
	}
}

func TestStopAlreadyStopped(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	p := newTestProvisioner(t, k8s)

	spec := StoredSpec{
		Name: "dev", ID: "abc123", Namespace: "hive-abc123",
		AgentType: AgentOpenCode,
		Stopped:   true,
	}
	if err := p.store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatalf("Reserve: %v", err)
	}

	_, err := p.Stop(ctx, spec.ID)
	if err != ErrAlreadyStopped {
		t.Errorf("Stop already stopped: err = %v, want ErrAlreadyStopped", err)
	}
}

func TestStopNotFound(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	p := newTestProvisioner(t, k8s)

	_, err := p.Stop(ctx, "nonexistent")
	if err != ErrNotFound {
		t.Errorf("Stop not found: err = %v, want ErrNotFound", err)
	}
}

func TestStopPersistsStopped(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	p := newTestProvisioner(t, k8s)

	spec := StoredSpec{
		Name: "dev", ID: "abc123", Namespace: "hive-abc123",
		AgentType:         AgentOpenCode,
		K8sSandboxEnabled: true,
	}
	if err := p.store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatalf("Reserve: %v", err)
	}

	_, err := p.Stop(ctx, spec.ID)
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}

	updated, err := p.store.GetByID(ctx, spec.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if !updated.Stopped {
		t.Error("Stop should persist stopped=true")
	}
}

func TestStartTaskMode(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	p := newTestProvisioner(t, k8s)

	spec := StoredSpec{
		Name: "task", ID: "abc123", Namespace: "hive-abc123",
		AgentType: AgentOpenCode, Mode: "task", Stopped: true,
	}
	if err := p.store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatalf("Reserve: %v", err)
	}

	_, err := p.Start(ctx, spec.ID)
	if err != ErrStopTaskMode {
		t.Errorf("Start task-mode: err = %v, want ErrStopTaskMode", err)
	}
}

func TestStartAlreadyRunning(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	p := newTestProvisioner(t, k8s)

	spec := StoredSpec{
		Name: "dev", ID: "abc123", Namespace: "hive-abc123",
		AgentType: AgentOpenCode,
		Stopped:   false,
	}
	if err := p.store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatalf("Reserve: %v", err)
	}

	_, err := p.Start(ctx, spec.ID)
	if err != ErrAlreadyRunning {
		t.Errorf("Start already running: err = %v, want ErrAlreadyRunning", err)
	}
}

func TestStartNotFound(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	p := newTestProvisioner(t, k8s)

	_, err := p.Start(ctx, "nonexistent")
	if err != ErrNotFound {
		t.Errorf("Start not found: err = %v, want ErrNotFound", err)
	}
}

func TestStartPersistsStoppedFalse(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	p := newTestProvisioner(t, k8s)
	p.agentSettings = NewAgentSettingsStore(k8s, "agenthive")
	if err := p.agentSettings.SetNetworkPolicySetting(ctx, NetworkPolicySetting{Mode: "open", AgentEgress: "open", EgressProxyMode: "required"}); err != nil {
		t.Fatal(err)
	}

	spec := StoredSpec{
		Name: "dev", ID: "abc123", Namespace: "hive-abc123",
		AgentType:         AgentOpenCode,
		Stopped:           true,
		K8sSandboxEnabled: true,
	}
	if err := p.store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatalf("Reserve: %v", err)
	}

	_, err := p.Start(ctx, spec.ID)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	updated, err := p.store.GetByID(ctx, spec.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if updated.Stopped {
		t.Error("Start should persist stopped=false")
	}
	if !updated.EgressProxyApplied {
		t.Fatal("Start should persist the applied proxy state in status")
	}
}

func TestStopStartIdempotent(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	p := newTestProvisioner(t, k8s)
	p.agentSettings = NewAgentSettingsStore(k8s, "agenthive")
	if err := p.agentSettings.SetNetworkPolicySetting(ctx, NetworkPolicySetting{Mode: "open", AgentEgress: "open", EgressProxyMode: "off"}); err != nil {
		t.Fatal(err)
	}

	spec := StoredSpec{
		Name: "dev", ID: "abc123", Namespace: "hive-abc123",
		AgentType: AgentOpenCode,
	}
	if err := p.store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatalf("Reserve: %v", err)
	}

	// Stop
	_, err := p.Stop(ctx, spec.ID)
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}

	// Idempotent stop
	controllerRelease, ok := p.tryAgentReconcileLock(spec.ID)
	if !ok {
		t.Fatal("could not hold simulated slow-apply controller lock")
	}
	_, err = p.Stop(ctx, spec.ID)
	controllerRelease()
	if err != ErrAlreadyStopped {
		t.Errorf("Idempotent stop: err = %v, want ErrAlreadyStopped", err)
	}

	// Start
	_, err = p.Start(ctx, spec.ID)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Idempotent start
	_, err = p.Start(ctx, spec.ID)
	if err != ErrAlreadyRunning {
		t.Errorf("Idempotent start: err = %v, want ErrAlreadyRunning", err)
	}
}

func TestStopCancelsActiveAndQueuedTasks(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVR: "AgentInstanceList"})
	store := NewStore(k8s, dyn, "agenthive")
	p := &Provisioner{
		k8s:          k8s,
		store:        store,
		taskExecutor: contextWaitTaskExec{},
	}

	spec := StoredSpec{
		Name: "dev", ID: "abc123", Namespace: "hive-abc123",
		AgentType: AgentOpenCode,
	}
	if err := store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatalf("Reserve: %v", err)
	}
	if err := store.UpdateStatus(ctx, spec.ID, func(st *v1alpha1.AgentInstanceStatus) {
		st.Phase = string(PhaseRunning)
		st.WorkloadPhase = string(PhaseRunning)
	}); err != nil {
		t.Fatalf("UpdateStatus: %v", err)
	}

	// Create a running task
	runningReq, err := store.CreateTaskRequest(ctx, spec.ID, TaskRequest{Instructions: "running task"}, "local:alice")
	if err != nil {
		t.Fatalf("CreateTaskRequest: %v", err)
	}
	cm, err := k8s.CoreV1().ConfigMaps("agenthive").Get(ctx, taskRequestName(spec.ID, runningReq.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatalf("Get running CM: %v", err)
	}
	cm.Labels[taskStateLabel] = "running"
	if _, err := k8s.CoreV1().ConfigMaps("agenthive").Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("Update running CM: %v", err)
	}
	started := metav1.NewTime(time.Now().UTC())
	if err := store.UpdateStatus(ctx, spec.ID, func(st *v1alpha1.AgentInstanceStatus) {
		st.Tasks = []v1alpha1.AgentTaskRecord{{ID: runningReq.ID, Status: "Running", StartedAt: &started}}
		setActiveTaskSummary(st)
	}); err != nil {
		t.Fatalf("UpdateStatus running: %v", err)
	}

	// Create a queued task
	queuedReq, err := store.CreateTaskRequest(ctx, spec.ID, TaskRequest{Instructions: "queued task"}, "local:alice")
	if err != nil {
		t.Fatalf("CreateTaskRequest queued: %v", err)
	}

	// Create the pod so exec doesn't fail with NotFound
	k8s.CoreV1().Pods(spec.Namespace).Create(ctx, &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: spec.podName()},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning},
	}, metav1.CreateOptions{})

	oldTimeout := taskExecCheckTimeout
	taskExecCheckTimeout = 10 * time.Millisecond
	defer func() { taskExecCheckTimeout = oldTimeout }()
	controllerRelease, ok := p.tryAgentReconcileLock(spec.ID)
	if !ok {
		t.Fatal("could not hold simulated slow-apply controller lock")
	}
	_, err = p.Stop(ctx, spec.ID)
	controllerRelease()
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}

	// Verify running task is cancelled
	got, err := p.TaskRecord(ctx, spec.ID, runningReq.ID)
	if err != nil {
		t.Fatalf("TaskRecord: %v", err)
	}
	if got.Status != "Cancelled" {
		t.Errorf("running task status = %q, want Cancelled", got.Status)
	}
	if !strings.Contains(got.Reason, "the agent was stopped") {
		t.Errorf("running task reason = %q, want 'the agent was stopped'", got.Reason)
	}

	// Verify queued task is cancelled
	got, err = p.TaskRecord(ctx, spec.ID, queuedReq.ID)
	if err != nil {
		t.Fatalf("TaskRecord queued: %v", err)
	}
	if got.Status != "Cancelled" {
		t.Errorf("queued task status = %q, want Cancelled", got.Status)
	}
	if !strings.Contains(got.Reason, "the agent was stopped") {
		t.Errorf("queued task reason = %q, want 'the agent was stopped'", got.Reason)
	}
}

func TestStartTaskReturns409WhenStopped(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVR: "AgentInstanceList"})
	store := NewStore(k8s, dyn, "agenthive")
	p := &Provisioner{
		k8s:   k8s,
		store: store,
	}

	spec := StoredSpec{
		Name: "dev", ID: "abc123", Namespace: "hive-abc123",
		AgentType: AgentOpenCode, Stopped: true,
	}
	if err := store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatalf("Reserve: %v", err)
	}
	if err := store.UpdateStatus(ctx, spec.ID, func(st *v1alpha1.AgentInstanceStatus) {
		st.Phase = string(PhaseRunning)
		st.WorkloadPhase = string(PhaseRunning)
	}); err != nil {
		t.Fatalf("UpdateStatus: %v", err)
	}

	_, err := p.StartTask(ctx, spec.ID, TaskRequest{Instructions: "test"})
	if err == nil {
		t.Fatal("StartTask on stopped agent should return error")
	}
	if !strings.Contains(err.Error(), "the agent is stopped") {
		t.Errorf("StartTask error = %v, want 'the agent is stopped'", err)
	}
}
