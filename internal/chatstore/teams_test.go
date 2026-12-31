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
	if _, err = s.AnswerQuestion(ctx, asked.Question.ID, chatapi.Answer{Text: "Looks good", By: "developer", Channel: chatapi.ChannelAgent}); err != nil {
		t.Fatal(err)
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
