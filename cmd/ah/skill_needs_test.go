package main

import (
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// Columns the agenthive-access skill tells agents to choose by (#1185).
func TestAttachableColumnsForChoosing(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/credentials":
			json.NewEncoder(w).Encode([]any{
				map[string]any{"id": "c1", "name": "gh", "kind": "env", "envKeys": []any{"GH_TOKEN", "GIT_AUTHOR_NAME"}, "description": "GitHub\nbot token"},
				map[string]any{"id": "c2", "name": "kube", "kind": "file", "envVar": "KUBECONFIG"},
				map[string]any{"id": "c3", "name": "harbor", "kind": "registry", "registryServer": "registry.example"},
			})
		case "/api/capabilities":
			json.NewEncoder(w).Encode([]any{map[string]any{"id": "buildkit", "summary": "Builds", "requires": map[string]any{"tools": []any{"buildctl"}}}})
		case "/api/settings/harness-tool-images":
			json.NewEncoder(w).Encode([]any{map[string]any{"name": "Minimal", "isDefault": true, "tools": []any{"git"}}})
		}
	})
	out := captureStdout(func() { cmdAttachable(c, []string{"credentials", "capabilities", "toolbox-images"}, false) })
	for _, want := range []string{
		"GH_TOKEN,GIT_AUTHOR_NAME", "GitHub bot token", "KUBECONFIG", "registry.example",
		"buildkit  buildctl", "Minimal  true",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestCreateFromTemplateWithName(t *testing.T) {
	var body map[string]any
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &body)
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{"spec": map[string]any{"id": "new1"}})
	})
	out := captureStdout(func() {
		cmdCreate(c, []string{"--template", "t1", "--name", "review-worker", "--param", "taskInstructions=Review", "--param", "credentials.model=c1"}, false)
	})
	if body["name"] != "review-worker" || body["templateId"] != "t1" {
		t.Fatalf("body = %v", body)
	}
	params, _ := body["parameters"].(map[string]any)
	if params["taskInstructions"] != "Review" || params["name"] != nil {
		t.Fatalf("parameters = %v", params)
	}
	if !strings.Contains(out, "new1") {
		t.Fatalf("output = %q", out)
	}
}

func TestWaitPollAndProxyFallback(t *testing.T) {
	var calls atomic.Int32
	var queries []string
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		switch calls.Add(1) {
		case 1:
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		case 2:
			json.NewEncoder(w).Encode(map[string]any{"phase": "Running", "spec": map[string]any{"mode": "task"}})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"phase": "Succeeded", "taskStatus": "Succeeded"})
	})
	if rc := cmdWait(c, []string{"a1"}, true); rc != 0 {
		t.Fatalf("rc = %d", rc)
	}
	if len(queries) != 3 || queries[0] != "" || queries[1] != "" || queries[2] != "wait=55" {
		t.Fatalf("queries = %q, want two mode checks then wait=55", queries)
	}
	queries = nil
	calls.Store(1)
	cmdWait(c, []string{"a1", "--poll", "30"}, true)
	if len(queries) != 2 || queries[0] != "" || queries[1] != "wait=30" {
		t.Fatalf("--poll 30 queries = %v", queries)
	}
	if rc := cmdWait(c, []string{"a1", "--poll", "400"}, true); rc != 2 {
		t.Fatalf("--poll 400 rc = %d, want 2", rc)
	}
}

func TestLimitsOutsidePodShowsQuota(t *testing.T) {
	t.Setenv("AGENTHIVE_INSTANCE_ID", "")
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/quota" {
			t.Errorf("path = %s", r.URL.Path)
		}
		w.Write([]byte(`{"limit":null,"used":2}`))
	})
	out := captureStdout(func() { cmdLimits(c, false) })
	if !strings.Contains(out, "agents: 2") || !strings.Contains(out, "agentLimit: unlimited") {
		t.Fatalf("output = %q", out)
	}
}

// One `ah wait` covers a task-mode agent and a persistent agent's round.
func TestWaitMixedAgentAndTaskRound(t *testing.T) {
	var paths []string
	var mu sync.Mutex
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		if strings.Contains(r.URL.Path, "/tasks/") {
			json.NewEncoder(w).Encode(map[string]any{"status": "Succeeded", "handoff": map[string]any{"state": "submitted"}})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"phase": "Succeeded", "taskStatus": "Succeeded", "taskHandoff": map[string]any{"state": "submitted"}})
	})
	out := captureStdout(func() { cmdWait(c, []string{"a1", "p1/t1"}, false) })
	sort.Strings(paths)
	if strings.Join(paths, " ") != "/api/instances/a1 /api/instances/p1/tasks/t1" {
		t.Fatalf("paths = %v", paths)
	}
	if !strings.Contains(out, "a1  ") || !strings.Contains(out, "p1/t1  Succeeded  yes") {
		t.Fatalf("output = %q", out)
	}
}
