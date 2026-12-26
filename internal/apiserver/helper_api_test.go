package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/instances"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

func newHelperAPITestServer(t *testing.T) (*Server, *instances.Store, context.Context) {
	t.Helper()
	ctx := context.Background()
	const namespace = "helper-api-test"
	k8s := kubefake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		{Group: v1alpha1.GroupVersion.Group, Version: v1alpha1.GroupVersion.Version, Resource: "agentinstances"}: "AgentInstanceList",
	})
	settings := instances.NewAgentSettingsStore(k8s, namespace)
	store := instances.NewStore(k8s, dyn, namespace)
	credentialsStore := credentials.NewManager(k8s, namespace)
	customSkills := instances.NewCustomSkillManager(k8s, namespace)
	const helperID = "bcdfghjklmnp"
	spec := instances.StoredSpec{Name: "test-helper", ID: helperID, Namespace: "hive-" + helperID, AgentType: instances.AgentOpenCode, Capabilities: map[string]json.RawMessage{"agenthive-docs": json.RawMessage(`{}`)}}
	if err := store.Reserve(ctx, spec, "test-create"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus(ctx, helperID, func(status *v1alpha1.AgentInstanceStatus) {
		status.Phase = string(instances.PhaseRunning)
		status.WorkloadPhase = string(instances.PhaseRunning)
	}); err != nil {
		t.Fatal(err)
	}
	provisioner := instances.NewProvisioner(k8s, dyn, nil, nil, store, credentialsStore, settings, nil, instances.DefaultConfig(), customSkills)
	if err := settings.SetHelperAgentID(ctx, helperID); err != nil {
		t.Fatal(err)
	}
	docs := filepath.Join(t.TempDir(), "docs")
	if err := os.MkdirAll(filepath.Join(docs, "use", "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, "use", "agents", "index.html"), []byte(`<html><head><title>Agents</title></head><body><main><h1>Agents</h1><p>Built-in docs.</p></main></body></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	server := &Server{provisioner: provisioner, agentSettings: settings, docsDir: docs, auditLogger: NewAuditLogger(&bytes.Buffer{})}
	return server, store, ctx
}

func helperRequest(server *Server, method, path, body, owner string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	id := Identity{Subject: owner, Via: "local"}
	ctx := withIdentity(req.Context(), id, "user")
	ctx = actor.With(ctx, owner)
	ctx = actor.WithRole(ctx, "user")
	req = req.WithContext(ctx)
	if strings.Contains(path, "/questions/") {
		req.SetPathValue("id", strings.TrimPrefix(path[strings.LastIndex(path, "/questions/")+len("/questions/"):], "/"))
	}
	rec := httptest.NewRecorder()
	switch {
	case method == http.MethodPost && path == "/api/helper/questions":
		server.handleAskHelper(rec, req)
	case method == http.MethodGet && strings.HasPrefix(path, "/api/helper/questions/"):
		server.handleGetHelperQuestion(rec, req)
	case method == http.MethodDelete:
		server.handleCancelHelperQuestion(rec, req)
	case method == http.MethodGet && path == "/api/helper":
		server.handleGetHelper(rec, req)
	}
	return rec
}

func TestHelperQuestionReservationExpiresWithoutTaskID(t *testing.T) {
	server, _, ctx := newHelperAPITestServer(t)
	stale := instances.HelperQuestion{ID: "stale-reservation", AgentID: "helper", Owner: "local:alice", CreatedAt: time.Now().Add(-helperQuestionReservationTimeout - time.Second)}
	if err := server.agentSettings.SaveHelperQuestion(ctx, stale); err != nil {
		t.Fatal(err)
	}
	busy, err := server.hasOpenHelperQuestion(ctx, stale.Owner)
	if err != nil || busy {
		t.Fatalf("stale reservation busy = %v, err = %v", busy, err)
	}
	questions, err := server.agentSettings.ListHelperQuestions(ctx)
	if err != nil || len(questions) != 1 || questions[0].Open {
		t.Fatalf("stale reservation = %#v, err = %v; want closed", questions, err)
	}
	fresh := instances.HelperQuestion{ID: "fresh-reservation", AgentID: "helper", Owner: "local:bob", CreatedAt: time.Now()}
	if err := server.agentSettings.SaveHelperQuestion(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	busy, err = server.hasOpenHelperQuestion(ctx, fresh.Owner)
	if err != nil || !busy {
		t.Fatalf("fresh reservation busy = %v, err = %v; want busy", busy, err)
	}
}

func TestHelperLookupErrorsDistinguishMissingFromTemporary(t *testing.T) {
	if reason, err := helperAvailabilityLookupError(instances.ErrNotFound); reason != "agent_not_found" || err != nil {
		t.Fatalf("missing helper result = (%q, %v)", reason, err)
	}
	transient := errors.New("temporary lookup failure")
	if reason, err := helperAvailabilityLookupError(transient); reason != "" || !errors.Is(err, transient) {
		t.Fatalf("temporary helper result = (%q, %v)", reason, err)
	}
	server, _, ctx := newHelperAPITestServer(t)
	question := instances.HelperQuestion{ID: "lookup-question", AgentID: "helper", Owner: "local:alice", TaskID: "missing-task", CreatedAt: time.Now()}
	if err := server.agentSettings.SaveHelperQuestion(ctx, question); err != nil {
		t.Fatal(err)
	}
	if gone, err := server.closeMissingHelperTask(ctx, question, transient); gone || err != nil {
		t.Fatalf("temporary task result = (%v, %v), want retained", gone, err)
	}
	questions, err := server.agentSettings.ListHelperQuestions(ctx)
	if err != nil || len(questions) != 1 || !questions[0].Open {
		t.Fatalf("temporary failure changed question state: %#v, %v", questions, err)
	}
	if gone, err := server.closeMissingHelperTask(ctx, question, instances.ErrTaskNotFound); !gone || err != nil {
		t.Fatalf("missing task result = (%v, %v), want closed", gone, err)
	}
	questions, err = server.agentSettings.ListHelperQuestions(ctx)
	if err != nil || len(questions) != 1 || questions[0].Open {
		t.Fatalf("missing task did not close question: %#v, %v", questions, err)
	}
}

func TestHelperDeletedAgentDoesNotLockUser(t *testing.T) {
	server, _, ctx := newHelperAPITestServer(t)
	question := instances.HelperQuestion{ID: "0123456789abcdef0123456789abcdef", AgentID: "deletedagent", TaskID: "0123456789abcdef", Owner: "local:alice"}
	if err := server.agentSettings.SaveHelperQuestion(ctx, question); err != nil {
		t.Fatal(err)
	}
	if _, err := server.provisioner.TaskRecord(ctx, question.AgentID, question.TaskID); err == nil {
		t.Fatal("expected deleted helper lookup to fail")
	}
	busy, err := server.hasOpenHelperQuestion(ctx, "local:alice")
	if busy || err != nil {
		t.Errorf("busy=%v err=%v, want free", busy, err)
	}
}

func TestHelperStartResponseKeepsIDWhenQueueLookupFails(t *testing.T) {
	record := instances.TaskRecord{ID: "task", Status: "Queued"}
	response := helperAcceptedQuestionResponse("question", record, 3, errors.New("queue lookup failed"))
	if response.ID != "question" || response.Status != "Queued" || response.QueuedAhead != 0 {
		t.Fatalf("accepted response = %#v", response)
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "queuedAhead") {
		t.Fatalf("response included unknown queue position: %s", encoded)
	}
}

func TestHelperAuditIncludesClientAndAuthVia(t *testing.T) {
	var output bytes.Buffer
	server := &Server{auditLogger: NewAuditLogger(&output)}
	req := httptest.NewRequest(http.MethodPost, "/api/helper/questions", nil)
	req.RemoteAddr = "192.0.2.1:1234"
	id := Identity{Subject: "local:alice", Role: "user", Via: "local"}
	req = req.WithContext(withIdentity(req.Context(), id, "user"))
	server.auditHelper(req, "helper.question.start", "question-id", "agent-page", http.StatusAccepted)
	var record AuditRecord
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &record); err != nil {
		t.Fatal(err)
	}
	if record.Client != req.RemoteAddr || record.Actor.Via != id.Via {
		t.Fatalf("audit client/via = (%q, %q), want (%q, %q)", record.Client, record.Actor.Via, req.RemoteAddr, id.Via)
	}
}

func TestValidateHelperQuestionPlaceUsesRestrictedIdentifier(t *testing.T) {
	for _, tc := range []struct {
		place string
		valid bool
	}{
		{"agents/edit-agent", true},
		{"a1-b2", true},
		{"", false},
		{"Agents", false},
		{"agent page", false},
		{"agents\nedit", false},
		{"agents?tab=edit", false},
	} {
		t.Run(tc.place, func(t *testing.T) {
			err := validateHelperQuestionRequest(helperQuestionRequest{Place: tc.place, DocsPage: "/docs/use/agents/", Question: "help"})
			if (err == nil) != tc.valid {
				t.Fatalf("place %q valid = %v, err = %v", tc.place, err == nil, err)
			}
		})
	}
}

func TestValidateHelperContextFieldSizeLimits(t *testing.T) {
	valid := strings.Repeat("x", 8187) // 5-byte label plus value totals exactly 8 KiB.
	request := helperQuestionRequest{Place: "images/recipe-editor", DocsPage: "/docs/admin/images/", Question: "help", Fields: []helperContextField{{Label: "Image", Value: valid}}}
	if err := validateHelperQuestionRequest(request); err != nil {
		t.Fatalf("8 KiB aggregate context rejected: %v", err)
	}
	request.Fields[0].Value += "x"
	if err := validateHelperQuestionRequest(request); err == nil {
		t.Fatal("context over the 8 KiB aggregate limit was accepted")
	}
	request.Fields[0].Value = strings.Repeat("x", 8193)
	if err := validateHelperQuestionRequest(request); err == nil {
		t.Fatal("field over the 8 KiB individual limit was accepted")
	}
}

func TestHelperQueuedAheadCountsOnlyEarlierQueuedTasks(t *testing.T) {
	start := time.Unix(100, 0)
	target := instances.TaskRecord{ID: "target", Status: "Queued", CreatedAt: &[]time.Time{start.Add(3 * time.Second)}[0], QueuedCount: 9}
	records := []instances.TaskRecord{
		{ID: "later", Status: "Queued", CreatedAt: &[]time.Time{start.Add(4 * time.Second)}[0]},
		{ID: "running", Status: "Running", CreatedAt: &[]time.Time{start}[0]},
		{ID: "earlier-1", Status: "Queued", CreatedAt: &[]time.Time{start}[0]},
		{ID: "target", Status: "Queued", CreatedAt: target.CreatedAt},
		{ID: "earlier-2", Status: "Queued", CreatedAt: &[]time.Time{start.Add(time.Second)}[0]},
	}
	if got := helperQueuedAhead(target, records); got != 2 {
		t.Fatalf("queued ahead = %d, want 2", got)
	}
	target.Status = "Running"
	if got := helperQueuedAhead(target, records); got != 0 {
		t.Fatalf("running queued ahead = %d, want 0", got)
	}
}

func TestHelperAskOwnershipCancelAndTaskContract(t *testing.T) {
	server, _, ctx := newHelperAPITestServer(t)
	const owner = "local:alice"
	body := `{"place":"agent-page","docsPage":"/docs/use/agents/","fields":[{"label":"Status","value":"Running"}],"question":"How do I inspect this?"}`
	availability := helperRequest(server, http.MethodGet, "/api/helper", "", owner)
	if availability.Code != http.StatusOK || strings.Contains(availability.Body.String(), "bcdfghjklmnp") || strings.Contains(availability.Body.String(), "test-helper") {
		t.Fatalf("availability response exposes helper or failed: %d %s", availability.Code, availability.Body.String())
	}
	accepted := helperRequest(server, http.MethodPost, "/api/helper/questions", body, owner)
	if accepted.Code != http.StatusAccepted {
		t.Fatalf("ask status = %d, body = %s", accepted.Code, accepted.Body.String())
	}
	var response helperQuestionResponse
	if err := json.Unmarshal(accepted.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.ID == "" || response.Status != "Queued" || strings.Contains(accepted.Body.String(), "bcdfghjklmnp") {
		t.Fatalf("ask response = %#v", response)
	}
	questions, err := server.agentSettings.ListHelperQuestions(ctx)
	if err != nil || len(questions) != 1 || questions[0].Owner != owner || questions[0].TaskID == "" || !questions[0].Open {
		t.Fatalf("durable question metadata = %#v, %v", questions, err)
	}
	record, err := server.provisioner.TaskRecord(ctx, questions[0].AgentID, questions[0].TaskID)
	if err != nil || record.TimeoutSeconds != helperQuestionTimeoutSeconds {
		t.Fatalf("question task = %#v, %v", record, err)
	}
	requests, err := server.provisioner.TaskRecords(ctx, questions[0].AgentID)
	if err != nil || len(requests) != 1 || requests[0].Handoff == nil || requests[0].Handoff.State != instances.TaskHandoffDisabled {
		t.Fatalf("task handoff contract = %#v, %v", requests, err)
	}
	second := helperRequest(server, http.MethodPost, "/api/helper/questions", body, owner)
	if second.Code != http.StatusConflict || !strings.Contains(second.Body.String(), `"code":"user_busy"`) {
		t.Fatalf("second open question = %d %s", second.Code, second.Body.String())
	}
	otherRead := helperRequest(server, http.MethodGet, "/api/helper/questions/"+response.ID, "", "local:bob")
	unknownRead := helperRequest(server, http.MethodGet, "/api/helper/questions/00000000000000000000000000000000", "", "local:bob")
	if otherRead.Code != http.StatusNotFound || unknownRead.Code != http.StatusNotFound || otherRead.Body.String() != unknownRead.Body.String() {
		t.Fatalf("other/unknown question responses differ: %d %s / %d %s", otherRead.Code, otherRead.Body.String(), unknownRead.Code, unknownRead.Body.String())
	}
	read := helperRequest(server, http.MethodGet, "/api/helper/questions/"+response.ID, "", owner)
	if read.Code != http.StatusOK || !strings.Contains(read.Body.String(), `"status":"Queued"`) {
		t.Fatalf("question read = %d %s", read.Code, read.Body.String())
	}
	cancel := helperRequest(server, http.MethodDelete, "/api/helper/questions/"+response.ID, "", owner)
	if cancel.Code != http.StatusAccepted || !strings.Contains(cancel.Body.String(), `"status":"Cancelling"`) {
		t.Fatalf("question cancel = %d %s", cancel.Code, cancel.Body.String())
	}
	if strings.Contains(server.auditLogger.out.(*bytes.Buffer).String(), "How do I inspect this?") {
		t.Fatal("audit log contains question text")
	}
}

func TestHelperAuthNoneUsesGlobalOpenQuestionLimit(t *testing.T) {
	server, _, _ := newHelperAPITestServer(t)
	body := `{"place":"agent-page","docsPage":"/docs/use/agents/","question":"Question"}`
	request := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/helper/questions", strings.NewReader(body))
		ctx := withIdentity(req.Context(), Identity{Subject: "none:", Via: "none"}, "admin")
		ctx = actor.With(ctx, "none:")
		ctx = actor.WithRole(ctx, "admin")
		req = req.WithContext(ctx)
		rec := httptest.NewRecorder()
		server.handleAskHelper(rec, req)
		return rec
	}
	if first := request(); first.Code != http.StatusAccepted {
		t.Fatalf("first auth-none question = %d %s", first.Code, first.Body.String())
	}
	if second := request(); second.Code != http.StatusConflict || !strings.Contains(second.Body.String(), `"code":"user_busy"`) {
		t.Fatalf("second auth-none question = %d %s", second.Code, second.Body.String())
	}
}

func TestHelperContinueAndTimedOutPartialAnswer(t *testing.T) {
	server, store, ctx := newHelperAPITestServer(t)
	previousLogOutput := log.Writer()
	var logOutput bytes.Buffer
	log.SetOutput(&logOutput)
	defer log.SetOutput(previousLogOutput)
	restarted := &Server{provisioner: server.provisioner, agentSettings: server.agentSettings, docsDir: server.docsDir, auditLogger: server.auditLogger}
	const owner = "local:alice"
	body := `{"place":"agent-page","docsPage":"/docs/use/agents/","question":"What happens?"}`
	accepted := helperRequest(server, http.MethodPost, "/api/helper/questions", body, owner)
	if accepted.Code != http.StatusAccepted {
		t.Fatalf("ask status = %d, body = %s", accepted.Code, accepted.Body.String())
	}
	var first helperQuestionResponse
	if err := json.Unmarshal(accepted.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	questions, err := server.agentSettings.ListHelperQuestions(ctx)
	if err != nil || len(questions) != 1 {
		t.Fatalf("question metadata = %#v, %v", questions, err)
	}
	initial, err := server.provisioner.TaskRecord(ctx, questions[0].AgentID, questions[0].TaskID)
	if err != nil {
		t.Fatal(err)
	}
	initial.Status = "Succeeded"
	initial.SessionID = "session-1"
	if err := store.SaveTaskRecord(ctx, questions[0].AgentID, initial, "Initial answer"); err != nil {
		t.Fatal(err)
	}
	otherContinue := helperRequest(restarted, http.MethodPost, "/api/helper/questions", `{"place":"agent-page","docsPage":"/docs/use/agents/","question":"No access","continue":"`+first.ID+`"}`, "local:bob")
	if otherContinue.Code != http.StatusNotFound {
		t.Fatalf("other owner continue = %d %s", otherContinue.Code, otherContinue.Body.String())
	}
	continuedBody := `{"place":"agent-page","docsPage":"/docs/use/agents/","question":"Can you explain the next step?","continue":"` + first.ID + `"}`
	continued := helperRequest(restarted, http.MethodPost, "/api/helper/questions", continuedBody, owner)
	if continued.Code != http.StatusAccepted {
		t.Fatalf("continue status = %d, body = %s", continued.Code, continued.Body.String())
	}
	var second helperQuestionResponse
	if err := json.Unmarshal(continued.Body.Bytes(), &second); err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID {
		t.Fatalf("continue changed question ID: %q -> %q", first.ID, second.ID)
	}
	questions, err = server.agentSettings.ListHelperQuestions(ctx)
	if err != nil || len(questions) != 1 || questions[0].TaskID == initial.ID {
		t.Fatalf("continued question metadata = %#v, %v", questions, err)
	}
	partial, err := server.provisioner.TaskRecord(ctx, questions[0].AgentID, questions[0].TaskID)
	if err != nil {
		t.Fatal(err)
	}
	partial.Status = "Failed"
	partial.Reason = "timed out"
	if err := store.SaveTaskRecord(ctx, questions[0].AgentID, partial, "Partial answer"); err != nil {
		t.Fatal(err)
	}
	read := helperRequest(server, http.MethodGet, "/api/helper/questions/"+first.ID, "", owner)
	if read.Code != http.StatusOK || !strings.Contains(read.Body.String(), `"answer":"Partial answer"`) || !strings.Contains(read.Body.String(), `"errorCode":"time_limit"`) {
		t.Fatalf("timed out partial answer = %d %s", read.Code, read.Body.String())
	}
	audit := server.auditLogger.out.(*bytes.Buffer).String()
	if strings.Contains(audit, "What happens?") || strings.Contains(audit, "Can you explain the next step?") || strings.Contains(audit, "Initial answer") || strings.Contains(audit, "Partial answer") {
		t.Fatal("audit log contains question or answer text")
	}
	if strings.Contains(logOutput.String(), "What happens?") || strings.Contains(logOutput.String(), "Can you explain the next step?") || strings.Contains(logOutput.String(), "Initial answer") || strings.Contains(logOutput.String(), "Partial answer") {
		t.Fatalf("process log contains question or answer text: %q", logOutput.String())
	}
	newHelper := instances.StoredSpec{Name: "replacement-helper", ID: "cdefghjklmnp", Namespace: "hive-cdefghjklmnp", AgentType: instances.AgentOpenCode, Capabilities: map[string]json.RawMessage{"agenthive-docs": json.RawMessage(`{}`)}}
	if err := store.Reserve(ctx, newHelper, "test-replacement"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus(ctx, newHelper.ID, func(status *v1alpha1.AgentInstanceStatus) {
		status.Phase = string(instances.PhaseRunning)
		status.WorkloadPhase = string(instances.PhaseRunning)
	}); err != nil {
		t.Fatal(err)
	}
	if err := server.agentSettings.SetHelperAgentID(ctx, newHelper.ID); err != nil {
		t.Fatal(err)
	}
	changedHelperContinue := helperRequest(restarted, http.MethodPost, "/api/helper/questions", continuedBody, owner)
	if changedHelperContinue.Code != http.StatusNotFound {
		t.Fatalf("continue after helper change = %d %s", changedHelperContinue.Code, changedHelperContinue.Body.String())
	}
}

func TestHelperQueueFullAndStoppedErrors(t *testing.T) {
	server, store, ctx := newHelperAPITestServer(t)
	const owner = "local:alice"
	const helperID = "bcdfghjklmnp"
	for i := 0; i < 10; i++ {
		if _, err := store.CreateTaskRequest(ctx, helperID, instances.TaskRequest{Instructions: "occupied"}, "local:bob"); err != nil {
			t.Fatal(err)
		}
	}
	body := `{"place":"agent-page","docsPage":"/docs/use/agents/","question":"Question"}`
	full := helperRequest(server, http.MethodPost, "/api/helper/questions", body, owner)
	if full.Code != http.StatusTooManyRequests || !strings.Contains(full.Body.String(), `"code":"queue_full"`) {
		t.Fatalf("full queue = %d %s", full.Code, full.Body.String())
	}
	spec, err := store.GetByID(ctx, helperID)
	if err != nil {
		t.Fatal(err)
	}
	spec.Stopped = true
	if err := store.SaveSpec(ctx, *spec, "test-stop"); err != nil {
		t.Fatal(err)
	}
	stopped := helperRequest(server, http.MethodPost, "/api/helper/questions", body, "local:carol")
	if stopped.Code != http.StatusConflict || !strings.Contains(stopped.Body.String(), `"code":"helper_stopped"`) {
		t.Fatalf("stopped helper = %d %s", stopped.Code, stopped.Body.String())
	}
}

func TestHelperSimultaneousQuestionsLeaveOnlyOneOpen(t *testing.T) {
	server, _, _ := newHelperAPITestServer(t)
	body := `{"place":"agent-page","docsPage":"/docs/use/agents/","question":"Question"}`
	start := make(chan struct{})
	statuses := make(chan int, 2)
	var wait sync.WaitGroup
	for range 2 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			statuses <- helperRequest(server, http.MethodPost, "/api/helper/questions", body, "local:alice").Code
		}()
	}
	close(start)
	wait.Wait()
	close(statuses)
	count := map[int]int{}
	for status := range statuses {
		count[status]++
	}
	if count[http.StatusAccepted] != 1 || count[http.StatusConflict] != 1 {
		t.Fatalf("simultaneous ask statuses = %#v", count)
	}
}
