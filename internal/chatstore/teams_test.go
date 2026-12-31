package chatstore

import (
	"context"
	"errors"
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
	if asked.Question.Delivery != chatapi.DeliveryNone {
		t.Fatalf("open peer delivery=%s", asked.Question.Delivery)
	}
	detail, err := s.GetConversation(ctx, asked.Question.BetweenID, 0, 10)
	if err != nil || len(detail.Items) != 1 || detail.Items[0].By != "architect" || detail.Items[0].AgentID != "architect" {
		t.Fatalf("peer item=%+v err=%v", detail, err)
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
	if err = s.UpdateRun(ctx, run.ID, chatapi.RunUpdate{State: chatapi.RunStarted}); err != nil {
		t.Fatal(err)
	}
	if err = s.FinishRun(ctx, run.ID, chatapi.RunResult{Outcome: chatapi.RunSucceeded, Handoff: "Looks good"}); err != nil {
		t.Fatal(err)
	}
	answered, err := s.Get(ctx, asked.Question.ID)
	if err != nil || answered.Answer == nil || answered.Answer.Text != "Looks good" || answered.Answer.By != "developer" {
		t.Fatalf("answered=%+v err=%v", answered, err)
	}
	deliveries, err := s.Deliveries(ctx, 0)
	if err != nil || len(deliveries) != 1 || deliveries[0].ID != asked.Question.ID {
		t.Fatalf("deliveries=%+v err=%v", deliveries, err)
	}
	answer, err := s.Take(ctx, asked.Question.ID, chatapi.Take{AgentID: "architect"})
	if err != nil || answer.Answer == nil || answer.Answer.Text != "Looks good" {
		t.Fatalf("answer=%+v err=%v", answer, err)
	}
	runs, err = s.Runs(ctx, 0)
	if err != nil || len(runs) != 0 {
		t.Fatalf("unexpected asker run=%+v err=%v", runs, err)
	}
}

func TestAskFromOwnerRunContinuesOwnerConversationWithItsSession(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	message, err := s.SendMessage(ctx, chatapi.NewMessage{AgentID: "a", AgentName: "A", Owner: "owner", By: "owner", Text: "Start work"})
	if err != nil {
		t.Fatal(err)
	}
	ownerRuns, err := s.Runs(ctx, 0)
	if err != nil || len(ownerRuns) != 1 {
		t.Fatalf("owner runs=%+v err=%v", ownerRuns, err)
	}
	if err = s.UpdateRun(ctx, ownerRuns[0].ID, chatapi.RunUpdate{State: chatapi.RunStarted}); err != nil {
		t.Fatal(err)
	}
	asked, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{From: chatapi.Peer{AgentID: "a", AgentName: "A", Role: "architect"}, To: chatapi.Peer{AgentID: "b", AgentName: "B", Role: "developer"}, Owner: "owner", TeamID: "team", TeamName: "website", Origin: chatapi.Origin{TaskID: ownerRuns[0].ID}, Text: "Review this"})
	if err != nil || asked.Question.Origin.ConversationID != message.ConversationID || asked.SeparateSession {
		t.Fatalf("asked=%+v err=%v", asked, err)
	}
	if err = s.FinishRun(ctx, ownerRuns[0].ID, chatapi.RunResult{Outcome: chatapi.RunSucceeded, Handoff: "Asked teammate", SessionID: "owner-session"}); err != nil {
		t.Fatal(err)
	}
	detail, err := s.GetConversation(ctx, message.ConversationID, 0, 10)
	if err != nil || len(detail.Items) != 2 || detail.Items[1].Kind != chatapi.ItemQuestion {
		t.Fatalf("owner detail=%+v err=%v", detail, err)
	}
	if detail.Items[1].Run == nil || detail.Items[1].AgentID != "a" {
		t.Fatalf("owner question item=%+v", detail.Items[1])
	}
	peerRuns, err := s.Runs(ctx, 0)
	if err != nil || len(peerRuns) != 1 || peerRuns[0].AgentID != "b" {
		t.Fatalf("peer runs=%+v err=%v", peerRuns, err)
	}
	if err = s.UpdateRun(ctx, peerRuns[0].ID, chatapi.RunUpdate{State: chatapi.RunStarted}); err != nil {
		t.Fatal(err)
	}
	if err = s.FinishRun(ctx, peerRuns[0].ID, chatapi.RunResult{Outcome: chatapi.RunSucceeded, Handoff: "Reviewed", SessionID: "b-session"}); err != nil {
		t.Fatal(err)
	}
	answerRuns, err := s.Runs(ctx, 0)
	if err != nil || len(answerRuns) != 1 || answerRuns[0].AgentID != "a" || answerRuns[0].ConversationID != message.ConversationID || answerRuns[0].SessionID != "owner-session" || answerRuns[0].SeparateSession {
		t.Fatalf("answer runs=%+v err=%v", answerRuns, err)
	}
}

func TestPeerAskBackAndSessionOriginReuse(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	from := chatapi.Peer{AgentID: "a", AgentName: "A", Role: "architect"}
	to := chatapi.Peer{AgentID: "b", AgentName: "B", Role: "developer"}
	first, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{From: from, To: to, Owner: "owner", TeamID: "team", TeamName: "website", Origin: chatapi.Origin{SessionID: "a-terminal"}, Text: "First"})
	if err != nil || first.SeparateSession {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	repeated, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{From: from, To: to, Owner: "owner", TeamID: "team", TeamName: "website", Origin: chatapi.Origin{SessionID: "a-terminal"}, Text: "First"})
	if err != nil || repeated.Question.ID != first.Question.ID {
		t.Fatalf("repeated=%+v err=%v", repeated, err)
	}
	second, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{From: from, To: to, Owner: "owner", TeamID: "team", TeamName: "website", Origin: chatapi.Origin{SessionID: "a-terminal"}, Text: "Second"})
	if err != nil || second.Question.BetweenID != first.Question.BetweenID {
		t.Fatalf("second=%+v err=%v", second, err)
	}
	newConversation, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{From: from, To: to, Owner: "owner", TeamID: "team", TeamName: "website", Origin: chatapi.Origin{SessionID: "a-terminal"}, Text: "New thread", New: true})
	if err != nil || newConversation.Question.BetweenID == first.Question.BetweenID {
		t.Fatalf("new=%+v err=%v", newConversation, err)
	}
	runs, err := s.Runs(ctx, 0)
	if err != nil || len(runs) != 1 {
		t.Fatalf("target runs=%+v err=%v", runs, err)
	}
	var bRun chatapi.Run
	for _, run := range runs {
		if run.AgentID == "b" && run.ConversationID == first.Question.BetweenID {
			bRun = run
		}
	}
	if bRun.ID == "" {
		t.Fatalf("target run missing: %+v", runs)
	}
	if err = s.UpdateRun(ctx, bRun.ID, chatapi.RunUpdate{State: chatapi.RunStarted}); err != nil {
		t.Fatal(err)
	}
	back, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{From: to, To: from, Owner: "owner", TeamID: "team", TeamName: "website", Origin: chatapi.Origin{TaskID: bRun.ID}, Text: "Need one detail"})
	if err != nil || back.Question.BetweenID != first.Question.BetweenID || !back.SeparateSession {
		t.Fatalf("back=%+v err=%v", back, err)
	}
	if err = s.FinishRun(ctx, bRun.ID, chatapi.RunResult{Outcome: chatapi.RunSucceeded, Handoff: "Asked back", SessionID: "b-session"}); err != nil {
		t.Fatal(err)
	}
	runs, err = s.Runs(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, run := range runs {
		if run.AgentID == "a" && run.ConversationID == first.Question.BetweenID && !run.SeparateSession {
			t.Fatalf("ask-back run lost SeparateSession: %+v", run)
		}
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
	if err != nil || q.Answer == nil || !q.Answer.Failed || q.Answer.Text != "agent stopped" || q.Status != chatapi.StatusAnswered {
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

// The owner reads "You stopped it" at the run, the agent that asked must not.
func TestStoppedPeerRunTellsTheAskerWhoStoppedIt(t *testing.T) {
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
	if err = s.FinishRun(ctx, runs[0].ID, chatapi.RunResult{Outcome: chatapi.RunCancelled, Reason: "You stopped it before the agent started."}); err != nil {
		t.Fatal(err)
	}
	q, err := s.Get(ctx, asked.Question.ID)
	if err != nil || q.Answer == nil || !q.Answer.Failed || q.Answer.Text != "Your owner stopped it before the agent started." {
		t.Fatalf("question=%+v err=%v", q, err)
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

func TestDeletingPeerConversationFailsAndPreservesTerminalQuestion(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	asked, err := s.AskAgent(ctx, chatapi.NewAgentQuestion{From: chatapi.Peer{AgentID: "a", AgentName: "A", Role: "reviewer"}, To: chatapi.Peer{AgentID: "b", AgentName: "B", Role: "developer"}, Owner: "owner", TeamID: "team", TeamName: "website", Origin: chatapi.Origin{SessionID: "terminal"}, Text: "Review"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteConversation(ctx, asked.Question.BetweenID); err != nil {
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
	if _, err = s.StopConversation(ctx, asked.Question.BetweenID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AskAgent(ctx, chatapi.NewAgentQuestion{From: chatapi.Peer{AgentID: "b", AgentName: "B", Role: "developer"}, To: chatapi.Peer{AgentID: "a", AgentName: "A", Role: "reviewer"}, Owner: "owner", TeamID: "team", TeamName: "website", Origin: chatapi.Origin{TaskID: runs[0].ID}, Text: "Too late"}); !errors.Is(err, chatapi.ErrConversationClosed) {
		t.Fatalf("closed source run error=%v", err)
	}
	active, err := s.ActiveRuns(ctx)
	if err != nil || len(active) != 1 || active[0].AgentID != "b" {
		t.Fatalf("active=%+v err=%v", active, err)
	}
	q, err := s.Get(ctx, asked.Question.ID)
	if err != nil || q.Answer == nil || q.Answer.Text != "Your owner stopped this conversation." || !q.Answer.Failed {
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
	team.Agents = []chatapi.Peer{{AgentID: "a"}, {AgentID: "b"}}
	if err = s.PutTeams(ctx, []chatapi.TeamAgents{team}, *now); err != nil {
		t.Fatal(err)
	}
	c, err = s.GetConversation(ctx, asked.Question.BetweenID, 0, 10)
	if err != nil || c.Between.From.AgentName != "A2" || c.Between.To.AgentName != "B2" {
		t.Fatalf("blank names overwrote stored names: %+v err=%v", c.Between, err)
	}
	team.Agents = []chatapi.Peer{{AgentID: "a", AgentName: "A2", Role: "lead"}, {AgentID: "b", AgentName: "B2", Role: "builder"}}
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

var rvA = chatapi.Peer{AgentID: "a", AgentName: "A", Role: "architect"}
var rvB = chatapi.Peer{AgentID: "b", AgentName: "B", Role: "developer"}

func rvAsk(t *testing.T, s *Store, from, to chatapi.Peer, o chatapi.Origin, text string) chatapi.AgentQuestion {
	t.Helper()
	q, err := s.AskAgent(context.Background(), chatapi.NewAgentQuestion{From: from, To: to, Owner: "owner", TeamID: "team", TeamName: "website", Origin: o, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	return q
}
func rvStart(t *testing.T, s *Store, agent string) chatapi.Run {
	t.Helper()
	runs, err := s.Runs(context.Background(), 0)
	if err != nil || len(runs) != 1 || runs[0].AgentID != agent {
		t.Fatalf("want one run of %s, got %+v err=%v", agent, runs, err)
	}
	if err = s.UpdateRun(context.Background(), runs[0].ID, chatapi.RunUpdate{State: chatapi.RunStarted}); err != nil {
		t.Fatal(err)
	}
	return runs[0]
}
func rvHeard(t *testing.T, s *Store, id int64) {
	t.Helper()
	ds, err := s.Deliveries(context.Background(), 0)
	if err != nil || len(ds) != 1 || ds[0].ID != id {
		q, _ := s.Get(context.Background(), id)
		t.Fatalf("deliveries=%d answer=%+v err=%v", len(ds), q.Answer, err)
	}
}

func TestRvLeftTeamTerminalHears(t *testing.T) {
	s, now := testStore(t)
	q := rvAsk(t, s, rvA, rvB, chatapi.Origin{SessionID: "s1"}, "x")
	if err := s.PutTeams(context.Background(), []chatapi.TeamAgents{{ID: "team", Name: "website", Owner: "owner", Agents: []chatapi.Peer{rvA}}}, *now); err != nil {
		t.Fatal(err)
	}
	rvHeard(t, s, q.Question.ID)
}
func TestRvLeftTeamOwnerConversationHears(t *testing.T) {
	s, now := testStore(t)
	ctx := context.Background()
	if _, err := s.SendMessage(ctx, chatapi.NewMessage{AgentID: "a", AgentName: "A", Owner: "owner", By: "owner", Text: "go"}); err != nil {
		t.Fatal(err)
	}
	r := rvStart(t, s, "a")
	rvAsk(t, s, rvA, rvB, chatapi.Origin{TaskID: r.ID}, "x")
	if err := s.FinishRun(ctx, r.ID, chatapi.RunResult{Outcome: chatapi.RunSucceeded}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutTeams(ctx, nil, *now); err != nil {
		t.Fatal(err)
	}
	rvStart(t, s, "a")
}
func TestRvRealAnswerSurvivesTeamDeletion(t *testing.T) {
	s, now := testStore(t)
	ctx := context.Background()
	q := rvAsk(t, s, rvA, rvB, chatapi.Origin{SessionID: "s1"}, "x")
	r := rvStart(t, s, "b")
	if err := s.FinishRun(ctx, r.ID, chatapi.RunResult{Outcome: chatapi.RunSucceeded, Handoff: "real answer"}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutTeams(ctx, nil, *now); err != nil {
		t.Fatal(err)
	}
	rvHeard(t, s, q.Question.ID)
}
func TestRvStopIsFailedAnswer(t *testing.T) {
	s, _ := testStore(t)
	q := rvAsk(t, s, rvA, rvB, chatapi.Origin{SessionID: "s1"}, "x")
	if _, err := s.StopConversation(context.Background(), q.Question.BetweenID); err != nil {
		t.Fatal(err)
	}
	rvHeard(t, s, q.Question.ID)
	got, err := s.Get(context.Background(), q.Question.ID)
	if err != nil || got.Answer == nil || !got.Answer.Failed {
		t.Fatalf("answer=%+v err=%v", got.Answer, err)
	}
}
func TestRvPauseContinuePairState(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	one := rvAsk(t, s, rvA, rvB, chatapi.Origin{SessionID: "s1"}, "x")
	two := rvAsk(t, s, rvA, rvB, chatapi.Origin{SessionID: "s2"}, "y")
	c, err := s.PauseConversation(ctx, one.Question.BetweenID)
	if err != nil || c.State != "paused" || c.Between.Messages != 2 {
		t.Fatalf("paused=%+v err=%v", c, err)
	}
	var a, b string
	if err = s.db.QueryRow(`SELECT state FROM conversations WHERE id=?`, one.Question.BetweenID).Scan(&a); err != nil {
		t.Fatal(err)
	}
	if err = s.db.QueryRow(`SELECT state FROM conversations WHERE id=?`, two.Question.BetweenID).Scan(&b); err != nil {
		t.Fatal(err)
	}
	n, err := s.CountOpen(ctx, "owner")
	if err != nil || a != "paused" || b != "paused" || n != 2 {
		t.Fatalf("states=%s/%s count=%d err=%v", a, b, n, err)
	}
	c, err = s.ContinueConversation(ctx, one.Question.BetweenID)
	n, _ = s.CountOpen(ctx, "owner")
	if err != nil || c.State == "paused" || n != 0 {
		t.Fatalf("continued=%+v count=%d err=%v", c, n, err)
	}
}
func TestRvRejectedSecondMessageKeepsFirstOpen(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	one := rvAsk(t, s, rvA, rvB, chatapi.Origin{SessionID: "s1"}, "x")
	r := rvStart(t, s, "b")
	if _, err := s.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "b", AgentName: "B", Owner: "owner", Origin: chatapi.Origin{TaskID: r.ID}, Text: "which?"}); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishRun(ctx, r.ID, chatapi.RunResult{Outcome: chatapi.RunSucceeded}); err != nil {
		t.Fatal(err)
	}
	rvAsk(t, s, rvA, rvB, chatapi.Origin{SessionID: "s1"}, "y")
	runs, err := s.Runs(ctx, 0)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	if err = s.UpdateRun(ctx, runs[0].ID, chatapi.RunUpdate{State: chatapi.RunRejected, Detail: "no"}); err != nil {
		t.Fatal(err)
	}
	q, err := s.Get(ctx, one.Question.ID)
	if err != nil || q.Status != chatapi.StatusOpen {
		t.Fatalf("question=%+v err=%v", q, err)
	}
}

func TestLimitPausedPairStaysPausedAfterLimitIncrease(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`UPDATE settings SET value='1' WHERE key='messagesBetweenAgents'`); err != nil {
		t.Fatal(err)
	}
	first := rvAsk(t, s, rvA, rvB, chatapi.Origin{SessionID: "s1"}, "first")
	if !first.Paused {
		t.Fatal("pair did not pause at its message limit")
	}
	if _, err := s.db.Exec(`UPDATE settings SET value='20' WHERE key='messagesBetweenAgents'`); err != nil {
		t.Fatal(err)
	}
	second := rvAsk(t, s, rvA, rvB, chatapi.Origin{SessionID: "s2"}, "second")
	if !second.Paused {
		t.Fatalf("increasing the limit unpaused the pair: %+v", second)
	}
	continued, err := s.ContinueConversation(ctx, first.Question.BetweenID)
	if err != nil || continued.Between.Paused {
		t.Fatalf("continue=%+v err=%v", continued, err)
	}
}

func TestDeletedAskerHasNoPeerDelivery(t *testing.T) {
	s, _ := testStore(t)
	q := rvAsk(t, s, rvA, rvB, chatapi.Origin{SessionID: "s1"}, "question")
	if err := s.DeleteAgent(context.Background(), "a"); err != nil {
		t.Fatal(err)
	}
	deliveries, err := s.Deliveries(context.Background(), 0)
	if err != nil || len(deliveries) != 0 {
		t.Fatalf("deliveries=%+v err=%v", deliveries, err)
	}
	got, err := s.Get(context.Background(), q.Question.ID)
	if err != nil || got.Delivery != chatapi.DeliveryFailed {
		t.Fatalf("question=%+v err=%v", got, err)
	}
}

func TestOwnerCannotAnswerPeerQuestion(t *testing.T) {
	s, _ := testStore(t)
	asked := rvAsk(t, s, rvA, rvB, chatapi.Origin{SessionID: "s"}, "peer question")
	if _, err := s.AnswerQuestion(context.Background(), asked.Question.ID, chatapi.Answer{Text: "owner answer", By: "owner", Channel: chatapi.ChannelWeb}); !errors.Is(err, chatapi.ErrNotWaiting) {
		t.Fatalf("answer error=%v", err)
	}
}

func TestOpenQuestionListOmitsPeerQuestions(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	if _, err := s.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "a", AgentName: "A", Owner: "owner", Text: "owner question"}); err != nil {
		t.Fatal(err)
	}
	rvAsk(t, s, rvA, rvB, chatapi.Origin{SessionID: "s"}, "peer question")
	page, err := s.List(ctx, chatapi.Filter{Owner: "owner", Status: chatapi.StatusOpen})
	if err != nil || len(page.Questions) != 1 || page.Questions[0].Text != "owner question" {
		t.Fatalf("page=%+v err=%v", page, err)
	}
}

func TestPeerThreadSectionsDistinguishPausedDoneAndAsking(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	first := rvAsk(t, s, rvA, rvB, chatapi.Origin{SessionID: "wait"}, "waiting")
	second := rvAsk(t, s, rvA, rvB, chatapi.Origin{SessionID: "done"}, "finished")
	third := rvAsk(t, s, rvA, rvB, chatapi.Origin{SessionID: "asking"}, "ask owner")
	if _, err := s.db.Exec(`UPDATE conversations SET state='paused' WHERE id=?`, first.Question.BetweenID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE conversations SET state='done' WHERE id=?`, second.Question.BetweenID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE conversations SET state='asking' WHERE id=?`, third.Question.BetweenID); err != nil {
		t.Fatal(err)
	}
	page, err := s.Threads(ctx, chatapi.ThreadFilter{Owner: "owner"})
	if err != nil || len(page.Waiting) != 2 || len(page.Recent) != 1 || page.Recent[0].ID != second.Question.BetweenID {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	states := map[int64]chatapi.ThreadState{}
	for _, th := range page.Waiting {
		states[th.ID] = th.State
	}
	if states[first.Question.BetweenID] != chatapi.ThreadPaused || states[third.Question.BetweenID] != chatapi.ThreadAsking {
		t.Fatalf("waiting states=%v", states)
	}
	count, err := s.CountOpen(ctx, "owner")
	if err != nil || count != len(page.Waiting) {
		t.Fatalf("count=%d waiting=%d err=%v", count, len(page.Waiting), err)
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
	if page.Recent[0].Between == nil || page.Recent[0].Between.TeamName != "website" {
		t.Fatalf("thread between metadata=%+v", page.Recent[0].Between)
	}
	teamPage, err := s.Threads(ctx, chatapi.ThreadFilter{Owner: "owner", TeamID: "team"})
	if err != nil || len(teamPage.Recent) != 1 || teamPage.Recent[0].ID != asked.Question.BetweenID {
		t.Fatalf("team threads=%+v err=%v", teamPage, err)
	}
	noTeam, err := s.Threads(ctx, chatapi.ThreadFilter{Owner: "owner", TeamID: "other"})
	if err != nil || len(noTeam.Waiting) != 0 || len(noTeam.Recent) != 0 {
		t.Fatalf("other-team threads=%+v err=%v", noTeam, err)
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
	if err != nil || len(page.Waiting) != 2 || page.Waiting[0].State != chatapi.ThreadPaused || page.Waiting[1].State != chatapi.ThreadPaused {
		t.Fatalf("waiting threads=%+v err=%v", page, err)
	}
	for _, agent := range []string{"a", "b"} {
		filtered, filterErr := s.Threads(ctx, chatapi.ThreadFilter{Owner: "owner", AgentID: agent})
		if filterErr != nil || len(filtered.Waiting) != 2 || filtered.Waiting[0].State != chatapi.ThreadPaused || filtered.Waiting[1].State != chatapi.ThreadPaused {
			t.Fatalf("agent %s waiting=%+v err=%v", agent, filtered.Waiting, filterErr)
		}
	}
	n, err := s.CountOpen(ctx, "owner")
	if err != nil || n != 2 {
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
