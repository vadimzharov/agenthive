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
	pending    bool
}

func (s *Server) handleRunEnded(w http.ResponseWriter, r *http.Request) {
	id := identityFromContext(r.Context())
	if id.Via != "api-key" || id.APIKeyScope != "instance" || id.Instance == "" {
		writeError(w, http.StatusNotFound, instances.ErrTaskNotFound)
		return
	}
	record, err := s.provisioner.TaskRecord(r.Context(), id.Instance, r.PathValue("id"))
	if err != nil {
		exists, started, stateErr := s.provisioner.ChatRunState(r.Context(), id.Instance, r.PathValue("id"))
		if stateErr != nil || !exists || !started {
			writeRunEndedTaskError(w, err)
			return
		}
	} else if record.Status != "Running" {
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
		stopRunEndedNudgeTimer(state)
		state.pending = false
		state.lastNudge = now
		s.scheduleRunEndedTimerLocked(agentID, state, runEndedNudgeInterval)
		s.runEndedMu.Unlock()
		return s.provisioner.NudgeTaskCheck(ctx, agentID)
	}
	state.pending = true
	if state.timer == nil {
		s.scheduleRunEndedTimerLocked(agentID, state, time.Until(state.lastNudge.Add(runEndedNudgeInterval)))
	}
	s.runEndedMu.Unlock()
	return nil
}

func stopRunEndedNudgeTimer(state *runEndedNudgeState) {
	if state.timer != nil {
		state.timer.Stop()
		state.timer = nil
		state.generation++
	}
}

func (s *Server) scheduleRunEndedTimerLocked(agentID string, state *runEndedNudgeState, delay time.Duration) {
	state.generation++
	generation := state.generation
	state.timer = time.AfterFunc(delay, func() {
		s.runEndedMu.Lock()
		current := s.runEnded[agentID]
		if current != state || current.generation != generation || current.timer == nil {
			s.runEndedMu.Unlock()
			return
		}
		current.timer = nil
		if !current.pending {
			delete(s.runEnded, agentID)
			s.runEndedMu.Unlock()
			return
		}
		current.pending = false
		current.lastNudge = time.Now()
		s.scheduleRunEndedTimerLocked(agentID, current, runEndedNudgeInterval)
		s.runEndedMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.provisioner.NudgeTaskCheck(ctx, agentID)
	})
}
