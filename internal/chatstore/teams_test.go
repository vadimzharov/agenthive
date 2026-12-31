package chatstore

import (
	"context"
	"testing"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

func TestAskAgentCreatesPeerQuestionAndRoutesRunToTarget(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	asked, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{
		From:  chatapi.Peer{AgentID: "architect", AgentName: "Architect", Role: "architect"},
		To:    chatapi.Peer{AgentID: "developer", AgentName: "Developer", Role: "developer"},
		Owner: "owner", TeamID: "team-1", TeamName: "website",
		Origin: chatapi.Origin{SessionID: "architect-session"}, Text: "Review the approach",
	})
	if err != nil {
		t.Fatal(err)
	}
	if asked.Question.AgentID != "architect" || asked.Question.To == nil || asked.Question.To.AgentID != "developer" || asked.Question.BetweenID == 0 || asked.Paused {
		t.Fatalf("asked=%+v", asked)
	}
	if _, err = s.db.Exec(`UPDATE conversations SET session_id='developer-session' WHERE id=?`, asked.Question.BetweenID); err != nil {
		t.Fatal(err)
	}
	runs, err := s.Runs(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("runs=%+v", runs)
	}
	run := runs[0]
	if run.AgentID != "developer" || run.AgentName != "Developer" || run.SessionID != "developer-session" || run.Between == nil || run.Between.From.AgentID != "architect" || run.Between.To.AgentID != "developer" {
		t.Fatalf("run=%+v", run)
	}
	if err = s.FinishRun(ctx, run.ID, chatapi.RunResult{Outcome: chatapi.RunSucceeded, Handoff: "Looks good"}); err != nil {
		t.Fatal(err)
	}
	answered, err := s.Get(ctx, asked.Question.ID)
	if err != nil || answered.Answer == nil || answered.Answer.Text != "Looks good" || answered.Answer.By != "developer" {
		t.Fatalf("answered=%+v err=%v", answered, err)
	}
	runs, err = s.Runs(ctx, 0)
	if err != nil || len(runs) != 1 {
		t.Fatalf("answer runs=%+v err=%v", runs, err)
	}
	answerRun := runs[0]
	if answerRun.AgentID != "architect" || answerRun.SessionID != "architect-session" || !answerRun.SeparateSession {
		t.Fatalf("answer run=%+v", answerRun)
	}
}

func TestFailedPeerRunAnswersQuestionOnce(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	asked, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{
		From:  chatapi.Peer{AgentID: "a", AgentName: "A", Role: "reviewer"},
		To:    chatapi.Peer{AgentID: "b", AgentName: "B", Role: "developer"},
		Owner: "owner", TeamID: "team", TeamName: "website", Text: "Review this",
	})
	if err != nil {
		t.Fatal(err)
	}
	runs, err := s.Runs(ctx, 0)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	if err = s.FinishRun(ctx, runs[0].ID, chatapi.RunResult{Outcome: chatapi.RunFailed, Reason: "agent stopped"}); err != nil {
		t.Fatal(err)
	}
	q, err := s.Get(ctx, asked.Question.ID)
	if err != nil || q.Answer == nil || !q.Answer.Failed || q.Answer.Text != "developer (B) didn't answer: agent stopped" || q.Status != chatapi.StatusAnswered {
		t.Fatalf("question=%+v err=%v", q, err)
	}
	if err = s.FinishRun(ctx, runs[0].ID, chatapi.RunResult{Outcome: chatapi.RunFailed, Reason: "duplicate"}); err != nil {
		t.Fatal(err)
	}
	again, err := s.Get(ctx, asked.Question.ID)
	if err != nil || again.Answer == nil || again.Answer.Text != q.Answer.Text {
		t.Fatalf("question after duplicate=%+v err=%v", again, err)
	}
}

func TestRejectedAndCancelledPeerMessagesAnswerQuestion(t *testing.T) {
	for _, end := range []string{"rejected", "cancelled"} {
		t.Run(end, func(t *testing.T) {
			s, _ := testStore(t)
			ctx := context.Background()
			asked, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{
				From:  chatapi.Peer{AgentID: "a", AgentName: "A", Role: "reviewer"},
				To:    chatapi.Peer{AgentID: "b", AgentName: "B", Role: "developer"},
				Owner: "owner", TeamID: "team", TeamName: "website", Text: "Review this",
			})
			if err != nil {
				t.Fatal(err)
			}
			if end == "cancelled" {
				if _, err = s.CancelMessage(ctx, func() int64 { return questionItem(t, s, asked.Question.BetweenID) }()); err != nil {
					t.Fatal(err)
				}
			} else {
				runs, runErr := s.Runs(ctx, 0)
				if runErr != nil || len(runs) != 1 {
					t.Fatalf("runs=%+v err=%v", runs, runErr)
				}
				if err = s.UpdateRun(ctx, runs[0].ID, chatapi.RunUpdate{State: chatapi.RunRejected, Detail: "agent stopped"}); err != nil {
					t.Fatal(err)
				}
			}
			q, err := s.Get(ctx, asked.Question.ID)
			if err != nil || q.Answer == nil || !q.Answer.Failed {
				t.Fatalf("question=%+v err=%v", q, err)
			}
		})
	}
}

func TestDismissedPeerQuestionBecomesFailedAnswer(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	asked, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{
		From:  chatapi.Peer{AgentID: "a", AgentName: "A", Role: "reviewer"},
		To:    chatapi.Peer{AgentID: "b", AgentName: "B", Role: "developer"},
		Owner: "owner", TeamID: "team", TeamName: "website", Text: "Review this",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Close(ctx, asked.Question.ID); err != nil {
		t.Fatal(err)
	}
	q, err := s.Get(ctx, asked.Question.ID)
	if err != nil || q.Answer == nil || !q.Answer.Failed {
		t.Fatalf("question=%+v err=%v", q, err)
	}
}

func questionItem(t *testing.T, s *Store, conversationID int64) int64 {
	t.Helper()
	var id int64
	if err := s.db.QueryRow(`SELECT id FROM conversation_items WHERE conversation_id=? AND kind='message'`, conversationID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}
