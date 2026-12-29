package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/instances"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRunEndedTaskErrorsOnlyHideMissingRuns(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"missing task", instances.ErrTaskNotFound, http.StatusNotFound},
		{"missing agent", instances.ErrNotFound, http.StatusNotFound},
		{"temporary storage error", errors.New("storage unavailable"), http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			writeRunEndedTaskError(w, tc.err)
			if w.Code != tc.want {
				t.Fatalf("status=%d want=%d", w.Code, tc.want)
			}
		})
	}
}

func addRunningPersistentTaskAgent(t *testing.T, s *testServer) string {
	t.Helper()
	ctx := context.Background()
	spec := instances.StoredSpec{Name: "task-agent", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: instances.AgentOpenCode, Owner: "local:alice"}
	if err := s.store.Reserve(ctx, spec, "create"); err != nil {
		t.Fatal(err)
	}
	if err := s.store.UpdateStatus(ctx, spec.ID, func(st *v1alpha1.AgentInstanceStatus) {
		st.Phase = string(instances.PhaseRunning)
		st.WorkloadPhase = string(instances.PhaseRunning)
	}); err != nil {
		t.Fatal(err)
	}
	return spec.ID
}

func ownerTaskRequest(r *http.Request) *http.Request {
	ctx := withIdentity(r.Context(), Identity{Subject: "local:alice", Via: "local"}, "user")
	ctx = actor.With(ctx, "local:alice")
	return r.WithContext(ctx)
}

func TestTaskAPIStartAndMetadataDoNotReturnPrompt(t *testing.T) {
	s := newTestServer(t)
	id := addRunningPersistentTaskAgent(t, s)
	prompt := strings.Repeat("x", 3000) + "private-prompt-sentinel"
	request := ownerTaskRequest(httptest.NewRequest(http.MethodPost, "/api/instances/"+id+"/tasks", strings.NewReader(`{"instructions":"`+prompt+`"}`)))
	request.SetPathValue("id", id)
	w := httptest.NewRecorder()
	s.handleStartTask(w, request)
	if w.Code != http.StatusAccepted {
		t.Fatalf("start status=%d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "private-prompt-sentinel") {
		t.Fatal("start response exposed full prompt")
	}
	var started instances.TaskRecord
	if err := json.Unmarshal(w.Body.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	get := ownerTaskRequest(httptest.NewRequest(http.MethodGet, "/api/instances/"+id+"/tasks", nil))
	get.SetPathValue("id", id)
	list := httptest.NewRecorder()
	s.handleListTasks(list, get)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), started.ID) || strings.Contains(list.Body.String(), "private-prompt-sentinel") {
		t.Fatalf("task list response=%d %s", list.Code, list.Body.String())
	}
	detail := ownerTaskRequest(httptest.NewRequest(http.MethodGet, "/api/instances/"+id+"/tasks/"+started.ID, nil))
	detail.SetPathValue("id", id)
	detail.SetPathValue("taskId", started.ID)
	dw := httptest.NewRecorder()
	s.handleGetTask(dw, detail)
	if dw.Code != http.StatusOK || strings.Contains(dw.Body.String(), "private-prompt-sentinel") {
		t.Fatalf("task detail response=%d %s", dw.Code, dw.Body.String())
	}
	cm, err := s.k8s.CoreV1().ConfigMaps(testNS).Get(context.Background(), "agenthive-task-req-"+id+"-"+started.ID, metav1.GetOptions{})
	if err != nil || !strings.Contains(cm.Data["request.json"], "private-prompt-sentinel") {
		t.Fatalf("prompt missing from owned request ConfigMap: %v", err)
	}
}

func TestRunEndedRequiresOwnActiveTaskAndAgentKey(t *testing.T) {
	s := newTestServer(t)
	agentID := addRunningPersistentTaskAgent(t, s)
	if err := s.store.UpdateStatus(context.Background(), agentID, func(st *v1alpha1.AgentInstanceStatus) {
		st.Tasks = []v1alpha1.AgentTaskRecord{{ID: "active-run", Status: "Running"}}
	}); err != nil {
		t.Fatal(err)
	}
	call := func(identity Identity, runID string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/agent/runs/"+runID+"/ended", nil)
		r.SetPathValue("id", runID)
		r = r.WithContext(withIdentity(r.Context(), identity, "user"))
		w := httptest.NewRecorder()
		s.handleRunEnded(w, r)
		return w
	}
	initialCR, err := s.store.GetCR(context.Background(), agentID)
	if err != nil {
		t.Fatal(err)
	}
	initialNudge := initialCR.Annotations["agenthive.io/task-nudge"]
	if got := call(Identity{Via: "api-key", APIKeyScope: "instance", Instance: agentID}, "active-run").Code; got != http.StatusAccepted {
		t.Fatalf("own active run status=%d, want 202", got)
	}
	record, err := s.provisioner.TaskRecord(context.Background(), agentID, "active-run")
	if err != nil || record.Status != "Running" {
		t.Fatalf("report changed the active run: status=%q err=%v", record.Status, err)
	}
	cr, err := s.store.GetCR(context.Background(), agentID)
	if err != nil {
		t.Fatal(err)
	}
	firstNudge := cr.Annotations["agenthive.io/task-nudge"]
	if firstNudge == initialNudge {
		t.Fatal("run-end report did not create the task-controller wake annotation")
	}
	if got := call(Identity{Via: "api-key", APIKeyScope: "instance", Instance: agentID}, "active-run").Code; got != http.StatusAccepted {
		t.Fatalf("second own active report status=%d, want 202", got)
	}
	cr, err = s.store.GetCR(context.Background(), agentID)
	if err != nil {
		t.Fatal(err)
	}
	if cr.Annotations["agenthive.io/task-nudge"] != firstNudge {
		t.Fatal("reports within one second caused more than one immediate nudge")
	}
	time.Sleep(1100 * time.Millisecond)
	cr, err = s.store.GetCR(context.Background(), agentID)
	if err != nil {
		t.Fatal(err)
	}
	if cr.Annotations["agenthive.io/task-nudge"] == firstNudge {
		t.Fatal("last report within the one-second window did not trigger a later nudge")
	}
	time.Sleep(1100 * time.Millisecond)
	s.runEndedMu.Lock()
	_, retained := s.runEnded[agentID]
	s.runEndedMu.Unlock()
	if retained {
		t.Fatal("run-end rate-limit state was retained after its cooldown")
	}
	for name, id := range map[string]Identity{
		"user session":    {Via: "local", Subject: "local:alice"},
		"user API key":    {Via: "api-key", APIKeyScope: "full"},
		"child agent key": {Via: "api-key", APIKeyScope: "instance", Instance: "child-agent"},
	} {
		if got := call(id, "active-run").Code; got != http.StatusNotFound {
			t.Errorf("%s status=%d, want 404", name, got)
		}
	}
	for _, runID := range []string{"another-agent-run", "missing-run"} {
		if got := call(Identity{Via: "api-key", APIKeyScope: "instance", Instance: agentID}, runID).Code; got != http.StatusNotFound {
			t.Errorf("run %q status=%d, want 404", runID, got)
		}
	}
	if err := s.store.UpdateStatus(context.Background(), agentID, func(st *v1alpha1.AgentInstanceStatus) {
		st.Tasks[0].Status = "Succeeded"
	}); err != nil {
		t.Fatal(err)
	}
	if got := call(Identity{Via: "api-key", APIKeyScope: "instance", Instance: agentID}, "active-run").Code; got != http.StatusNotFound {
		t.Fatalf("completed run status=%d, want 404", got)
	}
}

func TestChatOnlyKeyCanReportOnlyItsOwnRun(t *testing.T) {
	s := newTestServer(t)
	agentID := addRunningPersistentTaskAgent(t, s)
	if err := s.store.UpdateStatus(context.Background(), agentID, func(st *v1alpha1.AgentInstanceStatus) {
		st.Tasks = []v1alpha1.AgentTaskRecord{{ID: "own-run", Status: "Running"}}
	}); err != nil {
		t.Fatal(err)
	}
	identity := Identity{Via: "api-key", APIKeyScope: "instance", Instance: agentID}
	if !instanceKeyRouteAllowed("POST /api/agent/runs/{id}/ended", InstanceKeyResolution{Exists: true, Enabled: true, HasChat: true}) {
		t.Fatal("Chat-only key cannot reach the run-ended route")
	}
	call := func(runID string) int {
		r := httptest.NewRequest(http.MethodPost, "/api/agent/runs/"+runID+"/ended", nil)
		r.SetPathValue("id", runID)
		r = r.WithContext(withIdentity(r.Context(), identity, "user"))
		w := httptest.NewRecorder()
		s.handleRunEnded(w, r)
		return w.Code
	}
	if got := call("own-run"); got != http.StatusAccepted {
		t.Fatalf("own run report status=%d, want 202", got)
	}
	if got := call("another-agent-run"); got != http.StatusNotFound {
		t.Fatalf("other agent run report status=%d, want 404", got)
	}
}

func TestTaskAPIRejectsOversizedPrompt(t *testing.T) {
	s := newTestServer(t)
	id := addRunningPersistentTaskAgent(t, s)
	request := ownerTaskRequest(httptest.NewRequest(http.MethodPost, "/api/instances/"+id+"/tasks", strings.NewReader(`{"instructions":"`+strings.Repeat("x", 64*1024+1)+`"}`)))
	request.SetPathValue("id", id)
	w := httptest.NewRecorder()
	s.handleStartTask(w, request)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("oversized prompt status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestTaskAPIRejectsCredentialBearingRepoURLWithoutEcho(t *testing.T) {
	s := newTestServer(t)
	id := addRunningPersistentTaskAgent(t, s)
	body := `{"instructions":"clone","repos":[{"url":"ssh://git:do-not-echo@code.example/team/repo.git"}]}`
	request := ownerTaskRequest(httptest.NewRequest(http.MethodPost, "/api/instances/"+id+"/tasks", strings.NewReader(body)))
	request.SetPathValue("id", id)
	w := httptest.NewRecorder()
	s.handleStartTask(w, request)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("credential-bearing repo URL status=%d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "do-not-echo") {
		t.Fatalf("API echoed credential-like repository URL: %s", w.Body.String())
	}
}

func TestInstanceTemplateTaskRoundRejectsRepos(t *testing.T) {
	s := newTestServer(t)
	s.instanceKeyResolver = fixedInstanceKeyResolver{resolution: InstanceKeyResolution{Exists: true, Enabled: true, ChildrenSource: "templates", ChildTemplates: []string{"allowed"}}}
	r := httptest.NewRequest(http.MethodPost, "/api/instances/child/tasks", nil)
	r = r.WithContext(withIdentity(r.Context(), Identity{Subject: "local:alice", Via: "api-key", APIKeyScope: "instance", Instance: "parent"}, "user"))
	w := httptest.NewRecorder()
	if s.checkInstanceKeyTaskRepos(w, r, instances.TaskRequest{Repos: []instances.RepoSpec{{URL: "https://example.invalid/repo.git"}}}) {
		t.Fatal("restricted task repos were allowed")
	}
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "this orchestrator's children use the repositories their template sets") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}
