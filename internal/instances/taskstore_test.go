package instances

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func runningTaskStore(t *testing.T) (*Store, context.Context, string) {
	t.Helper()
	ctx := context.Background()
	store, _ := newCRTestStore()
	spec := StoredSpec{Name: "task-agent", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentOpenCode, Owner: "local:alice"}
	if err := store.Reserve(ctx, spec, "create"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus(ctx, spec.ID, func(st *v1alpha1.AgentInstanceStatus) {
		st.Phase = string(PhaseRunning)
		st.WorkloadPhase = string(PhaseRunning)
	}); err != nil {
		t.Fatal(err)
	}
	return store, ctx, spec.ID
}

func TestCreateTaskRequestQueueCapAndSecretBoundary(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	first, err := store.CreateTaskRequest(ctx, id, TaskRequest{Instructions: "make a file"}, "local:alice")
	if err != nil {
		t.Fatal(err)
	}
	if first.Status != "Queued" || first.ID == "" {
		t.Fatalf("unexpected task record: %#v", first)
	}
	cm, err := store.client.CoreV1().ConfigMaps(store.namespace).Get(ctx, taskRequestName(id, first.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cm.Labels[taskStateLabel] != "queued" || len(cm.OwnerReferences) != 1 || !strings.Contains(cm.Data[taskKey], "make a file") {
		t.Fatalf("request config map lacks expected ownership/data: %#v", cm.ObjectMeta)
	}
	cr, err := store.GetCR(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(cr.Status.Tasks) != 0 {
		t.Fatalf("request prompt/status leaked into CR task history: %#v", cr.Status.Tasks)
	}
	for i := 1; i < maxQueuedTasks; i++ {
		if _, err := store.CreateTaskRequest(ctx, id, TaskRequest{Instructions: "queued"}, "local:alice"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.CreateTaskRequest(ctx, id, TaskRequest{Instructions: "overflow"}, "local:alice"); !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("11th queued task error = %v, want conflict", err)
	}
}

func TestTaskRequestValidation(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	for _, req := range []TaskRequest{{Instructions: ""}, {Instructions: strings.Repeat("x", maxTaskPromptBytes+1)}, {Instructions: "ok", TimeoutSeconds: 86401}, {Instructions: "ok", Repos: []RepoSpec{{URL: "https://example.invalid/repo.git"}}}} {
		if _, err := store.CreateTaskRequest(ctx, id, req, "local:alice"); err == nil {
			t.Errorf("accepted invalid task request %#v", req)
		}
	}
}
