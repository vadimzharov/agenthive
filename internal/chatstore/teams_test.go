package chatstore

import (
	"context"
	"testing"
	"time"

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

func TestPairLimitPausesQueuedMessagesAndContinueReleasesThem(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`UPDATE settings SET value='2' WHERE key='messagesBetweenAgents'`); err != nil {
		t.Fatal(err)
	}
	input := func(text string) chatapi.NewAgentQuestion {
		return chatapi.NewAgentQuestion{From: chatapi.Peer{AgentID: "a", AgentName: "A", Role: "reviewer"}, To: chatapi.Peer{AgentID: "b", AgentName: "B", Role: "developer"}, Owner: "owner", TeamID: "team", TeamName: "website", Text: text}
	}
	if _, err := s.AskAgent(ctx, input("one")); err != nil {
		t.Fatal(err)
	}
	second, err := s.AskAgent(ctx, input("two"))
	if err != nil || !second.Paused {
		t.Fatalf("second=%+v err=%v", second, err)
	}
	runs, err := s.Runs(ctx, 0)
	if err != nil || len(runs) != 0 {
		t.Fatalf("paused runs=%+v err=%v", runs, err)
	}
	continued, err := s.ContinueConversation(ctx, second.Question.BetweenID)
	if err != nil || continued.Between == nil || continued.Between.Paused || continued.Between.Messages != 0 {
		t.Fatalf("continued=%+v err=%v", continued, err)
	}
	runs, err = s.Runs(ctx, 0)
	if err != nil || len(runs) != 1 {
		t.Fatalf("released runs=%+v err=%v", runs, err)
	}
}

func TestPauseAndStopConversation(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	asked, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{From: chatapi.Peer{AgentID: "a", AgentName: "A", Role: "reviewer"}, To: chatapi.Peer{AgentID: "b", AgentName: "B", Role: "developer"}, Owner: "owner", TeamID: "team", TeamName: "website", Text: "Review"})
	if err != nil {
		t.Fatal(err)
	}
	paused, err := s.PauseConversation(ctx, asked.Question.BetweenID)
	if err != nil || paused.Between == nil || !paused.Between.PausedByOwner {
		t.Fatalf("paused=%+v err=%v", paused, err)
	}
	runs, err := s.Runs(ctx, 0)
	if err != nil || len(runs) != 0 {
		t.Fatalf("paused runs=%+v err=%v", runs, err)
	}
	if _, err = s.ContinueConversation(ctx, asked.Question.BetweenID); err != nil {
		t.Fatal(err)
	}
	runs, err = s.Runs(ctx, 0)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	if err = s.UpdateRun(ctx, runs[0].ID, chatapi.RunUpdate{State: chatapi.RunStarted}); err != nil {
		t.Fatal(err)
	}
	active, err := s.StopConversation(ctx, asked.Question.BetweenID)
	if err != nil || len(active) != 1 || active[0].AgentID != "b" {
		t.Fatalf("active=%+v err=%v", active, err)
	}
	q, err := s.Get(ctx, asked.Question.ID)
	if err != nil || q.Answer == nil || q.Answer.Text != "Your owner stopped this conversation." {
		t.Fatalf("question=%+v err=%v", q, err)
	}
}

func TestPutTeamsRefreshesRolesAndClosesRemovedMember(t *testing.T) {
	s, now := testStore(t)
	ctx := context.Background()
	asked, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{From: chatapi.Peer{AgentID: "a", AgentName: "A", Role: "reviewer"}, To: chatapi.Peer{AgentID: "b", AgentName: "B", Role: "developer"}, Owner: "owner", TeamID: "team", TeamName: "website", Text: "Review"})
	if err != nil {
		t.Fatal(err)
	}
	team := chatapi.TeamAgents{ID: "team", Name: "site", Owner: "owner", Agents: []chatapi.Peer{{AgentID: "a", AgentName: "A2", Role: "lead"}, {AgentID: "b", AgentName: "B2", Role: "builder"}}}
	if err = s.PutTeams(ctx, []chatapi.TeamAgents{team}, *now); err != nil {
		t.Fatal(err)
	}
	c, err := s.GetConversation(ctx, asked.Question.BetweenID, 0, 10)
	if err != nil || c.Between == nil || c.Between.TeamName != "site" || c.Between.From.Role != "lead" || c.Between.To.AgentName != "B2" {
		t.Fatalf("conversation=%+v err=%v", c, err)
	}
	team.Agents = team.Agents[:1]
	if err = s.PutTeams(ctx, []chatapi.TeamAgents{team}, *now); err != nil {
		t.Fatal(err)
	}
	c, err = s.GetConversation(ctx, asked.Question.BetweenID, 0, 10)
	if err != nil || c.Between == nil || c.Between.ClosedAt == nil || c.Between.ClosedReason != "B2 left the team site." {
		t.Fatalf("closed=%+v err=%v", c, err)
	}
	q, err := s.Get(ctx, asked.Question.ID)
	if err != nil || q.Answer == nil || !q.Answer.Failed {
		t.Fatalf("question=%+v err=%v", q, err)
	}
}

func TestPutTeamsLeavesConversationChangedAfterReadAlone(t *testing.T) {
	s, now := testStore(t)
	ctx := context.Background()
	asked, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{From: chatapi.Peer{AgentID: "a", AgentName: "A", Role: "reviewer"}, To: chatapi.Peer{AgentID: "b", AgentName: "B", Role: "developer"}, Owner: "owner", TeamID: "team", TeamName: "website", Text: "Review"})
	if err != nil {
		t.Fatal(err)
	}
	team := chatapi.TeamAgents{ID: "other", Name: "other", Owner: "owner"}
	if err = s.PutTeams(ctx, []chatapi.TeamAgents{team}, now.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	c, err := s.GetConversation(ctx, asked.Question.BetweenID, 0, 10)
	if err != nil || c.Between == nil || c.Between.ClosedAt != nil {
		t.Fatalf("conversation=%+v err=%v", c, err)
	}
}

func TestAgentOwnerChangeClosesPeerConversationWithoutMovingOwner(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	asked, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{From: chatapi.Peer{AgentID: "a", AgentName: "A", Role: "reviewer"}, To: chatapi.Peer{AgentID: "b", AgentName: "B", Role: "developer"}, Owner: "owner", TeamID: "team", TeamName: "website", Text: "Review"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.UpdateAgent(ctx, "b", "B", "new-owner"); err != nil {
		t.Fatal(err)
	}
	c, err := s.GetConversation(ctx, asked.Question.BetweenID, 0, 10)
	if err != nil || c.Owner != "owner" || c.Between == nil || c.Between.ClosedAt == nil {
		t.Fatalf("conversation=%+v err=%v", c, err)
	}
}

func TestDeleteAgentKeepsConversationUntilBothAgentsAreGone(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	asked, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{From: chatapi.Peer{AgentID: "a", AgentName: "A", Role: "reviewer"}, To: chatapi.Peer{AgentID: "b", AgentName: "B", Role: "developer"}, Owner: "owner", TeamID: "team", TeamName: "website", Text: "Review"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteAgent(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	c, err := s.GetConversation(ctx, asked.Question.BetweenID, 0, 10)
	if err != nil || c.Between == nil || c.Between.ClosedAt == nil {
		t.Fatalf("conversation after first delete=%+v err=%v", c, err)
	}
	if _, err = s.Get(ctx, asked.Question.ID); err != nil {
		t.Fatalf("peer question was deleted: %v", err)
	}
	if err = s.DeleteAgent(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.GetConversation(ctx, asked.Question.BetweenID, 0, 10); err == nil {
		t.Fatal("conversation remained after both agents were deleted")
	}
}

func TestThreadStateAndFilterIncludePeerAndPausedConversations(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	asked, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{From: chatapi.Peer{AgentID: "a", AgentName: "A", Role: "reviewer"}, To: chatapi.Peer{AgentID: "b", AgentName: "B", Role: "developer"}, Owner: "owner", TeamID: "team", TeamName: "website", Text: "Review"})
	if err != nil {
		t.Fatal(err)
	}
	detail, err := s.GetConversation(ctx, asked.Question.BetweenID, 0, 10)
	if err != nil || detail.State != chatapi.ThreadWaiting {
		t.Fatalf("detail=%+v err=%v", detail, err)
	}
	page, err := s.Threads(ctx, chatapi.ThreadFilter{Owner: "owner", AgentID: "a"})
	if err != nil || len(page.Recent) != 1 || page.Recent[0].ID != asked.Question.BetweenID {
		t.Fatalf("from threads=%+v err=%v", page, err)
	}
	if _, err = s.db.Exec(`UPDATE settings SET value='1' WHERE key='messagesBetweenAgents'`); err != nil {
		t.Fatal(err)
	}
	second, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{From: chatapi.Peer{AgentID: "a", AgentName: "A", Role: "reviewer"}, To: chatapi.Peer{AgentID: "b", AgentName: "B", Role: "developer"}, Owner: "owner", TeamID: "team", TeamName: "website", Text: "Review another"})
	if err != nil || !second.Paused {
		t.Fatalf("second=%+v err=%v", second, err)
	}
	detail, err = s.GetConversation(ctx, second.Question.BetweenID, 0, 10)
	if err != nil || detail.State != chatapi.ThreadPaused {
		t.Fatalf("paused detail=%+v err=%v", detail, err)
	}
	page, err = s.Threads(ctx, chatapi.ThreadFilter{Owner: "owner", AgentID: "a"})
	if err != nil || len(page.Waiting) != 1 || page.Waiting[0].State != chatapi.ThreadPaused {
		t.Fatalf("waiting threads=%+v err=%v", page, err)
	}
	n, err := s.CountOpen(ctx, "owner")
	if err != nil || n != 1 {
		t.Fatalf("count open=%d err=%v", n, err)
	}
}

func TestPeerQuestionAndOutcomeNeverQueueTelegram(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`INSERT INTO channel_links(channel,external_user_id,owner,display_name,linked_at) VALUES('telegram','tg-user','owner','Owner',1)`); err != nil {
		t.Fatal(err)
	}
	asked, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{From: chatapi.Peer{AgentID: "a", AgentName: "A", Role: "reviewer"}, To: chatapi.Peer{AgentID: "b", AgentName: "B", Role: "developer"}, Owner: "owner", TeamID: "team", TeamName: "website", Text: "Review"})
	if err != nil {
		t.Fatal(err)
	}
	runs, err := s.Runs(ctx, 0)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	if err = s.FinishRun(ctx, runs[0].ID, chatapi.RunResult{Outcome: chatapi.RunSucceeded, Handoff: "Done"}); err != nil {
		t.Fatal(err)
	}
	var outbox, messages int
	if err = s.db.QueryRow(`SELECT count(*) FROM channel_outbox`).Scan(&outbox); err != nil {
		t.Fatal(err)
	}
	if err = s.db.QueryRow(`SELECT count(*) FROM channel_messages WHERE question_id=?`, asked.Question.ID).Scan(&messages); err != nil {
		t.Fatal(err)
	}
	if outbox != 0 || messages != 0 {
		t.Fatalf("outbox=%d question messages=%d", outbox, messages)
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
