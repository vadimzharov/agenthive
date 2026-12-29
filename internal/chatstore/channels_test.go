package chatstore

import (
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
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
	if err = s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != 8 {
		t.Fatalf("version=%d err=%v", version, err)
	}
	for _, table := range []string{"channel_links", "link_codes", "channel_messages", "channel_outbox", "channel_state", "pending_answers", "link_failures"} {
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
	if err = s.FinishChannelMessage(ctx, pending[0].ID, nil); err != nil {
		t.Fatal(err)
	}
	pending, err = s.DueChannelMessages(ctx, linked, 10)
	if err != nil || len(pending) != 0 {
		t.Fatalf("pending after finish=%+v err=%v", pending, err)
	}
}

func TestCompleteLinkConsumesCodeAndEnforcesUniqueOwner(t *testing.T) {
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
	owner, _, err := s.CompleteLink(ctx, "telegram", "first", "tg-a", "Ada", now)
	if err != nil || owner != "owner-a" {
		t.Fatalf("owner=%q err=%v", owner, err)
	}
	put("replace")
	owner, previous, err := s.CompleteLink(ctx, "telegram", "replace", "tg-b", "Ada B", now)
	if err != nil || owner != "owner-a" || len(previous) != 1 || previous[0].ExternalUserID != "tg-a" {
		t.Fatalf("owner=%q previous=%+v err=%v", owner, previous, err)
	}
	links, err := s.Links(ctx, "owner-a")
	if err != nil || len(links) != 1 || links[0].ExternalUserID != "tg-b" {
		t.Fatalf("links=%+v err=%v", links, err)
	}
	if _, _, err = s.CompleteLink(ctx, "telegram", "replace", "tg-b", "Ada B", now); err == nil {
		t.Fatal("used code was accepted twice")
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
	if err = s.FinishChannelMessage(ctx, pending[0].ID, nil); err != nil {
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

func TestWrongLinkCodesAreLimitedPerAccount(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		allowed, err := s.RecordWrongLinkCode(ctx, "telegram", "tg", now.Add(time.Duration(i)*time.Minute))
		if err != nil || !allowed {
			t.Fatalf("attempt %d allowed=%v err=%v", i, allowed, err)
		}
	}
	allowed, err := s.RecordWrongLinkCode(ctx, "telegram", "tg", now.Add(5*time.Minute))
	if err != nil || allowed {
		t.Fatalf("sixth attempt allowed=%v err=%v", allowed, err)
	}
	allowed, err = s.RecordWrongLinkCode(ctx, "telegram", "tg", now.Add(time.Hour+time.Second))
	if err != nil || !allowed {
		t.Fatalf("expired window allowed=%v err=%v", allowed, err)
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
	if err := s.SaveBotState(ctx, "telegram", 99, "bot-id", "bot-name"); err != nil {
		t.Fatal(err)
	}
	if err := s.QueueChannelMessage(ctx, OutboxMessage{Channel: "telegram", Owner: "owner", Kind: "note", Payload: "private-pending-text", NextTry: now}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := s.Export(ctx, &out); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private-code-digest", "private-pending-text", "bot-id", "bot-name", "99"} {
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
	if err := s.ResetChannelAccounts(ctx, "telegram"); err != nil {
		t.Fatal(err)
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
}
