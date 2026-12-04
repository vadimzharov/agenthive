package apiserver

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/vadimzharov/agenthive/internal/instances"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestValidSessionName(t *testing.T) {
	for _, name := range []string{"agent", "tab-2", "1", "a-very-long-session-123"} {
		if !validSessionName.MatchString(name) {
			t.Errorf("%q should be valid", name)
		}
	}
	for _, name := range []string{"", "Agent", "-tab", "tab_2", "tab/2", "tab-" + string(make([]byte, 32))} {
		if validSessionName.MatchString(name) {
			t.Errorf("%q should be invalid", name)
		}
	}
}

type fakeSessionCommandExecutor struct {
	mu       sync.Mutex
	sessions map[string]bool
}

func (f *fakeSessionCommandExecutor) ExecCommandAgentByID(_ context.Context, _ instances.ShellTarget, command []string, stdout io.Writer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case len(command) >= 3 && command[0] == "/bin/sh":
		names := make([]string, 0, len(f.sessions))
		for name := range f.sessions {
			names = append(names, name)
		}
		sort.Strings(names)
		_, _ = io.WriteString(stdout, strings.Join(names, "\n"))
	case len(command) == 4 && command[0] == "env" && command[1] == "AGENTHIVE_SESSION_DETACH=1" && strings.HasSuffix(command[2], "agenthive-session"):
		if f.sessions[command[3]] {
			return fmt.Errorf("already exists")
		}
		f.sessions[command[3]] = true
	case len(command) == 4 && command[0] == "tmux" && command[1] == "kill-session":
		// tmux matches "-t name" by prefix ("tab" would kill "tab-2", "agen"
		// the default tab); the handler must use the exact form "=name".
		if !strings.HasPrefix(command[3], "=") {
			return fmt.Errorf("non-exact tmux target %q", command[3])
		}
		name := strings.TrimPrefix(command[3], "=")
		if !f.sessions[name] {
			return fmt.Errorf("not found")
		}
		delete(f.sessions, name)
	default:
		return fmt.Errorf("unexpected command")
	}
	return nil
}

func TestSessionHandlersLimitAndLifecycle(t *testing.T) {
	s := newOwnershipTestServer(t)
	spec := instances.StoredSpec{Name: "sessions", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Mode: "persistent", AgentType: instances.AgentCodex, WorkloadName: "codex-01", Owner: "local:alice"}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatal(err)
	}
	_, err := s.k8s.CoreV1().Pods(spec.Namespace).Create(context.Background(), &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: spec.WorkloadName + "-0", Namespace: spec.Namespace},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{Name: "agent", Ready: true}}},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	fakeExec := &fakeSessionCommandExecutor{sessions: map[string]bool{}}
	s.sessionCommandExecutor = fakeExec
	path := "/api/instances/" + spec.ID + "/sessions"
	request := func(method, url, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, url, bytes.NewBufferString(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, r)
		return w
	}
	created := request(http.MethodPost, path, `{}`)
	if created.Code != http.StatusCreated || !strings.Contains(created.Body.String(), `"tab-2"`) {
		t.Fatalf("create response: %d %s", created.Code, created.Body.String())
	}
	deleted := request(http.MethodDelete, path+"/tab-2", "")
	if deleted.Code != http.StatusNoContent {
		t.Fatalf("delete status %d: %s", deleted.Code, deleted.Body.String())
	}
	reserved := request(http.MethodDelete, path+"/agent", "")
	if reserved.Code != http.StatusConflict {
		t.Fatalf("default delete status %d, want 409", reserved.Code)
	}

	var wg sync.WaitGroup
	statuses := make(chan int, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); statuses <- request(http.MethodPost, path, `{}`).Code }()
	}
	wg.Wait()
	close(statuses)
	createdCount, conflictCount := 0, 0
	for status := range statuses {
		if status == http.StatusCreated {
			createdCount++
		}
		if status == http.StatusConflict {
			conflictCount++
		}
	}
	if createdCount != 3 || conflictCount != 2 {
		t.Fatalf("concurrent creates: created=%d conflicts=%d, want 3 and 2", createdCount, conflictCount)
	}
	listed := request(http.MethodGet, path, "")
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"maxSessions":4`) {
		t.Fatalf("list response: %d %s", listed.Code, listed.Body.String())
	}
}

func TestSessionHandlersOpencode(t *testing.T) {
	s := newOwnershipTestServer(t)
	spec := instances.StoredSpec{Name: "oc-sessions", ID: "bcdfghjklmnr", Namespace: "hive-bcdfghjklmnr", Mode: "persistent", AgentType: instances.AgentOpenCode, WorkloadName: "opencode-01", Owner: "local:alice", OpencodeTerminalEnabled: true}
	if err := s.store.Reserve(context.Background(), spec, "req2"); err != nil {
		t.Fatal(err)
	}
	_, err := s.k8s.CoreV1().Pods(spec.Namespace).Create(context.Background(), &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: spec.WorkloadName + "-0", Namespace: spec.Namespace},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{Name: "agent", Ready: true}}},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	fakeExec := &fakeSessionCommandExecutor{sessions: map[string]bool{}}
	s.sessionCommandExecutor = fakeExec
	path := "/api/instances/" + spec.ID + "/sessions"
	request := func(method, url, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, url, bytes.NewBufferString(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, r)
		return w
	}
	listed := request(http.MethodGet, path, "")
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"maxSessions":4`) {
		t.Fatalf("opencode list response: %d %s", listed.Code, listed.Body.String())
	}
	created := request(http.MethodPost, path, `{}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("opencode create response: %d %s", created.Code, created.Body.String())
	}
}

func TestTerminalSessionArgValidation(t *testing.T) {
	for _, tc := range []struct {
		query  string
		wantOK bool
	}{
		{"", true}, {"?arg=agent", true}, {"?arg=tab-2", true},
		{"?arg=bad_name", false}, {"?arg=one&arg=two", false}, {"?arg=", false},
	} {
		t.Run(tc.query, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/terminal/"+tc.query, nil)
			w := httptest.NewRecorder()
			if got := validTerminalSessionArg(w, r); got != tc.wantOK {
				t.Fatalf("got valid=%v, want %v", got, tc.wantOK)
			}
			if !tc.wantOK && w.Code != 400 {
				t.Fatalf("status %d, want 400", w.Code)
			}
		})
	}
}
