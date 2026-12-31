package chatstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

const (
	telegramMessageUnits = 4096
	exampleText          = "Check the retry design"
)

// telegramCommand splits the first word from the rest. A path such as
// /to-do/list.md is a word of its own, so it isn't mistaken for /to.
func telegramCommand(text string) (command, rest string) {
	text = strings.TrimSpace(text)
	i := strings.IndexFunc(text, unicode.IsSpace)
	if i < 0 {
		return strings.ToLower(text), ""
	}
	return strings.ToLower(text[:i]), strings.TrimSpace(text[i:])
}

// telegramAgents returns the agents the user can write to.
func telegramAgents(ctx context.Context, tx *sql.Tx, owner string) ([]chatapi.DirectoryAgent, error) {
	rows, err := tx.QueryContext(ctx, `SELECT agent_id,name,owner,state FROM chat_directory WHERE owner=? ORDER BY name COLLATE NOCASE,agent_id`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []chatapi.DirectoryAgent
	for rows.Next() {
		var a chatapi.DirectoryAgent
		if err = rows.Scan(&a.ID, &a.Name, &a.Owner, &a.State); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// queueTelegramAgents answers /agents.
func queueTelegramAgents(ctx context.Context, tx *sql.Tx, link ChannelLink, now time.Time) error {
	agents, err := telegramAgents(ctx, tx, link.Owner)
	if err != nil {
		return err
	}
	if len(agents) == 0 {
		return queueTelegramDirect(ctx, tx, link.ExternalUserID, "direct_notice", "None of your agents has Chat. Add it in AgentHive with Edit on the agent.", now)
	}
	lines, example := []string{"Your agents:"}, ""
	for _, a := range agents {
		var waits bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM conversation_items i JOIN conversations c ON c.id=i.conversation_id WHERE c.agent_id=? AND c.from_agent_id='' AND i.kind='message' AND i.state='waiting')`, a.ID).Scan(&waits); err != nil {
			return err
		}
		line := a.Name + ": " + string(a.State)
		if waits {
			line += ", a message waits"
		}
		lines = append(lines, line)
		if example == "" && a.State != chatapi.DirectoryStopped {
			example = a.Name
		}
	}
	if example == "" {
		example = agents[0].Name
	}
	lines = append(lines, "", "Write /to and a name, for example:", "/to "+example+" "+exampleText)
	for _, part := range telegramLineChunks(strings.Join(lines, "\n"), telegramMessageUnits) {
		if err = queueTelegramDirect(ctx, tx, link.ExternalUserID, "direct_notice", part, now); err != nil {
			return err
		}
	}
	return nil
}

// telegramLineChunks splits a list at line ends.
func telegramLineChunks(text string, limit int) []string {
	var chunks []string
	current := ""
	for i, line := range strings.Split(text, "\n") {
		switch {
		case i == 0:
			current = line
		case telegramUTF16Units(current)+1+telegramUTF16Units(line) > limit:
			chunks = append(chunks, current)
			current = line
		default:
			current += "\n" + line
		}
	}
	return append(chunks, current)
}

// processTelegramTo starts a conversation: /to <name> <text>.
func (s *Store) processTelegramTo(ctx context.Context, tx *sql.Tx, link ChannelLink, rest string, now time.Time) error {
	notice := func(text string) error {
		return queueTelegramDirect(ctx, tx, link.ExternalUserID, "direct_notice", text, now)
	}
	if rest == "" {
		return notice("Nothing was sent. Write a name and the message after /to, for example:\n/to my-agent " + exampleText + "\n\n/agents lists your agents.")
	}
	agents, err := telegramAgents(ctx, tx, link.Owner)
	if err != nil {
		return err
	}
	agent, text := matchAgent(rest, agents)
	switch {
	case agent == nil:
		return notice("Nothing was sent: none of your agents with Chat has that name. /agents lists them.")
	case text == "":
		return notice("Nothing was sent. Write the message after the name, for example:\n/to " + agent.Name + " " + exampleText)
	}
	return s.sendTelegramMessage(ctx, tx, link, agent.ID, agent.Name, 0, text, now)
}

// matchAgent finds the agent a text starts with, and returns the rest. Names
// can have spaces: the longest one wins, unless the name is in quotes, which
// phones like to turn into typographic ones.
func matchAgent(text string, agents []chatapi.DirectoryAgent) (*chatapi.DirectoryAgent, string) {
	const quotes = "\"“”„«»"
	if r, n := utf8.DecodeRuneInString(text); strings.ContainsRune(quotes, r) {
		text = text[n:]
		end := strings.IndexAny(text, quotes)
		if end < 0 {
			return nil, ""
		}
		_, n = utf8.DecodeRuneInString(text[end:])
		for i := range agents {
			if strings.EqualFold(strings.TrimSpace(text[:end]), agents[i].Name) {
				return &agents[i], strings.TrimSpace(text[end+n:])
			}
		}
		return nil, ""
	}
	var found *chatapi.DirectoryAgent
	for i := range agents {
		n := len(agents[i].Name)
		if len(text) < n || !strings.EqualFold(text[:n], agents[i].Name) || found != nil && n <= len(found.Name) {
			continue
		}
		if next, _ := utf8.DecodeRuneInString(text[n:]); len(text) == n || unicode.IsSpace(next) {
			found = &agents[i]
		}
	}
	if found == nil {
		return nil, ""
	}
	return found, strings.TrimSpace(text[len(found.Name):])
}

// continueTelegramConversation handles a Reply to a message that isn't a
// question or note.
func (s *Store) continueTelegramConversation(ctx context.Context, tx *sql.Tx, u TelegramInbound, link ChannelLink, now time.Time) error {
	var id int64
	var agentID, agentName string
	err := tx.QueryRowContext(ctx, `SELECT c.id,c.agent_id,c.agent_name FROM conversation_channel_messages m JOIN conversations c ON c.id=m.conversation_id WHERE m.channel='telegram' AND m.external_user_id=? AND m.message_id=? AND c.owner=? AND c.from_agent_id=''`, u.ExternalUserID, u.ReplyToMessageID, link.Owner).Scan(&id, &agentID, &agentName)
	if err == sql.ErrNoRows {
		return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "Nothing was sent. I don't know what this belongs to. To start something new, use /to and a name.", now)
	}
	if err != nil {
		return err
	}
	return s.sendTelegramMessage(ctx, tx, link, agentID, agentName, id, u.Text, now)
}

// sendTelegramMessage sends the user's message to one of their agents, in a
// new conversation if the ID is 0. The user gets a confirmation, which they
// can reply to, or the reason why nothing was sent.
func (s *Store) sendTelegramMessage(ctx context.Context, tx *sql.Tx, link ChannelLink, agentID, agentName string, conversationID int64, text string, now time.Time) error {
	var state chatapi.DirectoryState
	err := tx.QueryRowContext(ctx, `SELECT name,state FROM chat_directory WHERE agent_id=? AND owner=?`, agentID, link.Owner).Scan(&agentName, &state)
	var refused string
	switch {
	case err == sql.ErrNoRows:
		refused = agentName + " was deleted or doesn't have Chat anymore."
	case err != nil:
		return err
	case state == chatapi.DirectoryStopped:
		refused = agentName + " is stopped. Start it in AgentHive first."
	}
	if refused == "" {
		item, err := s.sendMessageTx(ctx, tx, chatapi.NewMessage{AgentID: agentID, AgentName: agentName, Owner: link.Owner, ConversationID: conversationID, By: link.Owner, Channel: chatapi.ChannelTelegram, Text: text}, now)
		switch {
		case err == nil:
			confirmation := "Sent to " + agentName + "."
			if conversationID == 0 {
				confirmation += " This is a new conversation. It doesn't continue the agent's terminal session."
			}
			switch state {
			case chatapi.DirectoryBusy:
				confirmation += " The agent is busy, so your message waits."
			case chatapi.DirectoryStarting:
				confirmation += " The agent is starting, so your message waits."
			}
			return queueConversationMessage(ctx, tx, link.Owner, item.ConversationID, confirmation, now)
		case errors.Is(err, chatapi.ErrTooManyWaiting):
			refused = fmt.Sprintf("%d messages already wait for %s. Try again when it has finished one.", chatapi.MaxWaitingMessages, agentName)
		case errors.Is(err, chatapi.ErrTooManyMessages):
			refused = agentName + " got as many messages as allowed in the last hour. Try again later."
		case errors.Is(err, chatapi.ErrInvalid):
			refused = "the message is empty or too long."
		default:
			return err
		}
	}
	return queueTelegramDirect(ctx, tx, link.ExternalUserID, "direct_notice", "Nothing was sent: "+refused, now)
}

// cannotContinue explains why a Reply to a note, or to a question that isn't
// open anymore, started nothing, and shows how to start a conversation.
func cannotContinue(q chatapi.Question, text string) string {
	what := "This question was dismissed. It"
	switch {
	case q.Kind == chatapi.KindNote:
		what = "This note"
	case q.Status == chatapi.StatusAnswered:
		what = "This question was already answered. It"
	}
	if text = strings.TrimSpace(text); text == "" || telegramUTF16Units(text) > telegramMessageUnits/2 {
		text = exampleText
	}
	return "Nothing was sent. " + what + " came from the agent's own session, and you can't continue that one here. To start something new:\n/to " + q.AgentName + " " + text
}

// queueConversationMessage queues a message that belongs to a conversation:
// replying to it continues the conversation. It isn't queued if the owner has
// no linked account.
func queueConversationMessage(ctx context.Context, tx *sql.Tx, owner string, conversationID int64, text string, now time.Time) error {
	kinds := []string{"conversation_message"}
	if telegramUTF16Units(text) > telegramMessageUnits {
		kinds = append(kinds, "conversation_file")
	}
	for _, kind := range kinds {
		if _, err := tx.ExecContext(ctx, `INSERT INTO channel_outbox(channel,owner,conversation_id,kind,payload,next_try,created_at) SELECT channel,owner,?,?,?,?,? FROM channel_links WHERE channel='telegram' AND owner=? AND EXISTS(SELECT 1 FROM conversations c WHERE c.id=? AND c.owner=? AND c.from_agent_id='')`, conversationID, kind, text, now.UnixNano(), now.UnixNano(), owner, conversationID, owner); err != nil {
			return err
		}
	}
	return nil
}

// queueRunOutcome tells the owner how a run ended if they wrote last from
// Telegram.
func queueRunOutcome(ctx context.Context, tx *sql.Tx, conversationID int64, outcome, text string, now time.Time) error {
	var owner, agentName string
	if err := tx.QueryRowContext(ctx, `SELECT owner,agent_name FROM conversations WHERE id=?`, conversationID).Scan(&owner, &agentName); err != nil {
		return err
	}
	channel, err := lastWrittenFrom(ctx, tx, conversationID, owner)
	if err != nil || channel != chatapi.ChannelTelegram {
		return err
	}
	const again = "\n\nReply to this message to send another one."
	switch outcome {
	case string(chatapi.RunSucceeded):
		text = agentName + ":\n" + text
	case "rejected":
		text = agentName + " didn't get your message. " + text + again
	default:
		text = agentName + " didn't finish. " + text + again
	}
	return queueConversationMessage(ctx, tx, owner, conversationID, text, now)
}

// lastWrittenFrom returns where the owner's newest message or answer in a
// conversation came from.
func lastWrittenFrom(ctx context.Context, tx *sql.Tx, conversationID int64, owner string) (string, error) {
	var channel string
	var at int64
	if err := tx.QueryRowContext(ctx, `SELECT channel,at FROM conversation_items WHERE conversation_id=? AND kind='message' AND by=? ORDER BY id DESC LIMIT 1`, conversationID, owner).Scan(&channel, &at); err != nil && err != sql.ErrNoRows {
		return "", err
	}
	rows, err := tx.QueryContext(ctx, `SELECT answer FROM questions WHERE conversation_id=? AND status='answered' AND to_agent_id=''`, conversationID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		var answer chatapi.Answer
		if err = rows.Scan(&raw); err != nil {
			return "", err
		}
		if err = json.Unmarshal([]byte(raw), &answer); err != nil {
			return "", err
		}
		if answer.By == owner && answer.At.UnixNano() >= at {
			channel, at = string(answer.Channel), answer.At.UnixNano()
		}
	}
	return channel, rows.Err()
}
