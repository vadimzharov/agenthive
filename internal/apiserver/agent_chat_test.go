package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

type takeChatService struct {
	chatapi.Service
	gotID int64
	got   chatapi.Take
	q     chatapi.Question
	err   error
}

func (f *takeChatService) Take(_ context.Context, id int64, req chatapi.Take) (chatapi.Question, error) {
	f.gotID, f.got = id, req
	return f.q, f.err
}

func TestAgentTakeUsesKeyAgentAndService(t *testing.T) {
	service := &takeChatService{q: chatapi.Question{ID: 42, Status: chatapi.StatusAnswered}}
	s := &Server{chatService: service}
	r := httptest.NewRequest(http.MethodPost, "/api/agent/questions/42/take", strings.NewReader(`{"waitSeconds":25,"park":true}`))
	r.SetPathValue("id", "42")
	r = r.WithContext(withIdentity(r.Context(), Identity{Via: "api-key", APIKeyScope: "instance", Instance: "agent-123"}, "user"))
	w := httptest.NewRecorder()
	s.handleAgentTakeQuestion(w, r)
	if w.Code != http.StatusOK || service.gotID != 42 || service.got.AgentID != "agent-123" || service.got.WaitSeconds != 25 || !service.got.Park {
		t.Fatalf("status=%d called with id=%d take=%+v body=%s", w.Code, service.gotID, service.got, w.Body.String())
	}
}

func TestAgentQuestionUnavailableWhenChatIsOff(t *testing.T) {
	s := &Server{}
	r := httptest.NewRequest(http.MethodPost, "/api/agent/questions", strings.NewReader(`{}`))
	r = r.WithContext(withIdentity(r.Context(), Identity{Via: "api-key", APIKeyScope: "instance", Instance: "agent-123"}, "user"))
	w := httptest.NewRecorder()
	s.handleAgentQuestion(w, r)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusServiceUnavailable)
	}
}
