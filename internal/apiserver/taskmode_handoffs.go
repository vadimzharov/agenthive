package apiserver

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/vadimzharov/agenthive/internal/instances"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func (s *Server) handleTaskModeHandoff(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	if spec.Mode != "task" {
		writeError(w, http.StatusNotFound, errors.New("task-mode handoff is unavailable for persistent instances"))
		return
	}
	run := instances.EffectiveTaskRun(spec.TaskRun)
	if raw := r.URL.Query().Get("run"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			writeError(w, http.StatusBadRequest, errors.New("run must be a positive integer"))
			return
		}
		run = parsed
	}
	handoff, err := s.provisioner.TaskModeHandoff(r.Context(), spec.ID, run)
	if err != nil {
		if apierrors.IsNotFound(err) {
			writeError(w, http.StatusNotFound, instances.ErrNotFound)
		} else {
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, handoff)
}

func (s *Server) handleTaskModeHandoffs(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	if spec.Mode != "task" {
		writeError(w, http.StatusNotFound, errors.New("task-mode handoffs are unavailable for persistent instances"))
		return
	}
	handoffs, err := s.provisioner.TaskModeHandoffs(r.Context(), spec.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, handoffs)
}
