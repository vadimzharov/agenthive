package chatstore

import (
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

// bot drives a store the way Telegram does.
type bot struct {
	chat
	offset int64
}

func newBot(t *testing.T) *bot {
	b := &bot{chat: newChat(t)}
	b.link("tg", "owner")
	b.must(b.PutDirectory(b.ctx, []chatapi.DirectoryAgent{
		{ID: "a", Name: "builder", Owner: "owner", State: chatapi.DirectoryRunning},
		{ID: "b", Name: "Builder beta", Owner: "owner", State: chatapi.DirectoryBusy},
		{ID: "c", Name: "new one", Owner: "owner", State: chatapi.DirectoryStarting},
		{ID: "s", Name: "docs", Owner: "owner", State: chatapi.DirectoryStopped},
		{ID: "x", Name: "secret", Owner: "other", State: chatapi.DirectoryRunning},
	}))
	return b
}

func (b *bot) link(account, owner string) {
	b.t.Helper()
	b.must(b.PutLink(b.ctx, ChannelLink{Channel: "telegram", ExternalUserID: account, Owner: owner, DisplayName: "A", LinkedAt: *b.now}))
}

func (b *bot) says(want ...string) {
	b.t.Helper()
	var got []string
	for {
		due, err := b.DueChannelMessages(b.ctx, *b.now, 50)
		b.must(err)
		if len(due) == 0 {
			break
		}
		for _, m := range due {
			// The state of a question changes its message, and sends none.
			if m.Kind != "question_state" {
				got = append(got, m.Payload)
			}
			b.must(b.FinishChannelMessage(b.ctx, m.ID, m.Payload, nil))
		}
	}
	if strings.Join(got, "\n--\n") != strings.Join(want, "\n--\n") {
		b.t.Fatalf("the bot says:\n%s\n\nwant:\n%s", strings.Join(got, "\n--\n"), strings.Join(want, "\n--\n"))
	}
}

func (b *bot) receive(u TelegramInbound) {
	b.t.Helper()
	*b.now = b.now.Add(time.Second)
	b.offset++
	if u.ExternalUserID == "" {
		u.ExternalUserID = "tg"
	}
	u.Offset, u.BotID = b.offset, "1"
	b.must(b.ProcessTelegramUpdate(b.ctx, u))
	// Telegram sends an update again if the answer to it got lost.
	b.must(b.ProcessTelegramUpdate(b.ctx, u))
}

func (b *bot) write(text string, want ...string) {
	b.t.Helper()
	b.receive(TelegramInbound{Text: text})
	b.says(want...)
}

func (b *bot) replyTo(message, text string, want ...string) {
	b.t.Helper()
	b.receive(TelegramInbound{Text: text, ReplyToMessageID: message})
	b.says(want...)
}

func (b *bot) messages() (out []string) {
	b.t.Helper()
	rows, err := b.db.Query(`SELECT c.agent_id||': '||i.text FROM conversation_items i JOIN conversations c ON c.id=i.conversation_id WHERE i.kind='message' ORDER BY i.id`)
	b.must(err)
	defer rows.Close()
	for rows.Next() {
		var s string
		b.must(rows.Scan(&s))
		out = append(out, s)
	}
	return out
}

const newConversation = " This is a new conversation. It doesn't continue the agent's terminal session."

func TestTelegramAgents(t *testing.T) {
	b := newBot(t)
	b.write("/to builder beta x", "Sent to Builder beta."+newConversation+" The agent is busy, so your message waits.")
	b.write("/agents", "Your agents:\nbuilder: running\nBuilder beta: busy, a message waits\ndocs: stopped\nnew one: starting\n\nWrite /to and a name, for example:\n/to builder Check the retry design")
	b.must(b.PutDirectory(b.ctx, nil))
	b.write("/agents", "None of your agents has Chat. Add it in AgentHive with Edit on the agent.")

	for _, part := range telegramLineChunks(strings.Repeat("ü😀\n", 3000), 100) {
		if telegramUTF16Units(part) > 100 || strings.HasPrefix(part, "\n") {
			t.Fatalf("part %q", part)
		}
	}
}

func TestTelegramTo(t *testing.T) {
	const unknown = "Nothing was sent: none of your agents with Chat has that name. /agents lists them."
	b := newBot(t)
	b.write("/to builder Look at\nboth files", "Sent to builder."+newConversation)
	b.write("/TO BUILDER BETA\nhello", "Sent to Builder beta."+newConversation+" The agent is busy, so your message waits.")
	b.write("/to new one hello", "Sent to new one."+newConversation+" The agent is starting, so your message waits.")
	b.write(`/to "builder" beta test`, "Sent to builder."+newConversation)
	b.write("/to “builder beta” hi", "Sent to Builder beta."+newConversation+" The agent is busy, so your message waits.")
	want := []string{"a: Look at\nboth files", "b: hello", "c: hello", "a: beta test", "b: hi"}
	if got := b.messages(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("messages = %q", got)
	}
	b.write("/to docs hi", "Nothing was sent: docs is stopped. Start it in AgentHive first.")
	b.write("/to secret hi", unknown)
	b.write("/to buildernot hi", unknown)
	b.write(`/to "builder hi`, unknown)
	b.write("/to", "Nothing was sent. Write a name and the message after /to, for example:\n/to my-agent Check the retry design\n\n/agents lists your agents.")
	b.write("/to builder ", "Nothing was sent. Write the message after the name, for example:\n/to builder Check the retry design")
	b.write("Thanks!", "Nothing was sent. Use Reply on a message, or /to and a name. No question is waiting for you.")
	for len(b.messages()) < 5+chatapi.MaxWaitingMessages-2 {
		b.write("/to builder more", "Sent to builder."+newConversation)
	}
	b.receive(TelegramInbound{Text: "/to builder more"})
	if got := len(b.messages()); got != 5+chatapi.MaxWaitingMessages-2 {
		t.Fatalf("%d messages", got)
	}
}

func TestTelegramPathIsAnAnswer(t *testing.T) {
	b := newBot(t)
	q, err := b.Ask(b.ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "a", AgentName: "builder", Owner: "owner", Text: "Where?"})
	b.must(err)
	b.receive(TelegramInbound{Text: "/to-do/list.md"})
	if q, err = b.Get(b.ctx, q.ID); err != nil || q.Answer == nil || q.Answer.Text != "/to-do/list.md" {
		t.Fatalf("question = %+v, %v", q, err)
	}
}

func TestTelegramRunOutcomes(t *testing.T) {
	const again = "\n\nReply to this message to send another one."
	b := newBot(t)
	for i, end := range []struct {
		result chatapi.RunResult
		want   string
	}{
		{chatapi.RunResult{Outcome: chatapi.RunSucceeded, Handoff: "The design is fine."}, "builder:\nThe design is fine."},
		{chatapi.RunResult{Outcome: chatapi.RunSucceeded}, "builder didn't finish. " + noAnswerReason + again},
		{chatapi.RunResult{Outcome: chatapi.RunFailed, Reason: "The agent restarted."}, "builder didn't finish. The agent restarted." + again},
		{chatapi.RunResult{Outcome: chatapi.RunCancelled}, "builder didn't finish. " + cancelledReason + again},
	} {
		b.write("/to builder x", "Sent to builder."+newConversation)
		b.finish(b.start().ID, end.result)
		b.says(end.want)
		if i == 0 {
			b.says()
		}
	}
	b.write("/to builder x", "Sent to builder."+newConversation)
	b.report(b.runs(1)[0].ID, chatapi.RunUpdate{State: chatapi.RunRejected, Detail: "The agent is stopped."})
	b.says("builder didn't get your message. The agent is stopped." + again)
}

func TestTelegramGetsRepliesToWhatWasWrittenThere(t *testing.T) {
	b := newBot(t)
	b.write("/to builder x", "Sent to builder."+newConversation)
	run := b.start()
	id := run.ConversationID
	b.reply(run.ID, "one")
	b.says("builder:\none")
	// On the web page from here on.
	b.send("a", id, "from the web")
	run = b.start()
	q := b.askIn(run, "Which one?")
	if n := len(b.due()); n != 1 {
		t.Fatalf("%d messages for the question", n)
	}
	b.reply(run.ID, "I wait for an answer.")
	b.says()
	// The answer comes from Telegram, and so the reply goes there.
	b.must(b.BindChannelMessage(b.ctx, "telegram", q.ID, "tg", "50"))
	b.replyTo("50", "the first", "Answer sent.")
	b.reply(b.start().ID, "two")
	b.says("builder:\ntwo")
	// Replying again to the answered question is a message.
	b.replyTo("50", "and the second?", "Sent to builder.")
	b.reply(b.start().ID, "three")
	b.says("builder:\nthree")
	b.send("a", id, "from the web")
	b.reply(b.start().ID, "four")
	b.says()
}

// due drops what waits for the bot, and returns it.
func (b *bot) due() []OutboxMessage {
	b.t.Helper()
	due, err := b.DueChannelMessages(b.ctx, *b.now, 50)
	b.must(err)
	for _, m := range due {
		b.must(b.FinishChannelMessage(b.ctx, m.ID, m.Payload, nil))
	}
	return due
}

func TestTelegramRepliesThatStartNothing(t *testing.T) {
	const cannot = "came from the agent's own session, and you can't continue that one here. To start something new:\n/to builder "
	b := newBot(t)
	ask := func(kind chatapi.Kind, message string) int64 {
		q, err := b.Ask(b.ctx, chatapi.NewQuestion{Kind: kind, AgentID: "a", AgentName: "builder", Owner: "owner", Text: message, Origin: chatapi.Origin{SessionID: "s"}})
		b.must(err)
		b.must(b.BindChannelMessage(b.ctx, "telegram", q.ID, "tg", message))
		return q.ID
	}
	ask(chatapi.KindNote, "1")
	answered, dismissed := ask(chatapi.KindQuestion, "2"), ask(chatapi.KindQuestion, "3")
	b.answer(answered, "yes")
	_, err := b.Close(b.ctx, dismissed)
	b.must(err)
	b.due()
	b.replyTo("1", "Great, merge it", "Nothing was sent. This note "+cannot+"Great, merge it")
	b.replyTo("2", "or no", "Nothing was sent. This question was already answered. It "+cannot+"or no")
	b.replyTo("3", strings.Repeat("x", 3000), "Nothing was sent. This question was dismissed. It "+cannot+exampleText)
	b.replyTo("4", "hm", "Nothing was sent. I don't know what this belongs to. To start something new, use /to and a name.")
	if got := b.messages(); len(got) != 0 {
		t.Fatalf("messages = %q", got)
	}
	b.runs(0)
}

func TestTelegramReplyChecksTheAgentAndItsOwner(t *testing.T) {
	b := newBot(t)
	b.link("tg-other", "other")
	b.write("/to builder x", "Sent to builder."+newConversation)
	id := b.start().ConversationID
	b.must(b.BindConversationMessage(b.ctx, "telegram", "tg", "60", id))
	agents := func(owner string, state chatapi.DirectoryState) {
		b.must(b.PutDirectory(b.ctx, []chatapi.DirectoryAgent{{ID: "a", Name: "renamed", Owner: owner, State: state}}))
	}
	agents("owner", chatapi.DirectoryStopped)
	b.replyTo("60", "y", "Nothing was sent: renamed is stopped. Start it in AgentHive first.")
	b.must(b.PutDirectory(b.ctx, nil))
	b.replyTo("60", "y", "Nothing was sent: builder was deleted or doesn't have Chat anymore.")
	b.receive(TelegramInbound{ExternalUserID: "tg-other", Text: "y", ReplyToMessageID: "60"})
	b.says("Nothing was sent. I don't know what this belongs to. To start something new, use /to and a name.")
	agents("other", chatapi.DirectoryRunning)
	b.must(b.UpdateAgent(b.ctx, "a", "renamed", "other"))
	b.due()
	b.receive(TelegramInbound{Text: "y", ReplyToMessageID: "60"})
	for _, m := range b.due() {
		if !strings.HasPrefix(m.Payload, "Nothing was sent") {
			t.Fatalf("the old owner gets %q", m.Payload)
		}
	}
	if got := b.messages(); len(got) != 1 {
		t.Fatalf("messages = %q", got)
	}
}

func TestTelegramUnlinkAndAnotherBotForgetEverything(t *testing.T) {
	for name, forget := range map[string]func(*bot){
		"owner":       func(b *bot) { _, err := b.UnlinkOwner(b.ctx, "telegram", "owner"); b.must(err) },
		"account":     func(b *bot) { b.must(b.Unlink(b.ctx, "telegram", "tg")) },
		"stop":        func(b *bot) { b.receive(TelegramInbound{Text: "/stop"}); b.due() },
		"another bot": func(b *bot) { _, err := b.ActivateBot(b.ctx, "telegram", "2", "bot2", ""); b.must(err) },
		"reset":       func(b *bot) { b.must(b.ResetChannelAccounts(b.ctx, "telegram")) },
	} {
		t.Run(name, func(t *testing.T) {
			b := newBot(t)
			_, err := b.ActivateBot(b.ctx, "telegram", "1", "bot", "")
			b.must(err)
			b.receive(TelegramInbound{Text: "/to builder x"})
			q := b.askIn(b.start(), "Which?")
			b.must(b.BindConversationMessage(b.ctx, "telegram", "tg", "1", 1))
			b.must(b.BindChannelMessage(b.ctx, "telegram", q.ID, "tg", "2"))
			forget(b)
			for _, table := range []string{"channel_links", "channel_outbox", "channel_messages", "conversation_channel_messages"} {
				var n int
				if err := b.db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil || n != 0 {
					t.Errorf("%s: %d rows, %v", table, n, err)
				}
			}
			if len(b.messages()) != 1 {
				t.Error("the conversation is gone")
			}
		})
	}
}
