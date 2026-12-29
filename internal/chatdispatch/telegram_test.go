package chatdispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	messages, err = store.DueChannelMessages(ctx, time.Now().Add(time.Second), 10)
	if err != nil || len(messages) != 0 {
		t.Fatalf("blocked messages=%+v err=%v", messages, err)
	}
	if err = store.SetLinkBlocked(ctx, "telegram", "tg", false); err != nil {
		t.Fatal(err)
	}
	messages, err = store.DueChannelMessages(ctx, time.Now().Add(time.Second), 10)
	if err != nil || len(messages) != 1 {
		t.Fatalf("returned messages=%+v err=%v", messages, err)
	}
}
