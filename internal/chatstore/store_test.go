package chatstore

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

func testStore(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	s, err := Open(filepath.Join(t.TempDir(), "chat.db"), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Shutdown() })
	return s, &now
}
func ask(t *testing.T, s *Store) chatapi.Question {
	t.Helper()
	q, err := s.Ask(context.Background(), chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "agent-a", AgentName: "A", Owner: "local:owner", Text: "Need input", Origin: chatapi.Origin{SessionID: "session"}})
	if err != nil {
		t.Fatal(err)
	}
	return q
}
func TestAnswerFirstWinsAndTakeDelivers(t *testing.T) {
	s, _ := testStore(t)
	q := ask(t, s)
	a, err := s.AnswerQuestion(context.Background(), q.ID, chatapi.Answer{Text: "yes", By: "local:owner", Channel: chatapi.ChannelWeb})
	if err != nil {
		t.Fatal(err)
	}
	if a.Answer == nil || a.Answer.Text != "yes" {
		t.Fatalf("answer=%+v", a.Answer)
	}
	other, err := s.AnswerQuestion(context.Background(), q.ID, chatapi.Answer{Text: "no", By: "local:owner", Channel: chatapi.ChannelWeb})
	if !errors.Is(err, chatapi.ErrAlreadyAnswered) || other.Answer == nil || other.Answer.Text != "yes" {
		t.Fatalf("second answer: %+v %v", other, err)
	}
	got, err := s.Take(context.Background(), q.ID, chatapi.Take{AgentID: "agent-a"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Delivery != chatapi.DeliveryDelivered {
		t.Fatalf("delivery=%s", got.Delivery)
	}
}
func TestAskDeduplicatesExactOpenQuestion(t *testing.T) {
	s, _ := testStore(t)
	q := ask(t, s)
	again := ask(t, s)
	if q.ID != again.ID {
		t.Fatalf("duplicate ids %d and %d", q.ID, again.ID)
	}
}
func TestHistoryCleanupKeepsPendingAnswer(t *testing.T) {
	s, now := testStore(t)
	q := ask(t, s)
	if _, err := s.AnswerQuestion(context.Background(), q.ID, chatapi.Answer{Text: "yes", By: "owner", Channel: chatapi.ChannelWeb}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(100 * 24 * time.Hour)
	if err := s.CleanHistory(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(context.Background(), q.ID); err != nil {
		t.Fatalf("pending answer was removed: %v", err)
	}
}
func TestRestartOnDisk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.db")
	s, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	q, err := s.Ask(context.Background(), chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "a", Owner: "owner", Text: "persist"})
	if err != nil {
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
	got, err := s.Get(context.Background(), q.ID)
	if err != nil || got.Text != "persist" {
		t.Fatalf("got=%+v err=%v", got, err)
	}
}

func TestMigrateVersion4PreservesQuestionsLinksAndOutbox(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v4.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	statements := []string{
		`CREATE TABLE questions (id INTEGER PRIMARY KEY AUTOINCREMENT, kind TEXT NOT NULL, agent_id TEXT NOT NULL, agent_name TEXT NOT NULL, owner TEXT NOT NULL, origin TEXT NOT NULL, text TEXT NOT NULL, created_at INTEGER NOT NULL, status TEXT NOT NULL, answer TEXT, delivery TEXT NOT NULL, detail TEXT NOT NULL DEFAULT '', waiting_until INTEGER, parked INTEGER NOT NULL DEFAULT 0, lease_until INTEGER, due_at INTEGER)`,
		`CREATE TABLE agents (id TEXT PRIMARY KEY, name TEXT NOT NULL, owner TEXT NOT NULL)`,
		`CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`INSERT INTO settings VALUES('historyDays','90')`,
		`CREATE INDEX questions_owner_status_id ON questions(owner,status,id DESC)`,
		`CREATE INDEX questions_agent_created ON questions(agent_id,created_at)`,
	}
	statements = append(statements, channelTables()...)
	statements = append(statements,
		`INSERT INTO questions(id,kind,agent_id,agent_name,owner,origin,text,created_at,status,delivery) VALUES(17,'question','a','Agent','owner','{}','Need input',100,'open','pending')`,
		`INSERT INTO questions(id,kind,agent_id,agent_name,owner,origin,text,created_at,status,delivery) VALUES(18,'note','a','Agent','owner','{}','Existing note',101,'note','none')`,
		`INSERT INTO channel_links(channel,external_user_id,owner,display_name,linked_at) VALUES('telegram','tg-1','owner','Owner',100)`,
		`INSERT INTO channel_outbox(channel,owner,external_user_id,question_id,kind,payload,next_try,created_at) VALUES('telegram','owner','tg-1',17,'question','payload',200,100)`,
		`PRAGMA user_version=4`)
	for _, statement := range statements {
		if _, err = db.Exec(statement); err != nil {
			t.Fatal(err)
		}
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
	if err = s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != 6 {
		t.Fatalf("schema version=%d err=%v", version, err)
	}
	q, err := s.Get(context.Background(), 17)
	if err != nil || q.Text != "Need input" {
		t.Fatalf("question=%+v err=%v", q, err)
	}
	note, err := s.Get(context.Background(), 18)
	if err != nil || note.Kind != chatapi.KindNote || note.Text != "Existing note" {
		t.Fatalf("note=%+v err=%v", note, err)
	}
	link, err := s.Link(context.Background(), "telegram", "tg-1")
	if err != nil || link.Owner != "owner" {
		t.Fatalf("link=%+v err=%v", link, err)
	}
	msgs, err := s.DueChannelMessages(context.Background(), time.Unix(0, 200), 10)
	if err != nil || len(msgs) != 1 || msgs[0].Payload != "payload" {
		t.Fatalf("outbox=%+v err=%v", msgs, err)
	}
}

func TestMigrateVersion5TeamsMatchesFreshSchemaAndPreservesData(t *testing.T) {
	legacyPath := filepath.Join(t.TempDir(), "v5.db")
	db, err := sql.Open("sqlite", legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range append([]string{
		`CREATE TABLE questions (id INTEGER PRIMARY KEY AUTOINCREMENT, kind TEXT NOT NULL, agent_id TEXT NOT NULL, agent_name TEXT NOT NULL, owner TEXT NOT NULL, origin TEXT NOT NULL, text TEXT NOT NULL, created_at INTEGER NOT NULL, status TEXT NOT NULL, answer TEXT, delivery TEXT NOT NULL, detail TEXT NOT NULL DEFAULT '', waiting_until INTEGER, parked INTEGER NOT NULL DEFAULT 0, lease_until INTEGER, due_at INTEGER)`,
		`CREATE TABLE agents (id TEXT PRIMARY KEY, name TEXT NOT NULL, owner TEXT NOT NULL)`,
		`CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`INSERT INTO settings(key,value) VALUES('historyDays','90')`,
		`CREATE INDEX questions_owner_status_id ON questions(owner,status,id DESC)`,
		`CREATE INDEX questions_agent_created ON questions(agent_id,created_at)`,
	}, channelTables()...) {
		if _, err = db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	for _, statement := range conversationTables() {
		if _, err = db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	for _, statement := range []string{
		`INSERT INTO conversations(id,agent_id,agent_name,owner,title,state,session_id,created_at,updated_at) VALUES(1,'agent-a','A','owner','existing','idle','session-a',1,2)`,
		`INSERT INTO conversation_items(id,conversation_id,kind,text,at) VALUES(1,1,'message','keep me',3)`,
		`INSERT INTO questions(id,kind,agent_id,agent_name,owner,origin,text,created_at,updated_at,status,delivery,conversation_id) VALUES(1,'question','agent-a','A','owner','{}','keep question',4,4,'open','pending',1)`,
		`PRAGMA user_version=5`,
	} {
		if _, err = db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}

	migrated, err := Open(legacyPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Shutdown()
	fresh, err := Open(":memory:", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Shutdown()
	for _, table := range []string{"conversations", "conversation_items", "questions", "agent_pairs", "settings"} {
		got, gotErr := schemaColumns(migrated.db, table)
		want, wantErr := schemaColumns(fresh.db, table)
		if gotErr != nil || wantErr != nil || strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("%s columns migrated=%v (%v), fresh=%v (%v)", table, got, gotErr, want, wantErr)
		}
	}
	var version int
	if err = migrated.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != 6 {
		t.Fatalf("schema version=%d err=%v", version, err)
	}
	var title, item, question string
	if err = migrated.db.QueryRow(`SELECT title FROM conversations WHERE id=1`).Scan(&title); err != nil || title != "existing" {
		t.Fatalf("conversation=%q err=%v", title, err)
	}
	if err = migrated.db.QueryRow(`SELECT text FROM conversation_items WHERE id=1`).Scan(&item); err != nil || item != "keep me" {
		t.Fatalf("item=%q err=%v", item, err)
	}
	if err = migrated.db.QueryRow(`SELECT text FROM questions WHERE id=1`).Scan(&question); err != nil || question != "keep question" {
		t.Fatalf("question=%q err=%v", question, err)
	}
	var messages string
	if err = migrated.db.QueryRow(`SELECT value FROM settings WHERE key='messagesBetweenAgents'`).Scan(&messages); err != nil || messages != "20" {
		t.Fatalf("messagesBetweenAgents=%q err=%v", messages, err)
	}
}

func schemaColumns(db *sql.DB, table string) ([]string, error) {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var columns []string
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var defaultValue sql.NullString
		if err = rows.Scan(&cid, &name, &typ, &notnull, &defaultValue, &pk); err != nil {
			return nil, err
		}
		columns = append(columns, name)
	}
	return columns, rows.Err()
}

func TestSendMessageOwnershipLimitsAndCancel(t *testing.T) {
	s, now := testStore(t)
	if _, err := s.db.Exec(`INSERT INTO chat_directory(agent_id,name,owner,state) VALUES('agent-a','A','owner','running')`); err != nil {
		t.Fatal(err)
	}
	msg := chatapi.NewMessage{AgentID: "agent-a", AgentName: "A", Owner: "owner", By: "owner", Channel: chatapi.ChannelWeb, Text: "first line\nsecond line"}
	item, err := s.SendMessage(context.Background(), msg)
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := s.GetConversation(context.Background(), item.ConversationID, 0, 0)
	if err != nil || conversation.Title != "first line" || len(conversation.Items) != 1 {
		t.Fatalf("conversation=%+v err=%v", conversation, err)
	}
	other := msg
	other.Owner, other.ConversationID = "other", item.ConversationID
	if _, err = s.SendMessage(context.Background(), other); !errors.Is(err, chatapi.ErrConversationNotFound) {
		t.Fatalf("other owner error=%v", err)
	}
	cancelled, err := s.CancelMessage(context.Background(), item.ID)
	if err != nil || cancelled.State != chatapi.MessageCancelled {
		t.Fatalf("cancelled=%+v err=%v", cancelled, err)
	}
	if _, err = s.CancelMessage(context.Background(), item.ID); !errors.Is(err, chatapi.ErrNotWaiting) {
		t.Fatalf("second cancel=%v", err)
	}
	*now = now.Add(time.Hour)
	tooLong := msg
	tooLong.Text = strings.Repeat("x", chatapi.MaxTextBytes+1)
	if _, err = s.SendMessage(context.Background(), tooLong); !errors.Is(err, chatapi.ErrInvalid) {
		t.Fatalf("long message error=%v", err)
	}
}

func TestRunLeaseKeepsIDAcrossRetryAndFinishIsIdempotent(t *testing.T) {
	s, now := testStore(t)
	if _, err := s.db.Exec(`INSERT INTO chat_directory(agent_id,name,owner,state) VALUES('agent-a','A','owner','running')`); err != nil {
		t.Fatal(err)
	}
	item, err := s.SendMessage(context.Background(), chatapi.NewMessage{AgentID: "agent-a", Owner: "owner", By: "owner", Text: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	runs, err := s.Runs(context.Background(), 0)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	runID := runs[0].ID
	if len(runID) != 16 || strings.ToLower(runID) != runID {
		t.Fatalf("run id=%q", runID)
	}
	if err = s.UpdateRun(context.Background(), runID, chatapi.RunUpdate{State: chatapi.RunRetry, RetryAfterSeconds: 1}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(2 * time.Second)
	runs, err = s.Runs(context.Background(), 0)
	if err != nil || len(runs) != 1 || runs[0].ID != runID {
		t.Fatalf("retried runs=%+v err=%v", runs, err)
	}
	if err = s.UpdateRun(context.Background(), runID, chatapi.RunUpdate{State: chatapi.RunAccepted}); err != nil {
		t.Fatal(err)
	}
	if err = s.FinishRun(context.Background(), runID, chatapi.RunResult{Outcome: chatapi.RunSucceeded, Handoff: "reply", Output: "log"}); err != nil {
		t.Fatal(err)
	}
	if err = s.UpdateRun(context.Background(), runID, chatapi.RunUpdate{State: chatapi.RunStarted}); err != nil {
		t.Fatal(err)
	}
	detail, err := s.GetConversation(context.Background(), item.ConversationID, 0, 0)
	if err != nil || len(detail.Items) != 2 || detail.Items[1].Kind != chatapi.ItemReply {
		t.Fatalf("detail=%+v err=%v", detail, err)
	}
	_, _, output, err := s.GetRun(context.Background(), runID)
	if err != nil || output != "log" {
		t.Fatalf("output=%q err=%v", output, err)
	}
}

func TestConversationQuestionAnswerBecomesFollowupRun(t *testing.T) {
	s, _ := testStore(t)
	if _, err := s.db.Exec(`INSERT INTO chat_directory(agent_id,name,owner,state) VALUES('agent-a','A','owner','running')`); err != nil {
		t.Fatal(err)
	}
	item, err := s.SendMessage(context.Background(), chatapi.NewMessage{AgentID: "agent-a", Owner: "owner", By: "owner", Text: "work"})
	if err != nil {
		t.Fatal(err)
	}
	runs, err := s.Runs(context.Background(), 0)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	if err = s.UpdateRun(context.Background(), runs[0].ID, chatapi.RunUpdate{State: chatapi.RunAccepted}); err != nil {
		t.Fatal(err)
	}
	q, err := s.Ask(context.Background(), chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "agent-a", AgentName: "A", Owner: "owner", Text: "choose?", Origin: chatapi.Origin{TaskID: runs[0].ID}})
	if err != nil || q.Origin.ConversationID != item.ConversationID || q.BetweenID != 0 || q.To != nil {
		t.Fatalf("question=%+v err=%v", q, err)
	}
	if _, err = s.AnswerQuestion(context.Background(), q.ID, chatapi.Answer{Text: "yes", By: "owner", Channel: chatapi.ChannelWeb}); err != nil {
		t.Fatal(err)
	}
	if err = s.FinishRun(context.Background(), runs[0].ID, chatapi.RunResult{Outcome: chatapi.RunSucceeded, Handoff: "stale reply"}); err != nil {
		t.Fatal(err)
	}
	follow, err := s.Runs(context.Background(), 0)
	if err != nil || len(follow) != 1 || follow[0].Question == nil || follow[0].Question.ID != q.ID || follow[0].Message != nil {
		t.Fatalf("follow=%+v err=%v", follow, err)
	}
	if err = s.UpdateRun(context.Background(), follow[0].ID, chatapi.RunUpdate{State: chatapi.RunAccepted}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(context.Background(), q.ID)
	if err != nil || got.Delivery != chatapi.DeliveryDelivered {
		t.Fatalf("question=%+v err=%v", got, err)
	}
	if err = s.FinishRun(context.Background(), follow[0].ID, chatapi.RunResult{Outcome: chatapi.RunSucceeded, Handoff: "final reply"}); err != nil {
		t.Fatal(err)
	}
	detail, err := s.GetConversation(context.Background(), item.ConversationID, 0, 0)
	if err != nil || detail.State != chatapi.ThreadDone {
		t.Fatalf("detail=%+v err=%v", detail, err)
	}
}

func TestThreadsFilterAndCursorPagination(t *testing.T) {
	s, _ := testStore(t)
	if _, err := s.db.Exec(`INSERT INTO chat_directory(agent_id,name,owner,state) VALUES('agent-a','A','owner','running')`); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 3; n++ {
		if _, err := s.SendMessage(context.Background(), chatapi.NewMessage{AgentID: "agent-a", AgentName: "A", Owner: "owner", By: "owner", Text: fmt.Sprintf("conversation %d", n)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Ask(context.Background(), chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "agent-a", AgentName: "A", Owner: "owner", Text: "terminal question"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Ask(context.Background(), chatapi.NewQuestion{Kind: chatapi.KindNote, AgentID: "agent-a", AgentName: "A", Owner: "other", Text: "private note"}); err != nil {
		t.Fatal(err)
	}
	page, err := s.Threads(context.Background(), chatapi.ThreadFilter{Owner: "owner", Limit: 1})
	if err != nil || len(page.Waiting) != 1 || len(page.Recent) != 1 || page.Next == "" {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	seen := map[string]bool{fmt.Sprintf("%s:%d", page.Recent[0].Kind, page.Recent[0].ID): true}
	for page.Next != "" {
		page, err = s.Threads(context.Background(), chatapi.ThreadFilter{Owner: "owner", Limit: 1, Before: page.Next})
		if err != nil {
			t.Fatal(err)
		}
		for _, th := range page.Recent {
			key := fmt.Sprintf("%s:%d", th.Kind, th.ID)
			if seen[key] {
				t.Fatalf("duplicate thread %s", key)
			}
			seen[key] = true
		}
	}
	if len(seen) != 3 {
		t.Fatalf("threads=%v", seen)
	}
}

func TestUpdateAgentTransfersConversationAndRejectsOldWaitingMessage(t *testing.T) {
	s, _ := testStore(t)
	if _, err := s.db.Exec(`INSERT INTO chat_directory(agent_id,name,owner,state) VALUES('agent-a','A','owner','running'); INSERT INTO agents(id,name,owner) VALUES('agent-a','A','owner')`); err != nil {
		t.Fatal(err)
	}
	first, err := s.SendMessage(context.Background(), chatapi.NewMessage{AgentID: "agent-a", Owner: "owner", By: "owner", Text: "active"})
	if err != nil {
		t.Fatal(err)
	}
	runs, err := s.Runs(context.Background(), 0)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	if err = s.UpdateRun(context.Background(), runs[0].ID, chatapi.RunUpdate{State: chatapi.RunAccepted}); err != nil {
		t.Fatal(err)
	}
	second, err := s.SendMessage(context.Background(), chatapi.NewMessage{AgentID: "agent-a", Owner: "owner", By: "owner", Text: "waiting"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.UpdateAgent(context.Background(), "agent-a", "Agent A", "new-owner"); err != nil {
		t.Fatal(err)
	}
	_, conversation, err := s.GetItem(context.Background(), first.ID)
	if err != nil || conversation.Owner != "new-owner" {
		t.Fatalf("conversation=%+v err=%v", conversation, err)
	}
	waiting, _, err := s.GetItem(context.Background(), second.ID)
	if err != nil || waiting.State != chatapi.MessageRejected || waiting.Detail != "The agent has another owner now." {
		t.Fatalf("item=%+v err=%v", waiting, err)
	}
	active, err := s.ActiveRuns(context.Background())
	if err != nil || len(active) != 1 || active[0].ID != runs[0].ID {
		t.Fatalf("active=%+v err=%v", active, err)
	}
}

func TestDirectoryReplacementAndConversationSettings(t *testing.T) {
	s, _ := testStore(t)
	defaults, err := s.GetConversationSettings(context.Background())
	if err != nil || defaults.MaxRunsPerUser != chatapi.DefaultMaxRunsPerUser || defaults.MaxRuns != 0 || defaults.MessagesPerHour != chatapi.DefaultMessagesPerHour || defaults.RunMinutes != chatapi.DefaultRunMinutes {
		t.Fatalf("settings=%+v err=%v", defaults, err)
	}
	if err = s.PutConversationSettings(context.Background(), chatapi.ConversationSettings{MaxRunsPerUser: 2, MaxRuns: 7, MessagesPerHour: 12, RunMinutes: 90}); err != nil {
		t.Fatal(err)
	}
	if err = s.PutConversationSettings(context.Background(), chatapi.ConversationSettings{MaxRunsPerUser: 0}); !errors.Is(err, chatapi.ErrInvalid) {
		t.Fatalf("invalid settings=%v", err)
	}
	if err = s.PutDirectory(context.Background(), []chatapi.DirectoryAgent{{ID: "a", Name: "A", Owner: "one", State: chatapi.DirectoryRunning}, {ID: "b", Name: "B", Owner: "two", State: chatapi.DirectoryStopped}}); err != nil {
		t.Fatal(err)
	}
	if err = s.PutDirectory(context.Background(), []chatapi.DirectoryAgent{{ID: "a", Name: "A", Owner: "one", State: chatapi.DirectoryRunning}}); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM chat_directory`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("directory count=%d err=%v", count, err)
	}
}

func TestRunQueueLimitsAreFairAndOnePerAgent(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	if err := s.PutDirectory(ctx, []chatapi.DirectoryAgent{{ID: "a1", Name: "A1", Owner: "one", State: chatapi.DirectoryRunning}, {ID: "a2", Name: "A2", Owner: "one", State: chatapi.DirectoryRunning}, {ID: "b1", Name: "B1", Owner: "two", State: chatapi.DirectoryRunning}}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutConversationSettings(ctx, chatapi.ConversationSettings{MaxRunsPerUser: 1, MessagesPerHour: 60, RunMinutes: 60}); err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"a1", "a1", "a2", "b1"} {
		owner := "one"
		if agent == "b1" {
			owner = "two"
		}
		if _, err := s.SendMessage(ctx, chatapi.NewMessage{AgentID: agent, Owner: owner, By: owner, Text: agent}); err != nil {
			t.Fatal(err)
		}
	}
	runs, err := s.Runs(ctx, 0)
	if err != nil || len(runs) != 2 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	owners := map[string]bool{}
	agents := map[string]bool{}
	for _, run := range runs {
		if owners[run.Owner] || agents[run.AgentID] {
			t.Fatalf("unfair or duplicate runs=%+v", runs)
		}
		owners[run.Owner] = true
		agents[run.AgentID] = true
	}
}

func TestMessageWaitingAndHourlyLimitsAndConversationDelete(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	if err := s.PutDirectory(ctx, []chatapi.DirectoryAgent{{ID: "a", Name: "A", Owner: "owner", State: chatapi.DirectoryRunning}}); err != nil {
		t.Fatal(err)
	}
	var last chatapi.Item
	for i := 0; i < chatapi.MaxWaitingMessages; i++ {
		item, err := s.SendMessage(ctx, chatapi.NewMessage{AgentID: "a", Owner: "owner", By: "owner", Text: fmt.Sprintf("message %d", i)})
		if err != nil {
			t.Fatal(err)
		}
		last = item
	}
	if _, err := s.SendMessage(ctx, chatapi.NewMessage{AgentID: "a", Owner: "owner", By: "owner", Text: "too many"}); !errors.Is(err, chatapi.ErrTooManyWaiting) {
		t.Fatalf("waiting limit=%v", err)
	}
	for _, it := range []int64{last.ID} {
		if _, err := s.CancelMessage(ctx, it); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutConversationSettings(ctx, chatapi.ConversationSettings{MaxRunsPerUser: 5, MessagesPerHour: chatapi.MaxWaitingMessages, RunMinutes: 60}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SendMessage(ctx, chatapi.NewMessage{AgentID: "a", Owner: "owner", By: "owner", Text: "hourly limit"}); !errors.Is(err, chatapi.ErrTooManyMessages) {
		t.Fatalf("hourly limit=%v", err)
	}
	if err := s.DeleteConversation(ctx, last.ConversationID); err != nil {
		t.Fatalf("delete conversation: %v", err)
	}
}

func TestInstallRunLimitReleasesNextOwnerAfterFinish(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	if err := s.PutDirectory(ctx, []chatapi.DirectoryAgent{{ID: "a", Name: "A", Owner: "one", State: chatapi.DirectoryRunning}, {ID: "b", Name: "B", Owner: "two", State: chatapi.DirectoryRunning}}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutConversationSettings(ctx, chatapi.ConversationSettings{MaxRunsPerUser: 2, MaxRuns: 1, MessagesPerHour: 60, RunMinutes: 60}); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []struct{ agent, owner string }{{"a", "one"}, {"b", "two"}} {
		if _, err := s.SendMessage(ctx, chatapi.NewMessage{AgentID: entry.agent, Owner: entry.owner, By: entry.owner, Text: entry.agent}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := s.Runs(ctx, 0)
	if err != nil || len(first) != 1 {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	if err = s.UpdateRun(ctx, first[0].ID, chatapi.RunUpdate{State: chatapi.RunAccepted}); err != nil {
		t.Fatal(err)
	}
	if runs, e := s.Runs(ctx, 0); e != nil || len(runs) != 0 {
		t.Fatalf("over-limit runs=%+v err=%v", runs, e)
	}
	if err = s.FinishRun(ctx, first[0].ID, chatapi.RunResult{Outcome: chatapi.RunSucceeded, Handoff: "done"}); err != nil {
		t.Fatal(err)
	}
	next, err := s.Runs(ctx, 0)
	if err != nil || len(next) != 1 || next[0].Owner == first[0].Owner {
		t.Fatalf("next=%+v err=%v", next, err)
	}
}

func TestMultipleAnswersRunInQuestionOrder(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	if err := s.PutDirectory(ctx, []chatapi.DirectoryAgent{{ID: "a", Name: "A", Owner: "owner", State: chatapi.DirectoryRunning}}); err != nil {
		t.Fatal(err)
	}
	item, err := s.SendMessage(ctx, chatapi.NewMessage{AgentID: "a", Owner: "owner", By: "owner", Text: "start"})
	if err != nil {
		t.Fatal(err)
	}
	runs, err := s.Runs(ctx, 0)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	firstRun := runs[0]
	for _, text := range []string{"first?", "second?"} {
		if _, err = s.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "a", AgentName: "A", Owner: "owner", Text: text, Origin: chatapi.Origin{TaskID: firstRun.ID}}); err != nil {
			t.Fatal(err)
		}
	}
	questions, err := s.List(ctx, chatapi.Filter{Owner: "owner"})
	if err != nil || len(questions.Questions) != 2 {
		t.Fatalf("questions=%+v err=%v", questions, err)
	}
	for _, q := range questions.Questions {
		if _, err = s.AnswerQuestion(ctx, q.ID, chatapi.Answer{Text: "answer", By: "owner", Channel: chatapi.ChannelWeb}); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.FinishRun(ctx, firstRun.ID, chatapi.RunResult{Outcome: chatapi.RunSucceeded, Handoff: "ignored"}); err != nil {
		t.Fatal(err)
	}
	first, err := s.Runs(ctx, 0)
	if err != nil || len(first) != 1 || first[0].Question == nil || first[0].Question.ID != questions.Questions[1].ID {
		t.Fatalf("first followup=%+v err=%v", first, err)
	}
	if err = s.UpdateRun(ctx, first[0].ID, chatapi.RunUpdate{State: chatapi.RunAccepted}); err != nil {
		t.Fatal(err)
	}
	if err = s.FinishRun(ctx, first[0].ID, chatapi.RunResult{Outcome: chatapi.RunSucceeded, Handoff: "one"}); err != nil {
		t.Fatal(err)
	}
	second, err := s.Runs(ctx, 0)
	if err != nil || len(second) != 1 || second[0].Question == nil || second[0].Question.ID != questions.Questions[0].ID {
		t.Fatalf("second followup=%+v err=%v", second, err)
	}
	if err = s.UpdateRun(ctx, second[0].ID, chatapi.RunUpdate{State: chatapi.RunAccepted}); err != nil {
		t.Fatal(err)
	}
	if item.ConversationID != first[0].ConversationID {
		t.Fatal("followup changed conversation")
	}
}

func TestConversationRunsSurviveStoreRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.db")
	s, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var directory []chatapi.DirectoryAgent
	for _, id := range []string{"a1", "a2", "a3", "a4"} {
		directory = append(directory, chatapi.DirectoryAgent{ID: id, Name: id, Owner: "owner", State: chatapi.DirectoryRunning})
	}
	if err = s.PutDirectory(ctx, directory); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a1", "a2", "a3", "a4"} {
		if _, err = s.SendMessage(ctx, chatapi.NewMessage{AgentID: id, Owner: "owner", By: "owner", Text: id}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.SendMessage(ctx, chatapi.NewMessage{AgentID: "a1", Owner: "owner", By: "owner", Text: "still waiting"}); err != nil {
		t.Fatal(err)
	}
	runs, err := s.Runs(ctx, 0)
	if err != nil || len(runs) != 4 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	if err = s.UpdateRun(ctx, runs[1].ID, chatapi.RunUpdate{State: chatapi.RunAccepted}); err != nil {
		t.Fatal(err)
	}
	if err = s.UpdateRun(ctx, runs[2].ID, chatapi.RunUpdate{State: chatapi.RunStarted}); err != nil {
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
	active, err := s.ActiveRuns(ctx)
	if err != nil || len(active) != 2 { // the two others were only handed out
		t.Fatalf("active=%+v err=%v", active, err)
	}
	var runStates int
	if err = s.db.QueryRow(`SELECT count(*) FROM conversation_runs WHERE state IN ('leased','accepted','started')`).Scan(&runStates); err != nil || runStates != 4 {
		t.Fatalf("run states=%d err=%v", runStates, err)
	}
	var waiting int
	if err = s.db.QueryRow(`SELECT count(*) FROM conversation_items WHERE text='still waiting' AND state='waiting'`).Scan(&waiting); err != nil || waiting != 1 {
		t.Fatalf("waiting=%d err=%v", waiting, err)
	}
}

func TestResendRejectedAndNewestFailedMessageUsesNewRunID(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	if err := s.PutDirectory(ctx, []chatapi.DirectoryAgent{{ID: "a", Name: "A", Owner: "owner", State: chatapi.DirectoryRunning}}); err != nil {
		t.Fatal(err)
	}
	item, err := s.SendMessage(ctx, chatapi.NewMessage{AgentID: "a", Owner: "owner", By: "owner", Text: "retry"})
	if err != nil {
		t.Fatal(err)
	}
	runs, err := s.Runs(ctx, 0)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	first := runs[0].ID
	if err = s.UpdateRun(ctx, first, chatapi.RunUpdate{State: chatapi.RunRejected, Detail: "not started"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Resend(ctx, item.ID); err != nil {
		t.Fatal(err)
	}
	runs, err = s.Runs(ctx, 0)
	if err != nil || len(runs) != 1 || runs[0].ID == first {
		t.Fatalf("resent runs=%+v err=%v", runs, err)
	}
	second := runs[0].ID
	if err = s.FinishRun(ctx, second, chatapi.RunResult{Outcome: chatapi.RunFailed, Reason: "agent failed"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Resend(ctx, item.ID); err != nil {
		t.Fatal(err)
	}
	runs, err = s.Runs(ctx, 0)
	if err != nil || len(runs) != 1 || runs[0].ID == second {
		t.Fatalf("failed resend runs=%+v err=%v", runs, err)
	}
}

func TestConversationPerformanceAtScale(t *testing.T) {
	s, _ := testStore(t)
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for conv := 1; conv <= 1000; conv++ {
		if _, err = tx.Exec(`INSERT INTO conversations(id,agent_id,agent_name,owner,title,state,created_at,updated_at) VALUES(?, 'a','A','owner','title','done',100,100)`, conv); err != nil {
			t.Fatal(err)
		}
		for item := 1; item <= 50; item++ {
			if _, err = tx.Exec(`INSERT INTO conversation_items(conversation_id,kind,text,at) VALUES(?,'reply','reply',?)`, conv, item); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	page, err := s.Threads(context.Background(), chatapi.ThreadFilter{Owner: "owner", Limit: 50})
	elapsed := time.Since(start)
	if err != nil || len(page.Recent) != 50 || elapsed >= 50*time.Millisecond {
		t.Fatalf("Threads returned %d in %s: %v", len(page.Recent), elapsed, err)
	}
	start = time.Now()
	detail, err := s.GetConversation(context.Background(), 1000, 0, 0)
	elapsed = time.Since(start)
	if err != nil || len(detail.Items) != 50 || elapsed >= 50*time.Millisecond {
		t.Fatalf("GetConversation returned %d in %s: %v", len(detail.Items), elapsed, err)
	}
}

func TestExportImportRoundTrip(t *testing.T) {
	s, _ := testStore(t)
	q := ask(t, s)
	link := ChannelLink{Channel: "telegram", ExternalUserID: "tg-owner", Owner: "local:owner", DisplayName: "Owner", LinkedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	if err := s.PutLink(context.Background(), link); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AnswerQuestion(context.Background(), q.ID, chatapi.Answer{Text: "answer", By: "owner", Channel: chatapi.ChannelWeb}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSettings(context.Background(), chatapi.Settings{HistoryDays: 44}); err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	if err := s.Export(context.Background(), &data); err != nil {
		t.Fatal(err)
	}
	dst, err := Open(filepath.Join(t.TempDir(), "copy.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Shutdown()
	if err := dst.Import(context.Background(), &data); err != nil {
		t.Fatal(err)
	}
	got, err := dst.Get(context.Background(), q.ID)
	if err != nil || got.Answer == nil || got.Answer.Text != "answer" {
		t.Fatalf("question=%+v err=%v", got, err)
	}
	settings, err := dst.GetSettings(context.Background())
	if err != nil || settings.HistoryDays != 44 {
		t.Fatalf("settings=%+v err=%v", settings, err)
	}
	agents, err := dst.Agents(context.Background())
	if err != nil || len(agents) != 1 || agents[0].ID != "agent-a" {
		t.Fatalf("agents=%+v err=%v", agents, err)
	}
	links, err := dst.Links(context.Background(), "local:owner")
	if err != nil || len(links) != 1 || links[0].ExternalUserID != "tg-owner" {
		t.Fatalf("links=%+v err=%v", links, err)
	}
}

func TestTakeHidesOtherAgentsQuestion(t *testing.T) {
	s, _ := testStore(t)
	q := ask(t, s)
	if _, err := s.Take(context.Background(), q.ID, chatapi.Take{AgentID: "agent-b"}); !errors.Is(err, chatapi.ErrNotFound) {
		t.Fatalf("Take error=%v", err)
	}
	if _, err := s.AnswerQuestion(context.Background(), q.ID, chatapi.Answer{Text: "ok", By: "owner", Channel: chatapi.ChannelWeb}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Take(context.Background(), q.ID, chatapi.Take{AgentID: "agent-a"}); err != nil {
		t.Fatalf("owner Take error=%v", err)
	}
}

func TestParkWaitsUntilWaitSeconds(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "chat.db"), nil)
	defer s.Shutdown()
	q := ask(t, s)
	started := time.Now()
	got, err := s.Take(context.Background(), q.ID, chatapi.Take{AgentID: "agent-a", WaitSeconds: 1, Park: true})
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(started) < 900*time.Millisecond {
		t.Fatal("park returned before the poll wait elapsed")
	}
	if !got.Parked {
		t.Fatalf("question not parked: %+v", got)
	}
}

func TestTimedOutTakeKeepsWaiterGrace(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "chat.db"), nil)
	defer s.Shutdown()
	q := ask(t, s)
	if _, err := s.Take(context.Background(), q.ID, chatapi.Take{AgentID: "agent-a", WaitSeconds: 1}); err != nil {
		t.Fatal(err)
	}
	var waiting sql.NullString
	if err := s.db.QueryRow("SELECT waiting_until FROM questions WHERE id=?", q.ID).Scan(&waiting); err != nil {
		t.Fatal(err)
	}
	if !waiting.Valid {
		t.Fatal("timed out poll cleared the waiter grace")
	}
}

func TestDeliveriesLeasesOnlyPendingAndExpires(t *testing.T) {
	s, now := testStore(t)
	q := ask(t, s)
	if _, err := s.AnswerQuestion(context.Background(), q.ID, chatapi.Answer{Text: "answer", By: "owner", Channel: chatapi.ChannelWeb}); err != nil {
		t.Fatal(err)
	}
	first, err := s.Deliveries(context.Background(), 0)
	if err != nil || len(first) != 1 {
		t.Fatalf("first=%v err=%v", len(first), err)
	}
	second, err := s.Deliveries(context.Background(), 0)
	if err != nil || len(second) != 0 {
		t.Fatalf("second=%v err=%v", len(second), err)
	}
	*now = now.Add(time.Minute + time.Second)
	third, err := s.Deliveries(context.Background(), 0)
	if err != nil || len(third) != 1 {
		t.Fatalf("third=%v err=%v", len(third), err)
	}
	if err = s.Delivered(context.Background(), q.ID, chatapi.DeliveryResult{State: chatapi.DeliveryFailed}); err != nil {
		t.Fatal(err)
	}
	failed, err := s.Deliveries(context.Background(), 0)
	if err != nil || len(failed) != 0 {
		t.Fatalf("failed offered again: %v err=%v", len(failed), err)
	}
}

func TestDeliveryRetryDueAndLateResult(t *testing.T) {
	s, now := testStore(t)
	q := ask(t, s)
	if _, err := s.AnswerQuestion(context.Background(), q.ID, chatapi.Answer{Text: "answer", By: "owner", Channel: chatapi.ChannelWeb}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Deliveries(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Delivered(context.Background(), q.ID, chatapi.DeliveryResult{State: chatapi.DeliveryPending, RetryAfterSeconds: 60}); err != nil {
		t.Fatal(err)
	}
	due, err := s.Deliveries(context.Background(), 0)
	if err != nil || len(due) != 0 {
		t.Fatalf("early retry=%v err=%v", len(due), err)
	}
	*now = now.Add(time.Minute)
	due, err = s.Deliveries(context.Background(), 0)
	if err != nil || len(due) != 1 {
		t.Fatalf("due retry=%v err=%v", len(due), err)
	}
	if err = s.Delivered(context.Background(), q.ID, chatapi.DeliveryResult{State: chatapi.DeliveryDelivered}); err != nil {
		t.Fatal(err)
	}
	if err = s.Delivered(context.Background(), q.ID, chatapi.DeliveryResult{State: chatapi.DeliveryFailed, Detail: "late"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(context.Background(), q.ID)
	if err != nil || got.Delivery != chatapi.DeliveryDelivered {
		t.Fatalf("delivery=%v err=%v", got.Delivery, err)
	}
	if err = s.Delivered(context.Background(), 9999, chatapi.DeliveryResult{State: chatapi.DeliveryFailed}); !errors.Is(err, chatapi.ErrNotFound) {
		t.Fatalf("unknown id error=%v", err)
	}
}

func TestConversationExportImportKeepsSessionAndRejectsWaitingMessage(t *testing.T) {
	s, _ := testStore(t)
	if _, err := s.db.Exec(`INSERT INTO chat_directory(agent_id,name,owner,state) VALUES('agent-a','A','local:owner','running')`); err != nil {
		t.Fatal(err)
	}
	item, err := s.SendMessage(context.Background(), chatapi.NewMessage{AgentID: "agent-a", Owner: "local:owner", By: "local:owner", Text: "waiting message"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE conversations SET session_id='session-keep' WHERE id=?`, item.ConversationID); err != nil {
		t.Fatal(err)
	}
	if err = s.PutConversationSettings(context.Background(), chatapi.ConversationSettings{MaxRunsPerUser: 3, MaxRuns: 8, MessagesPerHour: 22, RunMinutes: 33}); err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	if err = s.Export(context.Background(), &data); err != nil {
		t.Fatal(err)
	}
	dst, err := Open(filepath.Join(t.TempDir(), "import.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Shutdown()
	if err = dst.Import(context.Background(), bytes.NewReader(data.Bytes())); err != nil {
		t.Fatal(err)
	}
	detail, err := dst.GetConversation(context.Background(), item.ConversationID, 0, 0)
	if err != nil || len(detail.Items) != 1 || detail.Items[0].State != chatapi.MessageRejected || detail.Items[0].Detail != "AgentHive was restored from a backup." {
		t.Fatalf("detail=%+v err=%v", detail, err)
	}
	var session string
	if err = dst.db.QueryRow(`SELECT session_id FROM conversations WHERE id=?`, item.ConversationID).Scan(&session); err != nil || session != "session-keep" {
		t.Fatalf("session=%q err=%v", session, err)
	}
	settings, err := dst.GetConversationSettings(context.Background())
	if err != nil || settings.MaxRunsPerUser != 3 || settings.MaxRuns != 8 || settings.RunMinutes != 33 {
		t.Fatalf("settings=%+v err=%v", settings, err)
	}
}

func TestPeerConversationExportImportPreservesPairAndClosesPendingWork(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	if err := s.PutConversationSettings(ctx, chatapi.ConversationSettings{MaxRunsPerUser: 5, MessagesPerHour: 60, RunMinutes: 60, MessagesBetweenAgents: 2}); err != nil {
		t.Fatal(err)
	}
	first, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{From: chatapi.Peer{AgentID: "a", AgentName: "A", Role: "reviewer"}, To: chatapi.Peer{AgentID: "b", AgentName: "B", Role: "developer"}, Owner: "owner", TeamID: "team", TeamName: "website", Origin: chatapi.Origin{SessionID: "from-session"}, Text: "First"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{From: chatapi.Peer{AgentID: "a", AgentName: "A", Role: "reviewer"}, To: chatapi.Peer{AgentID: "b", AgentName: "B", Role: "developer"}, Owner: "owner", TeamID: "team", TeamName: "website", Origin: chatapi.Origin{SessionID: "from-session"}, Text: "Second"})
	if err != nil || !second.Paused {
		t.Fatalf("second=%+v err=%v", second, err)
	}
	var data bytes.Buffer
	if err = s.Export(ctx, &data); err != nil {
		t.Fatal(err)
	}
	dst, err := Open(filepath.Join(t.TempDir(), "peer-import.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Shutdown()
	if err = dst.Import(ctx, bytes.NewReader(data.Bytes())); err != nil {
		t.Fatal(err)
	}
	detail, err := dst.GetConversation(ctx, first.Question.BetweenID, 0, 20)
	if err != nil || detail.Between == nil || detail.Between.From.Role != "reviewer" || detail.Between.To.Role != "developer" || !detail.Between.Paused || detail.Between.Messages != 2 || detail.Between.ClosedAt == nil || detail.Between.ClosedReason != restoredReason {
		t.Fatalf("detail=%+v err=%v", detail, err)
	}
	for _, id := range []int64{first.Question.ID, second.Question.ID} {
		q, e := dst.Get(ctx, id)
		if e != nil || q.Answer == nil || !q.Answer.Failed {
			t.Fatalf("question=%+v err=%v", q, e)
		}
	}
	settings, err := dst.GetConversationSettings(ctx)
	if err != nil || settings.MessagesBetweenAgents != 2 {
		t.Fatalf("settings=%+v err=%v", settings, err)
	}
}

func TestPeerConversationWithoutPendingWorkStaysOpenAfterImport(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	asked, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{From: chatapi.Peer{AgentID: "a", AgentName: "A"}, To: chatapi.Peer{AgentID: "b", AgentName: "B"}, Owner: "owner", TeamID: "team", TeamName: "website", Origin: chatapi.Origin{SessionID: "s"}, Text: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	runs, err := s.Runs(ctx, 0)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	if err = s.FinishRun(ctx, runs[0].ID, chatapi.RunResult{Outcome: chatapi.RunSucceeded, Handoff: "done"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Take(ctx, asked.Question.ID, chatapi.Take{AgentID: "a"}); err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	if err = s.Export(ctx, &data); err != nil {
		t.Fatal(err)
	}
	dst, err := Open(filepath.Join(t.TempDir(), "open-peer-import.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Shutdown()
	if err = dst.Import(ctx, bytes.NewReader(data.Bytes())); err != nil {
		t.Fatal(err)
	}
	c, err := dst.GetConversation(ctx, asked.Question.BetweenID, 0, 10)
	if err != nil || c.Between == nil || c.Between.ClosedAt != nil {
		t.Fatalf("restored conversation=%+v err=%v", c, err)
	}
}

func TestPeerImportDoesNotCloseConversationForOldFailure(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	one := rvAsk(t, s, rvA, rvB, chatapi.Origin{SessionID: "s"}, "first")
	r := rvStart(t, s, "b")
	if err := s.UpdateRun(ctx, r.ID, chatapi.RunUpdate{State: chatapi.RunRejected, Detail: "old failure"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Take(ctx, one.Question.ID, chatapi.Take{AgentID: "a"}); err != nil {
		t.Fatal(err)
	}
	two := rvAsk(t, s, rvA, rvB, chatapi.Origin{SessionID: "s"}, "second")
	r = rvStart(t, s, "b")
	if err := s.FinishRun(ctx, r.ID, chatapi.RunResult{Outcome: chatapi.RunSucceeded, Handoff: "good answer"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Take(ctx, two.Question.ID, chatapi.Take{AgentID: "a"}); err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	if err := s.Export(ctx, &data); err != nil {
		t.Fatal(err)
	}
	dst, err := Open(filepath.Join(t.TempDir(), "old-failure-import.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Shutdown()
	if err = dst.Import(ctx, bytes.NewReader(data.Bytes())); err != nil {
		t.Fatal(err)
	}
	c, err := dst.GetConversation(ctx, one.Question.BetweenID, 0, 20)
	if err != nil || c.Between == nil || c.Between.ClosedAt != nil {
		t.Fatalf("conversation=%+v err=%v", c, err)
	}
}

func TestCleanHistoryKeepsOldConversationWithOpenQuestion(t *testing.T) {
	s, now := testStore(t)
	id, err := s.SendMessage(context.Background(), chatapi.NewMessage{AgentID: "a", AgentName: "A", Owner: "owner", By: "owner", Text: "start"})
	if err != nil {
		t.Fatal(err)
	}
	runs, err := s.Runs(context.Background(), 0)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	if _, err = s.Ask(context.Background(), chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "a", AgentName: "A", Owner: "owner", Text: "need answer", Origin: chatapi.Origin{TaskID: runs[0].ID}}); err != nil {
		t.Fatal(err)
	}
	if err = s.FinishRun(context.Background(), runs[0].ID, chatapi.RunResult{Outcome: chatapi.RunSucceeded}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE conversations SET updated_at=1 WHERE id=?`, id.ConversationID); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(100 * 24 * time.Hour)
	if err = s.CleanHistory(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err = s.GetConversation(context.Background(), id.ConversationID, 0, 10); err != nil {
		t.Fatalf("conversation with open question deleted: %v", err)
	}
}

func TestImportRejectsTruncatedExport(t *testing.T) {
	s, _ := testStore(t)
	if err := s.Import(context.Background(), strings.NewReader("{\"version\":1,\"type\":\"header\"}\n")); err == nil {
		t.Fatal("truncated export accepted")
	}
}

func TestImportAcceptsVersion1Format(t *testing.T) {
	s, _ := testStore(t)
	legacy := strings.Join([]string{`{"version":1,"type":"header"}`, `{"version":1,"type":"agent","agent":{"id":"legacy","name":"Legacy","owner":"owner"}}`, `{"version":1,"type":"settings","settings":{"historyDays":44}}`, `{"version":1,"type":"complete"}`}, "\n")
	if err := s.Import(context.Background(), strings.NewReader(legacy)); err != nil {
		t.Fatal(err)
	}
	settings, err := s.GetSettings(context.Background())
	if err != nil || settings.HistoryDays != 44 {
		t.Fatalf("settings=%+v err=%v", settings, err)
	}
}

func TestOpenRefusesNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "newer.db")
	s, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("PRAGMA user_version=99"); err != nil {
		t.Fatal(err)
	}
	s.Shutdown()
	if _, err = Open(path, nil); err == nil || !strings.Contains(err.Error(), "newer than supported") {
		t.Fatalf("Open error=%v", err)
	}
}
