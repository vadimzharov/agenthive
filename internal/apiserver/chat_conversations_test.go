package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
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
	stub := &conversationSettingsStub{conversationSettings: chatapi.ConversationSettings{MaxRunsPerUser: 7, MaxRuns: 0, MessagesPerHour: 40, RunMinutes: 30, MessagesBetweenAgents: 20}}
	s.SetChat(stub)
	r := httptest.NewRequest("PUT", "/api/settings/chat", strings.NewReader(`{"maxRuns":12,"messagesBetweenAgents":32}`))
	r = chatRequest("local:admin", "admin", r)
	w := httptest.NewRecorder()
	s.handleChatSettings(w, r)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if stub.putSettings.MaxRunsPerUser != 7 || stub.putSettings.MaxRuns != 12 || stub.putSettings.MessagesPerHour != 40 || stub.putSettings.RunMinutes != 30 || stub.putSettings.MessagesBetweenAgents != 32 {
		t.Fatalf("merged settings = %#v", stub.putSettings)
	}
}

// conversationFake is a chat service with one conversation of Bob's.
type conversationFake struct {
	chatStub
	chatapi.ConversationService
	conversation chatapi.Conversation
	run          chatapi.RunInfo
	runErr       error
	sendErr      error
	finishErr    error
	filter       chatapi.ThreadFilter
	sent         []chatapi.NewMessage
	calls        []string
	active       []chatapi.ActiveRun
	updates      []chatapi.RunUpdate
	finishes     []chatapi.RunResult
	directory    []chatapi.DirectoryAgent
	puts         int
}

func (s *conversationFake) Threads(_ context.Context, f chatapi.ThreadFilter) (chatapi.ThreadPage, error) {
	s.filter = f
	return chatapi.ThreadPage{}, nil
}
func (s *conversationFake) SendMessage(_ context.Context, m chatapi.NewMessage) (chatapi.Item, error) {
	if s.sendErr != nil {
		return chatapi.Item{}, s.sendErr
	}
	s.sent = append(s.sent, m)
	return chatapi.Item{ID: 9, ConversationID: 4, Kind: chatapi.ItemMessage, Text: m.Text}, nil
}
func (s *conversationFake) GetConversation(context.Context, int64, int64, int) (chatapi.ConversationDetail, error) {
	return chatapi.ConversationDetail{Conversation: s.conversation}, nil
}
func (s *conversationFake) GetItem(context.Context, int64) (chatapi.Item, chatapi.Conversation, error) {
	return chatapi.Item{ID: 9, ConversationID: 4, Kind: chatapi.ItemMessage}, s.conversation, nil
}
func (s *conversationFake) CancelMessage(context.Context, int64) (chatapi.Item, error) {
	s.calls = append(s.calls, "cancel")
	return chatapi.Item{ID: 9}, nil
}
func (s *conversationFake) Resend(context.Context, int64) (chatapi.Item, error) {
	s.calls = append(s.calls, "resend")
	return chatapi.Item{ID: 9}, nil
}
func (s *conversationFake) DeleteConversation(context.Context, int64) error {
	s.calls = append(s.calls, "delete")
	return nil
}
func (s *conversationFake) GetRun(context.Context, string) (chatapi.RunInfo, chatapi.Conversation, string, error) {
	return s.run, s.conversation, "stored output", s.runErr
}
func (s *conversationFake) UpdateRun(_ context.Context, _ string, u chatapi.RunUpdate) error {
	s.updates = append(s.updates, u)
	return nil
}
func (s *conversationFake) FinishRun(_ context.Context, _ string, r chatapi.RunResult) error {
	s.finishes = append(s.finishes, r)
	return s.finishErr
}
func (s *conversationFake) ActiveRuns(context.Context) ([]chatapi.ActiveRun, error) {
	return s.active, nil
}
func (s *conversationFake) PutDirectory(_ context.Context, agents []chatapi.DirectoryAgent) error {
	s.directory = agents
	s.puts++
	return nil
}

const chatTestAgent, chatTestRun = "abc123def456", "0123456789abcdef"

func addChatAgent(t *testing.T, s *testServer, change func(*instances.StoredSpec)) {
	t.Helper()
	spec := instances.StoredSpec{Name: "chat-agent", ID: chatTestAgent, Namespace: "hive-abc123def456", AgentType: instances.AgentCodex, Owner: "local:bob", Capabilities: map[string]json.RawMessage{"chat": json.RawMessage(`{}`)}}
	if change != nil {
		change(&spec)
	}
	if err := s.store.Reserve(context.Background(), spec, "create"); err != nil {
		t.Fatal(err)
	}
	if err := s.store.UpdateStatus(context.Background(), spec.ID, func(st *v1alpha1.AgentInstanceStatus) {
		st.Phase, st.WorkloadPhase = string(instances.PhaseRunning), string(instances.PhaseRunning)
	}); err != nil {
		t.Fatal(err)
	}
}

type chatRoute struct {
	name, method, id, body string
	handler                func(*Server) func(http.ResponseWriter, *http.Request)
	success                int
}

var chatWriteRoutes = []chatRoute{
	{"send", "POST", "4", `{"text":"private text"}`, func(s *Server) func(http.ResponseWriter, *http.Request) { return s.handleChatSendMessage }, 201},
	{"delete", "DELETE", "4", "", func(s *Server) func(http.ResponseWriter, *http.Request) { return s.handleChatDeleteConversation }, 204},
	{"cancel", "DELETE", "9", "", func(s *Server) func(http.ResponseWriter, *http.Request) { return s.handleChatCancelMessage }, 200},
	{"resend", "POST", "9", "", func(s *Server) func(http.ResponseWriter, *http.Request) { return s.handleChatResendMessage }, 202},
	{"stop", "POST", chatTestRun, "", func(s *Server) func(http.ResponseWriter, *http.Request) { return s.handleChatStopRun }, 202},
}

var chatReadRoutes = []chatRoute{
	{"conversation", "GET", "4", "", func(s *Server) func(http.ResponseWriter, *http.Request) { return s.handleChatGetConversation }, 200},
	{"output", "GET", chatTestRun, "", func(s *Server) func(http.ResponseWriter, *http.Request) { return s.handleChatRunOutput }, 200},
}

func (c chatRoute) call(s *testServer, subject, role string) *httptest.ResponseRecorder {
	r := chatRequest(subject, role, httptest.NewRequest(c.method, "/api/chat/x", strings.NewReader(c.body)))
	r.SetPathValue("id", c.id)
	w := httptest.NewRecorder()
	c.handler(s.Server)(w, r)
	return w
}

func newConversationFake(owner string) *conversationFake {
	return &conversationFake{conversation: chatapi.Conversation{ID: 4, AgentID: chatTestAgent, Owner: owner}, run: chatapi.RunInfo{ID: chatTestRun}}
}

func TestConversationAccess(t *testing.T) {
	for _, route := range append(append([]chatRoute{}, chatWriteRoutes...), chatReadRoutes...) {
		write := route.method != "GET"
		for _, tc := range []struct {
			owner, subject, role string
			want                 int
		}{
			{"local:bob", "local:bob", "user", route.success},
			// The role doesn't matter for one's own: without sign-in,
			// everybody is an admin.
			{"local:bob", "local:bob", "admin", route.success},
			{"none:", "none:", "admin", route.success},
			{"local:bob", "local:alice", "user", 404},
			{"local:bob", "local:root", "admin", map[bool]int{true: 404, false: 200}[write]},
		} {
			t.Run(route.name+" by "+tc.role+" "+tc.subject, func(t *testing.T) {
				s := newTestServer(t)
				var audit strings.Builder
				s.auditLogger = NewAuditLogger(&audit)
				addChatAgent(t, s, func(spec *instances.StoredSpec) { spec.Owner = tc.owner })
				fake := newConversationFake(tc.owner)
				s.SetChat(fake)
				w := route.call(s, tc.subject, tc.role)
				if w.Code != tc.want {
					t.Fatalf("status = %d, want %d: %s", w.Code, tc.want, w.Body)
				}
				if tc.want == 404 && len(fake.sent)+len(fake.calls)+len(fake.updates) != 0 {
					t.Fatal("somebody else changed the conversation")
				}
				log := audit.String()
				if strings.Contains(log, "private text") {
					t.Fatal("the audit has the message")
				}
				if own := tc.owner == tc.subject; tc.want < 300 && write && !strings.Contains(log, `"chat-conversation"`) || own && !write && log != "" || !own && tc.want == 200 && !strings.Contains(log, `"crossUser":true`) {
					t.Fatalf("audit = %s", log)
				}
			})
		}
	}
}

func TestStartConversationChecksTheAgent(t *testing.T) {
	start := func(s *testServer, subject, role, agent string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.handleChatCreateConversation(w, chatRequest(subject, role, httptest.NewRequest("POST", "/api/chat/conversations", strings.NewReader(`{"agentId":"`+agent+`","text":"private text"}`))))
		return w
	}
	for _, tc := range []struct {
		name, subject, role, agent string
		change                     func(*instances.StoredSpec)
		want                       int
	}{
		{"own", "local:bob", "user", chatTestAgent, nil, 201},
		{"own as admin", "local:bob", "admin", chatTestAgent, nil, 201},
		{"without sign-in", "none:", "admin", chatTestAgent, func(s *instances.StoredSpec) { s.Owner = "none:" }, 201},
		{"another user's", "local:alice", "user", chatTestAgent, nil, 400},
		{"another user's as admin", "local:root", "admin", chatTestAgent, nil, 400},
		{"unknown", "local:bob", "user", "zzz123def456", nil, 400},
		{"missing", "local:bob", "user", "", nil, 400},
		{"no Chat", "local:bob", "user", chatTestAgent, func(s *instances.StoredSpec) { s.Capabilities = nil }, 400},
		{"task agent", "local:bob", "user", chatTestAgent, func(s *instances.StoredSpec) { s.Mode = "task" }, 400},
		{"stopped", "local:bob", "user", chatTestAgent, func(s *instances.StoredSpec) { s.Stopped = true }, 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t)
			addChatAgent(t, s, tc.change)
			fake := newConversationFake(tc.subject)
			s.SetChat(fake)
			w := start(s, tc.subject, tc.role, tc.agent)
			if w.Code != tc.want || (len(fake.sent) == 1) != (tc.want == 201) {
				t.Fatalf("status = %d, want %d, sent %d: %s", w.Code, tc.want, len(fake.sent), w.Body)
			}
			if tc.want == 201 {
				var got newConversationResponse
				if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Conversation.ID != 4 || got.Message.ID != 9 || fake.sent[0].Owner != tc.subject || fake.sent[0].AgentName != "chat-agent" || fake.sent[0].Channel != chatapi.ChannelWeb {
					t.Fatalf("answer = %s, sent = %+v", w.Body, fake.sent[0])
				}
			} else if strings.Contains(w.Body.String(), "private text") {
				t.Fatal("the error repeats the message")
			}
		})
	}
	for err, want := range map[error]int{chatapi.ErrTooManyWaiting: 429, chatapi.ErrTooManyMessages: 429, chatapi.ErrInvalid: 400, chatapi.ErrUnavailable: 503} {
		s := newTestServer(t)
		addChatAgent(t, s, nil)
		fake := newConversationFake("local:bob")
		fake.sendErr = err
		s.SetChat(fake)
		if w := start(s, "local:bob", "user", chatTestAgent); w.Code != want {
			t.Errorf("%v: status = %d, want %d", err, w.Code, want)
		}
	}
}

func TestChatThreadsOwnerFilterIsForAdmins(t *testing.T) {
	for role, want := range map[string]string{"admin": "local:bob", "user": "local:eve"} {
		s := newTestServer(t)
		var audit strings.Builder
		s.auditLogger = NewAuditLogger(&audit)
		fake := &conversationFake{}
		s.SetChat(fake)
		w := httptest.NewRecorder()
		s.handleChatThreads(w, chatRequest("local:eve", role, httptest.NewRequest("GET", "/api/chat/threads?owner=local:bob&agent=agent-a&team=team-a&before=cursor-a&limit=4", nil)))
		if w.Code != 200 || fake.filter != (chatapi.ThreadFilter{Owner: want, AgentID: "agent-a", TeamID: "team-a", Before: "cursor-a", Limit: 4}) {
			t.Fatalf("%s: status=%d filter=%+v", role, w.Code, fake.filter)
		}
		if strings.Contains(audit.String(), `"crossUser":true`) != (role == "admin") {
			t.Fatalf("%s: audit = %s", role, audit.String())
		}
	}
}

func TestStopRunBeforeItReachedTheAgent(t *testing.T) {
	s := newTestServer(t)
	addChatAgent(t, s, nil)
	fake := newConversationFake("local:bob")
	s.SetChat(fake)
	stop := chatWriteRoutes[4]
	if w := stop.call(s, "local:bob", "user"); w.Code != 202 || len(fake.updates) != 1 || fake.updates[0].State != chatapi.RunRejected || fake.updates[0].Detail == "" {
		t.Fatalf("status = %d, updates = %+v", w.Code, fake.updates)
	}
	ended := time.Now()
	fake.run.EndedAt = &ended
	if w := stop.call(s, "local:bob", "user"); w.Code != 409 || len(fake.updates) != 1 {
		t.Fatalf("ended run: status = %d, updates = %+v", w.Code, fake.updates)
	}
}

func TestChatRunOutputSources(t *testing.T) {
	s := newTestServer(t)
	addChatAgent(t, s, nil)
	fake := newConversationFake("local:bob")
	s.SetChat(fake)
	output := func(want string) {
		t.Helper()
		w := chatReadRoutes[1].call(s, "local:bob", "user")
		var got chatRunOutputResponse
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 || got.Output != want || got.Running {
			t.Fatalf("status = %d, output = %s, want %q", w.Code, w.Body, want)
		}
	}
	output("")
	if err := s.store.SaveChatRunResult(context.Background(), chatTestAgent, chatTestRun, chatapi.RunResult{Output: "kept output"}); err != nil {
		t.Fatal(err)
	}
	output("kept output")
	ended := time.Now()
	fake.run.EndedAt = &ended
	output("stored output")
}
