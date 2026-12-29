package chatstore

import (
	"context"
	"errors"
	"path/filepath"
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
