package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/chatapi"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

type chatStub struct {
	chatapi.Service
	question          chatapi.Question
	getErr, errorCall error
	gotFilter         chatapi.Filter
	listPage          chatapi.Page
	answerErr         error
}

type telegramStatusStub struct {
	chatStub
	username, state, detail, fingerprint string
}

func (c *telegramStatusStub) TelegramStatus(context.Context) (string, string, string, string, error) {
	return c.username, c.state, c.detail, c.fingerprint, nil
}

func (c *chatStub) Get(context.Context, int64) (chatapi.Question, error) { return c.question, c.getErr }
func (c *chatStub) List(_ context.Context, f chatapi.Filter) (chatapi.Page, error) {
	c.gotFilter = f
	return c.listPage, c.errorCall
}
func (c *chatStub) CountOpen(context.Context, string) (int, error) { return 0, c.errorCall }
func (c *chatStub) AnswerQuestion(context.Context, int64, chatapi.Answer) (chatapi.Question, error) {
	return c.question, c.answerErr
}
func (c *chatStub) Close(context.Context, int64) (chatapi.Question, error) {
	return c.question, c.answerErr
}
func (c *chatStub) Redeliver(context.Context, int64) (chatapi.Question, error) {
	return c.question, c.answerErr
}
func (c *chatStub) GetSettings(context.Context) (chatapi.Settings, error) {
	return chatapi.Settings{}, c.errorCall
}
func (c *chatStub) PutSettings(context.Context, chatapi.Settings) error { return c.errorCall }
func chatRequest(subject, role string, r *http.Request) *http.Request {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	for i, p := range parts {
		if p == "questions" && i+1 < len(parts) {
			r.SetPathValue("id", parts[i+1])
			break
		}
	}
	return r.WithContext(withIdentity(actor.WithRole(actor.With(r.Context(), subject), role), Identity{Subject: subject, Role: role, Via: "local"}, role))
}
func TestChatQuestionsFiltersAndValidation(t *testing.T) {
	s := newAuthTestServer()
	stub := &chatStub{}
	s.SetChat(stub)
	r := chatRequest("local:alice", "user", httptest.NewRequest("GET", "/api/chat/questions?status=open&agent=agent-a&before=12&limit=3", nil))
	w := httptest.NewRecorder()
	s.handleChatQuestions(w, r)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if stub.gotFilter.Status != chatapi.StatusOpen || stub.gotFilter.AgentID != "agent-a" || stub.gotFilter.Before != 12 || stub.gotFilter.Limit != 3 {
		t.Fatalf("filter=%+v", stub.gotFilter)
	}
	for _, query := range []string{"status=unknown", "before=bad", "limit=bad"} {
		w = httptest.NewRecorder()
		r = chatRequest("local:alice", "user", httptest.NewRequest("GET", "/api/chat/questions?"+query, nil))
		s.handleChatQuestions(w, r)
		if w.Code != 400 {
			t.Fatalf("%s status=%d", query, w.Code)
		}
	}
}
func TestChatServiceErrorsAndPrivateQuestionNotFoundMatch(t *testing.T) {
	s := newAuthTestServer()
	stub := &chatStub{question: chatapi.Question{ID: 2, Owner: "local:bob", Text: "private text"}}
	s.SetChat(stub)
	req := func(subject, role, url string) string {
		w := httptest.NewRecorder()
		r := chatRequest(subject, role, httptest.NewRequest("GET", url, nil))
		s.handleChatQuestion(w, r)
		if w.Code != 404 {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if a, b := req("local:alice", "user", "/api/chat/questions/1"), req("local:alice", "user", "/api/chat/questions/2"); a != b {
		t.Fatalf("404 differs for missing vs private: %q %q", a, b)
	}
	stub.errorCall = chatapi.ErrUnavailable
	w := httptest.NewRecorder()
	s.handleChatQuestions(w, chatRequest("local:alice", "user", httptest.NewRequest("GET", "/api/chat/questions", nil)))
	if w.Code != 503 || !strings.Contains(w.Body.String(), "reason") {
		t.Fatalf("unavailable response=%d %s", w.Code, w.Body.String())
	}
}
func TestChatAdminCrossUserAuditOmitsText(t *testing.T) {
	var audit bytes.Buffer
	s := newAuthTestServer()
	s.auditLogger = NewAuditLogger(&audit)
	stub := &chatStub{question: chatapi.Question{ID: 4, Owner: "local:bob", Text: "must not be logged"}}
	s.SetChat(stub)
	withoutOwner := chatRequest("local:admin", "admin", httptest.NewRequest("GET", "/api/chat/questions/4", nil))
	missing := httptest.NewRecorder()
	s.handleChatQuestion(missing, withoutOwner)
	if missing.Code != 404 {
		t.Fatalf("admin without owner status=%d", missing.Code)
	}
	r := chatRequest("local:admin", "admin", httptest.NewRequest("GET", "/api/chat/questions/4?owner=local:bob", nil))
	w := httptest.NewRecorder()
	s.handleChatQuestion(w, r)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(audit.String(), "\"crossUser\":true") || strings.Contains(audit.String(), "must not be logged") {
		t.Fatalf("audit=%s", audit.String())
	}
}
func TestChatErrorWireMapping(t *testing.T) {
	q := chatapi.Question{ID: 7, Answer: &chatapi.Answer{Text: "winner"}}
	wrapped := &chatErrorQuestion{q: q}
	for _, tc := range []struct {
		err      error
		status   int
		question bool
	}{{wrapped, 409, true}, {chatapi.ErrClosed, 409, false}, {chatapi.ErrTooManyOpen, 429, false}, {chatapi.ErrTooManyPerHour, 429, false}, {chatapi.ErrNotFound, 404, false}, {chatapi.ErrInvalid, 400, false}, {chatapi.ErrUnavailable, 503, false}} {
		w := httptest.NewRecorder()
		chatError(w, tc.err)
		if w.Code != tc.status {
			t.Fatalf("%v status=%d", tc.err, w.Code)
		}
		var body map[string]any
		if json.Unmarshal(w.Body.Bytes(), &body) != nil {
			t.Fatal("invalid JSON")
		}
		if _, ok := body["question"]; ok != tc.question {
			t.Fatalf("body=%v", body)
		}
	}
}

type chatErrorQuestion struct{ q chatapi.Question }

func (e *chatErrorQuestion) Error() string              { return chatapi.ErrAlreadyAnswered.Error() }
func (e *chatErrorQuestion) Unwrap() error              { return chatapi.ErrAlreadyAnswered }
func (e *chatErrorQuestion) Question() chatapi.Question { return e.q }

func TestChatAdminListOwnAndCrossOwnerAudit(t *testing.T) {
	var audit bytes.Buffer
	s := newAuthTestServer()
	s.auditLogger = NewAuditLogger(&audit)
	stub := &chatStub{}
	s.SetChat(stub)
	own := chatRequest("local:admin", "admin", httptest.NewRequest("GET", "/api/chat/questions", nil))
	w := httptest.NewRecorder()
	s.handleChatQuestions(w, own)
	if stub.gotFilter.Owner != "local:admin" {
		t.Fatalf("default owner=%q", stub.gotFilter.Owner)
	}
	if audit.Len() != 0 {
		t.Fatalf("own list audited: %s", audit.String())
	}
	cross := chatRequest("local:admin", "admin", httptest.NewRequest("GET", "/api/chat/questions?owner=local:bob", nil))
	w = httptest.NewRecorder()
	s.handleChatQuestions(w, cross)
	if stub.gotFilter.Owner != "local:bob" || !strings.Contains(audit.String(), "\"crossUser\":true") {
		t.Fatalf("filter=%+v audit=%s", stub.gotFilter, audit.String())
	}
	if strings.Contains(audit.String(), "question text") {
		t.Fatal("audit contained question text")
	}
}
func TestChatUnavailableReturns503OnEveryUserRoute(t *testing.T) {
	s := newAuthTestServer()
	s.SetChat(&chatStub{getErr: chatapi.ErrUnavailable, errorCall: chatapi.ErrUnavailable})
	status := httptest.NewRecorder()
	s.handleChatStatus(status, chatRequest("local:a", "user", httptest.NewRequest("GET", "/api/chat", nil)))
	if status.Code != 200 || !strings.Contains(status.Body.String(), "chat service is unavailable") {
		t.Fatalf("status endpoint=%d %s", status.Code, status.Body.String())
	}
	calls := []func(*httptest.ResponseRecorder){
		func(w *httptest.ResponseRecorder) {
			s.handleChatQuestions(w, chatRequest("local:a", "user", httptest.NewRequest("GET", "/api/chat/questions", nil)))
		},
		func(w *httptest.ResponseRecorder) {
			r := httptest.NewRequest("GET", "/api/chat/questions/5", nil)
			r.SetPathValue("id", "5")
			s.handleChatQuestion(w, chatRequest("local:a", "user", r))
		},
		func(w *httptest.ResponseRecorder) {
			r := httptest.NewRequest("DELETE", "/api/chat/questions/5", nil)
			r.SetPathValue("id", "5")
			s.handleChatClose(w, chatRequest("local:a", "user", r))
		},
		func(w *httptest.ResponseRecorder) {
			r := httptest.NewRequest("POST", "/api/chat/questions/5/answer", strings.NewReader(`{"text":"x"}`))
			r.SetPathValue("id", "5")
			s.handleChatAnswer(w, chatRequest("local:a", "user", r))
		},
		func(w *httptest.ResponseRecorder) {
			r := httptest.NewRequest("POST", "/api/chat/questions/5/redeliver", nil)
			r.SetPathValue("id", "5")
			s.handleChatRedeliver(w, chatRequest("local:a", "user", r))
		},
		func(w *httptest.ResponseRecorder) {
			s.handleChatSettings(w, chatRequest("local:admin", "admin", httptest.NewRequest("GET", "/api/settings/chat", nil)))
		},
		func(w *httptest.ResponseRecorder) {
			s.handleChatSettings(w, chatRequest("local:admin", "admin", httptest.NewRequest("PUT", "/api/settings/chat", strings.NewReader(`{"historyDays":90}`))))
		},
	}
	for i, call := range calls {
		w := httptest.NewRecorder()
		call(w)
		if w.Code != 503 {
			t.Errorf("route %d status=%d body=%s", i, w.Code, w.Body.String())
		}
	}
}
func TestChatRoutesDenyInstanceKeys(t *testing.T) {
	for _, pattern := range []string{"GET /api/chat", "GET /api/chat/questions", "GET /api/chat/questions/{id}", "POST /api/chat/questions/{id}/answer", "DELETE /api/chat/questions/{id}", "GET /api/chat/channels", "POST /api/chat/channels/telegram/link", "DELETE /api/chat/channels/telegram", "GET /api/settings/chat/telegram", "PUT /api/settings/chat/telegram", "DELETE /api/settings/chat/telegram",
		"GET /api/chat/threads", "POST /api/chat/conversations", "GET /api/chat/conversations/{id}", "DELETE /api/chat/conversations/{id}", "POST /api/chat/conversations/{id}/messages",
		"DELETE /api/chat/messages/{id}", "POST /api/chat/messages/{id}/resend", "GET /api/chat/runs/{id}/output", "POST /api/chat/runs/{id}/stop"} {
		if instanceAllowedPatterns[pattern] {
			t.Errorf("instance key allowed on %s", pattern)
		}
	}
	if readOnlyAllowedPatterns["POST /api/chat/questions/{id}/answer"] {
		t.Fatal("read-only key can answer")
	}
}

func TestChatAdminCrossUserMutationAuditUsesFinalStatus(t *testing.T) {
	var audit bytes.Buffer
	s := newAuthTestServer()
	s.auditLogger = NewAuditLogger(&audit)
	stub := &chatStub{question: chatapi.Question{ID: 5, Owner: "local:bob", Text: "secret question"}, answerErr: chatapi.ErrClosed}
	s.SetChat(stub)
	r := httptest.NewRequest("POST", "/api/chat/questions/5/answer?owner=local:bob", strings.NewReader(`{"text":"reply"}`))
	r.SetPathValue("id", "5")
	w := httptest.NewRecorder()
	s.handleChatAnswer(w, chatRequest("local:admin", "admin", r))
	if w.Code != 409 || !strings.Contains(audit.String(), "\"status\":409") || strings.Contains(audit.String(), "secret question") {
		t.Fatalf("status=%d audit=%s body=%s", w.Code, audit.String(), w.Body.String())
	}
}

func TestTelegramTokenSettingsAreWriteOnly(t *testing.T) {
	client := fake.NewSimpleClientset()
	s := newAuthTestServer()
	s.SetTelegramSecretClient(client, "agenthive")
	secret := "123456:abcdefghijklmnopqrstuvwxyzABCDE"
	put := httptest.NewRequest(http.MethodPut, "/api/settings/chat/telegram", strings.NewReader(`{"token":"`+secret+`"}`))
	w := httptest.NewRecorder()
	s.handleTelegramSettings(w, chatRequest("local:admin", "admin", put))
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), secret) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	stored, err := client.CoreV1().Secrets("agenthive").Get(context.Background(), telegramSecretName, metav1.GetOptions{})
	if err != nil || string(stored.Data["token"]) != secret {
		t.Fatalf("stored token missing: err=%v", err)
	}
	get := httptest.NewRequest(http.MethodGet, "/api/settings/chat/telegram", nil)
	w = httptest.NewRecorder()
	s.handleTelegramSettings(w, chatRequest("local:admin", "admin", get))
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), secret) || !strings.Contains(w.Body.String(), `"configured":true`) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	status := &telegramStatusStub{username: "old_bot", state: "connected", fingerprint: "different"}
	s.SetChat(status)
	w = httptest.NewRecorder()
	s.handleTelegramSettings(w, chatRequest("local:admin", "admin", get))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"state":"starting"`) || strings.Contains(w.Body.String(), "old_bot") || strings.Contains(w.Body.String(), "tokenFingerprint") {
		t.Fatalf("stale token status was exposed: status=%d body=%s", w.Code, w.Body.String())
	}
	status.fingerprint = telegramTokenFingerprint([]byte(secret))
	w = httptest.NewRecorder()
	s.handleTelegramSettings(w, chatRequest("local:admin", "admin", get))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"state":"connected"`) || !strings.Contains(w.Body.String(), `"botUsername":"old_bot"`) || strings.Contains(w.Body.String(), status.fingerprint) {
		t.Fatalf("matching token status was not shown safely: status=%d body=%s", w.Code, w.Body.String())
	}
	status.state = "off"
	w = httptest.NewRecorder()
	s.handleTelegramSettings(w, chatRequest("local:admin", "admin", get))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"state":"starting"`) {
		t.Fatalf("configured off service did not show starting: status=%d body=%s", w.Code, w.Body.String())
	}
	del := httptest.NewRequest(http.MethodDelete, "/api/settings/chat/telegram", nil)
	w = httptest.NewRecorder()
	s.handleTelegramSettings(w, chatRequest("local:admin", "admin", del))
	if w.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestChatChannelsRequireSignedInSubject(t *testing.T) {
	s := newAuthTestServer()
	s.SetChat(&chatStub{})
	r := httptest.NewRequest(http.MethodGet, "/api/chat/channels", nil)
	w := httptest.NewRecorder()
	s.handleChatChannels(w, chatRequest("", "user", r))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "signed-in user") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}
