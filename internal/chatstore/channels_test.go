package chatstore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

func TestMigrateSchemaThreeAddsChannelTables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE questions(id INTEGER PRIMARY KEY, kind TEXT NOT NULL, agent_id TEXT NOT NULL, agent_name TEXT NOT NULL, owner TEXT NOT NULL, origin TEXT NOT NULL, text TEXT NOT NULL, created_at INTEGER NOT NULL, status TEXT NOT NULL, answer TEXT, delivery TEXT NOT NULL, detail TEXT NOT NULL DEFAULT '', waiting_until INTEGER, parked INTEGER NOT NULL DEFAULT 0, lease_until INTEGER, due_at INTEGER); PRAGMA user_version=3`)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	var version int
	if err = s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != 5 {
		t.Fatalf("version=%d err=%v", version, err)
	}
	for _, table := range []string{"channel_links", "link_codes", "channel_messages", "channel_outbox", "channel_state", "pending_answers", "conversation_channel_messages"} {
		var name string
		if err = s.db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name); err != nil {
			t.Fatalf("table %s: %v", table, err)
		}
	}
}

func TestChannelLinksCodesAndOutboxPersist(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	linked := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	l := ChannelLink{Channel: "telegram", ExternalUserID: "tg-1", Owner: "owner-a", DisplayName: "A", LinkedAt: linked}
	if err := s.PutLink(ctx, l); err != nil {
		t.Fatal(err)
	}
	got, err := s.Link(ctx, "telegram", "tg-1")
	if err != nil || got.Owner != l.Owner || !got.LinkedAt.Equal(linked) {
		t.Fatalf("link=%+v err=%v", got, err)
	}
	if err = s.PutLinkCode(ctx, LinkCode{Channel: "telegram", Hash: "digest-only", Owner: "owner-a", Expires: linked.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	owner, err := s.ConsumeLinkCode(ctx, "telegram", "digest-only")
	if err != nil || owner != "owner-a" {
		t.Fatalf("owner=%q err=%v", owner, err)
	}
	if _, err = s.ConsumeLinkCode(ctx, "telegram", "digest-only"); err == nil {
		t.Fatal("used code was accepted")
	}
	if err = s.QueueChannelMessage(ctx, OutboxMessage{Channel: "telegram", Owner: "owner-a", Kind: "question", Payload: "payload", NextTry: linked}); err != nil {
		t.Fatal(err)
	}
	pending, err := s.DueChannelMessages(ctx, linked, 10)
	if err != nil || len(pending) != 1 || pending[0].Attempts != 0 {
		t.Fatalf("pending=%+v err=%v", pending, err)
	}
	if err = s.FinishChannelMessage(ctx, pending[0].ID, pending[0].Payload, nil); err != nil {
		t.Fatal(err)
	}
	pending, err = s.DueChannelMessages(ctx, linked, 10)
	if err != nil || len(pending) != 0 {
		t.Fatalf("pending after finish=%+v err=%v", pending, err)
	}
}

func TestTelegramUpdateConsumesCodeAndReplacesAccount(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	put := func(hash string) {
		t.Helper()
		if err := s.PutLinkCode(ctx, LinkCode{Channel: "telegram", Hash: hash, Owner: "owner-a", Expires: now.Add(time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	put("first")
	if err := s.ProcessTelegramUpdate(ctx, TelegramInbound{ExternalUserID: "tg-a", DisplayName: "Ada", CodeAttempt: true, CodeHash: "first", Offset: 1}); err != nil {
		t.Fatal(err)
	}
	put("replace")
	if err := s.ProcessTelegramUpdate(ctx, TelegramInbound{ExternalUserID: "tg-b", DisplayName: "Ada B", CodeAttempt: true, CodeHash: "replace", Offset: 2}); err != nil {
		t.Fatal(err)
	}
	links, err := s.Links(ctx, "owner-a")
	if err != nil || len(links) != 1 || links[0].ExternalUserID != "tg-b" {
		t.Fatalf("links=%+v err=%v", links, err)
	}
	if _, err = s.Link(ctx, "telegram", "tg-a"); err == nil {
		t.Fatal("replaced Telegram account remained linked")
	}
	if err = s.ProcessTelegramUpdate(ctx, TelegramInbound{ExternalUserID: "tg-c", DisplayName: "Ada C", CodeAttempt: true, CodeHash: "replace", Offset: 3}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Link(ctx, "telegram", "tg-c"); err == nil {
		t.Fatal("used code linked another account")
	}
}

func TestTelegramAgentsListsOnlyLinkedOwnersAgentsInNameOrder(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	if err := s.PutLink(ctx, ChannelLink{Channel: "telegram", ExternalUserID: "tg-list", Owner: "owner-a", DisplayName: "A", LinkedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutDirectory(ctx, []chatapi.DirectoryAgent{
		{ID: "z", Name: "Zulu", Owner: "owner-a", State: chatapi.DirectoryBusy},
		{ID: "a", Name: "Alpha", Owner: "owner-a", State: chatapi.DirectoryStarting},
		{ID: "other", Name: "Hidden", Owner: "owner-b", State: chatapi.DirectoryRunning},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SendMessage(ctx, chatapi.NewMessage{AgentID: "z", AgentName: "Zulu", Owner: "owner-a", Text: "waiting", By: "owner-a", Channel: chatapi.ChannelTelegram}); err != nil {
		t.Fatal(err)
	}
	if err := s.ProcessTelegramUpdate(ctx, TelegramInbound{ExternalUserID: "tg-list", Text: "/agents", Offset: 1}); err != nil {
		t.Fatal(err)
	}
	messages, err := s.DueChannelMessages(ctx, time.Now().Add(time.Second), 10)
	if err != nil || len(messages) != 1 {
		t.Fatalf("messages=%+v err=%v", messages, err)
	}
	want := "Alpha — starting\nZulu — busy, a message waits\n\nWrite to one with /to <name> <text>."
	if messages[0].Payload != want {
		t.Fatalf("payload=%q want=%q", messages[0].Payload, want)
	}
}

func TestTelegramToStartsOwnerConversationAndRejectsStoppedAgent(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	if err := s.PutLink(ctx, ChannelLink{Channel: "telegram", ExternalUserID: "tg-to", Owner: "owner-a", DisplayName: "A", LinkedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutDirectory(ctx, []chatapi.DirectoryAgent{
		{ID: "a", Name: "my agent", Owner: "owner-a", State: chatapi.DirectoryRunning},
		{ID: "b", Name: "my agent beta", Owner: "owner-a", State: chatapi.DirectoryBusy},
		{ID: "x", Name: "secret", Owner: "owner-b", State: chatapi.DirectoryRunning},
		{ID: "s", Name: "stopped one", Owner: "owner-a", State: chatapi.DirectoryStopped},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.ProcessTelegramUpdate(ctx, TelegramInbound{ExternalUserID: "tg-to", Text: "/to my agent beta\nPlease check", Offset: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.ProcessTelegramUpdate(ctx, TelegramInbound{ExternalUserID: "tg-to", Text: "/to my agent beta\nPlease check", Offset: 1}); err != nil {
		t.Fatal(err)
	}
	var agentID, body string
	if err := s.db.QueryRow(`SELECT c.agent_id,i.text FROM conversations c JOIN conversation_items i ON i.conversation_id=c.id`).Scan(&agentID, &body); err != nil || agentID != "b" || body != "Please check" {
		t.Fatalf("agent=%q body=%q err=%v", agentID, body, err)
	}
	if err := s.ProcessTelegramUpdate(ctx, TelegramInbound{ExternalUserID: "tg-to", Text: "/to \"stopped one\" no", Offset: 2}); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM conversations`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("conversations=%d err=%v", count, err)
	}
	messages, err := s.DueChannelMessages(ctx, time.Now().Add(time.Second), 10)
	if err != nil || len(messages) != 2 || !strings.Contains(messages[1].Payload, "Chat doesn't start agents") {
		t.Fatalf("messages=%+v err=%v", messages, err)
	}
}

func TestTelegramReplyToNoteAndAnsweredTerminalQuestionStartsNothing(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	if err := s.PutLink(ctx, ChannelLink{Channel: "telegram", ExternalUserID: "tg-replies", Owner: "owner", DisplayName: "A", LinkedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	note, err := s.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindNote, AgentID: "agent", AgentName: "Build helper", Owner: "owner", Text: "A note", Origin: chatapi.Origin{SessionID: "session"}})
	if err != nil {
		t.Fatal(err)
	}
	question, err := s.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "agent", AgentName: "Build helper", Owner: "owner", Text: "A question", Origin: chatapi.Origin{SessionID: "session"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.AnswerQuestion(ctx, question.ID, chatapi.Answer{Text: "done", By: "owner", Channel: chatapi.ChannelWeb, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err = s.BindChannelMessage(ctx, "telegram", note.ID, "tg-replies", "note-message"); err != nil {
		t.Fatal(err)
	}
	if err = s.BindChannelMessage(ctx, "telegram", question.ID, "tg-replies", "question-message"); err != nil {
		t.Fatal(err)
	}
	for offset, reply := range []struct{ id, text string }{{"note-message", "reply to note"}, {"question-message", "reply to answered question"}} {
		if err = s.ProcessTelegramUpdate(ctx, TelegramInbound{ExternalUserID: "tg-replies", ReplyToMessageID: reply.id, Text: reply.text, Offset: int64(offset + 1)}); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM conversation_items WHERE kind='message'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("conversation messages=%d err=%v", count, err)
	}
	messages, err := s.DueChannelMessages(ctx, time.Now().Add(time.Minute), 10)
	if err != nil || len(messages) < 2 || !strings.Contains(messages[len(messages)-2].Payload, "/to Build helper") || !strings.Contains(messages[len(messages)-1].Payload, "terminal question") {
		t.Fatalf("notices=%+v err=%v", messages, err)
	}
}

func TestTelegramUnlinkRemovesConversationOutboxAndReplyIDs(t *testing.T) {
	s, now := testStore(t)
	ctx := context.Background()
	if err := s.PutLink(ctx, ChannelLink{Channel: "telegram", ExternalUserID: "tg-unlink", Owner: "owner", DisplayName: "A", LinkedAt: *now}); err != nil {
		t.Fatal(err)
	}
	item, err := s.SendMessage(ctx, chatapi.NewMessage{AgentID: "agent", AgentName: "Agent", Owner: "owner", By: "owner", Channel: chatapi.ChannelTelegram, Text: "start"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.BindConversationChannelMessage(ctx, "telegram", "owner", "tg-unlink", "remembered", item.ConversationID, "conversation_reply", 0, *now); err != nil {
		t.Fatal(err)
	}
	question, err := s.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "agent", AgentName: "Agent", Owner: "owner", Text: "question"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.BindChannelMessage(ctx, "telegram", question.ID, "tg-unlink", "question-message"); err != nil {
		t.Fatal(err)
	}
	if err = s.QueueChannelMessage(ctx, OutboxMessage{Channel: "telegram", Owner: "owner", Kind: "conversation_reply", Payload: "reply", NextTry: *now}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.UnlinkOwner(ctx, "telegram", "owner"); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"conversation_channel_messages", "channel_messages", "channel_outbox"} {
		var count int
		if err = s.db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&count); err != nil || count != 0 {
			t.Fatalf("%s rows=%d err=%v", table, count, err)
		}
	}
}

func TestTelegramRelinkDoesNotUnlinkSameAccountAndUsesPublicOwnerName(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := s.PutLink(ctx, ChannelLink{Channel: "telegram", ExternalUserID: "tg-same", Owner: "local:alice", DisplayName: "Alice", LinkedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutLinkCode(ctx, LinkCode{Channel: "telegram", Hash: "relink", Owner: "local:alice", Expires: now.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if err := s.ProcessTelegramUpdate(ctx, TelegramInbound{ExternalUserID: "tg-same", DisplayName: "Alice", CodeAttempt: true, CodeHash: "relink", Offset: 1}); err != nil {
		t.Fatal(err)
	}
	messages, err := s.DueChannelMessages(ctx, now.Add(time.Second), 10)
	if err != nil || len(messages) != 1 {
		t.Fatalf("messages=%+v err=%v", messages, err)
	}
	if messages[0].ExternalUserID != "tg-same" || !strings.Contains(messages[0].Payload, "/agents") || !strings.Contains(messages[0].Payload, "/to <name> <text>") {
		t.Fatalf("unexpected relink notice: %+v", messages[0])
	}
}

func TestQuestionLifecycleQueuesChannelDeliveryAndState(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	if err := s.PutLink(ctx, ChannelLink{Channel: "telegram", ExternalUserID: "tg", Owner: "local:owner", DisplayName: "Owner", LinkedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	q := ask(t, s)
	pending, err := s.DueChannelMessages(ctx, time.Now().Add(time.Second), 10)
	if err != nil || len(pending) != 1 || pending[0].Kind != "question" {
		t.Fatalf("question outbox=%+v err=%v", pending, err)
	}
	if err = s.FinishChannelMessage(ctx, pending[0].ID, pending[0].Payload, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AnswerQuestion(ctx, q.ID, chatapi.Answer{Text: "yes", By: "owner", Channel: chatapi.ChannelWeb}); err != nil {
		t.Fatal(err)
	}
	pending, err = s.DueChannelMessages(ctx, time.Now().Add(time.Second), 10)
	if err != nil || len(pending) != 1 || pending[0].Kind != "question_state" || pending[0].Payload != "answered" {
		t.Fatalf("state outbox=%+v err=%v", pending, err)
	}
}

func TestAgentAndHistoryCleanupRemoveChannelState(t *testing.T) {
	s, now := testStore(t)
	ctx := context.Background()
	if err := s.PutLink(ctx, ChannelLink{Channel: "telegram", ExternalUserID: "tg", Owner: "local:owner", DisplayName: "Owner", LinkedAt: *now}); err != nil {
		t.Fatal(err)
	}
	q := ask(t, s)
	if err := s.BindChannelMessage(ctx, "telegram", q.ID, "tg", "91"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DueChannelMessages(ctx, now.Add(time.Second), 10); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAgent(ctx, q.AgentID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM channel_messages WHERE question_id=?`, q.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("deleted agent message rows=%d err=%v", n, err)
	}
	q = ask(t, s)
	if err := s.BindChannelMessage(ctx, "telegram", q.ID, "tg", "92"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AnswerQuestion(ctx, q.ID, chatapi.Answer{Text: "yes", By: "owner", Channel: chatapi.ChannelWeb}); err != nil {
		t.Fatal(err)
	}
	if err := s.Delivered(ctx, q.ID, chatapi.DeliveryResult{State: chatapi.DeliveryDelivered}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(100 * 24 * time.Hour)
	if err := s.CleanHistory(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM channel_messages WHERE question_id=?`, q.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("cleaned history message rows=%d err=%v", n, err)
	}
}

func TestExportExcludesCodesOffsetsAndUnsentMessages(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := s.PutLink(ctx, ChannelLink{Channel: "telegram", ExternalUserID: "tg", Owner: "owner", DisplayName: "Owner", LinkedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutLinkCode(ctx, LinkCode{Channel: "telegram", Hash: "private-code-digest", Owner: "owner", Expires: now.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveBotState(ctx, "telegram", 987654321012345, "bot-id", "bot-name"); err != nil {
		t.Fatal(err)
	}
	if err := s.QueueChannelMessage(ctx, OutboxMessage{Channel: "telegram", Owner: "owner", Kind: "note", Payload: "private-pending-text", NextTry: now}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := s.Export(ctx, &out); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private-code-digest", "private-pending-text", "bot-id", "bot-name", "987654321012345"} {
		if bytes.Contains(out.Bytes(), []byte(secret)) {
			t.Fatalf("export included transient channel data %q", secret)
		}
	}
}

func TestResetChannelAccountsClearsBotBoundState(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := s.PutLink(ctx, ChannelLink{Channel: "telegram", ExternalUserID: "tg", Owner: "owner", DisplayName: "Owner", LinkedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutLinkCode(ctx, LinkCode{Channel: "telegram", Hash: "digest", Owner: "owner", Expires: now.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	q := ask(t, s)
	if err := s.BindChannelMessage(ctx, "telegram", q.ID, "tg", "msg"); err != nil {
		t.Fatal(err)
	}
	if err := s.QueueChannelMessage(ctx, OutboxMessage{Channel: "telegram", Owner: "owner", QuestionID: sql.NullInt64{Int64: q.ID, Valid: true}, Kind: "question", Payload: "q", NextTry: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveBotState(ctx, "telegram", 88, "old-bot", "oldname"); err != nil {
		t.Fatal(err)
	}
	newOffset, err := s.ActivateBot(ctx, "telegram", "new-bot", "newname", "1234abcd")
	if err != nil || newOffset != 0 {
		t.Fatalf("offset=%d err=%v", newOffset, err)
	}
	if _, err := s.Link(ctx, "telegram", "tg"); err == nil {
		t.Fatal("old account link remains")
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM link_codes WHERE channel='telegram'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("codes=%d err=%v", count, err)
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM channel_messages WHERE channel='telegram'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("messages=%d err=%v", count, err)
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM channel_outbox WHERE channel='telegram'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("outbox=%d err=%v", count, err)
	}
	username, state, detail, fingerprint, err := s.TelegramStatus(ctx)
	if err != nil || username != "newname" || state != "connected" || detail != "" || fingerprint != "1234abcd" {
		t.Fatalf("status=(%q,%q,%q,%q) err=%v", username, state, detail, fingerprint, err)
	}
}

func TestLongQuestionAndFileAreSeparateOutboxItems(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := s.PutLink(ctx, ChannelLink{Channel: "telegram", ExternalUserID: "tg", Owner: "local:owner", DisplayName: "Owner", LinkedAt: now}); err != nil {
		t.Fatal(err)
	}
	text := strings.Repeat("x", 5000)
	q, err := s.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "agent", AgentName: "Agent", Owner: "local:owner", Text: text})
	if err != nil {
		t.Fatal(err)
	}
	items, err := s.DueChannelMessages(ctx, now.Add(time.Second), 10)
	if err != nil || len(items) != 2 {
		t.Fatalf("items=%+v err=%v", items, err)
	}
	if items[0].Kind != "question" || items[1].Kind != "question_file" || items[1].Payload != text || items[0].QuestionID.Int64 != q.ID {
		t.Fatalf("items=%+v", items)
	}
}

func TestTelegramAnswerAndOffsetSurviveRestartTogether(t *testing.T) {
	path := filepath.Join(t.TempDir(), "atomic.db")
	s, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	q, err := s.Ask(context.Background(), chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "agent", Owner: "owner", Text: "restart"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err = s.PutLink(ctx, ChannelLink{Channel: "telegram", ExternalUserID: "tg", Owner: "owner", DisplayName: "Owner", LinkedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err = s.ProcessTelegramUpdate(ctx, TelegramInbound{ExternalUserID: "tg", Text: "first", Offset: 44, BotID: "bot", BotUsername: "botname"}); err != nil {
		t.Fatal(err)
	}
	if err = s.Shutdown(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	offset, bot, name, err := s.BotState(context.Background(), "telegram")
	if err != nil || offset != 44 || bot != "bot" || name != "botname" {
		t.Fatalf("state=(%d,%q,%q) err=%v", offset, bot, name, err)
	}
	got, err := s.Get(context.Background(), q.ID)
	if err != nil || got.Answer == nil || got.Answer.Text != "first" {
		t.Fatalf("question=%+v err=%v", got, err)
	}
}

func TestTelegramUpdateRollsBackActionWhenOffsetCannotCommit(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	q, err := s.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "agent", Owner: "owner", Text: "atomic"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.PutLink(ctx, ChannelLink{Channel: "telegram", ExternalUserID: "tg", Owner: "owner", DisplayName: "Owner", LinkedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`CREATE TRIGGER reject_telegram_cursor BEFORE INSERT ON channel_state BEGIN SELECT RAISE(ABORT, 'test cursor failure'); END`); err != nil {
		t.Fatal(err)
	}
	in := TelegramInbound{ExternalUserID: "tg", Text: "answer", Offset: 8, BotID: "bot"}
	if err = s.ProcessTelegramUpdate(ctx, in); err == nil {
		t.Fatal("expected cursor write to abort")
	}
	got, err := s.Get(ctx, q.ID)
	if err != nil || got.Answer != nil {
		t.Fatalf("answer survived failed cursor transaction: question=%+v err=%v", got, err)
	}
	if _, err = s.db.Exec(`DROP TRIGGER reject_telegram_cursor`); err != nil {
		t.Fatal(err)
	}
	wake := s.waiter(q.ID)
	if err = s.ProcessTelegramUpdate(ctx, in); err != nil {
		t.Fatal(err)
	}
	select {
	case <-wake:
	case <-time.After(time.Second):
		t.Fatal("Telegram answer did not wake the waiting agent")
	}
	got, err = s.Get(ctx, q.ID)
	if err != nil || got.Answer == nil || got.Answer.Text != "answer" {
		t.Fatalf("question=%+v err=%v", got, err)
	}
	offset, _, _, err := s.BotState(ctx, "telegram")
	if err != nil || offset != 8 {
		t.Fatalf("offset=%d err=%v", offset, err)
	}
}

func TestCodeShapedTelegramTextFallsBackToLinkedAnswer(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	q, err := s.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "agent", Owner: "owner", Text: "code shaped"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.PutLink(ctx, ChannelLink{Channel: "telegram", ExternalUserID: "linked", Owner: "owner", DisplayName: "Owner", LinkedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	update := TelegramInbound{ExternalUserID: "linked", Text: "KUBERNETES", CodeAttempt: true, CodeHash: "no-match", Offset: 1}
	if err = s.ProcessTelegramUpdate(ctx, update); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, q.ID)
	if err != nil || got.Answer == nil || got.Answer.Text != "KUBERNETES" {
		t.Fatalf("linked code-shaped answer was swallowed: question=%+v err=%v", got, err)
	}
	update.ExternalUserID = "unlinked"
	update.Offset = 2
	if err = s.ProcessTelegramUpdate(ctx, update); err != nil {
		t.Fatal(err)
	}
	got, err = s.Get(ctx, q.ID)
	if err != nil || got.Answer == nil || got.Answer.Text != "KUBERNETES" {
		t.Fatalf("unlinked code-shaped message changed the answer: question=%+v err=%v", got, err)
	}
}

func TestChangedChannelPayloadSurvivesStaleDeliveryCompletion(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	q, err := s.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "agent", Owner: "owner", Text: "update"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.PutLink(ctx, ChannelLink{Channel: "telegram", ExternalUserID: "tg", Owner: "owner", DisplayName: "Owner", LinkedAt: now}); err != nil {
		t.Fatal(err)
	}
	queue := func(payload string, when time.Time) {
		t.Helper()
		tx, beginErr := s.db.BeginTx(ctx, nil)
		if beginErr != nil {
			t.Fatal(beginErr)
		}
		if beginErr = queueOwnerChannelMessage(ctx, tx, "owner", q.ID, "question_state", payload, when); beginErr != nil {
			_ = tx.Rollback()
			t.Fatal(beginErr)
		}
		if beginErr = tx.Commit(); beginErr != nil {
			t.Fatal(beginErr)
		}
	}
	queue("old state", now)
	old, err := s.DueChannelMessages(ctx, now, 10)
	if err != nil || len(old) != 1 || old[0].Payload != "old state" {
		t.Fatalf("old delivery=%+v err=%v", old, err)
	}
	queue("new state", now.Add(time.Second))
	if err = s.FinishChannelMessage(ctx, old[0].ID, old[0].Payload, nil); err != nil {
		t.Fatal(err)
	}
	current, err := s.DueChannelMessages(ctx, now.Add(time.Second), 10)
	if err != nil || len(current) != 1 || current[0].Payload != "new state" || current[0].Attempts != 0 {
		t.Fatalf("updated delivery=%+v err=%v", current, err)
	}
}

func TestTelegramQuestionChoicesAreLimitedToNewestTen(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := s.PutLink(ctx, ChannelLink{Channel: "telegram", ExternalUserID: "tg", Owner: "owner", DisplayName: "Owner", LinkedAt: now}); err != nil {
		t.Fatal(err)
	}
	var questions []chatapi.Question
	for i := 0; i < 12; i++ {
		q, err := s.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: fmt.Sprintf("agent-%d", i), AgentName: fmt.Sprintf("Agent %d", i), Owner: "owner", Text: fmt.Sprintf("Question %d", i)})
		if err != nil {
			t.Fatal(err)
		}
		questions = append(questions, q)
	}
	if err := s.ProcessTelegramUpdate(ctx, TelegramInbound{ExternalUserID: "tg", Text: "answer", Offset: 1}); err != nil {
		t.Fatal(err)
	}
	items, err := s.DueChannelMessages(ctx, now.Add(time.Second), 50)
	if err != nil {
		t.Fatal(err)
	}
	var selected telegramChoices
	found := false
	for _, item := range items {
		if item.Kind == "question_choices" {
			if err = json.Unmarshal([]byte(item.Payload), &selected); err != nil {
				t.Fatal(err)
			}
			found = true
		}
	}
	if !found || len(selected.Choices) != 10 {
		t.Fatalf("choices=%+v found=%v", selected.Choices, found)
	}
	if selected.Choices[0].ID != questions[11].ID || selected.Choices[9].ID != questions[2].ID {
		t.Fatalf("choice range first=%d tenth=%d", selected.Choices[0].ID, selected.Choices[9].ID)
	}
	if !strings.Contains(selected.Text, "Reply to a question to answer an older one.") {
		t.Fatalf("prompt=%q", selected.Text)
	}
}
