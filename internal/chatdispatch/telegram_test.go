package chatdispatch

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/chatchannel"
	"github.com/vadimzharov/agenthive/internal/chatchannel/telegram"
	"github.com/vadimzharov/agenthive/internal/chatstore"
)

func TestTelegramReplyAnswersOnlyLinkedOwnersQuestion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":51}}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	api, _ := telegram.NewAPI("123456:abcdefghijklmnopqrstuvwxyzABCDE", server.URL, server.Client())
	store, err := chatstore.Open(filepath.Join(t.TempDir(), "chat.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Shutdown()
	ctx := context.Background()
	now := time.Now().UTC()
	q1, err := store.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "a1", AgentName: "Agent 1", Owner: "owner-1", Text: "question one"})
	if err != nil {
		t.Fatal(err)
	}
	q2, err := store.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "a2", AgentName: "Agent 2", Owner: "owner-2", Text: "question two"})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.PutLink(ctx, chatapi.ChannelLink{Channel: "telegram", ExternalUserID: "tg-1", Owner: "owner-1", DisplayName: "Ada", LinkedAt: now}); err != nil {
		t.Fatal(err)
	}
	channel := telegram.NewChannel(api, store)
	messageID, err := channel.SendQuestion(ctx, chatchannel.Account{ExternalUserID: "tg-1"}, chatchannel.Question{ID: q1.ID, AgentName: q1.AgentName, Text: q1.Text})
	if err != nil {
		t.Fatal(err)
	}
	dispatch := &Telegram{Store: store, Channel: channel}
	if err = dispatch.Receive(ctx, chatchannel.Update{ExternalUserID: "tg-1", DisplayName: "Ada", Text: "yes", ReplyToMessageID: messageID, Offset: 22, BotID: "42", BotUsername: "bot"}); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(ctx, q1.ID)
	if err != nil || got.Answer == nil || got.Answer.Text != "yes" || got.Answer.By != "owner-1" {
		t.Fatalf("q1=%+v err=%v", got, err)
	}
	got, err = store.Get(ctx, q2.ID)
	if err != nil || got.Answer != nil {
		t.Fatalf("other owner's question changed: %+v err=%v", got, err)
	}
	offset, bot, username, err := store.BotState(ctx, "telegram")
	if err != nil || offset != 22 || bot != "42" || username != "bot" {
		t.Fatalf("state=(%d,%q,%q) err=%v", offset, bot, username, err)
	}
}

func TestMultipleQuestionsKeepTypedAnswerUntilButtonSelection(t *testing.T) {
	var selected string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			var in struct {
				ReplyMarkup struct {
					InlineKeyboard [][]struct {
						CallbackData string `json:"callback_data"`
					} `json:"inline_keyboard"`
				} `json:"reply_markup"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			if len(in.ReplyMarkup.InlineKeyboard) > 1 {
				selected = in.ReplyMarkup.InlineKeyboard[0][0].CallbackData
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":52}}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/answerCallbackQuery") {
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	api, _ := telegram.NewAPI("123456:abcdefghijklmnopqrstuvwxyzABCDE", server.URL, server.Client())
	store, err := chatstore.Open(filepath.Join(t.TempDir(), "chat.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Shutdown()
	ctx := context.Background()
	now := time.Now().UTC()
	first, _ := store.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "a", AgentName: "A", Owner: "owner", Text: "first"})
	second, _ := store.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "b", AgentName: "B", Owner: "owner", Text: "second"})
	if err = store.PutLink(ctx, chatapi.ChannelLink{Channel: "telegram", ExternalUserID: "tg", Owner: "owner", DisplayName: "Owner", LinkedAt: now}); err != nil {
		t.Fatal(err)
	}
	channel := telegram.NewChannel(api, store)
	dispatch := &Telegram{Store: store, Channel: channel}
	if err = dispatch.Receive(ctx, chatchannel.Update{ExternalUserID: "tg", Text: "answer intended for B", Offset: 1}); err != nil {
		t.Fatal(err)
	}
	queued, err := store.DueChannelMessages(ctx, time.Now().Add(time.Second), 10)
	if err != nil || len(queued) != 1 || queued[0].Kind != "question_choices" {
		t.Fatalf("choice outbox=%+v err=%v", queued, err)
	}
	dispatch.deliver(ctx, queued[0])
	if selected == "" || selected != fmt.Sprint(second.ID) {
		t.Fatalf("selected question id=%q want=%d", selected, second.ID)
	}
	if err = dispatch.Receive(ctx, chatchannel.Update{ExternalUserID: "tg", CallbackData: selected, CallbackQueryID: "cb-1", Offset: 2}); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(ctx, second.ID)
	if err != nil || got.Answer == nil || got.Answer.Text != "answer intended for B" {
		t.Fatalf("second=%+v err=%v", got, err)
	}
	got, err = store.Get(ctx, first.ID)
	if err != nil || got.Answer != nil {
		t.Fatalf("first=%+v err=%v", got, err)
	}
}

func TestPendingTelegramAnswerSurvivesRestart(t *testing.T) {
	var selected string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			var in struct {
				ReplyMarkup struct {
					InlineKeyboard [][]struct {
						CallbackData string `json:"callback_data"`
					} `json:"inline_keyboard"`
				} `json:"reply_markup"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			if len(in.ReplyMarkup.InlineKeyboard) > 1 {
				selected = in.ReplyMarkup.InlineKeyboard[0][0].CallbackData
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":52}}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/answerCallbackQuery") {
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	api, _ := telegram.NewAPI("123456:abcdefghijklmnopqrstuvwxyzABCDE", server.URL, server.Client())
	path := filepath.Join(t.TempDir(), "restart.db")
	store, err := chatstore.Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Now().UTC()
	first, _ := store.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "a", AgentName: "A", Owner: "owner", Text: "first"})
	second, _ := store.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "b", AgentName: "B", Owner: "owner", Text: "second"})
	if err = store.PutLink(ctx, chatapi.ChannelLink{Channel: "telegram", ExternalUserID: "tg", Owner: "owner", DisplayName: "Owner", LinkedAt: now}); err != nil {
		t.Fatal(err)
	}
	channel := telegram.NewChannel(api, store)
	dispatch := &Telegram{Store: store, Channel: channel}
	if err = dispatch.Receive(ctx, chatchannel.Update{ExternalUserID: "tg", Text: "durable answer", Offset: 1}); err != nil {
		t.Fatal(err)
	}
	queued, err := store.DueChannelMessages(ctx, time.Now().Add(time.Second), 10)
	if err != nil || len(queued) != 1 || queued[0].Kind != "question_choices" {
		t.Fatalf("choice outbox=%+v err=%v", queued, err)
	}
	dispatch.deliver(ctx, queued[0])
	if selected != fmt.Sprint(second.ID) {
		t.Fatalf("selected question id=%q want=%d", selected, second.ID)
	}
	if err = store.Shutdown(); err != nil {
		t.Fatal(err)
	}
	store, err = chatstore.Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Shutdown()
	dispatch = &Telegram{Store: store, Channel: telegram.NewChannel(api, store)}
	if err = dispatch.Receive(ctx, chatchannel.Update{ExternalUserID: "tg", CallbackData: selected, CallbackQueryID: "cb-1", Offset: 2}); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(ctx, second.ID)
	if err != nil || got.Answer == nil || got.Answer.Text != "durable answer" {
		t.Fatalf("second=%+v err=%v", got, err)
	}
	got, err = store.Get(ctx, first.ID)
	if err != nil || got.Answer != nil {
		t.Fatalf("first=%+v err=%v", got, err)
	}
}

func TestTelegramCannotAnswerAnotherOwnersQuestionByReplyOrButton(t *testing.T) {
	store, err := chatstore.Open(filepath.Join(t.TempDir(), "owners.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Shutdown()
	ctx := context.Background()
	now := time.Now().UTC()
	first, _ := store.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "a", AgentName: "A", Owner: "owner-a", Text: "A question"})
	second, _ := store.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "b", AgentName: "B", Owner: "owner-b", Text: "B question"})
	if err = store.PutLink(ctx, chatapi.ChannelLink{Channel: "telegram", ExternalUserID: "tg-a", Owner: "owner-a", DisplayName: "A", LinkedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err = store.BindChannelMessage(ctx, "telegram", second.ID, "tg-a", "message-b"); err != nil {
		t.Fatal(err)
	}
	dispatch := &Telegram{Store: store}
	if err = dispatch.Receive(ctx, chatchannel.Update{ExternalUserID: "tg-a", Text: "reply answer", ReplyToMessageID: "message-b", Offset: 1}); err != nil {
		t.Fatal(err)
	}
	if err = store.SavePendingAnswer(ctx, "telegram", "tg-a", "button answer", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err = dispatch.Receive(ctx, chatchannel.Update{ExternalUserID: "tg-a", CallbackData: fmt.Sprint(second.ID), CallbackQueryID: "cb-owner", Offset: 2}); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(ctx, second.ID)
	if err != nil || got.Answer != nil {
		t.Fatalf("other owner's question changed: %+v err=%v", got, err)
	}
	if err = dispatch.Receive(ctx, chatchannel.Update{ExternalUserID: "tg-a", Text: "answer for question 2", Offset: 3}); err != nil {
		t.Fatal(err)
	}
	got, err = store.Get(ctx, first.ID)
	if err != nil || got.Answer == nil || got.Answer.Text != "answer for question 2" {
		t.Fatalf("own question=%+v err=%v", got, err)
	}
	got, err = store.Get(ctx, second.ID)
	if err != nil || got.Answer != nil {
		t.Fatalf("another owner's numbered text reached question: %+v err=%v", got, err)
	}
}

func TestPolledTelegramCallbackAnswersQuestionAndAcknowledgesQuery(t *testing.T) {
	var mu sync.Mutex
	polls := 0
	acknowledged := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":42,"username":"bot"}}`))
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			mu.Lock()
			polls++
			first := polls == 1
			mu.Unlock()
			if first {
				_, _ = w.Write([]byte(`{"ok":true,"result":[{"update_id":10,"callback_query":{"id":"cb-real","data":"1","from":{"id":9,"first_name":"Ada","is_bot":false},"message":{"message_id":51,"text":"Choose a question","from":{"id":42,"is_bot":true},"chat":{"id":9,"type":"private"}}}}]}`))
				return
			}
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":409,"description":"conflict"}`))
		case strings.HasSuffix(r.URL.Path, "/answerCallbackQuery"):
			var in struct {
				ID string `json:"callback_query_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			acknowledged <- in.ID
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":52}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	api, err := telegram.NewAPI("123456:abcdefghijklmnopqrstuvwxyzABCDE", server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	store, err := chatstore.Open(filepath.Join(t.TempDir(), "callback.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Shutdown()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	q, err := store.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "agent", AgentName: "Agent", Owner: "owner", Text: "Question?"})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.PutLink(ctx, chatapi.ChannelLink{Channel: "telegram", ExternalUserID: "9", Owner: "owner", DisplayName: "Ada", LinkedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err = store.SavePendingAnswer(ctx, chatapi.ChannelTelegram, "9", "answer from a button", time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	channel := telegram.NewChannel(api, store)
	dispatch := &Telegram{Store: store, Channel: channel}
	if err = channel.Start(ctx, dispatch); err != nil {
		t.Fatal(err)
	}
	go dispatch.RunOutbound(ctx)
	deadline := time.After(3 * time.Second)
	for {
		got, getErr := store.Get(ctx, q.ID)
		if getErr == nil && got.Answer != nil {
			if got.Answer.Text != "answer from a button" {
				t.Fatalf("answer=%+v", got.Answer)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatalf("polled callback did not answer the question: %+v err=%v", got, getErr)
		case <-time.After(10 * time.Millisecond):
		}
	}
	select {
	case id := <-acknowledged:
		if id != "cb-real" {
			t.Fatalf("acknowledged callback %q, want cb-real", id)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Telegram callback query was not acknowledged")
	}
	cancel()
	stopCtx, stopCancel := context.WithTimeout(context.Background(), time.Second)
	defer stopCancel()
	if err = channel.Stop(stopCtx); err != nil {
		t.Fatal(err)
	}
}

func TestForbiddenSendBlocksLinkUntilUserReturns(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":403,"description":"bot blocked"}`))
	}))
	defer server.Close()
	api, _ := telegram.NewAPI("123456:abcdefghijklmnopqrstuvwxyzABCDE", server.URL, server.Client())
	store, err := chatstore.Open(filepath.Join(t.TempDir(), "chat.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Shutdown()
	ctx := context.Background()
	if err = store.PutLink(ctx, chatapi.ChannelLink{Channel: "telegram", ExternalUserID: "tg", Owner: "owner", DisplayName: "Owner", LinkedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	_, err = store.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "agent", AgentName: "Agent", Owner: "owner", Text: "Need help"})
	if err != nil {
		t.Fatal(err)
	}
	messages, err := store.DueChannelMessages(ctx, time.Now().Add(time.Second), 10)
	if err != nil || len(messages) != 1 {
		t.Fatalf("messages=%+v err=%v", messages, err)
	}
	d := &Telegram{Store: store, Channel: telegram.NewChannel(api, store)}
	d.deliver(ctx, messages[0])
	link, err := store.Link(ctx, "telegram", "tg")
	if err != nil || !link.Blocked {
		t.Fatalf("link=%+v err=%v", link, err)
	}
	messages, err = store.DueChannelMessages(ctx, time.Now().Add(2*time.Minute), 10)
	if err != nil || len(messages) != 0 {
		t.Fatalf("blocked messages=%+v err=%v", messages, err)
	}
	if err = store.SetLinkBlocked(ctx, "telegram", "tg", false); err != nil {
		t.Fatal(err)
	}
	messages, err = store.DueChannelMessages(ctx, time.Now().Add(2*time.Minute), 10)
	if err != nil || len(messages) != 1 {
		t.Fatalf("returned messages=%+v err=%v", messages, err)
	}
}

func TestForbiddenDirectMessageIsDeleted(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":403,"description":"bot blocked"}`))
	}))
	defer server.Close()
	api, _ := telegram.NewAPI("123456:abcdefghijklmnopqrstuvwxyzABCDE", server.URL, server.Client())
	store, err := chatstore.Open(filepath.Join(t.TempDir(), "blocked.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Shutdown()
	ctx := context.Background()
	if err = store.QueueDirectChannelMessage(ctx, "tg-old", "direct_notice", "This account was unlinked.", time.Now()); err != nil {
		t.Fatal(err)
	}
	messages, err := store.DueChannelMessages(ctx, time.Now().Add(time.Second), 10)
	if err != nil || len(messages) != 1 {
		t.Fatalf("messages=%+v err=%v", messages, err)
	}
	(&Telegram{Store: store, Channel: telegram.NewChannel(api, store)}).deliver(ctx, messages[0])
	messages, err = store.DueChannelMessages(ctx, time.Now().Add(2*time.Minute), 10)
	if err != nil || len(messages) != 0 {
		t.Fatalf("forbidden direct message was retried: messages=%+v err=%v", messages, err)
	}
}

func TestClosedQuestionAndFileAreDroppedBeforeTelegramSend(t *testing.T) {
	sends := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/sendMessage") || strings.HasSuffix(r.URL.Path, "/sendDocument") {
			sends++
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":99}}`))
	}))
	defer server.Close()
	api, _ := telegram.NewAPI("123456:abcdefghijklmnopqrstuvwxyzABCDE", server.URL, server.Client())
	store, err := chatstore.Open(filepath.Join(t.TempDir(), "closed.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Shutdown()
	ctx := context.Background()
	now := time.Now().UTC()
	if err = store.PutLink(ctx, chatapi.ChannelLink{Channel: "telegram", ExternalUserID: "tg", Owner: "owner", DisplayName: "Owner", LinkedAt: now}); err != nil {
		t.Fatal(err)
	}
	q, err := store.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "agent", AgentName: "Agent", Owner: "owner", Text: "Old question"})
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"question", "question_file"} {
		if err = store.QueueChannelMessage(ctx, chatstore.OutboxMessage{Channel: "telegram", Owner: "owner", QuestionID: sql.NullInt64{Int64: q.ID, Valid: true}, Kind: kind, Payload: q.Text, NextTry: now}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = store.AnswerQuestion(ctx, q.ID, chatapi.Answer{Text: "already handled", By: "owner", Channel: chatapi.ChannelWeb}); err != nil {
		t.Fatal(err)
	}
	items, err := store.DueChannelMessages(ctx, now.Add(time.Second), 10)
	if err != nil {
		t.Fatal(err)
	}
	d := &Telegram{Store: store, Channel: telegram.NewChannel(api, store)}
	for _, item := range items {
		if item.Kind == "question" || item.Kind == "question_file" {
			d.deliver(ctx, item)
		}
	}
	if sends != 0 {
		t.Fatalf("closed question generated %d Telegram sends", sends)
	}
}

func TestTelegramOutboundDropsTerminalErrorsAndAgesOutRetries(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		kind       string
		status     int
		retryAfter int
		missingMap bool
		old        bool
		wantRetry  bool
	}{
		{name: "missing message edit", kind: "question_state", missingMap: true},
		{name: "bad request", kind: "question", status: http.StatusBadRequest},
		{name: "expired server error", kind: "question", status: http.StatusInternalServerError, old: true},
		{name: "429 keeps retrying", kind: "question", status: http.StatusTooManyRequests, retryAfter: 5, old: true, wantRetry: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.status == 0 {
					t.Errorf("unexpected Telegram request %s", r.URL.Path)
					http.NotFound(w, r)
					return
				}
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprintf(w, `{"ok":false,"error_code":%d,"description":"test error","parameters":{"retry_after":%d}}`, tc.status, tc.retryAfter)
			}))
			defer server.Close()
			api, err := telegram.NewAPI("123456:abcdefghijklmnopqrstuvwxyzABCDE", server.URL, server.Client())
			if err != nil {
				t.Fatal(err)
			}
			store, err := chatstore.Open(filepath.Join(t.TempDir(), "outbound.db"), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Shutdown()
			ctx := context.Background()
			q, err := store.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "agent", Owner: "owner", Text: "retry"})
			if err != nil {
				t.Fatal(err)
			}
			if err = store.PutLink(ctx, chatapi.ChannelLink{Channel: "telegram", ExternalUserID: "tg", Owner: "owner", DisplayName: "Owner", LinkedAt: now}); err != nil {
				t.Fatal(err)
			}
			createdAt := now
			if tc.old {
				createdAt = now.Add(-25 * time.Hour)
			}
			payload := `{"id":1,"agentName":"Agent","text":"retry"}`
			if tc.missingMap {
				payload = string(chatapi.StatusAnswered)
			}
			if err = store.QueueChannelMessage(ctx, chatstore.OutboxMessage{Channel: "telegram", Owner: "owner", QuestionID: sql.NullInt64{Int64: q.ID, Valid: true}, Kind: tc.kind, Payload: payload, NextTry: now, CreatedAt: createdAt}); err != nil {
				t.Fatal(err)
			}
			items, err := store.DueChannelMessages(ctx, now, 10)
			if err != nil || len(items) != 1 {
				t.Fatalf("due items=%+v err=%v", items, err)
			}
			d := &Telegram{Store: store, Channel: telegram.NewChannel(api, store), Now: func() time.Time { return now }}
			d.deliver(ctx, items[0])
			if tc.wantRetry {
				items, err = store.DueChannelMessages(ctx, now.Add(4*time.Second), 10)
				if err != nil || len(items) != 0 {
					t.Fatalf("429 retry was due too early: items=%+v err=%v", items, err)
				}
				items, err = store.DueChannelMessages(ctx, now.Add(5*time.Second), 10)
			} else {
				items, err = store.DueChannelMessages(ctx, now.Add(2*time.Hour), 10)
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantRetry && len(items) != 1 {
				t.Fatalf("429 retry was discarded: items=%+v", items)
			}
			if !tc.wantRetry && len(items) != 0 {
				t.Fatalf("terminal/expired message remained queued: %+v", items)
			}
		})
	}
}

func TestStartCommandIsNotAnAnswer(t *testing.T) {
	ctx := context.Background()
	store, err := chatstore.Open(filepath.Join(t.TempDir(), "chat.db"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Shutdown()
	if err = store.PutLink(ctx, chatstore.ChannelLink{Channel: chatapi.ChannelTelegram, ExternalUserID: "tg", Owner: "local:alice", DisplayName: "@alice", LinkedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	question, err := store.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "agent", AgentName: "dev", Owner: "local:alice", Text: "Which folder?"})
	if err != nil {
		t.Fatal(err)
	}
	dispatch := &Telegram{Store: store}
	for i, text := range []string{"/start", "/start K7QM2XWPAB", " /start "} {
		if err = dispatch.Receive(ctx, chatchannel.Update{ExternalUserID: "tg", Text: text, Offset: int64(i + 1)}); err != nil {
			t.Fatal(err)
		}
		if got, _ := store.Get(ctx, question.ID); got.Status != chatapi.StatusOpen {
			t.Fatalf("%q answered the question", text)
		}
	}
	if err = dispatch.Receive(ctx, chatchannel.Update{ExternalUserID: "tg", Text: "/workspace/data", Offset: 9}); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Get(ctx, question.ID); got.Answer == nil || got.Answer.Text != "/workspace/data" {
		t.Fatalf("a path did not answer the question: %+v", got.Answer)
	}
}

func TestConversationMessagesCanBeRepliedTo(t *testing.T) {
	var texts, files []string
	failFile := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/sendDocument") {
			if failFile {
				failFile = false
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"slow down","parameters":{"retry_after":7}}`))
				return
			}
			file, _, err := r.FormFile("document")
			if err != nil {
				t.Error(err)
				return
			}
			b, _ := io.ReadAll(file)
			files = append(files, string(b))
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":99}}`))
			return
		}
		var body struct {
			Text string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		texts = append(texts, body.Text)
		fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d}}`, 70+len(texts))
	}))
	defer server.Close()
	api, _ := telegram.NewAPI("123456:abcdefghijklmnopqrstuvwxyzABCDE", server.URL, server.Client())
	store, err := chatstore.Open(filepath.Join(t.TempDir(), "conversation.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Shutdown()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.PutLink(ctx, chatapi.ChannelLink{Channel: "telegram", ExternalUserID: "tg-1", Owner: "owner", DisplayName: "A", LinkedAt: time.Now().UTC()}))
	must(store.PutDirectory(ctx, []chatapi.DirectoryAgent{{ID: "agent", Name: "builder", Owner: "owner", State: chatapi.DirectoryRunning}}))
	dispatch := &Telegram{Store: store, Channel: telegram.NewChannel(api, store)}
	deliver := func(after time.Duration) {
		t.Helper()
		due, err := store.DueChannelMessages(ctx, time.Now().Add(after), 10)
		must(err)
		for _, m := range due {
			dispatch.deliver(ctx, m)
		}
	}
	must(dispatch.Receive(ctx, chatchannel.Update{ExternalUserID: "tg-1", Text: "/to builder first", Offset: 1}))
	deliver(time.Second)
	runs, err := store.Runs(ctx, 0)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
	long := strings.Repeat("ü😀", 2000)
	must(store.UpdateRun(ctx, runs[0].ID, chatapi.RunUpdate{State: chatapi.RunAccepted}))
	must(store.FinishRun(ctx, runs[0].ID, chatapi.RunResult{Outcome: chatapi.RunSucceeded, Handoff: long}))
	deliver(time.Second)
	if len(texts) != 2 || !strings.HasPrefix(texts[0], "Sent to builder.") || !strings.HasPrefix(texts[1], "builder:\nü😀") || !strings.HasSuffix(texts[1], "The full text is in the file.") || len(utf16.Encode([]rune(texts[1]))) > 4096 {
		t.Fatalf("sent %d messages", len(texts))
	}
	// Only the file is sent again.
	deliver(2 * time.Minute)
	if len(texts) != 2 || len(files) != 1 || files[0] != "builder:\n"+long {
		t.Fatalf("%d messages and %d files", len(texts), len(files))
	}
	for i, id := range []string{"71", "72"} {
		must(dispatch.Receive(ctx, chatchannel.Update{ExternalUserID: "tg-1", Text: "go on", ReplyToMessageID: id, Offset: int64(i + 2)}))
	}
	detail, err := store.GetConversation(ctx, runs[0].ConversationID, 0, 20)
	if err != nil || len(detail.Items) != 4 || detail.Items[3].Text != "go on" {
		t.Fatalf("items = %+v, %v", detail.Items, err)
	}
}
