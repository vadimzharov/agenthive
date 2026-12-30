package chatstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

// TelegramInbound is a private human update already filtered by the transport.
type TelegramInbound struct {
	ExternalUserID   string
	DisplayName      string
	Text             string
	ReplyToMessageID string
	CallbackData     string
	CallbackQueryID  string
	Unsupported      bool
	CodeAttempt      bool
	CodeHash         string
	Offset           int64
	BotID            string
	BotUsername      string
}

type telegramChoice struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
}
type telegramChoices struct {
	Text    string           `json:"text"`
	Choices []telegramChoice `json:"choices"`
}
type callbackNotice struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// ProcessTelegramUpdate applies a Telegram action, queues its response, and
// advances the polling cursor in one SQLite transaction.
func (s *Store) ProcessTelegramUpdate(ctx context.Context, u TelegramInbound) error {
	if u.Offset < 1 {
		return chatapi.ErrInvalid
	}
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := s.now()
	var signalID int64
	finish := func() error {
		_, e := tx.ExecContext(ctx, `INSERT INTO channel_state(channel,update_offset,bot_id,bot_username,state,error) VALUES('telegram',?,?,?,?, '') ON CONFLICT(channel) DO UPDATE SET update_offset=excluded.update_offset,bot_id=excluded.bot_id,bot_username=excluded.bot_username`, u.Offset, u.BotID, u.BotUsername, "connected")
		if e != nil {
			return e
		}
		if e = tx.Commit(); e != nil {
			return e
		}
		if signalID != 0 {
			s.signal(signalID)
		}
		return nil
	}
	var savedOffset int64
	offsetErr := tx.QueryRowContext(ctx, `SELECT update_offset FROM channel_state WHERE channel='telegram'`).Scan(&savedOffset)
	if offsetErr != nil && offsetErr != sql.ErrNoRows {
		return offsetErr
	}
	if offsetErr == nil && u.Offset <= savedOffset {
		return finish()
	}
	if u.ExternalUserID == "" {
		return finish()
	}
	if u.CodeAttempt {
		linkedByCode, codeErr := s.processLinkCode(ctx, tx, u, now)
		if codeErr != nil {
			return codeErr
		}
		if linkedByCode {
			return finish()
		}
	}
	link, err := scanChannelLink(tx.QueryRowContext(ctx, `SELECT channel,external_user_id,owner,display_name,linked_at,blocked FROM channel_links WHERE channel='telegram' AND external_user_id=?`, u.ExternalUserID))
	if err == chatapi.ErrNotFound {
		if u.CallbackQueryID != "" {
			if err = queueCallback(ctx, tx, u, "That question is not available to this account.", now); err != nil {
				return err
			}
		}
		return finish()
	}
	if u.CallbackQueryID == "" && strings.TrimSpace(u.Text) == "/agents" {
		if err = s.queueTelegramAgents(ctx, tx, link.Owner, u.ExternalUserID, now); err != nil {
			return err
		}
		return finish()
	}
	if u.CallbackQueryID == "" && strings.HasPrefix(strings.ToLower(strings.TrimSpace(u.Text)), "/to") {
		if err = s.processTelegramTo(ctx, tx, u, link, now); err != nil {
			return err
		}
		return finish()
	}
	if err != nil {
		return err
	}
	if strings.TrimSpace(u.Text) == "/stop" {
		for _, q := range []string{`DELETE FROM channel_outbox WHERE channel='telegram' AND (external_user_id=? OR owner=?)`, `DELETE FROM conversation_channel_messages WHERE channel='telegram' AND (external_user_id=? OR owner=?)`} {
			if _, err = tx.ExecContext(ctx, q, u.ExternalUserID, link.Owner); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM channel_messages WHERE channel='telegram' AND external_user_id=?`, u.ExternalUserID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM channel_links WHERE channel='telegram' AND owner=?`, link.Owner); err != nil {
			return err
		}
		if err = queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "Your Telegram account was unlinked from AgentHive.", now); err != nil {
			return err
		}
		return finish()
	}
	if _, err = tx.ExecContext(ctx, `UPDATE channel_links SET blocked=0 WHERE channel='telegram' AND external_user_id=?`, u.ExternalUserID); err != nil {
		return err
	}
	if u.Unsupported {
		if err = queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "Only text for now.", now); err != nil {
			return err
		}
		return finish()
	}
	// Telegram sends /start when someone opens a bot, and /start <code> for a
	// link that was used or has expired. Neither is an answer; other texts with
	// a slash, such as a path, are.
	if command := strings.Fields(u.Text); u.CallbackQueryID == "" && len(command) > 0 && command[0] == "/start" {
		if err = queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "This account is linked to AgentHive user "+strings.TrimPrefix(link.Owner, "local:")+". Use /agents to list your agents and /to <name> <text> to start a conversation. Reply to a question to answer it, or send /stop to unlink.", now); err != nil {
			return err
		}
		return finish()
	}
	if err = s.processLinkedAnswer(ctx, tx, u, link, now, &signalID); err != nil {
		return err
	}
	return finish()
}

func (s *Store) processTelegramTo(ctx context.Context, tx *sql.Tx, u TelegramInbound, link ChannelLink, now time.Time) error {
	name, text, err := telegramToTarget(strings.TrimSpace(u.Text))
	if err != nil {
		return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "Write the message after the name, for example: /to my agent Please review this.", now)
	}
	rows, err := tx.QueryContext(ctx, `SELECT agent_id,name,state FROM chat_directory WHERE owner=? ORDER BY length(name) DESC,name COLLATE NOCASE`, link.Owner)
	if err != nil {
		return err
	}
	type candidate struct{ id, name, state string }
	var agents []candidate
	for rows.Next() {
		var a candidate
		if err = rows.Scan(&a.id, &a.name, &a.state); err != nil {
			rows.Close()
			return err
		}
		agents = append(agents, a)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	var match *candidate
	if name == "" {
		remaining := strings.TrimSpace(strings.TrimSpace(u.Text)[3:])
		for i := range agents {
			if len(remaining) >= len(agents[i].name) && strings.EqualFold(remaining[:len(agents[i].name)], agents[i].name) && (len(remaining) == len(agents[i].name) || remaining[len(agents[i].name)] == ' ' || remaining[len(agents[i].name)] == '\n' || remaining[len(agents[i].name)] == '\t') {
				match = &agents[i]
				text = strings.TrimSpace(remaining[len(agents[i].name):])
				break
			}
		}
	}
	for i := range agents {
		if match != nil {
			break
		}
		if strings.EqualFold(name, agents[i].name) {
			match = &agents[i]
			break
		}
	}
	if match == nil {
		return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "I couldn't find that agent. Use /agents to see your agents.", now)
	}
	if strings.TrimSpace(text) == "" {
		return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "Write the message after the name, for example: /to my agent Please review this.", now)
	}
	if match.state == string(chatapi.DirectoryStopped) {
		return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "This agent is stopped. Chat doesn't start agents, so no message was sent.", now)
	}
	item, err := s.sendMessageTx(ctx, tx, chatapi.NewMessage{AgentID: match.id, AgentName: match.name, Owner: link.Owner, By: link.Owner, Channel: chatapi.ChannelTelegram, Text: text}, now)
	if errors.Is(err, chatapi.ErrTooManyWaiting) {
		return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "Too many messages are waiting for this agent. Try again when one finishes.", now)
	}
	if errors.Is(err, chatapi.ErrTooManyMessages) {
		return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "This agent has reached its message limit for the last hour.", now)
	}
	if errors.Is(err, chatapi.ErrInvalid) {
		return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "That message isn't valid or is too long.", now)
	}
	if err != nil {
		return err
	}
	status := "Your message was sent in a separate session. It doesn't know about the agent's open terminal. Reply to this message to continue."
	if match.state == string(chatapi.DirectoryBusy) || match.state == string(chatapi.DirectoryStarting) {
		status = "Your message is waiting in a separate session. It doesn't know about the agent's open terminal. Reply to this message to continue."
	}
	var title string
	if err = tx.QueryRowContext(ctx, `SELECT title FROM conversations WHERE id=?`, item.ConversationID).Scan(&title); err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]any{"conversationId": item.ConversationID, "agentName": match.name, "title": title, "text": status, "kind": "conversation_confirmation"})
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO channel_outbox(channel,owner,external_user_id,conversation_id,kind,payload,next_try,created_at) VALUES('telegram',?,?,?, ?,?,?,?)`, link.Owner, u.ExternalUserID, item.ConversationID, "conversation_confirmation", string(payload), now.UnixNano(), now.UnixNano())
	return err
}

func telegramToTarget(command string) (string, string, error) {
	command = strings.TrimSpace(command)
	if len(command) < 3 || !strings.EqualFold(command[:3], "/to") || (len(command) > 3 && command[3] != ' ' && command[3] != '\n' && command[3] != '\t') {
		return "", "", chatapi.ErrInvalid
	}
	rest := strings.TrimSpace(command[3:])
	if strings.HasPrefix(rest, "\"") {
		end := strings.Index(rest[1:], "\"")
		if end < 0 {
			return "", "", chatapi.ErrInvalid
		}
		return rest[1 : end+1], strings.TrimSpace(rest[end+2:]), nil
	}
	if rest == "" {
		return "", "", chatapi.ErrInvalid
	}
	return "", rest, nil
}

func (s *Store) queueTelegramAgents(ctx context.Context, tx *sql.Tx, owner, externalID string, now time.Time) error {
	rows, err := tx.QueryContext(ctx, `SELECT d.agent_id,d.name,d.state,EXISTS(SELECT 1 FROM conversation_items i JOIN conversations c ON c.id=i.conversation_id WHERE c.agent_id=d.agent_id AND i.kind='message' AND i.state='waiting') FROM chat_directory d WHERE d.owner=? ORDER BY d.name COLLATE NOCASE,d.agent_id`, owner)
	if err != nil {
		return err
	}
	var lines []string
	for rows.Next() {
		var id, name, state string
		var waiting bool
		if err = rows.Scan(&id, &name, &state, &waiting); err != nil {
			rows.Close()
			return err
		}
		label := state
		if waiting && (state == "busy" || state == "starting") {
			label += ", a message waits"
		}
		lines = append(lines, fmt.Sprintf("%s — %s", name, label))
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	text := "None of your agents has Chat. Add it in AgentHive with Edit on the agent."
	if len(lines) > 0 {
		text = strings.Join(lines, "\n") + "\n\nWrite to one with /to <name> <text>."
	}
	for _, part := range telegramLineChunks(text, 4096) {
		if err = queueTelegramDirect(ctx, tx, externalID, "direct_notice", part, now); err != nil {
			return err
		}
	}
	return nil
}

func telegramLineChunks(text string, limit int) []string {
	var chunks []string
	var current strings.Builder
	units := 0
	for _, line := range strings.Split(text, "\n") {
		lineUnits := len(utf16.Encode([]rune(line)))
		if units > 0 && units+1+lineUnits > limit {
			chunks = append(chunks, current.String())
			current.Reset()
			units = 0
		}
		if units > 0 {
			current.WriteByte('\n')
			units++
		}
		current.WriteString(line)
		units += lineUnits
	}
	if current.Len() > 0 {
		chunks = append(chunks, current.String())
	}
	return chunks
}

func (s *Store) processLinkCode(ctx context.Context, tx *sql.Tx, u TelegramInbound, now time.Time) (bool, error) {
	var owner string
	var expires int64
	var used int
	err := tx.QueryRowContext(ctx, `SELECT owner,expires_at,used FROM link_codes WHERE channel='telegram' AND code_hash=?`, u.CodeHash).Scan(&owner, &expires, &used)
	if err == nil && used == 0 && expires > now.UnixNano() {
		if _, err = tx.ExecContext(ctx, `UPDATE link_codes SET used=1 WHERE channel='telegram' AND code_hash=? AND used=0`, u.CodeHash); err != nil {
			return false, err
		}
		rows, e := tx.QueryContext(ctx, `SELECT external_user_id,display_name FROM channel_links WHERE channel='telegram' AND (external_user_id=? OR owner=?)`, u.ExternalUserID, owner)
		if e != nil {
			return false, e
		}
		type oldAccount struct{ id, name string }
		var old []oldAccount
		for rows.Next() {
			var x oldAccount
			if e = rows.Scan(&x.id, &x.name); e != nil {
				rows.Close()
				return false, e
			}
			old = append(old, x)
		}
		if e = rows.Err(); e != nil {
			rows.Close()
			return false, e
		}
		rows.Close()
		if _, err = tx.ExecContext(ctx, `DELETE FROM channel_links WHERE channel='telegram' AND (external_user_id=? OR owner=?)`, u.ExternalUserID, owner); err != nil {
			return false, err
		}
		for _, q := range []string{`DELETE FROM channel_outbox WHERE channel='telegram' AND (external_user_id=? OR owner=?)`, `DELETE FROM conversation_channel_messages WHERE channel='telegram' AND (external_user_id=? OR owner=?)`} {
			if _, err = tx.ExecContext(ctx, q, u.ExternalUserID, owner); err != nil {
				return false, err
			}
		}
		for _, x := range old {
			if _, err = tx.ExecContext(ctx, `DELETE FROM channel_messages WHERE channel='telegram' AND external_user_id=?`, x.id); err != nil {
				return false, err
			}
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM channel_messages WHERE channel='telegram' AND external_user_id=?`, u.ExternalUserID); err != nil {
			return false, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO channel_links(channel,external_user_id,owner,display_name,linked_at,blocked) VALUES('telegram',?,?,?,?,0)`, u.ExternalUserID, owner, u.DisplayName, now.UnixNano()); err != nil {
			return false, err
		}
		for _, x := range old {
			if x.id == u.ExternalUserID {
				continue
			}
			if err = queueTelegramDirect(ctx, tx, x.id, "direct_notice", "Your Telegram account was unlinked from AgentHive.", now); err != nil {
				return false, err
			}
		}
		ownerName := strings.TrimPrefix(owner, "local:")
		if err = queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "Linked to AgentHive user "+ownerName+". Use /agents to list your agents and /to <name> <text> to start a conversation. Reply to a question to answer it.", now); err != nil {
			return false, err
		}
		if err = queueOpenTelegramQuestions(ctx, tx, owner, now); err != nil {
			return false, err
		}
		return true, nil
	}
	if err != nil && err != sql.ErrNoRows {
		return false, err
	}
	return false, nil
}

func (s *Store) processLinkedAnswer(ctx context.Context, tx *sql.Tx, u TelegramInbound, link ChannelLink, now time.Time, signalID *int64) error {
	questionID := int64(0)
	answerText := u.Text
	callback := u.CallbackQueryID != ""
	if u.CallbackData != "" {
		id, err := strconv.ParseInt(u.CallbackData, 10, 64)
		if err != nil {
			return queueCallback(ctx, tx, u, "That choice is not available.", now)
		}
		questionID = id
	}
	if u.ReplyToMessageID != "" {
		if err := tx.QueryRowContext(ctx, `SELECT question_id FROM channel_messages WHERE channel='telegram' AND external_user_id=? AND message_id=?`, u.ExternalUserID, u.ReplyToMessageID).Scan(&questionID); err != nil {
			if err == sql.ErrNoRows {
				var conversationID int64
				var owner, currentOwner, kind, agentID, agentName string
				lookupErr := tx.QueryRowContext(ctx, `SELECT m.conversation_id,m.owner,c.owner,m.kind,c.agent_id,c.agent_name FROM conversation_channel_messages m JOIN conversations c ON c.id=m.conversation_id WHERE m.channel='telegram' AND m.external_user_id=? AND m.message_id=?`, u.ExternalUserID, u.ReplyToMessageID).Scan(&conversationID, &owner, &currentOwner, &kind, &agentID, &agentName)
				if lookupErr == sql.ErrNoRows {
					return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "I don't know what this belongs to. Use /to <name> <text>.", now)
				}
				if lookupErr != nil {
					return lookupErr
				}
				if owner != link.Owner || currentOwner != link.Owner || (kind != "conversation_confirmation" && kind != "conversation_reply" && kind != "conversation_failure") {
					return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "This message can't continue that conversation. Use /to "+agentName+" <text> to start one.", now)
				}
				item, sendErr := s.sendMessageTx(ctx, tx, chatapi.NewMessage{AgentID: agentID, AgentName: agentName, Owner: owner, ConversationID: conversationID, By: owner, Channel: chatapi.ChannelTelegram, Text: u.Text}, now)
				if errors.Is(sendErr, chatapi.ErrTooManyWaiting) {
					return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "Too many messages are waiting for this agent. Try again when one finishes.", now)
				}
				if errors.Is(sendErr, chatapi.ErrTooManyMessages) {
					return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "This agent has reached its message limit for the last hour.", now)
				}
				if errors.Is(sendErr, chatapi.ErrInvalid) {
					return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "That message isn't valid or is too long.", now)
				}
				if sendErr != nil {
					return sendErr
				}
				var title string
				if e := tx.QueryRowContext(ctx, `SELECT title FROM conversations WHERE id=?`, item.ConversationID).Scan(&title); e != nil {
					return e
				}
				payload, e := json.Marshal(map[string]any{"conversationId": item.ConversationID, "agentName": agentName, "title": title, "text": "Your message was sent. Reply to this message to continue.", "kind": "conversation_confirmation"})
				if e != nil {
					return e
				}
				_, e = tx.ExecContext(ctx, `INSERT INTO channel_outbox(channel,owner,external_user_id,conversation_id,kind,payload,next_try,created_at) VALUES('telegram',?,?,?, ?,?,?,?)`, owner, u.ExternalUserID, item.ConversationID, "conversation_confirmation", string(payload), now.UnixNano(), now.UnixNano())
				return e
			}
			return err
		}
	}
	if questionID == 0 {
		rows, err := tx.QueryContext(ctx, `SELECT id FROM questions WHERE owner=? AND kind='question' AND status='open' ORDER BY id DESC LIMIT 11`, link.Owner)
		if err != nil {
			return err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if len(ids) == 0 {
			return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "No question is waiting. Reply to a conversation message to continue it, or use /to <name> <text> to start a conversation.", now)
		}
		if len(ids) > 1 {
			if _, err = tx.ExecContext(ctx, `INSERT INTO pending_answers(channel,external_user_id,text,expires_at) VALUES('telegram',?,?,?) ON CONFLICT(channel,external_user_id) DO UPDATE SET text=excluded.text,expires_at=excluded.expires_at`, u.ExternalUserID, u.Text, now.Add(10*time.Minute).UnixNano()); err != nil {
				return err
			}
			choiceCount := min(len(ids), 10)
			choices := make([]telegramChoice, 0, choiceCount)
			for _, id := range ids[:choiceCount] {
				q, e := get(ctx, tx, id, s.now)
				if e != nil {
					return e
				}
				label := fmt.Sprintf("%d · %s · %s", q.ID, q.AgentName, q.Text)
				runes := []rune(label)
				if len(runes) > 60 {
					label = string(runes[:60])
				}
				choices = append(choices, telegramChoice{ID: q.ID, Label: label})
			}
			choicePrompt := "Which question should get this answer?"
			if len(ids) > choiceCount {
				choicePrompt += " Reply to a question to answer an older one."
			}
			body, _ := json.Marshal(telegramChoices{Text: choicePrompt, Choices: choices})
			if err = queueTelegramDirect(ctx, tx, u.ExternalUserID, "question_choices", string(body), now); err != nil {
				return err
			}
			return nil
		}
		questionID = ids[0]
	}
	q, err := get(ctx, tx, questionID, s.now)
	if err != nil || q.Owner != link.Owner {
		if callback {
			return queueCallback(ctx, tx, u, "That question is not available to this account.", now)
		}
		return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "That question is not waiting for this account.", now)
	}
	if q.Kind == chatapi.KindNote {
		return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "That was a note, not an open question. Use /to "+q.AgentName+" <text> to start a conversation.", now)
	}
	if callback {
		var expires int64
		err = tx.QueryRowContext(ctx, `SELECT text,expires_at FROM pending_answers WHERE channel='telegram' AND external_user_id=?`, u.ExternalUserID).Scan(&answerText, &expires)
		if err == sql.ErrNoRows {
			return queueCallback(ctx, tx, u, "That choice expired. Send your answer again.", now)
		}
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM pending_answers WHERE channel='telegram' AND external_user_id=?`, u.ExternalUserID); err != nil {
			return err
		}
		if expires <= now.UnixNano() {
			return queueCallback(ctx, tx, u, "That choice expired. Send your answer again.", now)
		}
	}
	if q.Status == chatapi.StatusAnswered && q.Answer != nil {
		var conversationID int64
		if err = tx.QueryRowContext(ctx, `SELECT COALESCE(conversation_id,0) FROM questions WHERE id=?`, q.ID).Scan(&conversationID); err != nil {
			return err
		}
		if conversationID != 0 {
			item, sendErr := s.sendMessageTx(ctx, tx, chatapi.NewMessage{AgentID: q.AgentID, AgentName: q.AgentName, Owner: link.Owner, ConversationID: conversationID, By: link.Owner, Channel: chatapi.ChannelTelegram, Text: u.Text}, now)
			if errors.Is(sendErr, chatapi.ErrTooManyWaiting) {
				return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "Too many messages are waiting for this agent. Try again when one finishes.", now)
			}
			if errors.Is(sendErr, chatapi.ErrTooManyMessages) {
				return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "This agent has reached its message limit for the last hour.", now)
			}
			if errors.Is(sendErr, chatapi.ErrInvalid) {
				return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "That message isn't valid or is too long.", now)
			}
			if sendErr != nil {
				return sendErr
			}
			return queueTelegramConversationConfirmation(ctx, tx, link, item.ConversationID, q.AgentName, "Your message was sent. Reply to this message to continue.", now)
		}
		text := fmt.Sprintf("That terminal question was already answered: %s. Use /to %s <text> to start a conversation.", q.Answer.Text, q.AgentName)
		if callback {
			return queueCallback(ctx, tx, u, text, now)
		}
		return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", text, now)
	}
	if q.Status != chatapi.StatusOpen {
		return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "That terminal question is no longer open. Use /to "+q.AgentName+" <text> to start a conversation.", now)
	}
	if answerText == "" {
		return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "Only text for now.", now)
	}
	answer := chatapi.Answer{Text: answerText, By: link.Owner, Channel: chatapi.ChannelTelegram, At: now}
	answered, err := answerQuestionTx(ctx, tx, q.ID, answer, now)
	if err != nil {
		return err
	}
	*signalID = answered.ID
	if callback {
		return queueCallback(ctx, tx, u, "Answer sent.", now)
	}
	return queueTelegramDirect(ctx, tx, u.ExternalUserID, "direct_notice", "Answer sent.", now)
}

func scanChannelLink(row rowScanner) (ChannelLink, error) {
	var l ChannelLink
	var linked int64
	var blocked int
	err := row.Scan(&l.Channel, &l.ExternalUserID, &l.Owner, &l.DisplayName, &linked, &blocked)
	if err == sql.ErrNoRows {
		return l, chatapi.ErrNotFound
	}
	if err != nil {
		return l, err
	}
	l.LinkedAt = time.Unix(0, linked).UTC()
	l.Blocked = blocked != 0
	return l, nil
}
func queueTelegramDirect(ctx context.Context, tx *sql.Tx, externalID, kind, payload string, now time.Time) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO channel_outbox(channel,owner,external_user_id,kind,payload,next_try,created_at) VALUES('telegram','',?,?,?,?,?)`, externalID, kind, payload, now.UnixNano(), now.UnixNano())
	return err
}

func queueTelegramConversationConfirmation(ctx context.Context, tx *sql.Tx, link ChannelLink, conversationID int64, agentName, text string, now time.Time) error {
	var title string
	if err := tx.QueryRowContext(ctx, `SELECT title FROM conversations WHERE id=? AND owner=?`, conversationID, link.Owner).Scan(&title); err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]any{"conversationId": conversationID, "agentName": agentName, "title": title, "text": text, "kind": "conversation_confirmation"})
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO channel_outbox(channel,owner,external_user_id,conversation_id,kind,payload,next_try,created_at) VALUES('telegram',?,?,?, ?,?,?,?)`, link.Owner, link.ExternalUserID, conversationID, "conversation_confirmation", string(payload), now.UnixNano(), now.UnixNano())
	return err
}
func queueCallback(ctx context.Context, tx *sql.Tx, u TelegramInbound, text string, now time.Time) error {
	payload, _ := json.Marshal(callbackNotice{ID: u.CallbackQueryID, Text: text})
	_, err := tx.ExecContext(ctx, `INSERT INTO channel_outbox(channel,owner,external_user_id,kind,payload,next_try,created_at) VALUES('telegram','',?,?,?,?,?)`, u.ExternalUserID, "callback_ack", string(payload), now.UnixNano(), now.UnixNano())
	return err
}
func queueOpenTelegramQuestions(ctx context.Context, tx *sql.Tx, owner string, now time.Time) error {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM questions WHERE owner=? AND kind='question' AND status='open' ORDER BY id DESC`, owner)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, id := range ids {
		q, e := get(ctx, tx, id, time.Now)
		if e != nil {
			return e
		}
		payload := mustJSON(struct {
			ID        int64        `json:"id"`
			Kind      chatapi.Kind `json:"kind"`
			AgentName string       `json:"agentName"`
			Text      string       `json:"text"`
		}{q.ID, q.Kind, q.AgentName, q.Text})
		if e = queueOwnerChannelMessage(ctx, tx, owner, id, "question", payload, now); e != nil {
			return e
		}
		if telegramUTF16Units(q.Text) > 4096 {
			if e = queueOwnerChannelMessage(ctx, tx, owner, id, "question_file", q.Text, now); e != nil {
				return e
			}
		}
	}
	return nil
}
