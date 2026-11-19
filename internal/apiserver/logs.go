// Package apiserver exposes instances.Provisioner over a small JSON REST
// API, plus serves the static admin UI (web/dist, a React+Vite app) at
// "/". No auth/session layer of its own -- see this repo's docs/security.md for why
// that's deliberately left to whatever sits in front of AgentHive (an
// authenticating ingress/oauth2-proxy/SSO), not reimplemented here.
package apiserver

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/vadimzharov/agenthive/internal/instances"
)

// sseMaxLine is the maximum line length for a single SSE event.
// Lines longer than this are split into multiple events.
const sseMaxLine = 128 * 1024

// handleInstanceLogs serves the task-mode instance's pod log, either as a
// plain-text snapshot or a live SSE stream.
//
// Plain text (follow=false): returns the current log with timestamps stripped,
// capped at 64 KB.
//
// SSE stream (follow=true): streams log lines as they arrive, with heartbeats
// and resume support via Last-Event-ID / SinceTime.
func (s *Server) handleInstanceLogs(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")

	spec, err := s.provisioner.GetSpec(r.Context(), name)
	if errors.Is(err, instances.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if spec.Mode != "task" {
		writeError(w, http.StatusBadRequest, errors.New("logs endpoint is only available for task-mode instances"))
		return
	}

	follow := r.URL.Query().Get("follow") == "true"
	tailLines, _ := strconv.Atoi(r.URL.Query().Get("tailLines"))
	if tailLines == 0 {
		tailLines = 1000
	}
	if tailLines > 10000 {
		tailLines = 10000
	}
	if tailLines < 0 {
		tailLines = 0
	}

	if !follow {
		s.handleLogPlain(w, r, spec, tailLines)
		return
	}

	s.handleLogStream(w, r, spec, tailLines)
}

func (s *Server) handleLogPlain(w http.ResponseWriter, r *http.Request, spec instances.StoredSpec, tailLines int) {
	ctx := r.Context()
	k8s := s.provisioner.K8s()
	pod, err := instances.FindTaskPod(ctx, k8s, spec)
	if err != nil {
		if apierrors.IsNotFound(err) {
			writeError(w, http.StatusGone, errors.New("pod already gone — use taskOutput from GET /api/instances/{name}"))
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Errorf("finding task pod: %w", err))
		return
	}

	if !taskContainerReady(pod) {
		writeError(w, http.StatusConflict, errors.New("task container not started yet"))
		return
	}

	opts := &corev1.PodLogOptions{
		Container: "task",
		TailLines: ptrInt64(int64(tailLines)),
	}
	raw, err := k8s.CoreV1().Pods(spec.Namespace).GetLogs(pod.Name, opts).DoRaw(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Errorf("fetching pod log: %w", err))
		return
	}

	if len(raw) > instances.TaskOutputCap {
		raw = raw[len(raw)-instances.TaskOutputCap:]
	}

	stripped := instances.StripANSI(string(raw))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(stripped))
}

func (s *Server) handleLogStream(w http.ResponseWriter, r *http.Request, spec instances.StoredSpec, tailLines int) {
	ctx := r.Context()
	startTime := time.Now()
	k8s := s.provisioner.K8s()

	pod, err := instances.FindTaskPod(ctx, k8s, spec)
	if err != nil {
		if apierrors.IsNotFound(err) {
			writeError(w, http.StatusGone, errors.New("pod already gone — use taskOutput from GET /api/instances/{name}"))
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Errorf("finding task pod: %w", err))
		return
	}

	if !taskContainerReady(pod) {
		writeError(w, http.StatusConflict, errors.New("task container not started yet"))
		return
	}

	// Parse Last-Event-ID for resume.
	lastEventID := r.Header.Get("Last-Event-ID")
	var sinceTime *time.Time
	if lastEventID != "" {
		if t, err := time.Parse(time.RFC3339Nano, lastEventID); err == nil {
			sinceTime = &t
		}
	}

	// Build log options.
	opts := &corev1.PodLogOptions{
		Container:  "task",
		Follow:     true,
		Timestamps: true,
	}
	if sinceTime != nil {
		opts.SinceSeconds = ptrInt64(1)
	} else {
		opts.TailLines = ptrInt64(int64(tailLines))
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, errors.New("streaming not supported"))
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	log.Printf("logs stream open: %s", spec.Name)

	stream, err := k8s.CoreV1().Pods(spec.Namespace).GetLogs(pod.Name, opts).Stream(ctx)
	if err != nil {
		log.Printf("logs stream error %s: %v (%s)", spec.Name, err, time.Since(startTime))
		return
	}
	defer stream.Close()

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	reader := bufio.NewReader(stream)
	for {
		select {
		case <-ctx.Done():
			log.Printf("logs stream closed %s: client disconnected (%s)", spec.Name, time.Since(startTime))
			return
		case <-heartbeat.C:
			_, err := io.WriteString(w, ": keepalive\n\n")
			if err != nil {
				log.Printf("logs stream closed %s: write error (%s)", spec.Name, time.Since(startTime))
				return
			}
			flusher.Flush()
			continue
		default:
		}

		line, err := reader.ReadString('\n')
		if err == io.EOF {
			// Container exited.
			fmt.Fprintf(w, "event: done\n\n")
			flusher.Flush()
			log.Printf("logs stream closed %s: container exited (%s)", spec.Name, time.Since(startTime))
			return
		}
		if err != nil {
			log.Printf("logs stream closed %s: read error: %v (%s)", spec.Name, err, time.Since(startTime))
			return
		}

		// Parse timestamp prefix.
		line = strings.TrimRight(line, "\n")
		ts, content, ok := parseTimestampLine(line)
		if !ok {
			// No timestamp — send as-is.
			sendSSEChunk(w, "", content, flusher)
			continue
		}

		// Skip lines whose timestamp is <= Last-Event-ID (sinceTime).
		if sinceTime != nil && !ts.After(*sinceTime) {
			continue
		}

		sendSSEChunk(w, ts.Format(time.RFC3339Nano), content, flusher)
	}
}

func parseTimestampLine(line string) (time.Time, string, bool) {
	spaceIdx := strings.Index(line, " ")
	if spaceIdx == -1 {
		return time.Time{}, line, false
	}
	tsStr := line[:spaceIdx]
	content := line[spaceIdx+1:]
	t, err := time.Parse("2006-01-02T15:04:05.999999999Z07:00", tsStr)
	if err != nil {
		return time.Time{}, line, false
	}
	return t, content, true
}

func sendSSEChunk(w http.ResponseWriter, eventID, data string, flusher http.Flusher) {
	var buf bytes.Buffer
	if eventID != "" {
		buf.WriteString("id: ")
		buf.WriteString(eventID)
		buf.WriteString("\n")
	}
	buf.WriteString("event: chunk\n")
	buf.WriteString("data: ")

	// Split oversized lines into multiple events.
	for len(data) > sseMaxLine {
		chunk := data[:sseMaxLine]
		data = data[sseMaxLine:]
		buf.WriteString(chunk)
		buf.WriteString("\n\n")
		w.Write(buf.Bytes())
		buf.Reset()
		flusher.Flush()
		buf.WriteString("data: ")
	}
	buf.WriteString(data)
	buf.WriteString("\n\n")
	w.Write(buf.Bytes())
	flusher.Flush()
}

func taskContainerReady(pod *corev1.Pod) bool {
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Name == "task" {
			return cs.State.Running != nil || cs.State.Terminated != nil
		}
	}
	return false
}

func ptrInt64(v int64) *int64 { return &v }
