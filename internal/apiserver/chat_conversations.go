package apiserver

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/instances"
)

type chatMessageBody struct {
	Text string `json:"text"`
}
type newConversationBody struct {
	AgentID string `json:"agentId"`
	Text    string `json:"text"`
}

func (s *Server) conversationAccess(w http.ResponseWriter, r *http.Request, write bool) bool {
	if s.conversations == nil {
		writeError(w, http.StatusServiceUnavailable, chatapi.ErrUnavailable)
		return false
	}
	id := identityFromContext(r.Context())
	if write && roleFromContext(r.Context()) == "admin" {
		writeError(w, http.StatusForbidden, errors.New("administrators cannot write conversations"))
		return false
	}
	if id.Via == "api-key" && (id.APIKeyScope == "instance" || (write && id.APIKeyScope == "read-only")) {
		writeError(w, http.StatusForbidden, errors.New("API key cannot access Chat conversations"))
		return false
	}
	return true
}

func (s *Server) handleChatThreads(w http.ResponseWriter, r *http.Request) {
	if !s.conversationAccess(w, r, false) {
		return
	}
	id := identityFromContext(r.Context())
	owner, crossUser := id.Subject, false
	if roleFromContext(r.Context()) == "admin" && r.URL.Query().Get("owner") != "" {
		owner = r.URL.Query().Get("owner")
		crossUser = owner != id.Subject
	}
	limit, err := parseChatInt(r, "limit")
	if err != nil {
		chatError(w, chatapi.ErrInvalid)
		return
	}
	page, err := s.conversations.Threads(r.Context(), chatapi.ThreadFilter{Owner: owner, AgentID: r.URL.Query().Get("agent"), Before: r.URL.Query().Get("before"), Limit: limit})
	if err != nil {
		writeConversationError(w, err)
		if crossUser {
			s.auditChatCrossUser(r, "threads", owner, statusForChatError(err))
		}
		return
	}
	if crossUser {
		s.auditChatCrossUser(r, "threads", owner, http.StatusOK)
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleChatCreateConversation(w http.ResponseWriter, r *http.Request) {
	if !s.conversationAccess(w, r, true) {
		return
	}
	var req newConversationBody
	if err := decodeChatBody(w, r, 18*1024, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	id := identityFromContext(r.Context())
	agent, status, reason := s.chatWritableAgent(r, req.AgentID, id.Subject)
	if reason != "" {
		writeError(w, status, errors.New(reason))
		s.auditChatConversation(r, "conversation.start", req.AgentID, "", status)
		return
	}
	item, err := s.conversations.SendMessage(r.Context(), chatapi.NewMessage{AgentID: agent.Spec.ID, AgentName: agent.Spec.Name, Owner: agent.Spec.Owner, By: id.Subject, Channel: chatapi.ChannelWeb, Text: req.Text})
	if err != nil {
		writeConversationError(w, err)
		s.auditChatConversation(r, "conversation.start", agent.Spec.ID, "", statusForConversationError(err))
		return
	}
	detail, err := s.conversations.GetConversation(r.Context(), item.ConversationID, 0, 0)
	if err != nil {
		writeConversationError(w, err)
		return
	}
	s.auditChatConversation(r, "conversation.start", agent.Spec.ID, strconv.FormatInt(item.ConversationID, 10), http.StatusCreated)
	writeJSON(w, http.StatusCreated, map[string]any{"conversation": detail.Conversation, "message": item})
}

func (s *Server) handleChatGetConversation(w http.ResponseWriter, r *http.Request) {
	if !s.conversationAccess(w, r, false) {
		return
	}
	conversationID, err := chatID(r)
	if err != nil || conversationID < 1 {
		writeConversationError(w, chatapi.ErrConversationNotFound)
		return
	}
	before, err := parseChatInt64(r, "before")
	if err != nil {
		writeConversationError(w, chatapi.ErrConversationNotFound)
		return
	}
	limit, err := parseChatInt(r, "limit")
	if err != nil {
		writeConversationError(w, chatapi.ErrConversationNotFound)
		return
	}
	detail, err := s.conversations.GetConversation(r.Context(), conversationID, before, limit)
	if err != nil {
		writeConversationError(w, err)
		return
	}
	id := identityFromContext(r.Context())
	if detail.Owner != id.Subject && roleFromContext(r.Context()) != "admin" {
		writeConversationError(w, chatapi.ErrConversationNotFound)
		return
	}
	if detail.Owner != id.Subject {
		s.auditChatCrossUser(r, "conversation.read", detail.Owner, http.StatusOK)
	} else {
		s.auditChatConversation(r, "conversation.read", detail.AgentID, strconv.FormatInt(detail.ID, 10), http.StatusOK)
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleChatDeleteConversation(w http.ResponseWriter, r *http.Request) {
	if !s.conversationAccess(w, r, true) {
		return
	}
	conversationID, err := chatID(r)
	if err != nil || conversationID < 1 {
		writeConversationError(w, chatapi.ErrConversationNotFound)
		return
	}
	detail, err := s.conversations.GetConversation(r.Context(), conversationID, 0, 1)
	if err != nil {
		writeConversationError(w, err)
		return
	}
	if detail.Owner != identityFromContext(r.Context()).Subject {
		writeConversationError(w, chatapi.ErrConversationNotFound)
		return
	}
	err = s.conversations.DeleteConversation(r.Context(), conversationID)
	if err != nil {
		writeConversationError(w, err)
		s.auditChatConversation(r, "conversation.delete", detail.AgentID, strconv.FormatInt(conversationID, 10), statusForConversationError(err))
		return
	}
	s.auditChatConversation(r, "conversation.delete", detail.AgentID, strconv.FormatInt(conversationID, 10), http.StatusNoContent)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleChatSendMessage(w http.ResponseWriter, r *http.Request) {
	if !s.conversationAccess(w, r, true) {
		return
	}
	conversationID, err := chatID(r)
	if err != nil || conversationID < 1 {
		writeConversationError(w, chatapi.ErrConversationNotFound)
		return
	}
	var req chatMessageBody
	if err := decodeChatBody(w, r, 18*1024, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	detail, err := s.conversations.GetConversation(r.Context(), conversationID, 0, 1)
	if err != nil || detail.Owner != identityFromContext(r.Context()).Subject {
		writeConversationError(w, chatapi.ErrConversationNotFound)
		return
	}
	agent, status, reason := s.chatWritableAgent(r, detail.AgentID, detail.Owner)
	if reason != "" {
		writeError(w, status, errors.New(reason))
		s.auditChatConversation(r, "message.send", detail.AgentID, strconv.FormatInt(conversationID, 10), status)
		return
	}
	item, err := s.conversations.SendMessage(r.Context(), chatapi.NewMessage{ConversationID: conversationID, AgentID: agent.Spec.ID, AgentName: agent.Spec.Name, Owner: agent.Spec.Owner, By: identityFromContext(r.Context()).Subject, Channel: chatapi.ChannelWeb, Text: req.Text})
	if err != nil {
		writeConversationError(w, err)
		s.auditChatConversation(r, "message.send", agent.Spec.ID, strconv.FormatInt(conversationID, 10), statusForConversationError(err))
		return
	}
	s.auditChatConversation(r, "message.send", agent.Spec.ID, strconv.FormatInt(conversationID, 10), http.StatusCreated)
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleChatCancelMessage(w http.ResponseWriter, r *http.Request) {
	if !s.conversationAccess(w, r, true) {
		return
	}
	messageID, err := chatID(r)
	if err != nil || messageID < 1 {
		writeConversationError(w, chatapi.ErrMessageNotFound)
		return
	}
	item, conv, err := s.conversations.GetItem(r.Context(), messageID)
	if err != nil || conv.Owner != identityFromContext(r.Context()).Subject || item.Kind != chatapi.ItemMessage {
		writeConversationError(w, chatapi.ErrMessageNotFound)
		return
	}
	item, err = s.conversations.CancelMessage(r.Context(), messageID)
	if err != nil {
		writeConversationError(w, err)
		s.auditChatConversation(r, "message.cancel", conv.AgentID, strconv.FormatInt(conv.ID, 10), statusForConversationError(err))
		return
	}
	s.auditChatConversation(r, "message.cancel", conv.AgentID, strconv.FormatInt(conv.ID, 10), http.StatusOK)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleChatResendMessage(w http.ResponseWriter, r *http.Request) {
	if !s.conversationAccess(w, r, true) {
		return
	}
	messageID, err := chatID(r)
	if err != nil || messageID < 1 {
		writeConversationError(w, chatapi.ErrMessageNotFound)
		return
	}
	item, conv, err := s.conversations.GetItem(r.Context(), messageID)
	if err != nil || conv.Owner != identityFromContext(r.Context()).Subject {
		writeConversationError(w, chatapi.ErrMessageNotFound)
		return
	}
	_, status, reason := s.chatWritableAgent(r, conv.AgentID, conv.Owner)
	if reason != "" {
		writeError(w, status, errors.New(reason))
		return
	}
	item, err = s.conversations.Resend(r.Context(), messageID)
	if err != nil {
		writeConversationError(w, err)
		s.auditChatConversation(r, "message.resend", conv.AgentID, strconv.FormatInt(conv.ID, 10), statusForConversationError(err))
		return
	}
	s.auditChatConversation(r, "message.resend", conv.AgentID, strconv.FormatInt(conv.ID, 10), http.StatusAccepted)
	writeJSON(w, http.StatusAccepted, item)
}

func (s *Server) handleChatRunOutput(w http.ResponseWriter, r *http.Request) {
	if !s.conversationAccess(w, r, false) {
		return
	}
	runInfo, conv, output, err := s.conversations.GetRun(r.Context(), r.PathValue("id"))
	if err != nil {
		writeConversationError(w, err)
		return
	}
	if conv.Owner != identityFromContext(r.Context()).Subject && roleFromContext(r.Context()) != "admin" {
		writeConversationError(w, chatapi.ErrRunNotFound)
		return
	}
	if runInfo.EndedAt != nil {
		s.auditChatConversation(r, "run.output", conv.AgentID, strconv.FormatInt(conv.ID, 10), http.StatusOK)
		writeJSON(w, http.StatusOK, map[string]any{"output": output, "running": false})
		return
	}
	if pending, err := s.provisioner.PendingChatRunResults(r.Context()); err == nil {
		for _, result := range pending {
			if result.RunID == runInfo.ID {
				s.auditChatConversation(r, "run.output", conv.AgentID, strconv.FormatInt(conv.ID, 10), http.StatusOK)
				writeJSON(w, http.StatusOK, map[string]any{"output": result.Result.Output, "running": false})
				return
			}
		}
	}
	exists, _, err := s.provisioner.ChatRunState(r.Context(), conv.AgentID, runInfo.ID)
	if err != nil || !exists {
		writeConversationError(w, chatapi.ErrRunNotFound)
		return
	}
	target, err := s.provisioner.ResolveShellTargetByID(r.Context(), conv.AgentID)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	stream, err := s.provisioner.TaskLiveLog(r.Context(), target, runInfo.ID, false)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	defer stream.Close()
	live, err := io.ReadAll(io.LimitReader(stream, chatapi.MaxRunOutputBytes))
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	s.auditChatConversation(r, "run.output", conv.AgentID, strconv.FormatInt(conv.ID, 10), http.StatusOK)
	writeJSON(w, http.StatusOK, map[string]any{"output": string(live), "running": true})
}

func (s *Server) handleChatStopRun(w http.ResponseWriter, r *http.Request) {
	if !s.conversationAccess(w, r, true) {
		return
	}
	runInfo, conv, _, err := s.conversations.GetRun(r.Context(), r.PathValue("id"))
	if err != nil || conv.Owner != identityFromContext(r.Context()).Subject {
		writeConversationError(w, chatapi.ErrRunNotFound)
		return
	}
	if runInfo.EndedAt != nil {
		writeConversationError(w, chatapi.ErrNotWaiting)
		return
	}
	err = s.provisioner.CancelChatRun(r.Context(), conv.AgentID, runInfo.ID)
	if err != nil {
		writeConversationError(w, err)
		return
	}
	s.auditChatConversation(r, "run.stop", conv.AgentID, strconv.FormatInt(conv.ID, 10), http.StatusAccepted)
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) chatWritableAgent(r *http.Request, agentID, owner string) (*instances.Instance, int, string) {
	instance, err := s.provisioner.GetByID(r.Context(), agentID)
	if err != nil || instances.EffectiveOwner(instance.Spec.Owner) != instances.EffectiveOwner(owner) {
		return nil, http.StatusBadRequest, "The agent is not available to this owner."
	}
	if instance.Spec.Mode == "task" {
		return nil, http.StatusBadRequest, "Chat needs a persistent agent."
	}
	if !instances.CapabilityMapEnables(instance.Spec.Capabilities, "chat") {
		return nil, http.StatusBadRequest, "The agent does not have the Chat capability."
	}
	if instance.Spec.Stopped {
		return nil, http.StatusConflict, "The agent is stopped."
	}
	return instance, http.StatusOK, ""
}

func decodeChatBody(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return errors.New("request body must contain one JSON object")
	}
	return nil
}

func writeConversationError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, chatapi.ErrConversationNotFound), errors.Is(err, chatapi.ErrMessageNotFound), errors.Is(err, chatapi.ErrRunNotFound):
		status = http.StatusNotFound
	case errors.Is(err, chatapi.ErrTooManyWaiting), errors.Is(err, chatapi.ErrTooManyMessages):
		status = http.StatusTooManyRequests
	case errors.Is(err, chatapi.ErrRunActive), errors.Is(err, chatapi.ErrNotWaiting), errors.Is(err, instances.ErrTaskConflict):
		status = http.StatusConflict
	case errors.Is(err, chatapi.ErrUnavailable):
		status = http.StatusServiceUnavailable
	case errors.Is(err, chatapi.ErrInvalid), errors.Is(err, instances.ErrTaskInvalid):
		status = http.StatusBadRequest
	}
	writeError(w, status, err)
}

func statusForConversationError(err error) int {
	switch {
	case errors.Is(err, chatapi.ErrConversationNotFound), errors.Is(err, chatapi.ErrMessageNotFound), errors.Is(err, chatapi.ErrRunNotFound):
		return http.StatusNotFound
	case errors.Is(err, chatapi.ErrTooManyWaiting), errors.Is(err, chatapi.ErrTooManyMessages):
		return http.StatusTooManyRequests
	case errors.Is(err, chatapi.ErrRunActive), errors.Is(err, chatapi.ErrNotWaiting), errors.Is(err, instances.ErrTaskConflict):
		return http.StatusConflict
	case errors.Is(err, chatapi.ErrUnavailable):
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}
func (s *Server) auditChatConversation(r *http.Request, action, agentID, conversationID string, status int) {
	if s.auditLogger == nil {
		return
	}
	var rec AuditRecord
	rec.RequestID = requestIDFromContext(r.Context())
	rec.Action = "chat." + action
	rec.Status = status
	rec.Actor.Subject = identityFromContext(r.Context()).Subject
	rec.Actor.Role = roleFromContext(r.Context())
	rec.Actor.Via = identityFromContext(r.Context()).Via
	rec.Target.Kind = "chat-conversation"
	rec.Target.ID = agentID
	rec.Target.Name = conversationID
	rec.Target.Owner = identityFromContext(r.Context()).Subject
	s.auditLogger.Log(rec)
}
