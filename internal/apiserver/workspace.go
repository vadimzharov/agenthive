package apiserver

import (
	"errors"
	"io"
	"net/http"

	"github.com/vadimzharov/agenthive/internal/instances"
	"k8s.io/client-go/tools/remotecommand"
)

func workspaceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, instances.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, instances.ErrWorkspaceUnavailable), errors.Is(err, instances.ErrWorkspaceConflict), errors.Is(err, instances.ErrWorkspaceEphemeral):
		writeError(w, http.StatusConflict, err)
	case errors.Is(err, instances.ErrPodNotRunning):
		writeError(w, http.StatusServiceUnavailable, err)
	default:
		writeError(w, http.StatusInternalServerError, err)
	}
}

func (s *Server) handleGetWorkspace(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	status, err := s.provisioner.WorkspaceStatus(r.Context(), spec.ID)
	if err != nil {
		workspaceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}
func (s *Server) handleOpenWorkspace(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	status, err := s.provisioner.CreateWorkspace(r.Context(), spec.ID)
	if err != nil {
		workspaceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}
func (s *Server) handleCloseWorkspace(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	if err := s.provisioner.CloseWorkspace(r.Context(), spec.ID); err != nil {
		workspaceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "closed"})
}
func (s *Server) handleWorkspaceShell(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	target, err := s.provisioner.WorkspaceShellTarget(r.Context(), spec.ID)
	if err != nil {
		workspaceError(w, err)
		return
	}
	s.provisioner.AttachWorkspaceExec(spec.ID)
	defer s.provisioner.DetachWorkspaceExec(spec.ID)
	serveExecWebSocket(w, r, "workspace shell for "+spec.ID, func(stdin io.Reader, stdout io.Writer, sizeQueue remotecommand.TerminalSizeQueue) error {
		return s.provisioner.ExecWorkspace(r.Context(), target, stdin, stdout, sizeQueue)
	})
}
