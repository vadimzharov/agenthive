package apiserver

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/instances"
)

func (s *Server) handleStartTask(w http.ResponseWriter, r *http.Request) {
	id := s.taskInstanceID(w, r)
	if id == "" {
		return
	}
	var req instances.TaskRequest
	r.Body = http.MaxBytesReader(w, r.Body, 70*1024)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		writeError(w, http.StatusBadRequest, errors.New("request body must contain one JSON object"))
		return
	}
	if !s.checkInstanceKeyTaskRepos(w, r, req) {
		return
	}
	record, err := s.provisioner.StartTask(r.Context(), id, req)
	if err != nil {
		writeTaskError(w, err)
		s.auditTask(r, "task.start", id, "", taskHTTPStatus(err))
		return
	}
	s.auditTask(r, "task.start", id, record.ID, http.StatusAccepted)
	writeJSON(w, http.StatusAccepted, record)
}

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	id := s.taskInstanceID(w, r)
	if id == "" {
		return
	}
	records, err := s.provisioner.TaskRecords(r.Context(), id)
	if err != nil {
		writeTaskError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, records)
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	id := s.taskInstanceID(w, r)
	if id == "" {
		return
	}
	seconds, err := parseReadWait(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	record, err := s.provisioner.TaskRecord(r.Context(), id, r.PathValue("taskId"))
	if err != nil {
		writeTaskError(w, err)
		return
	}
	if seconds > 0 && record.Status != "Succeeded" && record.Status != "Failed" && record.Status != "Cancelled" {
		release, ok := s.waitIdentity(r)
		if !ok {
			writeError(w, http.StatusTooManyRequests, errWaitLimit)
			return
		}
		defer release()
		changes, unsubscribe := s.instanceWaitHub.subscribe(id)
		defer unsubscribe()
		waitErr := waitForRead(r.Context(), seconds, changes, func() (bool, error) {
			latest, e := s.provisioner.TaskRecord(r.Context(), id, r.PathValue("taskId"))
			if e != nil {
				return false, e
			}
			record = latest
			return latest.Status == "Succeeded" || latest.Status == "Failed" || latest.Status == "Cancelled", nil
		})
		if waitErr != nil && r.Context().Err() == nil {
			writeTaskError(w, waitErr)
			return
		}
		if r.Context().Err() != nil {
			return
		}
		if record.Status == "Queued" || record.Status == "Running" {
			latest, e := s.provisioner.TaskRecord(r.Context(), id, r.PathValue("taskId"))
			if e != nil {
				writeTaskError(w, e)
				return
			}
			record = latest
		}
	}
	writeJSON(w, http.StatusOK, record)
}

func (s *Server) handleTaskOutput(w http.ResponseWriter, r *http.Request) {
	id := s.taskInstanceID(w, r)
	if id == "" {
		return
	}
	record, err := s.provisioner.TaskRecord(r.Context(), id, r.PathValue("taskId"))
	if err != nil {
		writeTaskError(w, err)
		return
	}
	if record.Status == "Queued" || record.Status == "Running" {
		writeError(w, http.StatusConflict, errors.New("task output is available after the task finishes"))
		return
	}
	out, err := s.provisioner.TaskOutput(r.Context(), id, r.PathValue("taskId"))
	if err != nil {
		writeTaskError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, out)
}

func (s *Server) handleTaskLogs(w http.ResponseWriter, r *http.Request) {
	id, taskID := s.taskInstanceID(w, r), r.PathValue("taskId")
	if id == "" {
		return
	}
	if _, err := s.provisioner.TaskRecord(r.Context(), id, taskID); err != nil {
		writeTaskError(w, err)
		return
	}
	if r.URL.Query().Get("follow") == "true" {
		record, err := s.provisioner.TaskRecord(r.Context(), id, taskID)
		if err != nil {
			writeTaskError(w, err)
			return
		}
		if record.Status != "Running" {
			writeError(w, http.StatusConflict, errors.New("task is not running"))
			return
		}
		target, err := s.provisioner.ResolveShellTargetByID(r.Context(), id)
		if err != nil {
			writeTaskError(w, err)
			return
		}
		stream, err := s.provisioner.TaskLiveLog(r.Context(), target, taskID, true)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		defer stream.Close()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		copyFlushing(w, stream)
		return
	}
	out, err := s.provisioner.TaskOutput(r.Context(), id, taskID)
	if err == nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, out)
		return
	}
	if errors.Is(err, instances.ErrTaskOutputNotFound) {
		record, recordErr := s.provisioner.TaskRecord(r.Context(), id, taskID)
		if recordErr != nil {
			writeTaskError(w, recordErr)
			return
		}
		if record.Status != "Running" {
			writeError(w, http.StatusConflict, errors.New("task output is not available yet"))
			return
		}
		target, e := s.provisioner.ResolveShellTargetByID(r.Context(), id)
		if e != nil {
			writeTaskError(w, e)
			return
		}
		stream, e := s.provisioner.TaskLiveLog(r.Context(), target, taskID, false)
		if e != nil {
			writeError(w, http.StatusInternalServerError, e)
			return
		}
		defer stream.Close()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, stream)
		return
	}
	writeTaskError(w, err)
}

func (s *Server) handleCancelTask(w http.ResponseWriter, r *http.Request) {
	id, taskID := s.taskInstanceID(w, r), r.PathValue("taskId")
	if id == "" {
		return
	}
	accepted, err := s.provisioner.CancelTask(r.Context(), id, taskID)
	if err != nil {
		writeTaskError(w, err)
		s.auditTask(r, "task.cancel", id, taskID, taskHTTPStatus(err))
		return
	}
	if accepted {
		s.auditTask(r, "task.cancel", id, taskID, http.StatusAccepted)
		w.WriteHeader(http.StatusAccepted)
		return
	}
	s.auditTask(r, "task.delete", id, taskID, http.StatusNoContent)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) taskInstanceID(w http.ResponseWriter, r *http.Request) string {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return ""
	}
	return spec.ID
}

func (s *Server) auditTask(r *http.Request, action, instanceID, taskID string, status int) {
	if s.auditLogger == nil {
		return
	}
	var rec AuditRecord
	rec.RequestID = requestIDFromContext(r.Context())
	rec.Action = action
	rec.Status = status
	rec.Actor.Subject = actor.From(r.Context())
	rec.Actor.Role = actor.RoleFrom(r.Context())
	rec.Target.Kind = "task"
	rec.Target.ID = instanceID
	rec.Target.Name = taskID
	s.auditLogger.Log(rec)
}

func writeTaskError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, instances.ErrNotFound), errors.Is(err, instances.ErrTaskNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, instances.ErrTaskConflict):
		writeError(w, http.StatusConflict, err)
	case errors.Is(err, instances.ErrTaskInvalid):
		writeError(w, http.StatusBadRequest, err)
	case errors.Is(err, instances.ErrTaskOutputNotFound):
		writeError(w, http.StatusNotFound, err)
	default:
		if _, ok := err.(*json.SyntaxError); ok {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeError(w, http.StatusInternalServerError, err)
	}
}

func taskHTTPStatus(err error) int {
	switch {
	case errors.Is(err, instances.ErrNotFound), errors.Is(err, instances.ErrTaskNotFound):
		return http.StatusNotFound
	case errors.Is(err, instances.ErrTaskConflict):
		return http.StatusConflict
	case errors.Is(err, instances.ErrTaskInvalid):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}

// copyFlushing copies a live log to the client and flushes after every
// chunk. A plain io.Copy leaves a small, slowly growing log sitting in the
// response buffer, so a follower would see nothing until the task ends.
func copyFlushing(w http.ResponseWriter, r io.Reader) {
	f, _ := w.(http.Flusher)
	if f != nil {
		f.Flush()
	}
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if f != nil {
				f.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *Server) handleTaskHandoff(w http.ResponseWriter, r *http.Request) {
	id, taskID := s.taskInstanceID(w, r), r.PathValue("taskId")
	if id == "" {
		return
	}
	record, err := s.provisioner.TaskRecord(r.Context(), id, taskID)
	if err != nil {
		writeTaskError(w, err)
		return
	}
	handoff, err := s.provisioner.TaskHandoff(r.Context(), id, taskID)
	if err != nil {
		writeTaskError(w, err)
		return
	}
	handoff.TaskID = taskID
	if record.Handoff != nil {
		handoff.State, handoff.Outcome = record.Handoff.State, record.Handoff.Outcome
	} else if record.Status == "Queued" || record.Status == "Running" {
		handoff.State, handoff.Outcome = instances.TaskHandoffPending, instances.TaskHandoffUnspecified
	} else {
		handoff.State, handoff.Outcome = instances.TaskHandoffMissing, instances.TaskHandoffUnspecified
	}
	writeJSON(w, http.StatusOK, handoff)
}
