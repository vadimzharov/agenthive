package apiserver

import (
	"bytes"
	"net/http"
	"strings"

	"github.com/vadimzharov/agenthive/internal/instances"
)

const terminalHistoryLimit = 8 << 20

func (s *Server) handleTerminalHistory(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	target, err := s.provisioner.ResolveShellTargetByID(r.Context(), spec.ID)
	if err != nil {
		if err == instances.ErrNotFound {
			writeError(w, http.StatusNotFound, err)
		} else if err == instances.ErrPodNotRunning {
			writeError(w, http.StatusConflict, err)
		} else {
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}
	var out bytes.Buffer
	command := []string{"/bin/sh", "-c", "tmux has-session -t agent 2>/dev/null || { echo __AGENTHIVE_NO_TMUX_SESSION__; exit 42; }; tmux capture-pane -p -J -S - -t agent | tail -c 8388609"}
	if err := s.provisioner.ExecCommandAgentByID(r.Context(), target, command, &out); err != nil {
		if strings.Contains(out.String(), "__AGENTHIVE_NO_TMUX_SESSION__") {
			http.Error(w, "terminal tmux session is not available", http.StatusConflict)
		} else {
			writeError(w, http.StatusBadRequest, err)
		}
		return
	}
	text := out.Bytes()
	truncated := len(text) > terminalHistoryLimit
	if truncated {
		text = text[len(text)-terminalHistoryLimit:]
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if truncated {
		w.Header().Set("X-AgentHive-Truncated", "true")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(text)
}
