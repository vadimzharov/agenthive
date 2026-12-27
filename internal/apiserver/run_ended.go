package apiserver

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/vadimzharov/agenthive/internal/instances"
)

const runEndedNudgeInterval = time.Second

type runEndedNudgeState struct {
	lastNudge  time.Time
	timer      *time.Timer
	generation uint64
}

func (s *Server) handleRunEnded(w http.ResponseWriter, r *http.Request) {
	id := identityFromContext(r.Context())
	if id.Via != "api-key" || id.APIKeyScope != "instance" || id.Instance == "" {
		writeError(w, http.StatusNotFound, instances.ErrTaskNotFound)
		return
	}
	record, err := s.provisioner.TaskRecord(r.Context(), id.Instance, r.PathValue("id"))
	if err != nil {
		writeRunEndedTaskError(w, err)
		return
	}
	if record.Status != "Running" {
		writeError(w, http.StatusNotFound, instances.ErrTaskNotFound)
		return
	}
	if err := s.scheduleRunEndedNudge(r.Context(), id.Instance); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func writeRunEndedTaskError(w http.ResponseWriter, err error) {
	if errors.Is(err, instances.ErrTaskNotFound) || errors.Is(err, instances.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeError(w, http.StatusInternalServerError, err)
}

func (s *Server) scheduleRunEndedNudge(ctx context.Context, agentID string) error {
	now := time.Now()
	s.runEndedMu.Lock()
	if s.runEnded == nil {
		s.runEnded = make(map[string]*runEndedNudgeState)
	}
	state := s.runEnded[agentID]
	if state == nil {
		state = &runEndedNudgeState{}
		s.runEnded[agentID] = state
	}
	if state.lastNudge.IsZero() || now.Sub(state.lastNudge) >= runEndedNudgeInterval {
		if state.timer != nil {
			state.timer.Stop()
			state.timer = nil
			state.generation++
		}
		state.lastNudge = now
		s.runEndedMu.Unlock()
		return s.provisioner.NudgeTaskCheck(ctx, agentID)
	}
	if state.timer == nil {
		delay := time.Until(state.lastNudge.Add(runEndedNudgeInterval))
		state.generation++
		generation := state.generation
		state.timer = time.AfterFunc(delay, func() {
			s.runEndedMu.Lock()
			current := s.runEnded[agentID]
			if current == nil || current != state || current.generation != generation || current.timer == nil {
				s.runEndedMu.Unlock()
				return
			}
			current.timer = nil
			current.lastNudge = time.Now()
			s.runEndedMu.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = s.provisioner.NudgeTaskCheck(ctx, agentID)
		})
	}
	s.runEndedMu.Unlock()
	return nil
}
