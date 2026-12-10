package apiserver

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/vadimzharov/agenthive/internal/instances"
)

const testNS = "agenthive"

// agentInstanceGVRForTest mirrors instances.agentInstanceGVR for tests
// that can't access the unexported variable.
var agentInstanceGVRForTest = schema.GroupVersionResource{Group: "agenthive.io", Version: "v1alpha1", Resource: "agentinstances"}

func newTestServer(t *testing.T) *testServer {
	t.Helper()
	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
	store := instances.NewStore(k8s, dyn, testNS)
	prov := instances.NewProvisioner(k8s, nil, nil, nil, store, nil, nil, nil, instances.ProvisionerConfig{}, nil)
	server := &Server{provisioner: prov, mux: http.NewServeMux()}
	prov.SetInstanceChangeNotifier(server.instanceWaitHub.notify)
	return &testServer{
		Server: server,
		k8s:    k8s,
		store:  store,
		dyn:    dyn,
	}
}

type testServer struct {
	*Server
	k8s   *fake.Clientset
	store *instances.Store
	dyn   *dynamicfake.FakeDynamicClient
}

func (s *testServer) addTaskInstance(t *testing.T) instances.StoredSpec {
	t.Helper()
	spec := instances.StoredSpec{
		Name:         "testinst",
		ID:           "abc123def456",
		Namespace:    "hive-abc123def456",
		Mode:         "task",
		WorkloadName: "opencode-01",
		TaskStatus:   "Running",
	}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	return spec
}

func (s *testServer) addTaskPod(t *testing.T, spec instances.StoredSpec, modify func(*corev1.Pod)) {
	t.Helper()
	jobName := spec.WorkloadName + "-task"
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "testpod",
			Namespace: spec.Namespace,
			Labels:    map[string]string{"job-name": jobName},
		},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "agent"}},
		},
	}
	if modify != nil {
		modify(pod)
	}
	if _, err := s.k8s.CoreV1().Pods(spec.Namespace).Create(context.Background(), pod, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create pod: %v", err)
	}
}

func TestHandleInstanceLogsNotFound(t *testing.T) {
	s := newTestServer(t)
	r := httptest.NewRequest("GET", "/api/instances/nonexistent/logs", nil)
	w := httptest.NewRecorder()
	s.handleInstanceLogs(w, r)
	if w.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", w.Code)
	}
}

func TestContextCancellation(t *testing.T) {
	s := newTestServer(t)
	spec := s.addTaskInstance(t)
	s.addTaskPod(t, spec, func(p *corev1.Pod) {
		p.Status.ContainerStatuses = []corev1.ContainerStatus{
			{Name: "agent", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}},
		}
	})

	ctx, cancel := context.WithCancel(context.Background())
	name := spec.Name
	tailLines := 1000

	cancel()

	done := make(chan struct{})
	go func() {
		w := newFlushRecorder()
		r := httptest.NewRequest("GET", "/api/instances/testinst/logs?follow=true", nil).WithContext(ctx)
		s.handleLogStream(w, r, name, tailLines)
		close(done)
	}()

	select {
	case <-done:
		// Good — handler returned promptly.
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not return within 2s after context cancellation")
	}
}

// TestHeartbeatFiresDuringSilence verifies that the stream handler's
// select loop fires heartbeats while no log lines arrive. We test the
// core logic by simulating a stream that stays silent.
func TestHeartbeatFiresDuringSilence(t *testing.T) {
	// Save and restore heartbeat interval.
	old := heartbeatInterval
	heartbeatInterval = 50 * time.Millisecond
	defer func() { heartbeatInterval = old }()

	// Create a pipe that stays open (simulating a silent log stream).
	pr, pw := io.Pipe()

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	// Simulate the handler's select loop directly.
	w := newFlushRecorder()
	lineCh := instances.ReadLogLines(ctx, pr)

	heartbeat := time.NewTicker(heartbeatInterval)
	defer heartbeat.Stop()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case <-heartbeat.C:
				io.WriteString(w, ": keepalive\n\n")
				w.Flush()
			case _, ok := <-lineCh:
				if !ok {
					return
				}
			}
		}
	}()

	<-done // context timeout should end the loop
	pw.Close()

	body := w.Body.String()
	if !strings.Contains(body, ": keepalive") {
		t.Errorf("expected keepalive in output, got: %q", body)
	}
}

// TestSendSSEChunkSplitsLongLines verifies that long lines are split
// into multiple named events, all with "event: chunk".
func TestSendSSEChunkSplitsLongLines(t *testing.T) {
	w := newFlushRecorder()
	flusher := w

	// Build a line longer than sseMaxLine.
	longData := strings.Repeat("a", sseMaxLine+100)
	sendSSEChunk(w, "test-id", longData, flusher)

	body := w.Body.String()

	// Should contain multiple "event: chunk" lines.
	count := strings.Count(body, "event: chunk")
	if count < 2 {
		t.Errorf("expected at least 2 event: chunk for long line, got %d", count)
	}

	// All data chunks concatenated should equal the original.
	var reconstructed strings.Builder
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "data: ") {
			reconstructed.WriteString(strings.TrimPrefix(line, "data: "))
		}
	}
	if reconstructed.String() != longData {
		t.Errorf("reconstructed data does not match original")
	}
}

// TestSendSSEChunkNoSplitInsideRune verifies that splitting doesn't
// break a multi-byte UTF-8 rune.
func TestSendSSEChunkNoSplitInsideRune(t *testing.T) {
	w := newFlushRecorder()
	flusher := w

	// Build data where sseMaxLine lands in the middle of a multi-byte rune.
	prefix := strings.Repeat("a", sseMaxLine-1)
	data := prefix + "日本語" // 3 bytes per rune

	sendSSEChunk(w, "", data, flusher)

	body := w.Body.String()

	// Reconstruct data from events.
	var reconstructed strings.Builder
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "data: ") {
			reconstructed.WriteString(strings.TrimPrefix(line, "data: "))
		}
	}
	if reconstructed.String() != data {
		t.Errorf("reconstructed data does not match original: got %q, want %q", reconstructed.String(), data)
	}
}

// TestSendSSEChunkMultiByteBoundary verifies that a line of multi-byte
// characters (e.g. "€") straddling the 128 KB boundary produces events
// whose data is valid UTF-8 and concatenates back to the original.
func TestSendSSEChunkMultiByteBoundary(t *testing.T) {
	w := newFlushRecorder()
	flusher := w

	// € is 3 bytes: 0xE2 0x82 0xAC. Build a line where sseMaxLine lands
	// inside a € rune.
	euro := "€"
	// Each € is 3 bytes. We want sseMaxLine to fall in the middle of one.
	// Number of € to reach just past sseMaxLine:
	count := (sseMaxLine / len(euro)) + 2
	data := strings.Repeat(euro, count)

	sendSSEChunk(w, "test-id", data, flusher)

	body := w.Body.String()

	// Each "event: chunk" must produce valid UTF-8 data.
	var chunks []string
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "data: ") {
			chunks = append(chunks, strings.TrimPrefix(line, "data: "))
		}
	}

	for i, chunk := range chunks {
		if !utf8.ValidString(chunk) {
			t.Errorf("chunk %d is not valid UTF-8: %q", i, chunk)
		}
	}

	reconstructed := strings.Join(chunks, "")
	if reconstructed != data {
		t.Errorf("reconstructed data does not match original: got %d bytes, want %d", len(reconstructed), len(data))
	}
}

func TestReadLogLines(t *testing.T) {
	ctx := context.Background()
	reader := strings.NewReader("2026-01-15T10:30:00.123456789Z hello world\nplain line\n")
	ch := instances.ReadLogLines(ctx, reader)

	lines := make([]instances.LogLine, 0, 2)
	for ll := range ch {
		lines = append(lines, ll)
	}

	if len(lines) != 2 {
		t.Fatalf("expected 2 lines, got %d", len(lines))
	}

	if lines[0].Content != "hello world" {
		t.Errorf("first line content = %q, want %q", lines[0].Content, "hello world")
	}
	if lines[0].Timestamp.IsZero() {
		t.Error("first line should have a timestamp")
	}

	if lines[1].Content != "plain line" {
		t.Errorf("second line content = %q, want %q", lines[1].Content, "plain line")
	}
	if !lines[1].Timestamp.IsZero() {
		t.Error("second line should not have a timestamp")
	}
}

func TestReadLogLinesContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	pr, pw := io.Pipe()
	ch := instances.ReadLogLines(ctx, pr)

	// Write a line so the goroutine starts.
	pw.Write([]byte("line1\n"))
	// Read it.
	<-ch

	// Cancel context and close the pipe to unblock the reader.
	cancel()
	pw.Close()

	// Channel should close promptly.
	select {
	case _, ok := <-ch:
		if ok {
			t.Error("channel should be closed after context cancellation")
		}
	case <-time.After(time.Second):
		t.Fatal("channel did not close after context cancellation")
	}
}

type flushRecorder struct {
	*httptest.ResponseRecorder
}

func newFlushRecorder() *flushRecorder {
	return &flushRecorder{ResponseRecorder: httptest.NewRecorder()}
}

func (f *flushRecorder) Flush() {}
