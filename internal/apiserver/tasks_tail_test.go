package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/actor"
)

func TestTailLinesText(t *testing.T) {
	tests := []struct {
		name string
		text string
		n    int
		want string
	}{
		{
			name: "exact number of lines",
			text: "line1\nline2\nline3\n",
			n:    3,
			want: "line1\nline2\nline3\n",
		},
		{
			name: "fewer lines than n",
			text: "line1\nline2\n",
			n:    5,
			want: "line1\nline2\n",
		},
		{
			name: "one line",
			text: "only line\n",
			n:    1,
			want: "only line\n",
		},
		{
			name: "empty string",
			text: "",
			n:    10,
			want: "",
		},
		{
			name: "trailing partial line",
			text: "line1\nline2\nline3",
			n:    2,
			want: "line2\nline3",
		},
		{
			name: "trailing partial line with n=1",
			text: "line1\nline2\nline3",
			n:    1,
			want: "line3",
		},
		{
			name: "many lines tail 2",
			text: "line1\nline2\nline3\nline4\nline5\n",
			n:    2,
			want: "line4\nline5\n",
		},
		{
			name: "single newline",
			text: "\n",
			n:    1,
			want: "\n",
		},
		{
			name: "two newlines",
			text: "\n\n",
			n:    1,
			want: "\n",
		},
		{
			name: "long tail request",
			text: "a\nb\nc\nd\ne\nf\ng\nh\ni\nj\n",
			n:    100,
			want: "a\nb\nc\nd\ne\nf\ng\nh\ni\nj\n",
		},
		{
			name: "trailing partial line counts as line",
			text: "a\nb\nc",
			n:    3,
			want: "a\nb\nc",
		},
		{
			name: "trailing partial line with extra complete line before",
			text: "a\nb\nc\nd\npartial",
			n:    2,
			want: "d\npartial",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tailLinesText(tt.text, tt.n)
			if got != tt.want {
				t.Errorf("tailLinesText(%q, %d) = %q, want %q", tt.text, tt.n, got, tt.want)
			}
		})
	}
}

func TestParseTailLinesParam(t *testing.T) {
	tests := []struct {
		name           string
		query          string
		wantN          int
		wantErrWritten bool
		wantCode       int
	}{
		{
			name:           "absent",
			query:          "",
			wantN:          0,
			wantErrWritten: false,
			wantCode:       0,
		},
		{
			name:           "valid 20",
			query:          "tailLines=20",
			wantN:          20,
			wantErrWritten: false,
			wantCode:       0,
		},
		{
			name:           "valid 1",
			query:          "tailLines=1",
			wantN:          1,
			wantErrWritten: false,
			wantCode:       0,
		},
		{
			name:           "valid 10000",
			query:          "tailLines=10000",
			wantN:          10000,
			wantErrWritten: false,
			wantCode:       0,
		},
		{
			name:           "above 10000 returns 400",
			query:          "tailLines=10001",
			wantN:          0,
			wantErrWritten: true,
			wantCode:       http.StatusBadRequest,
		},
		{
			name:           "zero returns 400",
			query:          "tailLines=0",
			wantN:          0,
			wantErrWritten: true,
			wantCode:       http.StatusBadRequest,
		},
		{
			name:           "negative returns 400",
			query:          "tailLines=-5",
			wantN:          0,
			wantErrWritten: true,
			wantCode:       http.StatusBadRequest,
		},
		{
			name:           "non-integer returns 400",
			query:          "tailLines=abc",
			wantN:          0,
			wantErrWritten: true,
			wantCode:       http.StatusBadRequest,
		},
		{
			name:           "float returns 400",
			query:          "tailLines=3.5",
			wantN:          0,
			wantErrWritten: true,
			wantCode:       http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := &url.URL{}
			if tt.query != "" {
				u.RawQuery = tt.query
			}
			r := httptest.NewRequest("GET", "/?"+u.RawQuery, nil)
			w := httptest.NewRecorder()
			n, errWritten := parseTailLinesParam(w, r)
			if errWritten != tt.wantErrWritten {
				t.Errorf("errorWritten = %v, want %v", errWritten, tt.wantErrWritten)
			}
			if n != tt.wantN {
				t.Errorf("n = %d, want %d", n, tt.wantN)
			}
			if tt.wantCode != 0 && w.Code != tt.wantCode {
				t.Errorf("status = %d, want %d", w.Code, tt.wantCode)
			}
			if tt.wantCode == 0 && w.Code != http.StatusOK {
				t.Errorf("status = %d, want 200 (no error written)", w.Code)
			}
		})
	}
}

func TestTailLinesTextCountLines(t *testing.T) {
	// Verify that the number of lines returned matches the requested count.
	text := ""
	for i := 0; i < 100; i++ {
		text += "line" + string(rune('a'+i%26)) + "\n"
	}
	for _, n := range []int{1, 5, 10, 50, 100} {
		t.Run("n="+string(rune('0'+n/10)), func(t *testing.T) {
			result := tailLinesText(text, n)
			lines := strings.SplitAfter(result, "\n")
			// Remove trailing empty element from SplitAfter on text ending with \n
			if len(lines) > 0 && lines[len(lines)-1] == "" {
				lines = lines[:len(lines)-1]
			}
			if len(lines) != n {
				t.Errorf("got %d lines, want %d; result=%q", len(lines), n, result)
			}
		})
	}
}

// addFinishedTaskWithOutput creates a finished task record and a task output
// ConfigMap with the given content.
func addFinishedTaskWithOutput(t *testing.T, s *testServer, instanceID string, taskID, output string) {
	t.Helper()
	if err := s.store.UpdateStatus(context.Background(), instanceID, func(st *v1alpha1.AgentInstanceStatus) {
		st.Tasks = append(st.Tasks, v1alpha1.AgentTaskRecord{
			ID:     taskID,
			Status: "Succeeded",
		})
	}); err != nil {
		t.Fatalf("update status: %v", err)
	}
	_, err := s.k8s.CoreV1().ConfigMaps(testNS).Create(context.Background(), &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "agenthive-task-output-" + instanceID + "-" + taskID,
			Namespace: testNS,
		},
		Data: map[string]string{"output": output},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create output ConfigMap: %v", err)
	}
}

func TestHandleTaskLogsWithTailLines(t *testing.T) {
	s := newTestServer(t)
	id := addRunningPersistentTaskAgent(t, s)
	taskID := "0123456789abcdef"
	output := "line1\nline2\nline3\nline4\nline5\n"
	addFinishedTaskWithOutput(t, s, id, taskID, output)

	tests := []struct {
		name     string
		query    string
		wantCode int
		wantBody string
	}{
		{
			name:     "no tailLines returns full output",
			query:    "",
			wantCode: http.StatusOK,
			wantBody: output,
		},
		{
			name:     "tailLines=2 returns last 2 lines",
			query:    "tailLines=2",
			wantCode: http.StatusOK,
			wantBody: "line4\nline5\n",
		},
		{
			name:     "tailLines=1 returns last line",
			query:    "tailLines=1",
			wantCode: http.StatusOK,
			wantBody: "line5\n",
		},
		{
			name:     "tailLines=100 returns all lines",
			query:    "tailLines=100",
			wantCode: http.StatusOK,
			wantBody: output,
		},
		{
			name:     "tailLines=0 returns 400",
			query:    "tailLines=0",
			wantCode: http.StatusBadRequest,
		},
		{
			name:     "tailLines=abc returns 400",
			query:    "tailLines=abc",
			wantCode: http.StatusBadRequest,
		},
		{
			name:     "tailLines=-1 returns 400",
			query:    "tailLines=-1",
			wantCode: http.StatusBadRequest,
		},
		{
			name:     "tailLines with follow returns 400",
			query:    "tailLines=5&follow=true",
			wantCode: http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/api/instances/"+id+"/tasks/"+taskID+"/logs?"+tt.query, nil)
			r = r.WithContext(withIdentity(r.Context(), Identity{Subject: "local:alice", Via: "local"}, "user"))
			r = r.WithContext(actor.With(r.Context(), "local:alice"))
			r.SetPathValue("id", id)
			r.SetPathValue("taskId", taskID)
			w := httptest.NewRecorder()
			s.handleTaskLogs(w, r)
			if w.Code != tt.wantCode {
				t.Errorf("status = %d, want %d; body = %s", w.Code, tt.wantCode, w.Body.String())
			}
			if tt.wantCode == http.StatusOK && tt.wantBody != "" {
				body := w.Body.String()
				if body != tt.wantBody {
					t.Errorf("body = %q, want %q", body, tt.wantBody)
				}
			}
		})
	}
}

func TestInstanceScopeAllowsTaskLogsWithTailLines(t *testing.T) {
	// The tailLines query parameter doesn't change the route pattern, so the
	// instance-key allowlist already covers both log routes.
	// This test pins that fact so a future refactor can't accidentally break it.
	if !instanceAllowedPatterns["GET /api/instances/{id}/tasks/{taskId}/logs"] {
		t.Error("instance scope should allow GET task logs (needed for tailLines)")
	}
	if !instanceAllowedPatterns["GET /api/instances/{id}/logs"] {
		t.Error("instance scope should allow GET instance logs (needed for tailLines)")
	}
}
