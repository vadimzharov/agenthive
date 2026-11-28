package instances

import (
	"context"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
)

func newTestProvisioner(t *testing.T, k8s *fake.Clientset) *Provisioner {
	t.Helper()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVR: "AgentInstanceList"})
	store := NewStore(k8s, dyn, "agenthive")
	return &Provisioner{
		k8s:   k8s,
		store: store,
	}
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
}

func TestStopStartIdempotent(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	p := newTestProvisioner(t, k8s)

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
	_, err = p.Stop(ctx, spec.ID)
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
