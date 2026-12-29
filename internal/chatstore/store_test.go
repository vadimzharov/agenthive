package chatstore

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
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

func TestImportRejectsTruncatedExport(t *testing.T) {
	s, _ := testStore(t)
	if err := s.Import(context.Background(), strings.NewReader("{\"version\":1,\"type\":\"header\"}\n")); err == nil {
		t.Fatal("truncated export accepted")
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
