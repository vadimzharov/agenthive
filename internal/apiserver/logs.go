package apiserver

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/vadimzharov/agenthive/internal/instances"
)

// sseMaxLine is the maximum byte length for a single SSE data field.
// Lines longer than this are split into multiple events.
const sseMaxLine = 128 * 1024

// heartbeatInterval is how often the server sends an SSE comment to keep
// the connection alive.  Injected as a package var so tests can override.
var heartbeatInterval = 15 * time.Second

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

	// Check instance exists and is task mode.
	inst, err := s.provisioner.Get(r.Context(), name)
	if errors.Is(err, instances.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if inst.Spec.Mode != "task" {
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
		s.handleLogPlain(w, r, name, tailLines)
		return
	}

	s.handleLogStream(w, r, name, tailLines)
}

func (s *Server) handleLogPlain(w http.ResponseWriter, r *http.Request, name string, tailLines int) {
	opts := instances.TaskLogOptions{
		Follow:    false,
		TailLines: int64(tailLines),
	}
	stream, err := s.provisioner.TaskLog(r.Context(), name, opts)
	if err != nil {
		s.writeLogError(w, err)
		return
	}
	defer stream.Close()

	raw, err := io.ReadAll(stream)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Errorf("reading log: %w", err))
		return
	}

	stripped := instances.StripANSI(string(raw))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(stripped))
}

func (s *Server) handleLogStream(w http.ResponseWriter, r *http.Request, name string, tailLines int) {
	ctx := r.Context()
	startTime := time.Now()

	// Parse Last-Event-ID for resume. The Last-Event-ID header takes
	// precedence; fall back to the lastEventId query parameter (used by
	// the frontend for manual reconnects when EventSource is CLOSED).
	lastEventID := r.Header.Get("Last-Event-ID")
	if lastEventID == "" {
		lastEventID = r.URL.Query().Get("lastEventId")
	}
	var sinceTime *time.Time
	if lastEventID != "" {
		if t, err := time.Parse(time.RFC3339Nano, lastEventID); err == nil {
			sinceTime = &t
		}
	}

	// Open the stream BEFORE writing headers so errors become 409/410/500,
	// not an empty 200 that EventSource retries forever.
	opts := instances.TaskLogOptions{
		Follow:     true,
		TailLines:  int64(tailLines),
		SinceTime:  sinceTime,
		Timestamps: true,
	}
	stream, err := s.provisioner.TaskLog(ctx, name, opts)
	if err != nil {
		s.writeLogError(w, err)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		stream.Close()
		writeError(w, http.StatusInternalServerError, errors.New("streaming not supported"))
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	log.Printf("logs stream open: %s", name)

	// Read lines in a goroutine so the main select can also handle
	// heartbeats and context cancellation while the reader is blocked.
	lineCh := instances.ReadLogLines(ctx, stream)

	heartbeat := time.NewTicker(heartbeatInterval)
	defer heartbeat.Stop()
	defer stream.Close()

	for {
		select {
		case <-ctx.Done():
			log.Printf("logs stream closed %s: client disconnected (%s)", name, time.Since(startTime))
			return
		case <-heartbeat.C:
			_, err := io.WriteString(w, ": keepalive\n\n")
			if err != nil {
				log.Printf("logs stream closed %s: write error (%s)", name, time.Since(startTime))
				return
			}
			flusher.Flush()
		case ll, ok := <-lineCh:
			if !ok {
				// EOF — container exited.
				fmt.Fprintf(w, "event: done\n\n")
				flusher.Flush()
				log.Printf("logs stream closed %s: container exited (%s)", name, time.Since(startTime))
				return
			}
			// Skip lines whose timestamp is <= sinceTime (resume dedup).
			if sinceTime != nil && !ll.Timestamp.IsZero() && !ll.Timestamp.After(*sinceTime) {
				continue
			}
			// Strip ANSI codes server-side so every API client gets clean text.
			content := instances.StripANSI(ll.Content)
			eventID := ""
			if !ll.Timestamp.IsZero() {
				eventID = ll.Timestamp.Format(time.RFC3339Nano)
			}
			sendSSEChunk(w, eventID, content, flusher)
		}
	}
}

func (s *Server) writeLogError(w http.ResponseWriter, err error) {
	if errors.Is(err, instances.ErrTaskPodNotFound) {
		writeError(w, http.StatusConflict, err)
		return
	}
	if errors.Is(err, instances.ErrTaskPodGone) {
		writeError(w, http.StatusGone, err)
		return
	}
	writeError(w, http.StatusInternalServerError, err)
}

func sendSSEChunk(w http.ResponseWriter, eventID, data string, flusher http.Flusher) {
	var buf bytes.Buffer

	// Split oversized lines into multiple named events. Never split
	// inside a UTF-8 rune: back off to a rune boundary.
	for len(data) > 0 {
		chunkLen := len(data)
		if chunkLen > sseMaxLine {
			chunkLen = sseMaxLine
			// Back off to a rune boundary so we don't split a multi-byte
			// character in half.  Continuation bytes are 10xxxxxx;
			// utf8.RuneStart returns true for non-continuation bytes.
			for chunkLen > 0 && !utf8.RuneStart(data[chunkLen]) {
				chunkLen--
			}
			if chunkLen == 0 {
				chunkLen = 1 // safety: don't infinite loop
			}
		}

		if eventID != "" {
			buf.WriteString("id: ")
			buf.WriteString(eventID)
			buf.WriteString("\n")
		}
		buf.WriteString("event: chunk\n")
		buf.WriteString("data: ")
		buf.WriteString(data[:chunkLen])
		buf.WriteString("\n\n")

		_, _ = w.Write(buf.Bytes())
		flusher.Flush()
		buf.Reset()

		data = data[chunkLen:]
		// Only the first chunk gets the event ID.
		eventID = ""
	}
}
