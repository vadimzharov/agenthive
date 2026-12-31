package apiserver

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

func (s *Server) chatUnavailable(w http.ResponseWriter) bool {
	if s.chat == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "chat service unavailable", "reason": "chat service is off or unavailable"})
		return true
	}
	return false
}
func (s *Server) handleChatStatus(w http.ResponseWriter, r *http.Request) {
	enabled := s.chatEnabled
	available := s.chat != nil
	reason := ""
	open := 0
	if !enabled {
		reason = "chat is disabled"
	} else if !available {
		reason = "chat service client is not configured"
	} else if available {
		var err error
		open, err = s.chat.CountOpen(r.Context(), identityFromContext(r.Context()).Subject)
		if err != nil {
			available = false
			reason = "chat service is unavailable"
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": enabled, "available": available, "reason": reason, "openQuestions": open})
}
func chatID(r *http.Request) (int64, error) { return strconv.ParseInt(r.PathValue("id"), 10, 64) }
func (s *Server) handleChatQuestions(w http.ResponseWriter, r *http.Request) {
	if s.chatUnavailable(w) {
		return
	}
	id := identityFromContext(r.Context())
	owner := id.Subject
	crossOwner := false
	if roleFromContext(r.Context()) == "admin" && r.URL.Query().Get("owner") != "" {
		owner = r.URL.Query().Get("owner")
		crossOwner = owner != id.Subject
	}
	before, err := parseChatInt64(r, "before")
	if err != nil {
		chatError(w, chatapi.ErrInvalid)
		return
	}
	limit, err := parseChatInt(r, "limit")
	if err != nil {
		chatError(w, chatapi.ErrInvalid)
		return
	}
	status := chatapi.Status(r.URL.Query().Get("status"))
	if status != "" && status != chatapi.StatusOpen && status != chatapi.StatusAnswered && status != chatapi.StatusClosed && status != chatapi.StatusNote {
		chatError(w, chatapi.ErrInvalid)
		return
	}
	p, err := s.chat.List(r.Context(), chatapi.Filter{Owner: owner, AgentID: r.URL.Query().Get("agent"), Status: status, Before: before, Limit: limit})
	if err != nil {
		chatError(w, err)
		if crossOwner {
			s.auditChatCrossUser(r, "list", owner, statusForChatError(err))
		}
		return
	}
	if crossOwner {
		s.auditChatCrossUser(r, "list", owner, http.StatusOK)
	}
	writeJSON(w, http.StatusOK, p)
}
func (s *Server) handleChatQuestion(w http.ResponseWriter, r *http.Request) {
	if s.chatUnavailable(w) {
		return
	}
	id, err := chatID(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid question id"})
		return
	}
	q, err := s.chat.Get(r.Context(), id)
	if err != nil {
		chatError(w, err)
		return
	}
	if !s.chatCanAccessQuestion(r, q) {
		chatNotFound(w)
		return
	}
	if q.Owner != identityFromContext(r.Context()).Subject {
		s.auditChatCrossUser(r, "read", q.Owner, http.StatusOK)
	}
	writeJSON(w, http.StatusOK, q)
}
func (s *Server) handleChatAnswer(w http.ResponseWriter, r *http.Request) {
	if s.chatUnavailable(w) {
		return
	}
	id, err := chatID(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid question id"})
		return
	}
	q, err := s.chat.Get(r.Context(), id)
	if errors.Is(err, chatapi.ErrNotFound) {
		chatNotFound(w)
		return
	}
	if err != nil {
		chatError(w, err)
		return
	}
	if !s.chatCanAccessQuestion(r, q) {
		chatNotFound(w)
		return
	}
	var in struct {
		Text string `json:"text"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, chatapi.MaxTextBytes+1024)).Decode(&in) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid answer"})
		return
	}
	q, err = s.chat.AnswerQuestion(r.Context(), id, chatapi.Answer{Text: in.Text, By: identityFromContext(r.Context()).Subject, Channel: chatapi.ChannelWeb})
	if err != nil {
		chatError(w, err)
		if q.Owner != identityFromContext(r.Context()).Subject {
			s.auditChatCrossUser(r, "answer", q.Owner, statusForChatError(err))
		}
		return
	}
	if q.Owner != identityFromContext(r.Context()).Subject {
		s.auditChatCrossUser(r, "answer", q.Owner, http.StatusOK)
	}
	writeJSON(w, http.StatusOK, q)
}
func (s *Server) handleChatClose(w http.ResponseWriter, r *http.Request) {
	if s.chatUnavailable(w) {
		return
	}
	id, err := chatID(r)
	if err != nil {
		chatError(w, chatapi.ErrNotFound)
		return
	}
	q, err := s.chat.Get(r.Context(), id)
	if errors.Is(err, chatapi.ErrNotFound) {
		chatNotFound(w)
		return
	}
	if err != nil {
		chatError(w, err)
		return
	}
	if !s.chatCanAccessQuestion(r, q) {
		chatNotFound(w)
		return
	}
	q, err = s.chat.Close(r.Context(), id)
	if err != nil {
		chatError(w, err)
		if q.Owner != identityFromContext(r.Context()).Subject {
			s.auditChatCrossUser(r, "close", q.Owner, statusForChatError(err))
		}
		return
	}
	if q.Owner != identityFromContext(r.Context()).Subject {
		s.auditChatCrossUser(r, "close", q.Owner, http.StatusOK)
	}
	writeJSON(w, http.StatusOK, q)
}
func (s *Server) handleChatRedeliver(w http.ResponseWriter, r *http.Request) {
	if s.chatUnavailable(w) {
		return
	}
	id, err := chatID(r)
	if err != nil {
		chatError(w, chatapi.ErrNotFound)
		return
	}
	q, err := s.chat.Get(r.Context(), id)
	if errors.Is(err, chatapi.ErrNotFound) {
		chatNotFound(w)
		return
	}
	if err != nil {
		chatError(w, err)
		return
	}
	if !s.chatCanAccessQuestion(r, q) {
		chatNotFound(w)
		return
	}
	q, err = s.chat.Redeliver(r.Context(), id)
	if err != nil {
		chatError(w, err)
		if q.Owner != identityFromContext(r.Context()).Subject {
			s.auditChatCrossUser(r, "redeliver", q.Owner, statusForChatError(err))
		}
		return
	}
	if q.Owner != identityFromContext(r.Context()).Subject {
		s.auditChatCrossUser(r, "redeliver", q.Owner, http.StatusOK)
	}
	writeJSON(w, http.StatusOK, q)
}
func (s *Server) handleChatSettings(w http.ResponseWriter, r *http.Request) {
	if s.chatUnavailable(w) {
		return
	}
	if s.conversations == nil {
		chatError(w, chatapi.ErrUnavailable)
		return
	}
	if r.Method == http.MethodGet {
		history, err := s.chat.GetSettings(r.Context())
		if err != nil {
			chatError(w, err)
			return
		}
		conversations, err := s.conversations.GetConversationSettings(r.Context())
		if err != nil {
			writeConversationError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, chatSettingsResponse(history, conversations))
		return
	}
	var patch struct {
		HistoryDays           *int `json:"historyDays"`
		MaxRunsPerUser        *int `json:"maxRunsPerUser"`
		MaxRuns               *int `json:"maxRuns"`
		MessagesPerHour       *int `json:"messagesPerHour"`
		RunMinutes            *int `json:"runMinutes"`
		MessagesBetweenAgents *int `json:"messagesBetweenAgents"`
	}
	if err := decodeChatBody(w, r, 4096, &patch); err != nil {
		writeError(w, http.StatusBadRequest, chatapi.ErrInvalid)
		return
	}
	history, err := s.chat.GetSettings(r.Context())
	if err != nil {
		chatError(w, err)
		return
	}
	conversations, err := s.conversations.GetConversationSettings(r.Context())
	if err != nil {
		writeConversationError(w, err)
		return
	}
	if patch.HistoryDays != nil {
		history.HistoryDays = *patch.HistoryDays
	}
	if patch.MaxRunsPerUser != nil {
		conversations.MaxRunsPerUser = *patch.MaxRunsPerUser
	}
	if patch.MaxRuns != nil {
		conversations.MaxRuns = *patch.MaxRuns
	}
	if patch.MessagesPerHour != nil {
		conversations.MessagesPerHour = *patch.MessagesPerHour
	}
	if patch.RunMinutes != nil {
		conversations.RunMinutes = *patch.RunMinutes
	}
	if patch.MessagesBetweenAgents != nil {
		conversations.MessagesBetweenAgents = *patch.MessagesBetweenAgents
	}
	if conversations.MaxRunsPerUser < 1 || conversations.MaxRuns < 0 || conversations.MessagesPerHour < 1 || conversations.RunMinutes < 1 || conversations.RunMinutes > 1440 || (patch.MessagesBetweenAgents != nil && (conversations.MessagesBetweenAgents < 2 || conversations.MessagesBetweenAgents > 1000)) {
		writeError(w, http.StatusBadRequest, chatapi.ErrInvalid)
		return
	}
	if err := s.chat.PutSettings(r.Context(), history); err != nil {
		chatError(w, err)
		return
	}
	if err := s.conversations.PutConversationSettings(r.Context(), conversations); err != nil {
		writeConversationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, chatSettingsResponse(history, conversations))
	s.auditChatSettings(r, http.StatusOK)
}

func chatSettingsResponse(history chatapi.Settings, conversations chatapi.ConversationSettings) map[string]any {
	betweenLimit := conversations.MessagesBetweenAgents
	if betweenLimit == 0 {
		betweenLimit = chatapi.DefaultMessagesBetweenAgents
	}
	return map[string]any{"historyDays": history.HistoryDays, "maxRunsPerUser": conversations.MaxRunsPerUser, "maxRuns": conversations.MaxRuns, "messagesPerHour": conversations.MessagesPerHour, "runMinutes": conversations.RunMinutes, "messagesBetweenAgents": betweenLimit}
}

func (s *Server) auditChatSettings(r *http.Request, status int) {
	if s.auditLogger == nil {
		return
	}
	var rec AuditRecord
	rec.RequestID = requestIDFromContext(r.Context())
	rec.Action = "chat.settings"
	rec.Status = status
	rec.Actor.Subject = identityFromContext(r.Context()).Subject
	rec.Actor.Role = roleFromContext(r.Context())
	rec.Actor.Via = identityFromContext(r.Context()).Via
	rec.Target.Kind = "chat-settings"
	s.auditLogger.Log(rec)
}
func chatError(w http.ResponseWriter, err error) {
	status := statusForChatError(err)
	body := map[string]any{"error": "chat request failed"}
	switch {
	case errors.Is(err, chatapi.ErrNotFound):
		body["error"] = chatapi.ErrNotFound.Error()
	case errors.Is(err, chatapi.ErrInvalid):
		body["error"] = chatapi.ErrInvalid.Error()
	case errors.Is(err, chatapi.ErrAlreadyAnswered):
		body["error"] = chatapi.ErrAlreadyAnswered.Error()
		if q, ok := err.(interface{ Question() chatapi.Question }); ok {
			body["question"] = q.Question()
		}
	case errors.Is(err, chatapi.ErrClosed):
		body["error"] = chatapi.ErrClosed.Error()
	case errors.Is(err, chatapi.ErrTooManyOpen):
		body["error"] = chatapi.ErrTooManyOpen.Error()
	case errors.Is(err, chatapi.ErrTooManyPerHour):
		body["error"] = chatapi.ErrTooManyPerHour.Error()
	case errors.Is(err, chatapi.ErrUnavailable):
		body["error"] = chatapi.ErrUnavailable.Error()
		body["reason"] = chatapi.ErrUnavailable.Error()
	default:
		log.Printf("chat API operation failed: %T", err)
	}
	writeJSON(w, status, body)
}
func statusForChatError(err error) int {
	switch {
	case errors.Is(err, chatapi.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, chatapi.ErrInvalid):
		return http.StatusBadRequest
	case errors.Is(err, chatapi.ErrAlreadyAnswered), errors.Is(err, chatapi.ErrClosed):
		return http.StatusConflict
	case errors.Is(err, chatapi.ErrTooManyOpen), errors.Is(err, chatapi.ErrTooManyPerHour):
		return http.StatusTooManyRequests
	case errors.Is(err, chatapi.ErrUnavailable):
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}
func parseChatInt(r *http.Request, k string) (int, error) {
	v := r.URL.Query().Get(k)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 200 {
		return 0, chatapi.ErrInvalid
	}
	return n, nil
}
func parseChatInt64(r *http.Request, k string) (int64, error) {
	v := r.URL.Query().Get(k)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 1 {
		return 0, chatapi.ErrInvalid
	}
	return n, nil
}
func chatNotFound(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, map[string]string{"error": chatapi.ErrNotFound.Error()})
}
func (s *Server) chatCanAccessQuestion(r *http.Request, q chatapi.Question) bool {
	id := identityFromContext(r.Context())
	return q.Owner == id.Subject || (roleFromContext(r.Context()) == "admin" && r.URL.Query().Get("owner") == q.Owner)
}
func (s *Server) auditChatCrossUser(r *http.Request, action, owner string, status int) {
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
	rec.Target.Kind = "chat-question"
	rec.Target.Owner = owner
	rec.CrossUser = true
	s.auditLogger.Log(rec)
}
