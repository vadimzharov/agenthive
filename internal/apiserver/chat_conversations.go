package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/instances"
)

// maxChatMessageBody leaves room for a message in which every character is
// escaped. The chat service checks the length of the text itself.
const maxChatMessageBody = chatapi.MaxTextBytes*6 + 2048

type chatMessageBody struct {
	Text string `json:"text"`
}
type newConversationBody struct {
	AgentID string `json:"agentId"`
	Text    string `json:"text"`
}
type newConversationResponse struct {
	Conversation chatapi.Conversation `json:"conversation"`
	Message      chatapi.Item         `json:"message"`
}
type chatRunOutputResponse struct {
	Output  string `json:"output"`
	Running bool   `json:"running"`
}

// chatCaller returns the caller's subject. Only the owner writes in a
// conversation, whatever their role is; an admin can read others'.
func (s *Server) chatCaller(w http.ResponseWriter, r *http.Request) (string, bool) {
	if s.conversations == nil {
		writeConversationError(w, chatapi.ErrUnavailable)
		return "", false
	}
	return instances.EffectiveOwner(identityFromContext(r.Context()).Subject), true
}

func ownsConversation(caller string, c chatapi.Conversation) bool {
	return instances.EffectiveOwner(c.Owner) == caller
}

func (s *Server) handleChatThreads(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.chatCaller(w, r)
	if !ok {
		return
	}
	owner := caller
	if other := r.URL.Query().Get("owner"); other != "" && roleFromContext(r.Context()) == "admin" {
		owner = other
	}
	limit, err := parseChatInt(r, "limit")
	if err != nil {
		writeConversationError(w, err)
		return
	}
	page, err := s.conversations.Threads(r.Context(), chatapi.ThreadFilter{Owner: owner, AgentID: r.URL.Query().Get("agent"), TeamID: r.URL.Query().Get("team"), Before: r.URL.Query().Get("before"), Limit: limit})
	if owner != caller {
		s.auditChatCrossUser(r, "threads", owner, chatResultStatus(err, http.StatusOK))
	}
	if err != nil {
		writeConversationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleChatCreateConversation(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.chatCaller(w, r)
	if !ok {
		return
	}
	var req newConversationBody
	if err := decodeChatBody(w, r, maxChatMessageBody, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	item, err := s.sendChatMessage(r, req.AgentID, 0, caller, req.Text)
	var conversation chatapi.Conversation
	if err == nil {
		_, conversation, err = s.conversations.GetItem(r.Context(), item.ID)
	}
	s.auditChatWrite(r, "conversation.start", req.AgentID, item.ConversationID, chatResultStatus(err, http.StatusCreated))
	if err != nil {
		writeConversationError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, newConversationResponse{Conversation: conversation, Message: item})
}

func (s *Server) handleChatGetConversation(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.chatCaller(w, r)
	if !ok {
		return
	}
	id, err := chatID(r)
	if err != nil || id < 1 {
		writeConversationError(w, chatapi.ErrConversationNotFound)
		return
	}
	before, err := parseChatInt64(r, "before")
	if err != nil {
		writeConversationError(w, err)
		return
	}
	limit, err := parseChatInt(r, "limit")
	if err != nil {
		writeConversationError(w, err)
		return
	}
	detail, err := s.conversations.GetConversation(r.Context(), id, before, limit)
	if err != nil {
		writeConversationError(w, err)
		return
	}
	if !s.canReadConversation(r, caller, "conversation.read", detail.Conversation) {
		writeConversationError(w, chatapi.ErrConversationNotFound)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// canReadConversation also audits an admin who reads another user's.
func (s *Server) canReadConversation(r *http.Request, caller, action string, c chatapi.Conversation) bool {
	if ownsConversation(caller, c) {
		return true
	}
	if roleFromContext(r.Context()) != "admin" {
		return false
	}
	s.auditChatCrossUser(r, action, c.Owner, http.StatusOK)
	return true
}

func (s *Server) handleChatDeleteConversation(w http.ResponseWriter, r *http.Request) {
	conversation, ok := s.writableConversation(w, r)
	if !ok {
		return
	}
	err := s.conversations.DeleteConversation(r.Context(), conversation.ID)
	s.auditChatWrite(r, "conversation.delete", conversation.AgentID, conversation.ID, chatResultStatus(err, http.StatusNoContent))
	if err != nil {
		writeConversationError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleChatPauseConversation(w http.ResponseWriter, r *http.Request) {
	s.handleTeamConversationControl(w, r, "pause")
}

func (s *Server) handleChatContinueConversation(w http.ResponseWriter, r *http.Request) {
	s.handleTeamConversationControl(w, r, "continue")
}

func (s *Server) handleChatStopConversation(w http.ResponseWriter, r *http.Request) {
	s.handleTeamConversationControl(w, r, "stop")
}

func (s *Server) handleTeamConversationControl(w http.ResponseWriter, r *http.Request, action string) {
	conversation, ok := s.writableConversation(w, r)
	if !ok {
		return
	}
	if s.teams == nil {
		writeConversationError(w, chatapi.ErrUnavailable)
		return
	}
	if conversation.Between == nil {
		writeError(w, http.StatusConflict, chatapi.ErrNotBetweenAgents)
		return
	}
	var result chatapi.Conversation
	var runs []chatapi.ActiveRun
	var err error
	switch action {
	case "pause":
		result, err = s.teams.PauseConversation(r.Context(), conversation.ID)
	case "continue":
		result, err = s.teams.ContinueConversation(r.Context(), conversation.ID)
	case "stop":
		controlCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
		defer cancel()
		runs, err = s.teams.StopConversation(controlCtx, conversation.ID)
		if err == nil {
			var cancelErr error
			for _, run := range runs {
				if runErr := s.provisioner.CancelChatRun(controlCtx, run.AgentID, run.ID); runErr != nil && !errors.Is(runErr, instances.ErrTaskNotFound) && cancelErr == nil {
					cancelErr = runErr
				}
			}
			if cancelErr != nil {
				err = cancelErr
			}
		}
		if err == nil {
			if detail, getErr := s.conversations.GetConversation(controlCtx, conversation.ID, 0, 1); getErr == nil {
				result = detail.Conversation
			} else {
				err = getErr
			}
		}
	}
	status := chatResultStatus(err, http.StatusOK)
	s.auditChatWrite(r, "conversation."+action, conversation.AgentID, conversation.ID, status)
	if err != nil {
		writeConversationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleChatSendMessage(w http.ResponseWriter, r *http.Request) {
	conversation, ok := s.writableConversation(w, r)
	if !ok {
		return
	}
	if conversation.Between != nil {
		writeError(w, http.StatusConflict, errors.New("You can't write in a conversation between agents. Start a new conversation with one of them."))
		return
	}
	var req chatMessageBody
	if err := decodeChatBody(w, r, maxChatMessageBody, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	item, err := s.sendChatMessage(r, conversation.AgentID, conversation.ID, conversation.Owner, req.Text)
	s.auditChatWrite(r, "message.send", conversation.AgentID, conversation.ID, chatResultStatus(err, http.StatusCreated))
	if err != nil {
		writeConversationError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

// writableConversation returns the caller's own conversation with the ID in
// the path. Without one it has answered the request.
func (s *Server) writableConversation(w http.ResponseWriter, r *http.Request) (chatapi.Conversation, bool) {
	caller, ok := s.chatCaller(w, r)
	if !ok {
		return chatapi.Conversation{}, false
	}
	id, err := chatID(r)
	if err != nil || id < 1 {
		writeConversationError(w, chatapi.ErrConversationNotFound)
		return chatapi.Conversation{}, false
	}
	detail, err := s.conversations.GetConversation(r.Context(), id, 0, 1)
	if err == nil && !ownsConversation(caller, detail.Conversation) {
		err = chatapi.ErrConversationNotFound
	}
	if err != nil {
		writeConversationError(w, err)
		return chatapi.Conversation{}, false
	}
	return detail.Conversation, true
}

func (s *Server) sendChatMessage(r *http.Request, agentID string, conversationID int64, owner, text string) (chatapi.Item, error) {
	spec, err := s.chatWritableAgent(r, agentID, owner)
	if err != nil {
		return chatapi.Item{}, err
	}
	return s.conversations.SendMessage(r.Context(), chatapi.NewMessage{
		ConversationID: conversationID, AgentID: spec.ID, AgentName: spec.Name, Owner: instances.EffectiveOwner(owner),
		By: identityFromContext(r.Context()).Subject, Channel: chatapi.ChannelWeb, Text: text,
	})
}

func (s *Server) handleChatCancelMessage(w http.ResponseWriter, r *http.Request) {
	item, conversation, ok := s.writableItem(w, r)
	if !ok {
		return
	}
	item, err := s.conversations.CancelMessage(r.Context(), item.ID)
	s.auditChatWrite(r, "message.cancel", conversation.AgentID, conversation.ID, chatResultStatus(err, http.StatusOK))
	if err != nil {
		writeConversationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleChatResendMessage(w http.ResponseWriter, r *http.Request) {
	item, conversation, ok := s.writableItem(w, r)
	if !ok {
		return
	}
	_, err := s.chatWritableAgent(r, conversation.AgentID, conversation.Owner)
	if err == nil {
		item, err = s.conversations.Resend(r.Context(), item.ID)
	}
	s.auditChatWrite(r, "message.resend", conversation.AgentID, conversation.ID, chatResultStatus(err, http.StatusAccepted))
	if err != nil {
		writeConversationError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, item)
}

// writableItem is writableConversation for the ID of an entry.
func (s *Server) writableItem(w http.ResponseWriter, r *http.Request) (chatapi.Item, chatapi.Conversation, bool) {
	caller, ok := s.chatCaller(w, r)
	if !ok {
		return chatapi.Item{}, chatapi.Conversation{}, false
	}
	id, err := chatID(r)
	if err != nil || id < 1 {
		writeConversationError(w, chatapi.ErrMessageNotFound)
		return chatapi.Item{}, chatapi.Conversation{}, false
	}
	item, conversation, err := s.conversations.GetItem(r.Context(), id)
	if err == nil && !ownsConversation(caller, conversation) {
		err = chatapi.ErrMessageNotFound
	}
	if err != nil {
		writeConversationError(w, err)
		return chatapi.Item{}, chatapi.Conversation{}, false
	}
	return item, conversation, true
}

func (s *Server) handleChatRunOutput(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.chatCaller(w, r)
	if !ok {
		return
	}
	run, conversation, output, err := s.conversations.GetRun(r.Context(), r.PathValue("id"))
	if err != nil {
		writeConversationError(w, err)
		return
	}
	if !s.canReadConversation(r, caller, "run.output", conversation) {
		writeConversationError(w, chatapi.ErrRunNotFound)
		return
	}
	if run.EndedAt != nil {
		writeJSON(w, http.StatusOK, chatRunOutputResponse{Output: output})
		return
	}
	state, err := s.provisioner.ChatRunState(r.Context(), conversation.AgentID, run.ID)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("AgentHive couldn't check the run"))
		return
	}
	switch state {
	case instances.ChatRunRunning:
		live, err := s.liveChatRunOutput(r, conversation.AgentID, run.ID)
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, errors.New("the agent's output can't be read right now"))
			return
		}
		writeJSON(w, http.StatusOK, chatRunOutputResponse{Output: live, Running: true})
	case instances.ChatRunEnded:
		// The chat service gets the result in a moment.
		result, _, err := s.provisioner.ChatRunResult(r.Context(), conversation.AgentID, run.ID)
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, errors.New("the agent's output can't be read right now"))
			return
		}
		writeJSON(w, http.StatusOK, chatRunOutputResponse{Output: result.Output})
	default:
		// Not started yet.
		writeJSON(w, http.StatusOK, chatRunOutputResponse{})
	}
}

func (s *Server) liveChatRunOutput(r *http.Request, agentID, runID string) (string, error) {
	target, err := s.provisioner.ResolveShellTargetByID(r.Context(), agentID)
	if err != nil {
		return "", err
	}
	// Without follow, it's the end of the log, at most 64 KiB.
	stream, err := s.provisioner.TaskLiveLog(r.Context(), target, runID, false)
	if err != nil {
		return "", err
	}
	defer stream.Close()
	live, err := io.ReadAll(io.LimitReader(stream, chatapi.MaxRunOutputBytes))
	return string(live), err
}

func (s *Server) handleChatStopRun(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.chatCaller(w, r)
	if !ok {
		return
	}
	run, conversation, _, err := s.conversations.GetRun(r.Context(), r.PathValue("id"))
	if err == nil && !ownsConversation(caller, conversation) {
		err = chatapi.ErrRunNotFound
	}
	if err != nil {
		writeConversationError(w, err)
		return
	}
	if run.EndedAt != nil {
		err = chatapi.ErrNotWaiting
	} else if err = s.provisioner.CancelChatRun(r.Context(), conversation.AgentID, run.ID); errors.Is(err, instances.ErrTaskNotFound) {
		// It waits for a restarting agent, or its result is on the way. The
		// chat service ignores this for a run that ended.
		err = s.conversations.UpdateRun(r.Context(), run.ID, chatapi.RunUpdate{State: chatapi.RunRejected, Detail: "You stopped it before the agent started."})
	}
	s.auditChatWrite(r, "run.stop", conversation.AgentID, conversation.ID, chatResultStatus(err, http.StatusAccepted))
	if err != nil {
		writeConversationError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// chatAgentError says why the caller can't write to an agent.
type chatAgentError struct {
	status int
	text   string
}

func (e *chatAgentError) Error() string { return e.text }

// chatWritableAgent returns the agent if its owner can write to it now.
func (s *Server) chatWritableAgent(r *http.Request, agentID, owner string) (*instances.StoredSpec, error) {
	notFound := &chatAgentError{http.StatusBadRequest, "You have no agent with this ID."}
	if agentID == "" {
		return nil, notFound
	}
	spec, err := s.provisioner.GetStoredSpecByID(r.Context(), agentID)
	switch {
	case errors.Is(err, instances.ErrNotFound):
		return nil, notFound
	case err != nil:
		return nil, &chatAgentError{http.StatusServiceUnavailable, "AgentHive couldn't check the agent. Try again."}
	case instances.EffectiveOwner(spec.Owner) != instances.EffectiveOwner(owner):
		return nil, notFound
	case spec.Mode == "task":
		return nil, &chatAgentError{http.StatusBadRequest, "Conversations need a persistent agent."}
	case !instances.CapabilityMapEnables(spec.Capabilities, "chat"):
		return nil, &chatAgentError{http.StatusBadRequest, "The agent doesn't have the Chat capability."}
	case spec.Stopped:
		return nil, &chatAgentError{http.StatusConflict, "The agent is stopped. Start it, then send the message."}
	}
	return spec, nil
}

func decodeChatBody(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return errors.New("the request body isn't valid")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return errors.New("request body must contain one JSON object")
	}
	return nil
}

func writeConversationError(w http.ResponseWriter, err error) {
	status := statusForConversationError(err)
	switch {
	case errors.Is(err, chatapi.ErrTooManyWaiting):
		err = errors.New("too many messages wait for this agent; wait until it has worked on some of them")
	case errors.Is(err, chatapi.ErrTooManyMessages):
		err = errors.New("this agent got too many messages in the last hour; try again later")
	}
	writeError(w, status, err)
}

func statusForConversationError(err error) int {
	var agentErr *chatAgentError
	switch {
	case errors.As(err, &agentErr):
		return agentErr.status
	case errors.Is(err, chatapi.ErrConversationNotFound), errors.Is(err, chatapi.ErrMessageNotFound), errors.Is(err, chatapi.ErrRunNotFound):
		return http.StatusNotFound
	case errors.Is(err, chatapi.ErrTooManyWaiting), errors.Is(err, chatapi.ErrTooManyMessages):
		return http.StatusTooManyRequests
	case errors.Is(err, chatapi.ErrRunActive), errors.Is(err, chatapi.ErrNotWaiting):
		return http.StatusConflict
	}
	return statusForChatError(err)
}

// chatResultStatus is the status a request is answered with, for the audit.
func chatResultStatus(err error, success int) int {
	if err == nil {
		return success
	}
	return statusForConversationError(err)
}

// auditChatWrite records who did what in which conversation. Never the text.
func (s *Server) auditChatWrite(r *http.Request, action, agentID string, conversationID int64, status int) {
	if s.auditLogger == nil {
		return
	}
	var rec AuditRecord
	rec.RequestID = requestIDFromContext(r.Context())
	rec.Action = "chat." + action
	rec.Status = status
	identity := identityFromContext(r.Context())
	rec.Actor.Subject, rec.Actor.Role, rec.Actor.Via = identity.Subject, roleFromContext(r.Context()), identity.Via
	rec.Target.Kind = "chat-conversation"
	rec.Target.ID = agentID
	if conversationID != 0 {
		rec.Target.Name = strconv.FormatInt(conversationID, 10)
	}
	rec.Target.Owner = identity.Subject
	s.auditLogger.Log(rec)
}
