package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

type teamControlFake struct {
	chatapi.TeamService
	called string
	gotID  int64
}

func (f *teamControlFake) PauseConversation(_ context.Context, id int64) (chatapi.Conversation, error) {
	f.called, f.gotID = "pause", id
	return chatapi.Conversation{ID: id, Between: &chatapi.Between{Paused: true}}, nil
}
func (f *teamControlFake) ContinueConversation(_ context.Context, id int64) (chatapi.Conversation, error) {
	f.called, f.gotID = "continue", id
	return chatapi.Conversation{ID: id, Between: &chatapi.Between{}}, nil
}
func (f *teamControlFake) StopConversation(_ context.Context, id int64) ([]chatapi.ActiveRun, error) {
	f.called, f.gotID = "stop", id
	return nil, nil
}

func TestOwnerControlsOnlyBetweenAgentConversations(t *testing.T) {
	for _, action := range []struct {
		name string
		h    func(*Server) func(http.ResponseWriter, *http.Request)
	}{
		{"pause", func(s *Server) func(http.ResponseWriter, *http.Request) { return s.handleChatPauseConversation }},
		{"continue", func(s *Server) func(http.ResponseWriter, *http.Request) { return s.handleChatContinueConversation }},
		{"stop", func(s *Server) func(http.ResponseWriter, *http.Request) { return s.handleChatStopConversation }},
	} {
		team := &teamControlFake{}
		conversation := &conversationFake{conversation: chatapi.Conversation{ID: 44, AgentID: "agent", Owner: "local:alice", Between: &chatapi.Between{TeamID: "team"}}}
		s := newTestServer(t)
		s.SetChat(conversation)
		s.SetAgentTeams(nil, team)
		r := chatRequest("local:alice", "user", httptest.NewRequest(http.MethodPost, "/api/chat/conversations/44/"+action.name, nil))
		r.SetPathValue("id", "44")
		w := httptest.NewRecorder()
		action.h(s.Server)(w, r)
		if w.Code != http.StatusOK || team.called != action.name || team.gotID != 44 {
			t.Fatalf("%s status=%d called=%s id=%d body=%s", action.name, w.Code, team.called, team.gotID, w.Body.String())
		}
	}
}

func TestOwnerCannotWriteBetweenAgentConversation(t *testing.T) {
	conversation := &conversationFake{conversation: chatapi.Conversation{ID: 44, AgentID: "agent", Owner: "local:alice", Between: &chatapi.Between{TeamID: "team"}}}
	s := newTestServer(t)
	s.SetChat(conversation)
	r := chatRequest("local:alice", "user", httptest.NewRequest(http.MethodPost, "/api/chat/conversations/44/messages", strings.NewReader(`{"text":"write"}`)))
	r.SetPathValue("id", "44")
	w := httptest.NewRecorder()
	s.handleChatSendMessage(w, r)
	if w.Code != http.StatusConflict || len(conversation.sent) != 0 {
		t.Fatalf("status=%d sent=%v body=%s", w.Code, conversation.sent, w.Body.String())
	}
}
