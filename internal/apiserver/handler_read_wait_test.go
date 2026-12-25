package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/instances"
)

const readWaitTaskID = "0123456789abcdef"

func readWaitRequest(method, path string, key bool) *http.Request {
	r := httptest.NewRequest(method, path, nil)
	id := Identity{Subject: "local:alice", Via: "local"}
	if key {
		id.Via = "api-key"
		id.APIKeyID = "read-wait-key"
		id.APIKeyScope = "full"
	}
	return r.WithContext(withIdentity(r.Context(), id, "user"))
}

func readWaitIdentityContext(ctx context.Context, key bool) context.Context {
	id := Identity{Subject: "local:alice", Via: "local"}
	if key {
		id.Via, id.APIKeyID, id.APIKeyScope = "api-key", "read-wait-key", "full"
	}
	return withIdentity(ctx, id, "user")
}

func addRunningReadWaitTask(t *testing.T, s *testServer) string {
	t.Helper()
	spec := instances.StoredSpec{Name: "wait-task-record", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Mode: "task", WorkloadName: "opencode-01", TaskStatus: "Running", Owner: "local:alice"}
	if err := s.store.Reserve(context.Background(), spec, "wait-task-record"); err != nil {
		t.Fatal(err)
	}
	record := instances.TaskRecord{ID: readWaitTaskID, Status: "Running", CreatedAt: readWaitTimePtr(time.Now().UTC()), RequestedBy: "local:alice"}
	if err := s.store.SaveTaskRecord(context.Background(), spec.ID, record, ""); err != nil {
		t.Fatal(err)
	}
	return spec.ID
}

func getTaskReadWait(s *testServer, id, query string, key bool) *httptest.ResponseRecorder {
	return getTaskReadWaitContext(s, id, query, key, context.Background())
}

func getTaskReadWaitContext(s *testServer, id, query string, key bool, ctx context.Context) *httptest.ResponseRecorder {
	r := readWaitRequest(http.MethodGet, "/api/instances/"+id+"/tasks/"+readWaitTaskID+query, key).WithContext(readWaitIdentityContext(ctx, key))
	r.SetPathValue("id", id)
	r.SetPathValue("taskId", readWaitTaskID)
	w := httptest.NewRecorder()
	s.handleGetTask(w, r)
	return w
}

func TestHandleGetTaskWaitReturnsOnSavedTerminalRecord(t *testing.T) {
	s := newTestServer(t)
	id := addRunningReadWaitTask(t, s)
	done := make(chan *httptest.ResponseRecorder, 1)
	started := time.Now()
	go func() { done <- getTaskReadWait(s, id, "?wait=5", false) }()
	time.Sleep(50 * time.Millisecond)
	record := instances.TaskRecord{ID: readWaitTaskID, Status: "Succeeded", CreatedAt: readWaitTimePtr(started), CompletedAt: readWaitTimePtr(time.Now().UTC()), RequestedBy: "local:alice"}
	if err := s.store.SaveTaskRecord(context.Background(), id, record, "finished"); err != nil {
		t.Fatal(err)
	}
	select {
	case w := <-done:
		if elapsed := time.Since(started); elapsed >= 5*time.Second {
			t.Fatalf("terminal task wait took %s", elapsed)
		}
		if w.Code != http.StatusOK || !jsonHasStatus(w.Body.Bytes(), "Succeeded") {
			t.Fatalf("task GET = %d %s", w.Code, w.Body.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("task wait did not return on saved terminal record")
	}
}

func TestHandleGetTaskWaitTimeoutReturnsRunningRecord(t *testing.T) {
	s := newTestServer(t)
	id := addRunningReadWaitTask(t, s)
	started := time.Now()
	w := getTaskReadWait(s, id, "?wait=1", false)
	elapsed := time.Since(started)
	if w.Code != http.StatusOK || !jsonHasStatus(w.Body.Bytes(), "Running") {
		t.Fatalf("task GET = %d %s", w.Code, w.Body.String())
	}
	if elapsed < 900*time.Millisecond || elapsed > 3*time.Second {
		t.Fatalf("wait timeout took %s", elapsed)
	}
}

func TestHandleGetTaskWaitLimitAndValidation(t *testing.T) {
	s := newTestServer(t)
	id := addRunningReadWaitTask(t, s)
	type waiter struct {
		cancel context.CancelFunc
		done   chan *httptest.ResponseRecorder
	}
	waiters := make([]waiter, 5)
	for i := range waiters {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan *httptest.ResponseRecorder, 1)
		waiters[i] = waiter{cancel: cancel, done: done}
		go func() { done <- getTaskReadWaitContext(s, id, "?wait=60", true, ctx) }()
	}
	listenerCount := func() int {
		s.instanceWaitHub.mu.Lock()
		defer s.instanceWaitHub.mu.Unlock()
		return len(s.instanceWaitHub.listeners[id])
	}
	waitForListeners := func(want int) bool {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if listenerCount() == want {
				return true
			}
			time.Sleep(5 * time.Millisecond)
		}
		return listenerCount() == want
	}
	if !waitForListeners(5) {
		t.Fatalf("active handler wait listeners = %d, want 5", listenerCount())
	}
	if w := getTaskReadWait(s, id, "?wait=60", true); w.Code != http.StatusTooManyRequests {
		t.Fatalf("sixth wait status=%d body=%s", w.Code, w.Body.String())
	}
	for _, query := range []string{"?wait=301", "?wait=abc"} {
		if w := getTaskReadWait(s, id, query, false); w.Code != http.StatusBadRequest {
			t.Errorf("query %s status=%d body=%s", query, w.Code, w.Body.String())
		}
	}

	waiters[0].cancel()
	<-waiters[0].done
	if !waitForListeners(4) {
		t.Fatalf("cancelled handler did not release its listener; count=%d", listenerCount())
	}
	ctx, cancel := context.WithCancel(context.Background())
	replacementDone := make(chan *httptest.ResponseRecorder, 1)
	go func() { replacementDone <- getTaskReadWaitContext(s, id, "?wait=60", true, ctx) }()
	if !waitForListeners(5) {
		cancel()
		<-replacementDone
		t.Fatal("new handler was not accepted after a wait slot was released")
	}
	cancel()
	<-replacementDone

	if err := s.store.SaveTaskRecord(context.Background(), id, instances.TaskRecord{ID: readWaitTaskID, Status: "Succeeded", RequestedBy: "local:alice"}, ""); err != nil {
		t.Fatal(err)
	}
	for _, pending := range waiters[1:] {
		<-pending.done
	}
}

func TestHandleGetInstanceWaitAndPersistentImmediate(t *testing.T) {
	s := newTestServer(t)
	const taskModeID = "bcdfghjklmnp"
	taskSpec := instances.StoredSpec{Name: "wait-task", ID: taskModeID, Namespace: "hive-" + taskModeID, Mode: "task", TaskStatus: "Running", Owner: "local:alice"}
	if err := s.store.Reserve(context.Background(), taskSpec, "wait-task"); err != nil {
		t.Fatal(err)
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		r := readWaitRequest(http.MethodGet, "/api/instances/"+taskModeID+"?wait=5", false)
		r.SetPathValue("id", taskModeID)
		w := httptest.NewRecorder()
		s.handleGet(w, r)
		done <- w
	}()
	time.Sleep(50 * time.Millisecond)
	taskSpec.TaskStatus = "Succeeded"
	taskSpec.UpdatedAt = time.Now().UTC()
	if err := s.store.SaveTaskResult(context.Background(), taskSpec); err != nil {
		t.Fatal(err)
	}
	select {
	case w := <-done:
		if w.Code != http.StatusOK || !jsonHasStatus(w.Body.Bytes(), "Succeeded") {
			t.Fatalf("instance GET = %d %s", w.Code, w.Body.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("instance wait did not return after SaveTaskResult")
	}
	const persistentID = "qrstvwxz2456"
	if err := s.store.Reserve(context.Background(), instances.StoredSpec{Name: "wait-persistent", ID: persistentID, Namespace: "hive-" + persistentID, Mode: "persistent", Owner: "local:alice"}, "wait-persistent"); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	r := readWaitRequest(http.MethodGet, "/api/instances/"+persistentID+"?wait=60", false)
	r.SetPathValue("id", persistentID)
	w := httptest.NewRecorder()
	s.handleGet(w, r)
	if w.Code != http.StatusOK || time.Since(started) > time.Second {
		t.Fatalf("persistent GET waited or failed: elapsed=%s status=%d body=%s", time.Since(started), w.Code, w.Body.String())
	}
}

func TestHandleGetWaitEnrichesLatestSurfaceAuth(t *testing.T) {
	s := newTestServer(t)
	const id = "bcdfghjklmnp"
	spec := instances.StoredSpec{
		Name: "wait-protected", ID: id, Namespace: "hive-" + id, AgentType: instances.AgentOpenCode,
		Mode: "task", TaskStatus: "Running", Owner: "local:alice",
		Capabilities: map[string]json.RawMessage{"terminal": json.RawMessage(`{"tty":{"external":true,"host":"tty.example","auth":"agenthive"}}`)},
	}
	if err := s.store.Reserve(context.Background(), spec, "wait-protected"); err != nil {
		t.Fatal(err)
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		r := readWaitRequest(http.MethodGet, "/api/instances/"+id+"?wait=5", false)
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		s.handleGet(w, r)
		done <- w
	}()
	time.Sleep(50 * time.Millisecond)
	spec.TaskStatus = "Succeeded"
	if err := s.store.SaveTaskResult(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	w := <-done
	var got struct {
		SurfaceAuthAvailable  bool                         `json:"surfaceAuthAvailable"`
		SurfaceAuthReasonCode string                       `json:"surfaceAuthReasonCode"`
		SurfaceAuthIssues     []instances.SurfaceAuthIssue `json:"surfaceAuthIssues"`
		Capabilities          map[string]json.RawMessage   `json:"capabilities"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("instance GET = %d %s", w.Code, w.Body.String())
	}
	if got.SurfaceAuthAvailable || got.SurfaceAuthReasonCode != "public-url-missing" || len(got.SurfaceAuthIssues) == 0 || got.SurfaceAuthIssues[0].Code != "public-url-missing" || !strings.Contains(string(got.Capabilities["terminal"]), `"auth":"agenthive"`) {
		t.Fatalf("wait response lost surface auth enrichment: %+v", got)
	}
}

func jsonHasStatus(data []byte, status string) bool {
	var value map[string]any
	if json.Unmarshal(data, &value) != nil {
		return false
	}
	return value["status"] == status || value["taskStatus"] == status
}

func readWaitTimePtr(value time.Time) *time.Time { return &value }
