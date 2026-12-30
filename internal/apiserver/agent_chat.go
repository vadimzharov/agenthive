package apiserver

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/instances"
)

type agentQuestionRequest struct {
	Kind      chatapi.Kind `json:"kind"`
	Text      string       `json:"text"`
	SessionID string       `json:"sessionId,omitempty"`
	TaskID    string       `json:"taskId,omitempty"`
}

type agentTakeQuestionRequest struct {
	WaitSeconds int  `json:"waitSeconds"`
	Park        bool `json:"park"`
}

func (s *Server) handleAgentQuestion(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		chatError(w, chatapi.ErrUnavailable)
		return
	}
	id := identityFromContext(r.Context())
	if id.Via != "api-key" || id.APIKeyScope != "instance" || id.Instance == "" {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, chatapi.MaxTextBytes*6+2048)
	var req agentQuestionRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if (req.Kind != chatapi.KindQuestion && req.Kind != chatapi.KindNote) || req.Text == "" || len([]byte(req.Text)) > chatapi.MaxTextBytes || (req.SessionID != "" && req.TaskID != "") {
		writeError(w, http.StatusBadRequest, chatapi.ErrInvalid)
		return
	}
	spec, err := s.provisioner.GetStoredSpecByID(r.Context(), id.Instance)
	if err != nil || spec.Owner != id.Subject {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return
	}
	if req.TaskID != "" {
		if _, err := s.provisioner.TaskRecord(r.Context(), spec.ID, req.TaskID); err != nil && !s.isActiveChatRun(r, spec.ID, req.TaskID) {
			writeError(w, http.StatusBadRequest, errors.New("taskId must be a run of this agent"))
			return
		}
	}
	question, err := s.chat.Ask(r.Context(), chatapi.NewQuestion{
		Kind: req.Kind, AgentID: spec.ID, AgentName: spec.Name, Owner: spec.Owner,
		Origin: chatapi.Origin{SessionID: req.SessionID, TaskID: req.TaskID}, Text: req.Text,
	})
	if err != nil {
		if !writeAgentChatLimitError(w, err) {
			chatError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusCreated, question)
}

// isActiveChatRun reports whether runID is a conversation run that this agent
// works on now.
func (s *Server) isActiveChatRun(r *http.Request, agentID, runID string) bool {
	state, err := s.provisioner.ChatRunState(r.Context(), agentID, runID)
	return err == nil && state == instances.ChatRunRunning
}

func (s *Server) handleAgentTakeQuestion(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		chatError(w, chatapi.ErrUnavailable)
		return
	}
	id := identityFromContext(r.Context())
	if id.Via != "api-key" || id.APIKeyScope != "instance" || id.Instance == "" {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return
	}
	var req agentTakeQuestionRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.WaitSeconds < 0 || req.WaitSeconds > int(chatapi.MaxWait.Seconds()) {
		writeError(w, http.StatusBadRequest, chatapi.ErrInvalid)
		return
	}
	questionID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || questionID < 1 {
		writeError(w, http.StatusBadRequest, chatapi.ErrInvalid)
		return
	}
	question, err := s.chat.Take(r.Context(), questionID, chatapi.Take{AgentID: id.Instance, WaitSeconds: req.WaitSeconds, Park: req.Park})
	if err != nil {
		if !writeAgentChatLimitError(w, err) {
			chatError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, question)
}

func writeAgentChatLimitError(w http.ResponseWriter, err error) bool {
	if errors.Is(err, chatapi.ErrTooManyOpen) || errors.Is(err, chatapi.ErrTooManyPerHour) {
		writeError(w, http.StatusTooManyRequests, errors.New("Chat has reached its question limit. Wait for an answer, then try again."))
		return true
	}
	return false
}
