package apiserver

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/instances"
)

type conversationSettingsStub struct {
	chatStub
	chatapi.ConversationService
	conversationSettings chatapi.ConversationSettings
	putSettings          chatapi.ConversationSettings
}

func (s *conversationSettingsStub) GetConversationSettings(_ context.Context) (chatapi.ConversationSettings, error) {
	return s.conversationSettings, nil
}
func (s *conversationSettingsStub) PutConversationSettings(_ context.Context, settings chatapi.ConversationSettings) error {
	s.putSettings = settings
	return nil
}

func TestPutChatSettingsKeepsOmittedConversationLimits(t *testing.T) {
	s := newTestServer(t)
	stub := &conversationSettingsStub{conversationSettings: chatapi.ConversationSettings{MaxRunsPerUser: 7, MaxRuns: 0, MessagesPerHour: 40, RunMinutes: 30}}
	s.SetChat(stub)
	r := httptest.NewRequest("PUT", "/api/settings/chat", strings.NewReader(`{"maxRuns":12}`))
	r = chatRequest("local:admin", "admin", r)
	w := httptest.NewRecorder()
	s.handleChatSettings(w, r)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if stub.putSettings.MaxRunsPerUser != 7 || stub.putSettings.MaxRuns != 12 || stub.putSettings.MessagesPerHour != 40 || stub.putSettings.RunMinutes != 30 {
		t.Fatalf("merged settings = %#v", stub.putSettings)
	}
}

type conversationRouteStub struct {
	chatStub
	chatapi.ConversationService
	page   chatapi.ThreadPage
	filter chatapi.ThreadFilter
	detail chatapi.ConversationDetail
	item   chatapi.Item
	sent   chatapi.NewMessage
}

func (s *conversationRouteStub) Threads(_ context.Context, f chatapi.ThreadFilter) (chatapi.ThreadPage, error) {
	s.filter = f
	return s.page, nil
}
func (s *conversationRouteStub) SendMessage(_ context.Context, message chatapi.NewMessage) (chatapi.Item, error) {
	s.sent = message
	return s.item, nil
}
func (s *conversationRouteStub) GetConversation(_ context.Context, id, before int64, limit int) (chatapi.ConversationDetail, error) {
	return s.detail, nil
}

func TestChatThreadAdminOwnerFilterIsAudited(t *testing.T) {
	s := newTestServer(t)
	var audit strings.Builder
	s.auditLogger = NewAuditLogger(&audit)
	stub := &conversationRouteStub{}
	s.SetChat(stub)
	r := chatRequest("local:admin", "admin", httptest.NewRequest("GET", "/api/chat/threads?owner=local:bob&agent=agent-a&before=cursor-a&limit=4", nil))
	w := httptest.NewRecorder()
	s.handleChatThreads(w, r)
	if w.Code != 200 || stub.filter.Owner != "local:bob" || stub.filter.AgentID != "agent-a" || stub.filter.Before != "cursor-a" || stub.filter.Limit != 4 {
		t.Fatalf("status=%d filter=%#v body=%s", w.Code, stub.filter, w.Body.String())
	}
	if !strings.Contains(audit.String(), `"crossUser":true`) || strings.Contains(audit.String(), "cursor-a") {
		t.Fatalf("cross-user audit record is missing or contains request data: %s", audit.String())
	}
}

func TestChatConversationReadHidesOtherOwnerFromUser(t *testing.T) {
	s := newTestServer(t)
	stub := &conversationRouteStub{detail: chatapi.ConversationDetail{Conversation: chatapi.Conversation{ID: 4, AgentID: "agent-a", Owner: "local:bob"}}}
	s.SetChat(stub)
	r := chatRequest("local:alice", "user", httptest.NewRequest("GET", "/api/chat/conversations/4", nil))
	r.SetPathValue("id", "4")
	w := httptest.NewRecorder()
	s.handleChatGetConversation(w, r)
	if w.Code != 404 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestNewChatConversationRejectsStoppedAgent(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	spec := instances.StoredSpec{Name: "chat-agent", ID: "abc123def456", Namespace: "hive-abc123def456", AgentType: instances.AgentOpenCode, Owner: "local:alice", Stopped: true, Capabilities: map[string]json.RawMessage{"chat": json.RawMessage(`{}`)}}
	if err := s.store.Reserve(ctx, spec, "create"); err != nil {
		t.Fatal(err)
	}
	if err := s.store.UpdateStatus(ctx, spec.ID, func(st *v1alpha1.AgentInstanceStatus) {
		st.Phase = string(instances.PhaseStopped)
		st.WorkloadPhase = string(instances.PhaseStopped)
	}); err != nil {
		t.Fatal(err)
	}
	stub := &conversationRouteStub{}
	s.SetChat(stub)
	r := chatRequest("local:alice", "user", httptest.NewRequest("POST", "/api/chat/conversations", strings.NewReader(`{"agentId":"abc123def456","text":"private text"}`)))
	w := httptest.NewRecorder()
	s.handleChatCreateConversation(w, r)
	if w.Code != 409 || stub.sent.Text != "" || strings.Contains(w.Body.String(), "private text") {
		t.Fatalf("status=%d body=%s sent=%#v", w.Code, w.Body.String(), stub.sent)
	}
}

type chatRunLoopStub struct {
	chatStub
	chatapi.ConversationService
	runs      []chatapi.Run
	active    []chatapi.ActiveRun
	updates   []chatapi.RunUpdate
	finishes  []chatapi.RunResult
	directory []chatapi.DirectoryAgent
}

func (s *chatRunLoopStub) Runs(context.Context, time.Duration) ([]chatapi.Run, error) {
	return s.runs, nil
}
func (s *chatRunLoopStub) UpdateRun(_ context.Context, _ string, update chatapi.RunUpdate) error {
	s.updates = append(s.updates, update)
	return nil
}
func (s *chatRunLoopStub) ActiveRuns(context.Context) ([]chatapi.ActiveRun, error) {
	return s.active, nil
}
func (s *chatRunLoopStub) FinishRun(_ context.Context, _ string, result chatapi.RunResult) error {
	s.finishes = append(s.finishes, result)
	return nil
}
func (s *chatRunLoopStub) PutDirectory(_ context.Context, agents []chatapi.DirectoryAgent) error {
	s.directory = agents
	return nil
}

func TestChatRunDeliveryRejectsStoppedAgent(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	spec := instances.StoredSpec{Name: "chat-agent", ID: "abc123def456", Namespace: "hive-abc123def456", AgentType: instances.AgentOpenCode, Owner: "local:alice", Stopped: true, Capabilities: map[string]json.RawMessage{"chat": json.RawMessage(`{}`)}}
	if err := s.store.Reserve(ctx, spec, "create"); err != nil {
		t.Fatal(err)
	}
	if err := s.store.UpdateStatus(ctx, spec.ID, func(st *v1alpha1.AgentInstanceStatus) {
		st.Phase = string(instances.PhaseStopped)
		st.WorkloadPhase = string(instances.PhaseStopped)
	}); err != nil {
		t.Fatal(err)
	}
	stub := &chatRunLoopStub{runs: []chatapi.Run{{ID: "0123456789abcdef", AgentID: spec.ID, Owner: spec.Owner, FirstTriedAt: time.Now()}}}
	s.SetChat(stub)
	s.startChatRuns(ctx)
	if len(stub.updates) != 1 || stub.updates[0].State != chatapi.RunRejected || stub.updates[0].Detail != "The agent is stopped." {
		t.Fatalf("run updates = %#v", stub.updates)
	}
}

func TestChatRunRecoveryFailsOrphanAfterTwoMinutes(t *testing.T) {
	s := newTestServer(t)
	stub := &chatRunLoopStub{active: []chatapi.ActiveRun{{ID: "0123456789abcdef", AgentID: "abc123def456", AcceptedAt: time.Now().Add(-3 * time.Minute)}}}
	s.SetChat(stub)
	s.reconcileChatRuns(context.Background())
	if len(stub.finishes) != 1 || stub.finishes[0].Outcome != chatapi.RunFailed || stub.finishes[0].Reason != "The run was lost, probably because AgentHive was restored or restarted." {
		t.Fatalf("run finishes = %#v", stub.finishes)
	}
}
