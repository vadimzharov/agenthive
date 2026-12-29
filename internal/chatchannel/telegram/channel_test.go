package telegram

import (
	"context"
	"encoding/json"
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
func (s *testOffsetStore) SetTelegramStatus(context.Context, string, string) error { return nil }
func (s *testOffsetStore) ResetChannelAccounts(context.Context, string) error      { return nil }

type eventSink struct{ ch chan chatchannel.Update }

func (s eventSink) Receive(_ context.Context, u chatchannel.Update) error { s.ch <- u; return nil }

func TestChannelPollsPrivateHumanMessagesAndDropsOtherUpdates(t *testing.T) {
	var polls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			_, _ = w.Write([]byte(`{"ok":true,"result":[{"update_id":10,"message":{"message_id":5,"text":"hello","from":{"id":9,"first_name":"Ada","is_bot":false},"chat":{"id":9,"type":"private"}}},{"update_id":11,"message":{"message_id":6,"text":"group","from":{"id":9,"is_bot":false},"chat":{"id":7,"type":"group"}}},{"update_id":12,"edited_message":{"message_id":7,"text":"edit","from":{"id":9,"is_bot":false},"chat":{"id":9,"type":"private"}}},{"update_id":13,"message":{"message_id":8,"text":"bot","from":{"id":8,"is_bot":true},"chat":{"id":8,"type":"private"}}}]}`))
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
	for want := int64(11); want <= 14; want++ {
		select {
		case got := <-sink.ch:
			if got.Offset != want {
				t.Fatalf("offset=%d want=%d", got.Offset, want)
			}
			if want == 11 && (got.ExternalUserID != "9" || got.Text != "hello") {
				t.Fatalf("message=%+v", got)
			}
			if want > 11 && got.ExternalUserID != "" {
				t.Fatalf("non-private or automated update escaped filter: %+v", got)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing update offset %d", want)
		}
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
	id, err := channel.SendQuestion(context.Background(), chatchannel.Account{ExternalUserID: "7"}, chatchannel.Question{ID: 42, AgentName: "Agent", Text: full})
	if err != nil {
		t.Fatal(err)
	}
	if id != "99" || utf16Units(messageText) > 4096 || !strings.Contains(messageText, "Reply to this message") {
		t.Fatalf("id=%s text units=%d", id, utf16Units(messageText))
	}
	if documentName != "question-42.txt" || documentText != full {
		t.Fatalf("document=%q text length=%d", documentName, len(documentText))
	}
}
