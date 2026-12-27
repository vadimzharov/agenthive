package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testClient(t *testing.T, handler http.HandlerFunc) *apiClient {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	cfg := &config{url: s.URL, key: "test-key"}
	c, err := newAPIClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func captureStdout(fn func()) string {
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	fn()
	w.Close()
	os.Stdout = old
	b, _ := io.ReadAll(r)
	return string(b)
}

func captureStderr(fn func()) string {
	old := os.Stderr
	r, w, _ := os.Pipe()
	os.Stderr = w
	fn()
	w.Close()
	os.Stderr = old
	b, _ := io.ReadAll(r)
	return string(b)
}

// ---- ME ----

func TestMe(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("missing bearer")
		}
		if r.URL.Path != "/api/auth/me" {
			t.Errorf("wrong path: %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode(map[string]any{"subject": "user-123", "role": "admin", "mode": "local", "via": "apiKey"})
	})
	out := captureStdout(func() { cmdMe(c, false) })
	if !strings.Contains(out, "auth: local") || !strings.Contains(out, "via: apiKey") {
		t.Errorf("output missing auth mode or via: %s", out)
	}
	if !strings.Contains(out, "subject: user-123") {
		t.Errorf("output missing subject: %s", out)
	}
	if !strings.Contains(out, "role: admin") {
		t.Errorf("output missing role: %s", out)
	}
}

func TestRunEndedRetriesServerErrors(t *testing.T) {
	var calls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/agent/runs/run-1/ended" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := calls.Add(1); got < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	if code := cmdRun(c, []string{"ended", "run-1"}, false); code != 0 {
		t.Fatalf("exit = %d", code)
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("calls = %d, want 3", got)
	}
}

func TestRunEndedCheckDoesNotCallServer(t *testing.T) {
	var calls atomic.Int32
	c := testClient(t, func(http.ResponseWriter, *http.Request) { calls.Add(1) })
	if code := cmdRun(c, []string{"ended", "--check"}, false); code != 0 {
		t.Fatalf("exit = %d", code)
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("calls = %d, want 0", got)
	}
}

func TestRunEndedDoesNotRetryClientErrors(t *testing.T) {
	var calls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNotFound)
	})
	if code := cmdRun(c, []string{"ended", "missing"}, false); code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("calls = %d, want 1", got)
	}
}

func TestRunEndedBoundsHangingRequests(t *testing.T) {
	var calls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		<-r.Context().Done()
	})
	started := time.Now()
	_ = captureStderr(func() { _ = cmdRun(c, []string{"ended", "run-1"}, false) })
	if got := calls.Load(); got != 3 {
		t.Fatalf("calls = %d, want 3", got)
	}
	if elapsed := time.Since(started); elapsed > 11*time.Second {
		t.Fatalf("hanging request retries took %s", elapsed)
	}
}

func TestMeJSON(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"subject": "user-123", "role": "admin"})
	})
	out := captureStdout(func() { cmdMe(c, true) })
	if !strings.Contains(out, `"subject"`) || !strings.Contains(out, `"role"`) {
		t.Errorf("json output: %s", out)
	}
}

// ---- LIMITS ----

func TestLimits(t *testing.T) {
	os.Setenv("AGENTHIVE_INSTANCE_ID", "test-id")
	defer os.Unsetenv("AGENTHIVE_INSTANCE_ID")

	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/instances/test-id" {
			t.Errorf("wrong path: %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode(map[string]any{
			"effectiveMaxChildren": 5,
			"childCount":           2,
		})
	})
	out := captureStdout(func() { cmdLimits(c, false) })
	if !strings.Contains(out, "maxChildren: 5") {
		t.Errorf("output: %s", out)
	}
	if !strings.Contains(out, "children: 2") {
		t.Errorf("output: %s", out)
	}
}

// Outside a pod `ah limits` shows the owner quota: TestLimitsOutsidePodShowsQuota.

// ---- TEMPLATES ----

func TestTemplates(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]map[string]any{
			{"id": "tpl-1", "name": "reviewer", "builtIn": false, "description": "code reviewer"},
		})
	})
	out := captureStdout(func() { cmdTemplates(c, false) })
	if !strings.Contains(out, "tpl-1") || !strings.Contains(out, "reviewer") {
		t.Errorf("output: %s", out)
	}
}

func TestTemplatesEmpty(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("[]"))
	})
	out := captureStdout(func() { cmdTemplates(c, false) })
	if !strings.Contains(out, "(none)") {
		t.Errorf("expected (none) for empty templates: %q", out)
	}
}

func TestNoTrailingSpacesInTables(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]map[string]any{
			{"id": "a", "name": "short", "builtIn": false, "description": "x"},
			{"id": "b", "name": "a very long name", "builtIn": true, "description": "this is a long description"},
		})
	})
	out := captureStdout(func() { cmdTemplates(c, false) })
	for i, line := range strings.Split(out, "\n") {
		if strings.HasSuffix(line, " ") {
			t.Errorf("line %d has trailing space: %q", i, line)
		}
	}
}

// ---- GET ----

func TestGet(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"spec":       map[string]any{"id": "abc", "name": "worker", "agentType": "opencode", "mode": "task"},
			"phase":      "Succeeded",
			"taskStatus": "Succeeded",
			"childCount": 0,
		})
	})
	out := captureStdout(func() { cmdGet(c, []string{"abc"}, false) })
	if !strings.Contains(out, "id: abc") || !strings.Contains(out, "phase: Succeeded") {
		t.Errorf("output: %s", out)
	}
}

// ---- CREATE ----

func TestCreateFromFile(t *testing.T) {
	tmp := t.TempDir()
	f := tmp + "/agent.json"
	os.WriteFile(f, []byte(`{"name":"test","agentType":"opencode"}`), 0644)

	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/instances" {
			t.Errorf("wrong method/path: %s %s", r.Method, r.URL.Path)
		}
		io.ReadAll(r.Body)
		json.NewEncoder(w).Encode(map[string]any{"spec": map[string]any{"id": "new-id"}})
	})
	out := captureStdout(func() { cmdCreate(c, []string{"-f", f}, false) })
	if !strings.Contains(out, "new-id") {
		t.Errorf("output: %s", out)
	}
}

func TestCreateCheck(t *testing.T) {
	tmp := t.TempDir()
	f := tmp + "/agent.json"
	os.WriteFile(f, []byte(`{"name":"test","agentType":"opencode"}`), 0644)

	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/instances/check" {
			t.Errorf("wrong path: %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode(map[string]any{"warnings": []any{}})
	})
	out := captureStdout(func() { cmdCreate(c, []string{"-f", f, "--check"}, false) })
	if !strings.Contains(out, "Validation passed") {
		t.Errorf("output: %s", out)
	}
}

func TestCreateCheckWarnings(t *testing.T) {
	tmp := t.TempDir()
	f := tmp + "/agent.json"
	os.WriteFile(f, []byte(`{"name":"test","agentType":"opencode"}`), 0644)

	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"warnings": []any{"deprecated agent type", "missing capability"},
		})
	})
	out := captureStdout(func() { cmdCreate(c, []string{"-f", f, "--check"}, false) })
	if !strings.Contains(out, "deprecated agent type") {
		t.Errorf("output: %s", out)
	}
}

func TestCreateTemplate(t *testing.T) {
	var body map[string]any
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&body)
		json.NewEncoder(w).Encode(map[string]any{"spec": map[string]any{"id": "tpl-created"}})
	})
	out := captureStdout(func() {
		cmdCreate(c, []string{"--template", "tpl-1", "--param", "taskInstructions=do work"}, false)
	})
	if !strings.Contains(out, "tpl-created") {
		t.Errorf("output: %s", out)
	}
	if body["templateId"] != "tpl-1" {
		t.Errorf("templateId: %v", body["templateId"])
	}
}

func TestCreateTemplateWithCredentials(t *testing.T) {
	var body map[string]any
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&body)
		json.NewEncoder(w).Encode(map[string]any{"spec": map[string]any{"id": "tpl-cred"}})
	})
	cmdCreate(c, []string{"--template", "tpl-1", "--param", "credentials.model=cred-1"}, false)
	params, _ := body["parameters"].(map[string]any)
	creds, _ := params["credentials"].(map[string]any)
	if creds["model"] != "cred-1" {
		t.Errorf("credential not set: %v", creds)
	}
}

// ---- DELETE ----

func TestDelete(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			t.Error("wrong method")
		}
		if r.URL.Query().Get("confirm") != "true" {
			t.Error("missing confirm")
		}
		w.WriteHeader(http.StatusNoContent)
	})
	out := captureStdout(func() { cmdDelete(c, []string{"abc"}, false) })
	if !strings.Contains(out, "abc") {
		t.Errorf("output: %s", out)
	}
}

func TestDelete202(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		w.Write([]byte(`{"spec":{"id":"abc"},"phase":"Deleting"}`))
	})
	code := cmdDelete(c, []string{"abc"}, false)
	if code != 0 {
		t.Errorf("expected exit 0 for 202, got %d", code)
	}
	out := captureStdout(func() { cmdDelete(c, []string{"abc"}, false) })
	if !strings.Contains(out, "abc") {
		t.Errorf("output: %s", out)
	}
}

func TestDelete200(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"spec":{"id":"abc"}}`))
	})
	code := cmdDelete(c, []string{"abc"}, false)
	if code != 0 {
		t.Errorf("expected exit 0 for 200, got %d", code)
	}
}

// ---- HANDOFF ----

func TestHandoff(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"state":   "submitted",
			"outcome": "completed",
			"body":    "PR merged, tests passing",
		})
	})
	out := captureStdout(func() { cmdHandoff(c, []string{"abc"}, false) })
	if !strings.Contains(out, "state: submitted") {
		t.Errorf("output: %s", out)
	}
	if !strings.Contains(out, "PR merged") {
		t.Errorf("output: %s", out)
	}
}

func TestHandoffTask(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/instances/abc/tasks/t1/handoff" {
			t.Errorf("wrong path: %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode(map[string]any{"state": "submitted", "body": "done"})
	})
	cmdHandoff(c, []string{"abc", "--task", "t1"}, false)
}

// ---- LOGS ----

func TestLogs(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/instances/abc/logs" {
			t.Errorf("wrong path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte("line1\nline2\n"))
	})
	out := captureStdout(func() { cmdLogs(c, []string{"abc"}, false) })
	if !strings.Contains(out, "line1") || !strings.Contains(out, "line2") {
		t.Errorf("output: %s", out)
	}
}

func TestLogsTail(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("tailLines") != "10" {
			t.Errorf("wrong query: %s", r.URL.RawQuery)
		}
		w.Write([]byte("last line"))
	})
	cmdLogs(c, []string{"abc", "--tail", "10"}, false)
}

func TestLogsFiltersHandoffMarkers(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("line1\nline2\nAGENTHIVE-HANDOFF-BEGIN nonce123\nYWJj\nAGENTHIVE-HANDOFF-END nonce123 sha256\n"))
	})
	out := captureStdout(func() { cmdLogs(c, []string{"abc"}, false) })
	if strings.Contains(out, "AGENTHIVE-HANDOFF-BEGIN") {
		t.Errorf("handoff markers should be filtered: %s", out)
	}
	if strings.Contains(out, "YWJj") {
		t.Errorf("handoff base64 should be filtered: %s", out)
	}
	if !strings.Contains(out, "line1") || !strings.Contains(out, "line2") {
		t.Errorf("normal lines should remain: %s", out)
	}
	if !strings.Contains(out, "ah handoff") {
		t.Errorf("should mention handoff command: %s", out)
	}
}

func TestLogsRawKeepsMarkers(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("line1\nAGENTHIVE-HANDOFF-BEGIN n\nYWJj\nAGENTHIVE-HANDOFF-END n sha\n"))
	})
	out := captureStdout(func() { cmdLogs(c, []string{"abc", "--raw"}, false) })
	if !strings.Contains(out, "AGENTHIVE-HANDOFF-BEGIN") {
		t.Errorf("raw should keep markers: %s", out)
	}
}

// ---- TASK ----

func TestTaskStart(t *testing.T) {
	tmp := t.TempDir()
	f := tmp + "/task.json"
	os.WriteFile(f, []byte(`{"instructions":"do work"}`), 0644)

	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/instances/abc/tasks" {
			t.Errorf("wrong: %s %s", r.Method, r.URL.Path)
		}
		json.NewEncoder(w).Encode(map[string]any{"id": "task-1"})
	})
	out := captureStdout(func() { cmdTask(c, []string{"abc", "-f", f}, false) })
	if !strings.Contains(out, "task-1") {
		t.Errorf("output: %s", out)
	}
}

func TestTaskFilePassesAutoContinue(t *testing.T) {
	tmp := t.TempDir()
	f := tmp + "/task.json"
	if err := os.WriteFile(f, []byte(`{"instructions":"continue work","autoContinue":{"maxRounds":7}}`), 0600); err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		json.NewEncoder(w).Encode(map[string]any{"id": "task-7"})
	})
	if code := cmdTask(c, []string{"abc", "-f", f}, false); code != 0 {
		t.Fatalf("cmdTask exit = %d", code)
	}
	auto, ok := body["autoContinue"].(map[string]any)
	if !ok || auto["maxRounds"] != float64(7) {
		t.Fatalf("autoContinue request = %#v", body["autoContinue"])
	}
}

func TestTaskInstructions(t *testing.T) {
	var body map[string]any
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&body)
		json.NewEncoder(w).Encode(map[string]any{"id": "task-2"})
	})
	cmdTask(c, []string{"abc", "--instructions", "do work", "--handoff", "report"}, false)
	if body["instructions"] != "do work" {
		t.Errorf("instructions: %v", body["instructions"])
	}
}

// ---- TASKS ----

func TestTasksList(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]map[string]any{
			{"id": "t1", "status": "Succeeded", "continuable": true},
			{"id": "t2", "status": "Running", "continuable": false},
		})
	})
	out := captureStdout(func() { cmdTasks(c, []string{"abc"}, false) })
	if !strings.Contains(out, "t1") || !strings.Contains(out, "Succeeded") {
		t.Errorf("output: %s", out)
	}
}

func TestTasksEmpty(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/tasks") {
			w.Write([]byte("[]"))
			return
		}
		// GET /api/instances/abc returns persistent mode
		json.NewEncoder(w).Encode(map[string]any{
			"spec": map[string]any{"id": "abc", "mode": "persistent"},
		})
	})
	out := captureStdout(func() { cmdTasks(c, []string{"abc"}, false) })
	if !strings.Contains(out, "(none)") {
		t.Errorf("expected (none): %q", out)
	}
}

func TestTasksTaskModeAgent(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/tasks") {
			w.Write([]byte("[]"))
			return
		}
		// GET /api/instances/abc returns task mode
		json.NewEncoder(w).Encode(map[string]any{
			"spec": map[string]any{"id": "abc", "mode": "task"},
		})
	})
	out := captureStdout(func() { cmdTasks(c, []string{"abc"}, false) })
	if !strings.Contains(out, "task-mode agent") || !strings.Contains(out, "ah handoff") {
		t.Errorf("expected task-mode message: %q", out)
	}
}

// ---- WAIT CONCURRENCY ----

func TestWaitConcurrency(t *testing.T) {
	var mu sync.Mutex
	var maxConcurrent int32
	var current int32
	var totalRequests int32

	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&current, 1)
		defer atomic.AddInt32(&current, -1)
		atomic.AddInt32(&totalRequests, 1)

		mu.Lock()
		if int(n) > int(maxConcurrent) {
			maxConcurrent = n
		}
		mu.Unlock()

		// Small delay to allow concurrency to build up
		time.Sleep(50 * time.Millisecond)

		json.NewEncoder(w).Encode(map[string]any{
			"phase":           "Succeeded",
			"taskStatus":      "Succeeded",
			"taskHandoff":     map[string]any{"state": "submitted"},
			"spec":            map[string]any{"id": r.URL.Query().Get("id")},
			"taskStartedAt":   time.Now().Add(-time.Minute),
			"taskCompletedAt": time.Now(),
		})
	}))
	defer s.Close()

	cfg := &config{url: s.URL, key: "test-key"}
	c, _ := newAPIClient(cfg)

	// 7 IDs to test max 5 concurrent
	ids := make([]string, 7)
	for i := range ids {
		ids[i] = fmt.Sprintf("id-%d", i)
	}

	captureStdout(func() {
		cmdWait(c, ids, false)
	})

	if maxConcurrent > 5 {
		t.Errorf("max concurrent requests: %d (expected <= 5)", maxConcurrent)
	}
	if totalRequests < 7 {
		t.Errorf("total requests: %d (expected 7)", totalRequests)
	}
}

func TestWaitOutputHeader(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"phase":       "Succeeded",
			"taskStatus":  "Succeeded",
			"taskHandoff": map[string]any{"state": "submitted"},
		})
	})
	out := captureStdout(func() { cmdWait(c, []string{"abc"}, false) })
	if !strings.Contains(out, "ID") || !strings.Contains(out, "STATUS") || !strings.Contains(out, "HANDOFF") || !strings.Contains(out, "TOOK") {
		t.Errorf("missing header: %s", out)
	}
	if !strings.Contains(out, "abc") {
		t.Errorf("missing id row: %s", out)
	}
}

func TestWaitJSON(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"phase":       "Succeeded",
			"taskStatus":  "Succeeded",
			"taskHandoff": map[string]any{"state": "submitted"},
		})
	})
	out := captureStdout(func() { cmdWait(c, []string{"abc"}, true) })
	if !strings.Contains(out, `"id":"abc"`) {
		t.Errorf("expected JSON with id: %s", out)
	}
	if strings.Contains(out, "ID") && strings.Contains(out, "STATUS") {
		t.Errorf("should not have table header in JSON: %s", out)
	}
}

func TestWaitErrorExit(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":"instance not found"}`))
	})
	code := cmdWait(c, []string{"nonexistent"}, false)
	if code != 1 {
		t.Errorf("expected exit code 1 for error, got %d", code)
	}
}

func TestWaitErrorStderr(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":"instance not found"}`))
	})
	errOut := captureStderr(func() { cmdWait(c, []string{"nonexistent"}, false) })
	if !strings.Contains(errOut, "nonexistent") || !strings.Contains(errOut, "404") {
		t.Errorf("expected error on stderr: %s", errOut)
	}
}

// ---- Bearer auth ----

func TestBearerAuth(t *testing.T) {
	const key = "recognizable-secret-key"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			t.Error("missing bearer")
		}
		w.WriteHeader(http.StatusConflict)
		w.Write([]byte(`{"error":"child limit reached"}`))
	}))
	defer s.Close()
	cfg := &config{url: s.URL, key: key}
	c, _ := newAPIClient(cfg)
	b, status, _ := c.do(http.MethodGet, "/api/test", nil)
	if status != 409 || serverMessage(b) != "child limit reached" {
		t.Fatalf("status=%d message=%q", status, serverMessage(b))
	}
	if strings.Contains(serverMessage(b), key) {
		t.Fatal("key leaked in serverMessage")
	}
}

// ---- Error format ----

func TestErrorFormat(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		w.Write([]byte(`{"error":"child limit reached (3/3)"}`))
	})
	errOut := captureStderr(func() { cmdGet(c, []string{"abc"}, false) })
	if !strings.Contains(errOut, "error: 409 Conflict: child limit reached (3/3)") {
		t.Errorf("error: %s", errOut)
	}
}

func TestExitCodeError(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":"not found"}`))
	})
	code := cmdGet(c, []string{"abc"}, false)
	if code != 1 {
		t.Errorf("expected exit code 1, got %d", code)
	}
}

func TestExitCodeUsage(t *testing.T) {
	code := cmdGet(nil, []string{}, false)
	if code != 2 {
		t.Errorf("expected exit code 2, got %d", code)
	}
}

// ---- Global flags after command ----

func TestGlobalFlagAfterCommand(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"spec":  map[string]any{"id": "abc", "name": "test"},
			"phase": "Running",
		})
	}))
	defer s.Close()
	os.Setenv("AGENTHIVE_URL", s.URL)
	os.Setenv("AGENTHIVE_API_KEY", "test-key")
	defer func() {
		os.Unsetenv("AGENTHIVE_URL")
		os.Unsetenv("AGENTHIVE_API_KEY")
	}()
	out := captureStdout(func() { run([]string{"get", "abc", "--json"}) })
	if !strings.Contains(out, `"id"`) || !strings.Contains(out, `"spec"`) {
		t.Errorf("expected JSON output: %s", out)
	}
}

func TestGlobalFlagBeforeCommand(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"spec":  map[string]any{"id": "abc", "name": "test"},
			"phase": "Running",
		})
	}))
	defer s.Close()
	os.Setenv("AGENTHIVE_URL", s.URL)
	os.Setenv("AGENTHIVE_API_KEY", "test-key")
	defer func() {
		os.Unsetenv("AGENTHIVE_URL")
		os.Unsetenv("AGENTHIVE_API_KEY")
	}()
	out := captureStdout(func() { run([]string{"--json", "get", "abc"}) })
	if !strings.Contains(out, `"id"`) || !strings.Contains(out, `"spec"`) {
		t.Errorf("expected JSON output: %s", out)
	}
}

// A task round's record has status/handoff, not phase/taskHandoff (#1183 review).
func TestWaitTaskRoundRecord(t *testing.T) {
	var gotPath string
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		json.NewEncoder(w).Encode(map[string]any{
			"status":  "Succeeded",
			"handoff": map[string]any{"state": "submitted", "outcome": "completed"},
		})
	})
	out := captureStdout(func() { cmdWait(c, []string{"abc", "--task", "t1"}, false) })
	if gotPath != "/api/instances/abc/tasks/t1" {
		t.Errorf("path = %q", gotPath)
	}
	if !strings.Contains(out, "abc  Succeeded  yes") {
		t.Errorf("row = %q", out)
	}
}

func TestWaitTaskAutoContinueNotice(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"status":       "Succeeded",
			"handoff":      map[string]any{"state": "missing"},
			"autoContinue": map[string]any{"maxRounds": 4, "round": 3, "stopReason": "no-changes"},
		})
	})
	errOut := captureStderr(func() { cmdWait(c, []string{"abc", "--task", "t1"}, false) })
	if !strings.Contains(errOut, "stopped after 3 rounds: no-changes") || !strings.Contains(errOut, "work may be unfinished") || !strings.Contains(errOut, "continueTask or autoContinue") {
		t.Fatalf("wait stderr = %q", errOut)
	}
	jsonErr := captureStderr(func() { cmdWait(c, []string{"abc", "--task", "t1"}, true) })
	if !strings.Contains(jsonErr, "stopped after 3 rounds: no-changes") || !strings.Contains(jsonErr, "work may be unfinished") {
		t.Fatalf("JSON wait stderr = %q", jsonErr)
	}
}

func TestWaitRunningOneAndSeveral(t *testing.T) {
	oldInterval := waitRunningInterval
	waitRunningInterval = 0
	t.Cleanup(func() { waitRunningInterval = oldInterval })
	var calls sync.Map
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			t.Errorf("unexpected long poll query %q", r.URL.RawQuery)
		}
		v, _ := calls.LoadOrStore(r.URL.Path, new(atomic.Int32))
		n := v.(*atomic.Int32).Add(1)
		phase := "Starting"
		if n > 1 {
			phase = "Running"
		}
		json.NewEncoder(w).Encode(map[string]any{"phase": phase, "spec": map[string]any{"mode": "persistent"}})
	})
	for _, ids := range [][]string{{"one"}, {"one", "two"}} {
		if code := cmdWait(c, append([]string{"--running"}, ids...), true); code != 0 {
			t.Fatalf("ids %v: exit %d", ids, code)
		}
	}
}

func TestWaitRunningFailsOnEachTerminalStartPhase(t *testing.T) {
	for _, phase := range []string{"Failed", "Stopped", "Deleting", "NotDeployed"} {
		t.Run(phase, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				json.NewEncoder(w).Encode(map[string]any{"phase": phase, "message": "start reason"})
			})
			result := waitOneMode(c, "agent", "", 290, true, 0)
			if result.Phase != "error" || !strings.Contains(result.Status, phase) || !strings.Contains(result.Status, "start reason") {
				t.Fatalf("result = %#v", result)
			}
		})
	}
}

func TestWaitRunningReturnsOnFirstFailure(t *testing.T) {
	oldInterval := waitRunningInterval
	waitRunningInterval = 0
	t.Cleanup(func() { waitRunningInterval = oldInterval })
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		phase := "Starting"
		if strings.HasSuffix(r.URL.Path, "/failed") {
			phase = "Failed"
		}
		json.NewEncoder(w).Encode(map[string]any{"phase": phase})
	})
	if code := cmdWait(c, []string{"--running", "waiting", "failed", "--timeout", "1h"}, true); code != 1 {
		t.Fatalf("exit = %d, want immediate failure", code)
	}
}

func TestWaitRunningDegradedRecoversAndTimeout(t *testing.T) {
	oldInterval := waitRunningInterval
	waitRunningInterval = 0
	t.Cleanup(func() { waitRunningInterval = oldInterval })
	var calls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		phase := "Degraded"
		if calls.Add(1) > 1 {
			phase = "Running"
		}
		json.NewEncoder(w).Encode(map[string]any{"phase": phase})
	})
	if result := waitOneMode(c, "agent", "", 290, true, 0); result.Phase != "Running" {
		t.Fatalf("result = %#v", result)
	}
	cTimeout := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"phase": "Starting"})
	})
	if code := cmdWait(cTimeout, []string{"--running", "agent", "--timeout", "1ns"}, true); code != 1 {
		t.Fatalf("timeout exit = %d", code)
	}
}

func TestWaitPersistentWithoutTaskAndRunningUsage(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			t.Errorf("unexpected query %q", r.URL.RawQuery)
		}
		json.NewEncoder(w).Encode(map[string]any{"phase": "Running", "spec": map[string]any{"mode": "persistent"}})
	})
	errOut := captureStderr(func() {
		if code := cmdWait(c, []string{"agent"}, false); code != 1 {
			t.Errorf("exit = %d", code)
		}
	})
	if !strings.Contains(errOut, "ah wait --running agent") || !strings.Contains(errOut, "ah wait agent/<task>") {
		t.Fatalf("stderr = %q", errOut)
	}
	if code := cmdWait(c, []string{"--running", "agent/task"}, true); code != 2 {
		t.Fatalf("task path exit = %d", code)
	}
	if code := cmdWait(c, []string{"--running", "agent", "--task", "task"}, true); code != 2 {
		t.Fatalf("--task exit = %d", code)
	}
}

func TestWaitRunningRetriesGatewayErrorsAndOmitsEmptyMessage(t *testing.T) {
	var calls atomic.Int32
	codes := []int{http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout}
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if n := int(calls.Add(1)); n <= len(codes) {
			w.WriteHeader(codes[n-1])
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"phase": "Running"})
	})
	result := waitOneMode(c, "agent", "", 290, true, 0)
	if result.Phase != "Running" || result.Status != "" {
		t.Fatalf("result = %#v", result)
	}
}
