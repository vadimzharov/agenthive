package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatchannel"
)

type testOffsetStore struct {
	mu     sync.Mutex
	offset int64
	bot    string
}

func (s *testOffsetStore) BotState(context.Context, string) (int64, string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.offset, s.bot, "bot", nil
}
func (s *testOffsetStore) SaveBotState(_ context.Context, _ string, o int64, b, _ string) error {
	s.mu.Lock()
	s.offset = o
	s.bot = b
	s.mu.Unlock()
	return nil
}

func (s *testOffsetStore) BindChannelMessage(context.Context, string, int64, string, string) error {
	return nil
}
func (s *testOffsetStore) QuestionForChannelMessage(context.Context, string, string, string) (int64, error) {
	return 0, nil
}
func (s *testOffsetStore) MessageForQuestion(context.Context, string, int64, string) (string, error) {
	return "1", nil
}
func (s *testOffsetStore) SetTelegramStatus(context.Context, string, string, string) error {
	return nil
}
func (s *testOffsetStore) ActivateBot(context.Context, string, string, string, string) (int64, error) {
	return s.offset, nil
}

type eventSink struct{ ch chan chatchannel.Update }

func (s eventSink) Receive(_ context.Context, u chatchannel.Update) error { s.ch <- u; return nil }

func TestChannelPollsPrivateHumanMessagesAndDropsOtherUpdates(t *testing.T) {
	var polls int
	menuSet := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/setMyCommands") {
			var body struct {
				Commands []struct {
					Command string `json:"command"`
				} `json:"commands"`
				Scope struct {
					Type string `json:"type"`
				} `json:"scope"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Commands) != 3 || body.Commands[0].Command != "agents" || body.Commands[1].Command != "to" || body.Commands[2].Command != "stop" || body.Scope.Type != "all_private_chats" {
				t.Errorf("unexpected command menu: %+v err=%v", body, err)
			}
			menuSet = true
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
			return
		}
		if r.URL.Path == "/bot123456:abcdefghijklmnopqrstuvwxyzABCDE/getMe" {
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":42,"username":"bot"}}`))
			return
		}
		if r.URL.Path != "/bot123456:abcdefghijklmnopqrstuvwxyzABCDE/getUpdates" {
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		polls++
		if polls == 1 {
			_, _ = w.Write([]byte(`{"ok":true,"result":[{"update_id":10,"message":{"message_id":5,"text":"hello","from":{"id":9,"first_name":"Ada","is_bot":false},"chat":{"id":9,"type":"private"}}},{"update_id":11,"message":{"message_id":6,"text":"group","from":{"id":9,"is_bot":false},"chat":{"id":7,"type":"group"}}},{"update_id":12,"edited_message":{"message_id":7,"text":"edit","from":{"id":9,"is_bot":false},"chat":{"id":9,"type":"private"}}},{"update_id":13,"message":{"message_id":8,"text":"bot","from":{"id":8,"is_bot":true},"chat":{"id":8,"type":"private"}}},{"update_id":14,"callback_query":{"id":"cb-human","data":"42","from":{"id":9,"first_name":"Ada","is_bot":false},"message":{"message_id":9,"text":"bot's question text","from":{"id":42,"is_bot":true},"chat":{"id":9,"type":"private"}}}},{"update_id":15,"callback_query":{"id":"cb-bot","data":"42","from":{"id":42,"is_bot":true},"message":{"message_id":9,"text":"bot's question text","from":{"id":42,"is_bot":true},"chat":{"id":9,"type":"private"}}}},{"update_id":16,"message":{"message_id":10,"photo":[{}],"from":{"id":9,"is_bot":false},"chat":{"id":9,"type":"private"}}}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":false,"error_code":409,"description":"conflict"}`))
	}))
	defer server.Close()
	api, err := NewAPI("123456:abcdefghijklmnopqrstuvwxyzABCDE", server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	sink := eventSink{ch: make(chan chatchannel.Update, 4)}
	c := NewChannel(api, &testOffsetStore{})
	ctx, cancel := context.WithCancel(context.Background())
	if err = c.Start(ctx, sink); err != nil {
		t.Fatal(err)
	}
	for want := int64(11); want <= 17; want++ {
		select {
		case got := <-sink.ch:
			if got.Offset != want {
				t.Fatalf("offset=%d want=%d", got.Offset, want)
			}
			if want == 11 && (got.ExternalUserID != "9" || got.Text != "hello") {
				t.Fatalf("message=%+v", got)
			}
			if want > 11 && want != 15 && want != 17 && got.ExternalUserID != "" {
				t.Fatalf("non-private or automated update escaped filter: %+v", got)
			}
			if want == 15 && (got.ExternalUserID != "9" || got.CallbackData != "42" || got.CallbackQueryID != "cb-human" || got.Text != "") {
				t.Fatalf("human callback was not kept separate from bot message: %+v", got)
			}
			if want == 17 && (got.ExternalUserID != "9" || !got.Unsupported) {
				t.Fatalf("unsupported private content was not marked: %+v", got)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing update offset %d", want)
		}
	}
	if !menuSet {
		t.Fatal("private command menu wasn't configured")
	}
	cancel()
	stopCtx, stopCancel := context.WithTimeout(context.Background(), time.Second)
	defer stopCancel()
	if err = c.Stop(stopCtx); err != nil {
		t.Fatal(err)
	}
}

func TestLongQuestionUsesUTF16LimitAndSendsFullTextFile(t *testing.T) {
	var messageText, documentName, documentText string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			var in struct {
				Text      string `json:"text"`
				ParseMode string `json:"parse_mode"`
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			messageText = in.Text
			if in.ParseMode != "" {
				t.Error("unexpected parse_mode")
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":99}}`))
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
		}
		file, header, err := r.FormFile("document")
		if err != nil {
			t.Error(err)
			return
		}
		defer file.Close()
		data, _ := io.ReadAll(file)
		documentName, documentText = header.Filename, string(data)
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":100}}`))
	}))
	defer server.Close()
	api, _ := NewAPI("123456:abcdefghijklmnopqrstuvwxyzABCDE", server.URL, server.Client())
	store := &testOffsetStore{}
	channel := NewChannel(api, store)
	full := strings.Repeat("🧪", 2100)
	account := chatchannel.Account{ExternalUserID: "7"}
	question := chatchannel.Question{ID: 42, AgentName: "Agent", Text: full}
	id, err := channel.SendQuestion(context.Background(), account, question)
	if err != nil {
		t.Fatal(err)
	}
	if err = channel.SendQuestionFile(context.Background(), account, question); err != nil {
		t.Fatal(err)
	}
	if id != "99" || utf16Units(messageText) > 4096 || !strings.Contains(messageText, "Reply to this message") {
		t.Fatalf("id=%s text units=%d", id, utf16Units(messageText))
	}
	if documentName != "question-42.txt" || documentText != full {
		t.Fatalf("document=%q text length=%d", documentName, len(documentText))
	}
}

func TestUpdateQuestionKeepsQuestionAndWinningAnswer(t *testing.T) {
	var edited string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Text string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		edited = in.Text
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer server.Close()
	api, _ := NewAPI("123456:abcdefghijklmnopqrstuvwxyzABCDE", server.URL, server.Client())
	store := &testOffsetStore{}
	channel := NewChannel(api, store)
	if err := channel.UpdateQuestion(context.Background(), chatchannel.Account{ExternalUserID: "tg"}, chatchannel.Question{ID: 5, AgentName: "Build agent", Text: "Which queue?", AnswerText: "Use the work queue.", AnsweredBy: "local:alice", AnswerChannel: "web"}, chatchannel.QuestionAnswered); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Which queue?", "Answered by alice in AgentHive: Use the work queue."} {
		if !strings.Contains(edited, want) {
			t.Fatalf("edited message missing %q: %s", want, edited)
		}
	}
}

func TestAcknowledgeCallbackTruncatesTelegramText(t *testing.T) {
	var text string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ID   string `json:"callback_query_id"`
			Text string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.ID != "cb" {
			t.Errorf("callback id=%q", in.ID)
		}
		text = in.Text
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer server.Close()
	api, _ := NewAPI("123456:abcdefghijklmnopqrstuvwxyzABCDE", server.URL, server.Client())
	channel := NewChannel(api, &testOffsetStore{})
	if err := channel.AcknowledgeCallback(context.Background(), "cb", strings.Repeat("🧪", 300)); err != nil {
		t.Fatal(err)
	}
	if utf16Units(text) > 200 {
		t.Fatalf("callback acknowledgment has %d UTF-16 units", utf16Units(text))
	}
}

type failingSink struct{}

func (failingSink) Receive(context.Context, chatchannel.Update) error {
	return errors.New("disk unavailable")
}

func TestStartRetriesGetMeAndKeeps409Status(t *testing.T) {
	getMe := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/setMyCommands") {
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/getMe") {
			getMe++
			if getMe == 1 {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"ok":false,"error_code":401,"description":"bad token"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":42,"username":"owner_bot"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":false,"error_code":409,"description":"conflict"}`))
	}))
	defer server.Close()
	api, _ := NewAPI("123456:abcdefghijklmnopqrstuvwxyzABCDE", server.URL, server.Client())
	channel := NewChannel(api, &testOffsetStore{})
	ctx, cancel := context.WithCancel(context.Background())
	if err := channel.Start(ctx, eventSink{ch: make(chan chatchannel.Update, 1)}); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(4 * time.Second)
	for {
		_, username, detail := channel.Status()
		if username == "owner_bot" && strings.Contains(detail, "Another program reads this bot") {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("start did not retry or 409 status missing: username=%q error=%q getMe=%d", username, detail, getMe)
		case <-time.After(20 * time.Millisecond):
		}
	}
	cancel()
	stopCtx, stopCancel := context.WithTimeout(context.Background(), time.Second)
	defer stopCancel()
	if err := channel.Stop(stopCtx); err != nil {
		t.Fatal(err)
	}
	if getMe < 2 {
		t.Fatalf("getMe attempts=%d", getMe)
	}
}

func TestReceiveFailurePausesBeforeRetryingSameUpdate(t *testing.T) {
	polls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/setMyCommands") {
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/getMe") {
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":42,"username":"bot"}}`))
			return
		}
		polls++
		_, _ = w.Write([]byte(`{"ok":true,"result":[{"update_id":1,"message":{"message_id":5,"text":"answer","from":{"id":9,"is_bot":false},"chat":{"id":9,"type":"private"}}}]}`))
	}))
	defer server.Close()
	api, _ := NewAPI("123456:abcdefghijklmnopqrstuvwxyzABCDE", server.URL, server.Client())
	channel := NewChannel(api, &testOffsetStore{})
	ctx, cancel := context.WithCancel(context.Background())
	if err := channel.Start(ctx, failingSink{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	cancel()
	stopCtx, stopCancel := context.WithTimeout(context.Background(), time.Second)
	defer stopCancel()
	if err := channel.Stop(stopCtx); err != nil {
		t.Fatal(err)
	}
	if polls != 1 {
		t.Fatalf("same update was retried without a pause: polls=%d", polls)
	}
}
