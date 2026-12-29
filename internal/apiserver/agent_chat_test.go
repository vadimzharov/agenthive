package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/instances"
)

type askChatService struct {
	chatapi.Service
	got chatapi.NewQuestion
	q   chatapi.Question
}

func (f *askChatService) Ask(_ context.Context, q chatapi.NewQuestion) (chatapi.Question, error) {
	f.got = q
	return f.q, nil
}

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

func TestAgentTakeRefusesQuestionOwnedByAnotherAgent(t *testing.T) {
	service := &takeChatService{err: chatapi.ErrNotFound}
	s := &Server{chatService: service}
	r := httptest.NewRequest(http.MethodPost, "/api/agent/questions/42/take", strings.NewReader(`{"waitSeconds":0,"park":false}`))
	r.SetPathValue("id", "42")
	r = r.WithContext(withIdentity(r.Context(), Identity{Via: "api-key", APIKeyScope: "instance", Instance: "other-agent"}, "user"))
	w := httptest.NewRecorder()
	s.handleAgentTakeQuestion(w, r)
	if w.Code != http.StatusNotFound || service.got.AgentID != "other-agent" {
		t.Fatalf("status=%d called with agent=%q body=%s", w.Code, service.got.AgentID, w.Body.String())
	}
}

func TestAgentQuestionUsesStoredAgentIdentity(t *testing.T) {
	k8s, dyn, _ := newAPIKeyE2EClients(t)
	store := instances.NewStore(k8s, dyn, apiKeyE2ENamespace)
	p := instances.NewProvisioner(k8s, dyn, nil, nil, store, nil, nil, nil, instances.ProvisionerConfig{}, nil)
	spec := instances.StoredSpec{Name: "worker", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Owner: "local:alice", Mode: "persistent", Capabilities: map[string]json.RawMessage{"chat": json.RawMessage(`{}`)}}
	if err := store.Reserve(context.Background(), spec, "test"); err != nil {
		t.Fatal(err)
	}
	service := &askChatService{q: chatapi.Question{ID: 42, AgentID: spec.ID}}
	s := &Server{provisioner: p, chatService: service}
	body := `{"kind":"question","text":"Should I ship this?","sessionId":"session-1"}`
	r := httptest.NewRequest(http.MethodPost, "/api/agent/questions", strings.NewReader(body))
	r = r.WithContext(withIdentity(r.Context(), Identity{Subject: spec.Owner, Via: "api-key", APIKeyScope: "instance", Instance: spec.ID}, "user"))
	w := httptest.NewRecorder()
	s.handleAgentQuestion(w, r)
	if w.Code != http.StatusCreated || service.got.AgentID != spec.ID || service.got.AgentName != spec.Name || service.got.Owner != spec.Owner || service.got.Origin.SessionID != "session-1" || service.got.Text != "Should I ship this?" {
		t.Fatalf("status=%d question=%+v body=%s", w.Code, service.got, w.Body.String())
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
