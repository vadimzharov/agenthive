package apiserver

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"k8s.io/client-go/tools/remotecommand"

	"github.com/vadimzharov/agenthive/internal/instances"
)

// Saved-config "Access files" sessions (issue #25) -- see
// instances/configeditor.go. None of these endpoints ever return file
// contents: the terminal WebSocket is the only way into a session's files.

// fallback is the status for anything unclassified -- 400 for save (bad
// saveAs name, empty tarball), 500 elsewhere.
func writeEditSessionError(w http.ResponseWriter, err error, fallback int) {
	switch {
	case errors.Is(err, instances.ErrSavedConfigNotFound), errors.Is(err, instances.ErrEditSessionNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, instances.ErrSavedConfigAlreadyExists):
		writeError(w, http.StatusConflict, err)
	default:
		writeError(w, fallback, err)
	}
}

// handleStartEditSession creates the session (or returns the open one --
// a second "Access files" reattaches). Slow on first open: it waits for
// the helper pod and extracts the tarball before responding.
func (s *Server) handleStartEditSession(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.savedConfigFor(w, r, false)
	if !ok {
		return
	}
	sess, err := s.provisioner.StartEditSession(r.Context(), cfg.ID)
	if err != nil {
		writeEditSessionError(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleEditSessionShell(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.savedConfigFor(w, r, false)
	if !ok {
		return
	}
	if err := s.provisioner.CheckEditSession(r.Context(), cfg.ID); err != nil {
		writeEditSessionError(w, err, http.StatusInternalServerError)
		return
	}
	serveExecWebSocket(w, r, "config editor shell for "+cfg.Name, func(stdin io.Reader, stdout io.Writer, sizeQueue remotecommand.TerminalSizeQueue) error {
		return s.provisioner.EditSessionShell(r.Context(), cfg.ID, stdin, stdout, sizeQueue)
	})
}

// handleSaveEditSession writes the session's files back -- over the same
// saved config, or as a new one with {"saveAs": "<name>"} -- and ends it.
func (s *Server) handleSaveEditSession(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.savedConfigFor(w, r, true)
	if !ok {
		return
	}
	var req struct {
		SaveAs string `json:"saveAs"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	saved, err := s.provisioner.SaveEditSession(r.Context(), cfg.ID, req.SaveAs)
	if err != nil {
		writeEditSessionError(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDiscardEditSession(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.savedConfigFor(w, r, true)
	if !ok {
		return
	}
	if err := s.provisioner.DiscardEditSession(r.Context(), cfg.ID); err != nil {
		writeEditSessionError(w, err, http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
