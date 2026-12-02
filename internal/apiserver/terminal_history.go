package apiserver

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/vadimzharov/agenthive/internal/instances"
)

const terminalHistoryLimit = 8 << 20

func capTerminalHistory(text []byte) ([]byte, bool) {
	if len(text) <= terminalHistoryLimit {
		return text, false
	}
	start := len(text) - terminalHistoryLimit
	if newline := bytes.IndexByte(text[start:], '\n'); newline >= 0 {
		start += newline + 1
	}
	return text[start:], true
}

func writeTerminalHistoryResponse(w http.ResponseWriter, text []byte, execErr error) {
	if execErr != nil {
		if strings.Contains(string(text), "__AGENTHIVE_NO_TMUX_SESSION__") {
			writeError(w, http.StatusConflict, errors.New("the terminal's tmux session isn't running yet: open the TTY tab once, then retry"))
		} else {
			// The exec into the agent pod failed: an upstream problem,
			// not a bad request from the caller.
			writeError(w, http.StatusBadGateway, fmt.Errorf("reading terminal history: %w", execErr))
		}
		return
	}
	text, truncated := capTerminalHistory(text)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if truncated {
		w.Header().Set("X-AgentHive-Truncated", "true")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(text)
}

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
	// stdout only: tmux warnings on stderr must never end up in the
	// user's clipboard.
	var out bytes.Buffer
	command := []string{"/bin/sh", "-c", "tmux has-session -t agent 2>/dev/null || { echo __AGENTHIVE_NO_TMUX_SESSION__; exit 42; }; tmux capture-pane -p -J -S - -t agent | tail -c 8388609"}
	err = s.provisioner.ExecCommandAgentByID(r.Context(), target, command, &out)
	writeTerminalHistoryResponse(w, out.Bytes(), err)
}
