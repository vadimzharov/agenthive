package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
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
	r := readWaitRequest(http.MethodGet, "/api/instances/"+id+"/tasks/"+readWaitTaskID+query, key)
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
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() { defer wg.Done(); getTaskReadWait(s, id, "?wait=60", true) }()
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s.instanceWaitHub.mu.Lock()
		count := len(s.instanceWaitHub.listeners[id])
		s.instanceWaitHub.mu.Unlock()
		if count == 5 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if w := getTaskReadWait(s, id, "?wait=60", true); w.Code != http.StatusTooManyRequests {
		t.Fatalf("sixth wait status=%d body=%s", w.Code, w.Body.String())
	}
	for _, query := range []string{"?wait=301", "?wait=abc"} {
		if w := getTaskReadWait(s, id, query, false); w.Code != http.StatusBadRequest {
			t.Errorf("query %s status=%d body=%s", query, w.Code, w.Body.String())
		}
	}
	if err := s.store.SaveTaskRecord(context.Background(), id, instances.TaskRecord{ID: readWaitTaskID, Status: "Succeeded", RequestedBy: "local:alice"}, ""); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	// All five held requests have released their shared API-key slots.
	release, ok := s.readWaits.acquire("key:read-wait-key")
	if !ok {
		t.Fatal("wait slot remained occupied after handlers returned")
	}
	release()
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

func jsonHasStatus(data []byte, status string) bool {
	var value map[string]any
	if json.Unmarshal(data, &value) != nil {
		return false
	}
	return value["status"] == status || value["taskStatus"] == status
}

func readWaitTimePtr(value time.Time) *time.Time { return &value }
