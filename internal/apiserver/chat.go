package apiserver

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

func (s *Server) chatUnavailable(w http.ResponseWriter) bool {
	if s.chat == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"reason": "chat service is off or unavailable"})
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
	if id.Role == "admin" && r.URL.Query().Get("owner") != "" {
		owner = r.URL.Query().Get("owner")
	}
	p, err := s.chat.List(r.Context(), chatapi.Filter{Owner: owner, Before: queryInt64(r, "before"), Limit: queryInt(r, "limit")})
	if err != nil {
		chatError(w, err)
		return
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
	if !s.chatCanAccessQuestion(w, r, q, "read") {
		http.NotFound(w, r)
		return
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
	if err != nil || !s.chatCanAccessQuestion(w, r, q, "answer") {
		http.NotFound(w, r)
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
		return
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
	if err != nil || !s.chatCanAccessQuestion(w, r, q, "close") {
		http.NotFound(w, r)
		return
	}
	q, err = s.chat.Close(r.Context(), id)
	if err != nil {
		chatError(w, err)
		return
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
	if err != nil || !s.chatCanAccessQuestion(w, r, q, "redeliver") {
		http.NotFound(w, r)
		return
	}
	q, err = s.chat.Redeliver(r.Context(), id)
	if err != nil {
		chatError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, q)
}
func (s *Server) handleChatSettings(w http.ResponseWriter, r *http.Request) {
	if s.chatUnavailable(w) {
		return
	}
	if r.Method == http.MethodGet {
		x, err := s.chat.GetSettings(r.Context())
		if err != nil {
			chatError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, x)
		return
	}
	var x chatapi.Settings
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&x) != nil {
		chatError(w, chatapi.ErrInvalid)
		return
	}
	if err := s.chat.PutSettings(r.Context(), x); err != nil {
		chatError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, x)
}
func chatError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, chatapi.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, chatapi.ErrInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, chatapi.ErrUnavailable):
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
func queryInt(r *http.Request, k string) int { v, _ := strconv.Atoi(r.URL.Query().Get(k)); return v }
func queryInt64(r *http.Request, k string) int64 {
	v, _ := strconv.ParseInt(r.URL.Query().Get(k), 10, 64)
	return v
}

func (s *Server) chatCanAccessQuestion(w http.ResponseWriter, r *http.Request, q chatapi.Question, action string) bool {
	id := identityFromContext(r.Context())
	if q.Owner == id.Subject {
		return true
	}
	if roleFromContext(r.Context()) != "admin" || r.URL.Query().Get("owner") != q.Owner {
		return false
	}
	s.auditChatCrossUser(r, action, q.Owner, http.StatusOK)
	return true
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
