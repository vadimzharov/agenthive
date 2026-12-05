package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/vadimzharov/agenthive/internal/instances"
)

const maxAgentSessions = 4

var validSessionName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

type sessionCommandExecutor interface {
	ExecCommandAgentByID(context.Context, instances.ShellTarget, []string, io.Writer) error
}

func (s *Server) execSessionCommand(ctx context.Context, target instances.ShellTarget, command []string, stdout io.Writer) error {
	if s.sessionCommandExecutor != nil {
		return s.sessionCommandExecutor.ExecCommandAgentByID(ctx, target, command, stdout)
	}
	return s.provisioner.ExecCommandAgentByID(ctx, target, command, stdout)
}

func (s *Server) sessionLock(id string) *sync.Mutex {
	s.sessionsLocksMu.Lock()
	defer s.sessionsLocksMu.Unlock()
	if s.sessionsLocks == nil {
		s.sessionsLocks = make(map[string]*sync.Mutex)
	}
	lock := s.sessionsLocks[id]
	if lock == nil {
		lock = &sync.Mutex{}
		s.sessionsLocks[id] = lock
	}
	return lock
}

type sessionsResponse struct {
	Sessions    []string `json:"sessions"`
	MaxSessions int      `json:"maxSessions"`
}

func (s *Server) listAgentSessions(w http.ResponseWriter, r *http.Request, spec *instances.StoredSpec) ([]string, bool) {
	target, err := s.provisioner.ResolveShellTargetByID(r.Context(), spec.ID)
	if err != nil {
		writeSessionExecError(w, err)
		return nil, false
	}
	var out bytes.Buffer
	err = s.execSessionCommand(r.Context(), target, []string{"/bin/sh", "-c", "tmux list-sessions -F '#{session_name}' 2>/dev/null || true"}, &out)
	if err != nil {
		writeError(w, http.StatusBadGateway, errors.New("couldn't list terminal sessions"))
		return nil, false
	}
	var names []string
	for _, name := range strings.Fields(out.String()) {
		if validSessionName.MatchString(name) {
			names = append(names, name)
		}
	}
	return names, true
}

// writeSessionExecError maps pod resolution failures without exposing exec details.
func writeSessionExecError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, instances.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, instances.ErrPodNotRunning):
		writeError(w, http.StatusConflict, err)
	default:
		writeError(w, http.StatusInternalServerError, err)
	}
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	names, ok := s.listAgentSessions(w, r, spec)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, sessionsResponse{Sessions: names, MaxSessions: maxAgentSessions})
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if r.Body != nil {
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, errors.New("invalid session request"))
			return
		}
		var extra any
		if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, errors.New("invalid session request"))
			return
		}
	}
	lock := s.sessionLock(spec.ID)
	lock.Lock()
	defer lock.Unlock()
	names, ok := s.listAgentSessions(w, r, spec)
	if !ok {
		return
	}
	used := make(map[string]bool, len(names)+1)
	used["agent"] = true // The UI's default tab counts even before tmux creates it.
	for _, n := range names {
		used[n] = true
	}
	name := body.Name
	if name == "" {
		for i := 2; ; i++ {
			candidate := "tab-" + strconv.Itoa(i)
			if !used[candidate] {
				name = candidate
				break
			}
		}
	}
	if !validSessionName.MatchString(name) || name == "agent" {
		writeError(w, http.StatusBadRequest, errors.New("session name must match ^[a-z0-9][a-z0-9-]{0,31}$ and cannot be agent"))
		return
	}
	if used[name] {
		writeError(w, http.StatusConflict, errors.New("session already exists"))
		return
	}
	if len(used) >= maxAgentSessions {
		writeError(w, http.StatusConflict, errors.New("maximum of 4 terminal sessions reached"))
		return
	}
	target, err := s.provisioner.ResolveShellTargetByID(r.Context(), spec.ID)
	if err != nil {
		writeSessionExecError(w, err)
		return
	}
	var out bytes.Buffer
	err = s.execSessionCommand(r.Context(), target, []string{"env", "AGENTHIVE_SESSION_DETACH=1", "/etc/agent-entrypoint/agenthive-session", name}, &out)
	if err != nil {
		writeError(w, http.StatusBadGateway, fmt.Errorf("couldn't create terminal session: %w", err))
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"name": name})
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	name := r.PathValue("name")
	if !validSessionName.MatchString(name) {
		writeError(w, http.StatusBadRequest, errors.New("invalid session name"))
		return
	}
	if name == "agent" {
		writeError(w, http.StatusConflict, errors.New("the default tab can't be closed; it's re-created on the next connect"))
		return
	}
	target, err := s.provisioner.ResolveShellTargetByID(r.Context(), spec.ID)
	if err != nil {
		writeSessionExecError(w, err)
		return
	}
	var out bytes.Buffer
	err = s.execSessionCommand(r.Context(), target, []string{"tmux", "kill-session", "-t", "=" + name}, &out)
	if err != nil {
		writeError(w, http.StatusNotFound, errors.New("terminal session not found"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
