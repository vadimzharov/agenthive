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

// chat drives a store the way AgentHive and an agent do.
type chat struct {
	*Store
	t   *testing.T
	now *time.Time
	ctx context.Context
}

func newChat(t *testing.T) chat {
	s, now := testStore(t)
	return chat{Store: s, t: t, now: now, ctx: context.Background()}
}

func (c chat) must(err error) {
	c.t.Helper()
	if err != nil {
		c.t.Fatal(err)
	}
}

func (c chat) send(agent string, conversation int64, text string) chatapi.Item {
	c.t.Helper()
	*c.now = c.now.Add(time.Second)
	it, err := c.SendMessage(c.ctx, chatapi.NewMessage{AgentID: agent, AgentName: agent, Owner: "owner", By: "owner", Channel: chatapi.ChannelWeb, ConversationID: conversation, Text: text})
	c.must(err)
	return it
}

// runs returns the runs that are handed out now.
func (c chat) runs(want int) []chatapi.Run {
	c.t.Helper()
	runs, err := c.Runs(c.ctx, 0)
	c.must(err)
	if len(runs) != want {
		c.t.Fatalf("got %d runs, want %d: %+v", len(runs), want, runs)
	}
	return runs
}

func (c chat) report(id string, u chatapi.RunUpdate) {
	c.t.Helper()
	c.must(c.UpdateRun(c.ctx, id, u))
}

// start hands out the next run and accepts it.
func (c chat) start() chatapi.Run {
	c.t.Helper()
	run := c.runs(1)[0]
	c.report(run.ID, chatapi.RunUpdate{State: chatapi.RunAccepted})
	return run
}

func (c chat) finish(id string, r chatapi.RunResult) {
	c.t.Helper()
	*c.now = c.now.Add(time.Second)
	c.must(c.FinishRun(c.ctx, id, r))
}

func (c chat) reply(id, text string) {
	c.t.Helper()
	c.finish(id, chatapi.RunResult{Outcome: chatapi.RunSucceeded, Handoff: text})
}

func (c chat) askIn(run chatapi.Run, text string) chatapi.Question {
	c.t.Helper()
	*c.now = c.now.Add(time.Second)
	q, err := c.Ask(c.ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: run.AgentID, AgentName: run.AgentName, Owner: run.Owner, Text: text, Origin: chatapi.Origin{TaskID: run.ID}})
	c.must(err)
	return q
}

func (c chat) answer(id int64, text string) {
	c.t.Helper()
	*c.now = c.now.Add(time.Second)
	_, err := c.AnswerQuestion(c.ctx, id, chatapi.Answer{Text: text, By: "owner", Channel: chatapi.ChannelWeb})
	c.must(err)
}

func (c chat) detail(id int64) chatapi.ConversationDetail {
	c.t.Helper()
	d, err := c.GetConversation(c.ctx, id, 0, 0)
	c.must(err)
	return d
}

func (c chat) wantState(id int64, want chatapi.ThreadState) {
	c.t.Helper()
	if d := c.detail(id); d.State != want {
		c.t.Fatalf("state %q, want %q: %+v", d.State, want, d.Items)
	}
}

func last(d chatapi.ConversationDetail) chatapi.Item { return d.Items[len(d.Items)-1] }

func TestConversationStateFollowsItsRuns(t *testing.T) {
	c := newChat(t)
	m := c.send("a", 0, "\n  Check the branch \nplease")
	id := m.ConversationID
	if d := c.detail(id); d.Title != "Check the branch" || d.State != chatapi.ThreadWaiting {
		t.Fatalf("%+v", d)
	}
	run := c.start()
	if run.Message == nil || run.Question != nil || run.Message.ID != m.ID || !run.Message.At.Equal(m.At) {
		t.Fatalf("%+v", run)
	}
	c.wantState(id, chatapi.ThreadWorking)
	next := c.send("a", id, "and this") // doesn't hide that the agent works
	c.wantState(id, chatapi.ThreadWorking)
	if next.Ahead != 1 {
		t.Fatalf("ahead %d", next.Ahead)
	}
	c.reply(run.ID, "done")
	c.wantState(id, chatapi.ThreadWaiting)
	run = c.start()
	c.finish(run.ID, chatapi.RunResult{Outcome: chatapi.RunFailed, Reason: "It took too long.", SessionID: "s1"})
	c.wantState(id, chatapi.ThreadFailed)
	d := c.detail(id)
	if f := last(d); f.Kind != chatapi.ItemFailure || f.Detail != "It took too long." || !f.CanResend || f.Run == nil {
		t.Fatalf("%+v", f)
	}
	if d.Items[0].State != chatapi.MessageDone || d.Items[2].Kind != chatapi.ItemReply || d.Items[2].Text != "done" {
		t.Fatalf("%+v", d.Items)
	}

	// The failure is what is sent again, once.
	if _, err := c.Resend(c.ctx, last(d).ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Resend(c.ctx, last(d).ID); !errors.Is(err, chatapi.ErrNotWaiting) {
		t.Fatalf("second resend: %v", err)
	}
	if _, err := c.Resend(c.ctx, d.Items[2].ID); !errors.Is(err, chatapi.ErrNotWaiting) {
		t.Fatalf("resend a reply: %v", err)
	}
	c.wantState(id, chatapi.ThreadWaiting)
	again := c.start()
	if again.ID == run.ID || again.Message.ID != next.ID || again.SessionID != "s1" {
		t.Fatalf("%+v", again)
	}
	c.finish(again.ID, chatapi.RunResult{Outcome: chatapi.RunCancelled})
	c.wantState(id, chatapi.ThreadDone)
	if f := last(c.detail(id)); f.Detail != cancelledReason || !f.CanResend {
		t.Fatalf("%+v", f)
	}
}

func TestSucceededWithoutHandoffIsAFailure(t *testing.T) {
	c := newChat(t)
	id := c.send("a", 0, "x").ConversationID
	c.reply(c.start().ID, "")
	if f := last(c.detail(id)); f.Kind != chatapi.ItemFailure || f.Detail != noAnswerReason {
		t.Fatalf("%+v", f)
	}
}

func TestExpiredLeaseIsHandedOutAgainAtTheLimit(t *testing.T) {
	c := newChat(t)
	c.must(c.PutConversationSettings(c.ctx, chatapi.ConversationSettings{MaxRunsPerUser: 1, MaxRuns: 1, MessagesPerHour: 60, RunMinutes: 60}))
	c.send("a", 0, "x")
	c.send("b", 0, "y")
	first := c.runs(1)[0]
	c.runs(0)
	*c.now = c.now.Add(chatapi.RunLease)
	if again := c.runs(1)[0]; again.ID != first.ID || !again.FirstTriedAt.Equal(first.FirstTriedAt) {
		t.Fatalf("%+v", again)
	}
}

func TestRunThatIsTriedLaterBlocksOnlyItsAgent(t *testing.T) {
	c := newChat(t)
	c.must(c.PutConversationSettings(c.ctx, chatapi.ConversationSettings{MaxRunsPerUser: 1, MessagesPerHour: 60, RunMinutes: 60}))
	m := c.send("a", 0, "first")
	c.send("a", 0, "second")
	run := c.runs(1)[0]
	c.report(run.ID, chatapi.RunUpdate{State: chatapi.RunRetry, RetryAfterSeconds: 30, Detail: "The agent is restarting."})
	it, _, err := c.GetItem(c.ctx, m.ID)
	c.must(err)
	if it.State != chatapi.MessageWaiting || it.Detail != "The agent is restarting." || it.Ahead != 0 {
		t.Fatalf("%+v", it)
	}
	c.runs(0)
	c.send("b", 0, "other agent")
	if other := c.runs(1)[0]; other.AgentID != "b" {
		t.Fatalf("%+v", other)
	}
	// It isn't with AgentHive now, so it can be taken back.
	if it, err = c.CancelMessage(c.ctx, m.ID); err != nil || it.State != chatapi.MessageCancelled {
		t.Fatalf("%+v %v", it, err)
	}
}

func TestReportsInAnyOrder(t *testing.T) {
	c := newChat(t)
	m := c.send("a", 0, "x")
	run := c.runs(1)[0]
	if _, err := c.CancelMessage(c.ctx, m.ID); !errors.Is(err, chatapi.ErrNotWaiting) {
		t.Fatalf("cancel a handed out message: %v", err)
	}
	if active, err := c.ActiveRuns(c.ctx); err != nil || len(active) != 0 {
		t.Fatalf("handed out isn't accepted: %+v %v", active, err)
	}
	c.report(run.ID, chatapi.RunUpdate{State: chatapi.RunStarted})
	c.report(run.ID, chatapi.RunUpdate{State: chatapi.RunAccepted})
	c.report(run.ID, chatapi.RunUpdate{State: chatapi.RunRetry})
	c.wantState(m.ConversationID, chatapi.ThreadWorking)
	if active, err := c.ActiveRuns(c.ctx); err != nil || len(active) != 1 {
		t.Fatalf("%+v %v", active, err)
	}
	if err := c.DeleteConversation(c.ctx, m.ConversationID); !errors.Is(err, chatapi.ErrRunActive) {
		t.Fatalf("delete: %v", err)
	}
	c.reply(run.ID, "ok")
	for _, state := range []chatapi.RunState{chatapi.RunAccepted, chatapi.RunStarted, chatapi.RunRetry, chatapi.RunRejected} {
		c.report(run.ID, chatapi.RunUpdate{State: state})
	}
	c.reply(run.ID, "twice")
	c.wantState(m.ConversationID, chatapi.ThreadDone)
	if d := c.detail(m.ConversationID); len(d.Items) != 2 {
		t.Fatalf("%+v", d.Items)
	}
	c.must(c.DeleteConversation(c.ctx, m.ConversationID))
	if err := c.UpdateRun(c.ctx, run.ID, chatapi.RunUpdate{State: chatapi.RunAccepted}); !errors.Is(err, chatapi.ErrRunNotFound) {
		t.Fatalf("%v", err)
	}
}

func TestAnswerStartsOneRunAfterTheOneThatAsked(t *testing.T) {
	c := newChat(t)
	id := c.send("a", 0, "x").ConversationID
	run := c.start()
	q := c.askIn(run, "Which one?")
	c.wantState(id, chatapi.ThreadAsking)
	c.answer(q.ID, "the first")
	c.wantState(id, chatapi.ThreadWorking)
	c.runs(0) // the run that asked isn't over
	if handed, err := c.Deliveries(c.ctx, 0); err != nil || len(handed) != 0 {
		t.Fatalf("also delivered to a terminal: %+v %v", handed, err)
	}
	c.reply(run.ID, "I asked something")
	c.wantState(id, chatapi.ThreadWaiting)
	follow := c.start()
	if follow.Question == nil || follow.Question.Answer.Text != "the first" || follow.Message != nil {
		t.Fatalf("%+v", follow)
	}
	c.reply(follow.ID, "all done")
	c.runs(0)
	c.wantState(id, chatapi.ThreadDone)
	d := c.detail(id)
	if len(d.Items) != 3 || d.Items[1].Question == nil || d.Items[1].Question.Delivery != chatapi.DeliveryDelivered || last(d).Text != "all done" {
		t.Fatalf("%+v", d.Items)
	}
}

func TestAnswerTheRunTookStartsNothing(t *testing.T) {
	for _, gone := range []bool{false, true} {
		c := newChat(t)
		id := c.send("a", 0, "x").ConversationID
		run := c.start()
		q := c.askIn(run, "Which one?")
		// The agent polls, and between two polls the owner answers.
		waiting, cancel := context.WithTimeout(c.ctx, 20*time.Millisecond)
		_, _ = c.Take(waiting, q.ID, chatapi.Take{AgentID: "a", WaitSeconds: 20})
		cancel()
		c.answer(q.ID, "yes")
		if !gone {
			got, err := c.Take(c.ctx, q.ID, chatapi.Take{AgentID: "a", WaitSeconds: 20})
			if err != nil || got.Answer == nil {
				t.Fatalf("%+v %v", got, err)
			}
			c.reply(run.ID, "used it")
			c.runs(0)
			c.wantState(id, chatapi.ThreadDone)
			if last(c.detail(id)).Text != "used it" {
				t.Fatalf("%+v", c.detail(id).Items)
			}
			continue
		}
		// `ah answer` went away without it: it must not be lost.
		c.reply(run.ID, "")
		if follow := c.start(); follow.Question == nil || follow.Question.ID != q.ID {
			t.Fatalf("%+v", follow)
		}
	}
}

func TestAnswerInTelegramStartsARun(t *testing.T) {
	c := newChat(t)
	c.send("a", 0, "x")
	run := c.start()
	q := c.askIn(run, "Which one?")
	c.reply(run.ID, "")
	c.must(c.update(c.ctx, func(tx *sql.Tx) error {
		_, err := answerQuestionTx(c.ctx, tx, q.ID, chatapi.Answer{Text: "yes", By: "owner", Channel: chatapi.ChannelTelegram}, *c.now)
		return err
	}))
	if follow := c.start(); follow.Question == nil {
		t.Fatalf("%+v", follow)
	}
}

func TestRunReplyRoutesToNewestTelegramConversationMessage(t *testing.T) {
	c := newChat(t)
	if err := c.PutLink(c.ctx, ChannelLink{Channel: "telegram", ExternalUserID: "tg-owner", Owner: "owner", DisplayName: "A", LinkedAt: *c.now}); err != nil {
		c.t.Fatal(err)
	}
	item, err := c.SendMessage(c.ctx, chatapi.NewMessage{AgentID: "agent", AgentName: "Agent", Owner: "owner", By: "owner", Channel: chatapi.ChannelTelegram, Text: "first request"})
	if err != nil {
		c.t.Fatal(err)
	}
	run := c.start()
	c.reply(run.ID, "done")
	_ = item
	messages, err := c.DueChannelMessages(c.ctx, c.now.Add(time.Minute), 10)
	if err != nil || len(messages) != 1 || messages[0].Kind != "conversation_reply" || !strings.Contains(messages[0].Payload, "done") {
		c.t.Fatalf("messages=%+v err=%v", messages, err)
	}
}

func TestRunFailureAndRejectedMessageRouteToTelegram(t *testing.T) {
	c := newChat(t)
	if err := c.PutLink(c.ctx, ChannelLink{Channel: "telegram", ExternalUserID: "tg-owner", Owner: "owner", DisplayName: "A", LinkedAt: *c.now}); err != nil {
		c.t.Fatal(err)
	}
	if _, err := c.SendMessage(c.ctx, chatapi.NewMessage{AgentID: "agent", AgentName: "agent", Owner: "owner", By: "owner", Channel: chatapi.ChannelTelegram, Text: "first request"}); err != nil {
		c.t.Fatal(err)
	}
	run := c.start()
	c.finish(run.ID, chatapi.RunResult{Outcome: chatapi.RunFailed, Reason: "the agent stopped"})
	messages, err := c.DueChannelMessages(c.ctx, c.now.Add(time.Minute), 10)
	if err != nil || len(messages) != 1 || messages[0].Kind != "conversation_failure" || !strings.Contains(messages[0].Payload, "the agent stopped") || !strings.Contains(messages[0].Payload, "Reply") {
		c.t.Fatalf("failure messages=%+v err=%v", messages, err)
	}
	if err = c.FinishChannelMessage(c.ctx, messages[0].ID, messages[0].Payload, nil); err != nil {
		c.t.Fatal(err)
	}
	if _, err = c.SendMessage(c.ctx, chatapi.NewMessage{AgentID: "agent", AgentName: "agent", Owner: "owner", By: "owner", Channel: chatapi.ChannelTelegram, Text: "second request"}); err != nil {
		c.t.Fatal(err)
	}
	rejected := c.runs(1)[0]
	c.report(rejected.ID, chatapi.RunUpdate{State: chatapi.RunRejected, Detail: "agent is stopped"})
	messages, err = c.DueChannelMessages(c.ctx, c.now.Add(time.Minute), 10)
	if err != nil || len(messages) != 1 || messages[0].Kind != "conversation_failure" || !strings.Contains(messages[0].Payload, "agent is stopped") {
		c.t.Fatalf("rejection messages=%+v err=%v", messages, err)
	}
}

func TestTelegramConversationOutboxStopsAfterOwnerChanges(t *testing.T) {
	c := newChat(t)
	if err := c.PutLink(c.ctx, ChannelLink{Channel: "telegram", ExternalUserID: "tg-owner", Owner: "owner", DisplayName: "A", LinkedAt: *c.now}); err != nil {
		c.t.Fatal(err)
	}
	if _, err := c.SendMessage(c.ctx, chatapi.NewMessage{AgentID: "agent", AgentName: "agent", Owner: "owner", By: "owner", Channel: chatapi.ChannelTelegram, Text: "request"}); err != nil {
		c.t.Fatal(err)
	}
	run := c.start()
	c.reply(run.ID, "answer")
	if err := c.UpdateAgent(c.ctx, "agent", "agent", "other-owner"); err != nil {
		c.t.Fatal(err)
	}
	messages, err := c.DueChannelMessages(c.ctx, c.now.Add(time.Minute), 10)
	if err != nil || len(messages) != 0 {
		c.t.Fatalf("outbox after owner change=%+v err=%v", messages, err)
	}
}

func TestDismissedQuestionStartsNothing(t *testing.T) {
	c := newChat(t)
	id := c.send("a", 0, "x").ConversationID
	run := c.start()
	q := c.askIn(run, "Which one?")
	c.reply(run.ID, "")
	_, err := c.Close(c.ctx, q.ID)
	c.must(err)
	c.runs(0)
	c.wantState(id, chatapi.ThreadDone)
}

func TestOldOpenQuestionDoesNotHideAReply(t *testing.T) {
	c := newChat(t)
	id := c.send("a", 0, "x").ConversationID
	run := c.start()
	c.askIn(run, "Which one?")
	c.reply(run.ID, "")
	c.send("a", id, "never mind, do this")
	c.reply(c.start().ID, "did it")
	if it := last(c.detail(id)); it.Text != "did it" {
		t.Fatalf("%+v", it)
	}
	c.wantState(id, chatapi.ThreadAsking)
}

func TestRejectedAnswerCanBeSentAgain(t *testing.T) {
	c := newChat(t)
	id := c.send("a", 0, "x").ConversationID
	run := c.start()
	q := c.askIn(run, "Which one?")
	c.reply(run.ID, "")
	c.answer(q.ID, "yes")
	c.report(c.runs(1)[0].ID, chatapi.RunUpdate{State: chatapi.RunRejected, Detail: "The agent is stopped."})
	c.wantState(id, chatapi.ThreadFailed)
	it := last(c.detail(id))
	if !it.CanResend || it.Question.Detail != "The agent is stopped." {
		t.Fatalf("%+v", it)
	}
	_, err := c.Resend(c.ctx, it.ID)
	c.must(err)
	if again := c.start(); again.Question == nil || again.Question.ID != q.ID {
		t.Fatalf("%+v", again)
	}
}

func TestQuestionOfAnotherAgentIsNotInTheConversation(t *testing.T) {
	c := newChat(t)
	id := c.send("a", 0, "x").ConversationID
	run := c.start()
	q, err := c.Ask(c.ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "b", AgentName: "b", Owner: "owner", Text: "?", Origin: chatapi.Origin{TaskID: run.ID, ConversationID: id}})
	c.must(err)
	if q.Origin.ConversationID != 0 || len(c.detail(id).Items) != 1 {
		t.Fatalf("%+v", q)
	}
}

func TestThreadsShowAskingConversationsOnTop(t *testing.T) {
	c := newChat(t)
	plain, err := c.Ask(c.ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "b", AgentName: "b", Owner: "owner", Text: strings.Repeat("long ", 100) + "\nmore"})
	c.must(err)
	id := c.send("a", 0, "x").ConversationID
	run := c.start()
	q := c.askIn(run, "Which one?")
	page, err := c.Threads(c.ctx, chatapi.ThreadFilter{Owner: "owner"})
	c.must(err)
	if len(page.Waiting) != 2 || page.Waiting[0].ID != plain.ID || len([]rune(page.Waiting[0].Title)) != maxTitle || page.Waiting[1].Kind != chatapi.ThreadConversation || page.Waiting[1].ID != id || !page.Waiting[1].UpdatedAt.Equal(q.CreatedAt) || len(page.Recent) != 0 {
		t.Fatalf("%+v", page)
	}
	// An answered question is the last changed entry, however old it is.
	c.answer(q.ID, "yes")
	c.answer(plain.ID, "no")
	page, err = c.Threads(c.ctx, chatapi.ThreadFilter{Owner: "owner"})
	c.must(err)
	if len(page.Waiting) != 0 || len(page.Recent) != 2 || page.Recent[0].Kind != chatapi.ThreadQuestion || page.Recent[0].State != chatapi.ThreadWaiting {
		t.Fatalf("%+v", page)
	}
	if page, err = c.Threads(c.ctx, chatapi.ThreadFilter{Owner: "owner", AgentID: "a"}); err != nil || len(page.Recent) != 1 {
		t.Fatalf("%+v %v", page, err)
	}
}

func TestNewOwnerRejectsWhatTheOldOneWrote(t *testing.T) {
	c := newChat(t)
	asked := c.send("a", 0, "x").ConversationID
	run := c.start()
	q := c.askIn(run, "Which one?")
	c.reply(run.ID, "")
	c.answer(q.ID, "yes")
	waiting := c.send("a", 0, "y").ConversationID
	before := c.detail(asked).UpdatedAt
	c.runs(1) // handed out, not accepted
	c.must(c.UpdateAgent(c.ctx, "a", "renamed", "new"))
	c.runs(0)
	c.wantState(asked, chatapi.ThreadFailed)
	c.wantState(waiting, chatapi.ThreadRejected)
	if d := c.detail(asked); d.Owner != "new" || d.AgentName != "renamed" || !d.UpdatedAt.Equal(before) {
		t.Fatalf("%+v", d.Conversation)
	}
}

func TestHistoryKeepsQuestionsOfLivingConversations(t *testing.T) {
	c := newChat(t)
	id := c.send("a", 0, "x").ConversationID
	run := c.start()
	q := c.askIn(run, "Which one?")
	c.answer(q.ID, "yes")
	c.reply(run.ID, "")
	c.reply(c.start().ID, "done")
	*c.now = c.now.Add(80 * 24 * time.Hour)
	c.reply(func() string { c.send("a", id, "again"); return c.start().ID }(), "done")
	*c.now = c.now.Add(20 * 24 * time.Hour)
	c.must(c.CleanHistory(c.ctx))
	if d := c.detail(id); d.Items[1].Question == nil {
		t.Fatalf("%+v", d.Items)
	}
	*c.now = c.now.Add(90 * 24 * time.Hour)
	c.must(c.CleanHistory(c.ctx))
	if _, err := c.GetConversation(c.ctx, id, 0, 0); !errors.Is(err, chatapi.ErrConversationNotFound) {
		t.Fatalf("%v", err)
	}
	if _, err := c.Get(c.ctx, q.ID); !errors.Is(err, chatapi.ErrNotFound) {
		t.Fatalf("%v", err)
	}
}

func TestImportStopsWhatWasGoingOn(t *testing.T) {
	c := newChat(t)
	working := c.send("a", 0, "x").ConversationID
	c.start()
	answered := c.send("b", 0, "y").ConversationID
	run := c.start()
	q := c.askIn(run, "Which one?")
	c.reply(run.ID, "")
	c.answer(q.ID, "yes")
	terminal, err := c.Ask(c.ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "b", AgentName: "b", Owner: "owner", Text: "terminal"})
	c.must(err)
	c.answer(terminal.ID, "yes")
	var data bytes.Buffer
	c.must(c.Export(c.ctx, &data))
	dst, err := Open(filepath.Join(t.TempDir(), "import.db"), func() time.Time { return *c.now })
	c.must(err)
	defer dst.Shutdown()
	c.must(dst.Import(c.ctx, &data))
	c.Store = dst
	c.wantState(working, chatapi.ThreadRejected)
	c.wantState(answered, chatapi.ThreadFailed)
	c.runs(0)
	// Answers for terminals are delivered after a restore, as before.
	if handed, err := c.Deliveries(c.ctx, 0); err != nil || len(handed) != 1 || handed[0].ID != terminal.ID {
		t.Fatalf("%+v %v", handed, err)
	}
	_, err = c.Resend(c.ctx, last(c.detail(answered)).ID)
	c.must(err)
	c.start()
}
