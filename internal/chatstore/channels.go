package chatstore

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

// ChannelLink is the chat API account-link shape.
type ChannelLink = chatapi.ChannelLink

// LinkCode is the chat API one-use link-code shape.
type LinkCode = chatapi.LinkCode

// OutboxMessage is durable work for a channel sender.
type OutboxMessage struct {
	ID             int64
	Channel        string
	Owner          string
	ExternalUserID string
	QuestionID     sql.NullInt64
	ConversationID sql.NullInt64
	Kind           string
	Payload        string
	Attempts       int
	NextTry        time.Time
	CreatedAt      time.Time
}

// PutLink atomically replaces either side of an account/channel association.
func (s *Store) PutLink(ctx context.Context, l ChannelLink) error {
	if l.Channel == "" || l.ExternalUserID == "" || l.Owner == "" || l.DisplayName == "" || l.LinkedAt.IsZero() {
		return chatapi.ErrInvalid
	}
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `DELETE FROM channel_links WHERE channel=? AND (external_user_id=? OR owner=?)`, l.Channel, l.ExternalUserID, l.Owner); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO channel_links(channel,external_user_id,owner,display_name,linked_at,blocked) VALUES(?,?,?,?,?,?)`, l.Channel, l.ExternalUserID, l.Owner, l.DisplayName, l.LinkedAt.UTC().UnixNano(), boolInt(l.Blocked))
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Link returns the owner account mapping for a channel user.
func (s *Store) Link(ctx context.Context, channel, externalID string) (ChannelLink, error) {
	var l ChannelLink
	var linked int64
	var blocked int
	err := s.db.QueryRowContext(ctx, `SELECT channel,external_user_id,owner,display_name,linked_at,blocked FROM channel_links WHERE channel=? AND external_user_id=?`, channel, externalID).Scan(&l.Channel, &l.ExternalUserID, &l.Owner, &l.DisplayName, &linked, &blocked)
	if err == sql.ErrNoRows {
		return l, chatapi.ErrNotFound
	}
	l.LinkedAt, l.Blocked = time.Unix(0, linked).UTC(), blocked != 0
	return l, err
}

// Links lists an owner's connected accounts.
func (s *Store) Links(ctx context.Context, owner string) ([]ChannelLink, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT channel,external_user_id,owner,display_name,linked_at,blocked FROM channel_links WHERE owner=? ORDER BY channel`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChannelLink{}
	for rows.Next() {
		var l ChannelLink
		var linked int64
		var blocked int
		if err = rows.Scan(&l.Channel, &l.ExternalUserID, &l.Owner, &l.DisplayName, &linked, &blocked); err != nil {
			return nil, err
		}
		l.LinkedAt, l.Blocked = time.Unix(0, linked).UTC(), blocked != 0
		out = append(out, l)
	}
	return out, rows.Err()
}

// Unlink removes an external account mapping.
func (s *Store) Unlink(ctx context.Context, channel, externalID string) error {
	return s.update(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{`DELETE FROM channel_outbox WHERE channel=? AND external_user_id=?`, `DELETE FROM conversation_channel_messages WHERE channel=? AND external_user_id=?`, `DELETE FROM channel_messages WHERE channel=? AND external_user_id=?`, `DELETE FROM channel_links WHERE channel=? AND external_user_id=?`} {
			if _, err := tx.ExecContext(ctx, q, channel, externalID); err != nil {
				return err
			}
		}
		return nil
	})
}

// UnlinkOwner removes and returns one owner's account for a channel.
func (s *Store) UnlinkOwner(ctx context.Context, channel, owner string) (ChannelLink, error) {
	var l ChannelLink
	var linked int64
	var blocked int
	err := s.db.QueryRowContext(ctx, `SELECT channel,external_user_id,owner,display_name,linked_at,blocked FROM channel_links WHERE channel=? AND owner=?`, channel, owner).Scan(&l.Channel, &l.ExternalUserID, &l.Owner, &l.DisplayName, &linked, &blocked)
	if err == sql.ErrNoRows {
		return l, chatapi.ErrNotFound
	}
	if err != nil {
		return l, err
	}
	for _, q := range []string{`DELETE FROM channel_outbox WHERE channel=? AND owner=?`, `DELETE FROM conversation_channel_messages WHERE channel=? AND owner=?`, `DELETE FROM channel_messages WHERE channel=? AND external_user_id=?`} {
		arg := owner
		if q == `DELETE FROM channel_messages WHERE channel=? AND external_user_id=?` {
			arg = l.ExternalUserID
		}
		if _, err = s.db.ExecContext(ctx, q, channel, arg); err != nil {
			return l, err
		}
	}
	l.LinkedAt = time.Unix(0, linked).UTC()
	l.Blocked = blocked != 0
	_, err = s.db.ExecContext(ctx, `DELETE FROM channel_links WHERE channel=? AND owner=?`, channel, owner)
	return l, err
}

// SetLinkBlocked records Telegram's blocked-bot response; a later user message clears it.
func (s *Store) SetLinkBlocked(ctx context.Context, channel, externalID string, blocked bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE channel_links SET blocked=? WHERE channel=? AND external_user_id=?`, boolInt(blocked), channel, externalID)
	return err
}

// PutLinkCode replaces an owner's unused code for a channel. Hash is the only code material persisted.
func (s *Store) PutLinkCode(ctx context.Context, c LinkCode) error {
	if c.Channel == "" || c.Hash == "" || c.Owner == "" || c.Expires.IsZero() {
		return chatapi.ErrInvalid
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM link_codes WHERE channel=? AND owner=? AND used=0`, c.Channel, c.Owner)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO link_codes(channel,code_hash,owner,expires_at,used) VALUES(?,?,?,?,0)`, c.Channel, c.Hash, c.Owner, c.Expires.UTC().UnixNano())
	return err
}

// ConsumeLinkCode marks a valid code used exactly once and returns its owner.
func (s *Store) ConsumeLinkCode(ctx context.Context, channel, hash string) (string, error) {
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var owner string
	var expires int64
	var used int
	err = tx.QueryRowContext(ctx, `SELECT owner,expires_at,used FROM link_codes WHERE channel=? AND code_hash=?`, channel, hash).Scan(&owner, &expires, &used)
	if err == sql.ErrNoRows || used != 0 || expires <= s.now().UnixNano() {
		return "", chatapi.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE link_codes SET used=1 WHERE channel=? AND code_hash=? AND used=0`, channel, hash); err != nil {
		return "", err
	}
	return owner, tx.Commit()
}

// SaveBotState commits an update offset with its bot identity.
func (s *Store) SaveBotState(ctx context.Context, channel string, offset int64, botID, username string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO channel_state(channel,update_offset,bot_id,bot_username) VALUES(?,?,?,?) ON CONFLICT(channel) DO UPDATE SET update_offset=excluded.update_offset,bot_id=excluded.bot_id,bot_username=excluded.bot_username`, channel, offset, botID, username)
	return err
}

// BotState reads the last Telegram update offset and bot identity.
func (s *Store) BotState(ctx context.Context, channel string) (int64, string, string, error) {
	var offset int64
	var botID, username string
	err := s.db.QueryRowContext(ctx, `SELECT update_offset,bot_id,bot_username FROM channel_state WHERE channel=?`, channel).Scan(&offset, &botID, &username)
	if err == sql.ErrNoRows {
		return 0, "", "", nil
	}
	return offset, botID, username, err
}

// QueueChannelMessage durably queues a send or state update.
func (s *Store) QueueChannelMessage(ctx context.Context, m OutboxMessage) error {
	if m.Channel == "" || m.Owner == "" || m.Kind == "" || m.Payload == "" {
		return chatapi.ErrInvalid
	}
	createdAt := m.CreatedAt
	if createdAt.IsZero() {
		createdAt = m.NextTry
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO channel_outbox(channel,owner,question_id,kind,payload,attempts,next_try,created_at) VALUES(?,?,?,?,?,0,?,?) ON CONFLICT(channel,question_id,kind,owner) DO UPDATE SET attempts=CASE WHEN channel_outbox.payload<>excluded.payload THEN 0 ELSE channel_outbox.attempts END,payload=excluded.payload,next_try=excluded.next_try,created_at=CASE WHEN channel_outbox.payload<>excluded.payload THEN excluded.created_at ELSE channel_outbox.created_at END`, m.Channel, m.Owner, m.QuestionID, m.Kind, m.Payload, m.NextTry.UTC().UnixNano(), createdAt.UTC().UnixNano())
	return err
}

// DueChannelMessages leases due messages by advancing their retry time.
func (s *Store) DueChannelMessages(ctx context.Context, now time.Time, limit int) ([]OutboxMessage, error) {
	if limit < 1 || limit > 200 {
		return nil, chatapi.ErrInvalid
	}
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT o.id,o.channel,o.owner,o.external_user_id,o.question_id,o.conversation_id,o.kind,o.payload,o.attempts,o.next_try,o.created_at FROM channel_outbox o WHERE o.next_try<=? AND (o.conversation_id IS NULL OR EXISTS(SELECT 1 FROM conversations c WHERE c.id=o.conversation_id AND c.owner=o.owner)) AND (o.external_user_id<>'' OR EXISTS(SELECT 1 FROM channel_links l WHERE l.channel=o.channel AND l.owner=o.owner AND l.blocked=0)) ORDER BY o.id LIMIT ?`, now.UTC().UnixNano(), limit)
	if err != nil {
		return nil, err
	}
	var out []OutboxMessage
	for rows.Next() {
		var m OutboxMessage
		var next, createdAt int64
		if err = rows.Scan(&m.ID, &m.Channel, &m.Owner, &m.ExternalUserID, &m.QuestionID, &m.ConversationID, &m.Kind, &m.Payload, &m.Attempts, &next, &createdAt); err != nil {
			rows.Close()
			return nil, err
		}
		m.NextTry = time.Unix(0, next).UTC()
		m.CreatedAt = time.Unix(0, createdAt).UTC()
		out = append(out, m)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for _, m := range out {
		if _, err = tx.ExecContext(ctx, `UPDATE channel_outbox SET attempts=attempts+1,next_try=? WHERE id=?`, now.Add(time.Minute).UTC().UnixNano(), m.ID); err != nil {
			return nil, err
		}
	}
	return out, tx.Commit()
}

// FinishChannelMessage removes delivered work or schedules another attempt.
func (s *Store) FinishChannelMessage(ctx context.Context, id int64, payload string, retryAt *time.Time) error {
	if retryAt == nil {
		_, err := s.db.ExecContext(ctx, `DELETE FROM channel_outbox WHERE id=? AND payload=?`, id, payload)
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE channel_outbox SET next_try=? WHERE id=? AND payload=?`, retryAt.UTC().UnixNano(), id, payload)
	return err
}

// BindChannelMessage records which bot message represents a question.
func (s *Store) BindChannelMessage(ctx context.Context, channel string, questionID int64, externalID, messageID string) error {
	if channel == "" || questionID < 1 || externalID == "" || messageID == "" {
		return chatapi.ErrInvalid
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO channel_messages(channel,question_id,external_user_id,message_id) VALUES(?,?,?,?) ON CONFLICT(channel,question_id,external_user_id) DO UPDATE SET message_id=excluded.message_id`, channel, questionID, externalID, messageID)
	return err
}

// BindConversationChannelMessage remembers a bot message that can continue a conversation.
func (s *Store) BindConversationChannelMessage(ctx context.Context, channel, owner, externalID, messageID string, conversationID int64, kind string, questionID int64, now time.Time) error {
	if channel == "" || owner == "" || externalID == "" || messageID == "" || conversationID < 1 || kind == "" {
		return chatapi.ErrInvalid
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO conversation_channel_messages(channel,owner,external_user_id,message_id,conversation_id,kind,question_id,created_at) VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(channel,external_user_id,message_id) DO UPDATE SET owner=excluded.owner,conversation_id=excluded.conversation_id,kind=excluded.kind,question_id=excluded.question_id,created_at=excluded.created_at`, channel, owner, externalID, messageID, conversationID, kind, nullableID(questionID), now.UTC().UnixNano())
	return err
}

// QuestionForChannelMessage finds the question identified by a reply target.
func (s *Store) QuestionForChannelMessage(ctx context.Context, channel, externalID, messageID string) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT question_id FROM channel_messages WHERE channel=? AND external_user_id=? AND message_id=?`, channel, externalID, messageID).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, chatapi.ErrNotFound
	}
	return id, err
}

// MessageForQuestion returns the bot message representing a question for one account.
func (s *Store) MessageForQuestion(ctx context.Context, channel string, questionID int64, externalID string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT message_id FROM channel_messages WHERE channel=? AND question_id=? AND external_user_id=?`, channel, questionID, externalID).Scan(&id)
	if err == sql.ErrNoRows {
		return "", chatapi.ErrNotFound
	}
	return id, err
}

// SetTelegramStatus records connection state without storing the token.
func (s *Store) SetTelegramStatus(ctx context.Context, state, detail, tokenFingerprint string) error {
	if state != "off" && state != "starting" && state != "connected" && state != "error" {
		return chatapi.ErrInvalid
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO channel_state(channel,state,error,token_fingerprint) VALUES('telegram',?,?,?) ON CONFLICT(channel) DO UPDATE SET state=excluded.state,error=excluded.error,token_fingerprint=excluded.token_fingerprint`, state, detail, tokenFingerprint)
	return err
}

// TelegramStatus returns the last connection state and safe public error.
func (s *Store) TelegramStatus(ctx context.Context) (string, string, string, string, error) {
	var username, state, detail, fingerprint string
	err := s.db.QueryRowContext(ctx, `SELECT bot_username,state,error,token_fingerprint FROM channel_state WHERE channel='telegram'`).Scan(&username, &state, &detail, &fingerprint)
	if err == sql.ErrNoRows {
		return "", "off", "", "", nil
	}
	return username, state, detail, fingerprint, err
}

// SavePendingAnswer retains a typed answer briefly while the owner selects a question.
func (s *Store) SavePendingAnswer(ctx context.Context, channel, externalID, text string, expires time.Time) error {
	if channel == "" || externalID == "" || text == "" || len(text) > chatapi.MaxTextBytes {
		return chatapi.ErrInvalid
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO pending_answers(channel,external_user_id,text,expires_at) VALUES(?,?,?,?) ON CONFLICT(channel,external_user_id) DO UPDATE SET text=excluded.text,expires_at=excluded.expires_at`, channel, externalID, text, expires.UTC().UnixNano())
	return err
}

// TakePendingAnswer returns and deletes a live selection payload exactly once.
func (s *Store) TakePendingAnswer(ctx context.Context, channel, externalID string) (string, error) {
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var text string
	var expires int64
	err = tx.QueryRowContext(ctx, `SELECT text,expires_at FROM pending_answers WHERE channel=? AND external_user_id=?`, channel, externalID).Scan(&text, &expires)
	if err == sql.ErrNoRows {
		return "", chatapi.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM pending_answers WHERE channel=? AND external_user_id=?`, channel, externalID); err != nil {
		return "", err
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	if expires <= s.now().UnixNano() {
		return "", chatapi.ErrNotFound
	}
	return text, nil
}

// AnswerTelegram commits the first answer and the polling offset in one transaction.
func (s *Store) AnswerTelegram(ctx context.Context, id int64, a chatapi.Answer, offset int64, botID, username string) (chatapi.Question, error) {
	if a.Text == "" || len(a.Text) > chatapi.MaxTextBytes || a.By == "" {
		return chatapi.Question{}, chatapi.ErrInvalid
	}
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return chatapi.Question{}, err
	}
	defer tx.Rollback()
	q, answerErr := answerQuestionTx(ctx, tx, id, a, s.now())
	if answerErr != nil && !errors.Is(answerErr, chatapi.ErrAlreadyAnswered) && !errors.Is(answerErr, chatapi.ErrClosed) {
		return q, answerErr
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO channel_state(channel,update_offset,bot_id,bot_username) VALUES('telegram',?,?,?) ON CONFLICT(channel) DO UPDATE SET update_offset=excluded.update_offset,bot_id=excluded.bot_id,bot_username=excluded.bot_username`, offset, botID, username); err != nil {
		return q, err
	}
	if err = tx.Commit(); err != nil {
		return q, err
	}
	if answerErr == nil {
		s.signal(id)
	}
	updated, err := s.Get(ctx, id)
	if err != nil {
		return q, err
	}
	return updated, answerErr
}

type channelQueueExec interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func queueOwnerChannelMessage(ctx context.Context, tx channelQueueExec, owner string, id int64, kind, payload string, now time.Time) error {
	rows, err := tx.ExecContext(ctx, `INSERT INTO channel_outbox(channel,owner,question_id,kind,payload,next_try,created_at) SELECT channel,owner,?, ?, ?, ?, ? FROM channel_links WHERE owner=? ON CONFLICT(channel,question_id,kind,owner) DO UPDATE SET attempts=CASE WHEN channel_outbox.payload<>excluded.payload THEN 0 ELSE channel_outbox.attempts END,payload=excluded.payload,next_try=excluded.next_try,created_at=CASE WHEN channel_outbox.payload<>excluded.payload THEN excluded.created_at ELSE channel_outbox.created_at END`, id, kind, payload, now.UTC().UnixNano(), now.UTC().UnixNano(), owner)
	_ = rows
	return err
}

// ResetChannelAccounts removes account and message state when the bot identity changes.
func (s *Store) ResetChannelAccounts(ctx context.Context, channel string) error {
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{`DELETE FROM channel_links WHERE channel=?`, `DELETE FROM link_codes WHERE channel=?`, `DELETE FROM channel_messages WHERE channel=?`, `DELETE FROM channel_outbox WHERE channel=?`} {
		if _, err = tx.ExecContext(ctx, q, channel); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ActivateBot atomically switches bot identity and removes state tied to another bot.
func (s *Store) ActivateBot(ctx context.Context, channel, botID, username, tokenFingerprint string) (int64, error) {
	if channel == "" || botID == "" {
		return 0, chatapi.ErrInvalid
	}
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var old string
	var offset int64
	err = tx.QueryRowContext(ctx, `SELECT bot_id,update_offset FROM channel_state WHERE channel=?`, channel).Scan(&old, &offset)
	if err != nil && err != sql.ErrNoRows {
		return 0, err
	}
	if err == sql.ErrNoRows {
		offset = 0
	}
	if old != "" && old != botID {
		for _, q := range []string{`DELETE FROM channel_links WHERE channel=?`, `DELETE FROM link_codes WHERE channel=?`, `DELETE FROM channel_messages WHERE channel=?`, `DELETE FROM channel_outbox WHERE channel=?`} {
			if _, err = tx.ExecContext(ctx, q, channel); err != nil {
				return 0, err
			}
		}
		offset = 0
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO channel_state(channel,update_offset,bot_id,bot_username,state,error,token_fingerprint) VALUES(?,?,?,?,'connected','',?) ON CONFLICT(channel) DO UPDATE SET update_offset=excluded.update_offset,bot_id=excluded.bot_id,bot_username=excluded.bot_username,state='connected',error='',token_fingerprint=excluded.token_fingerprint`, channel, offset, botID, username, tokenFingerprint)
	if err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return offset, nil
}

// QueueDirectChannelMessage targets an account even if processing unlinks it.
func (s *Store) QueueDirectChannelMessage(ctx context.Context, externalID, kind, payload string, now time.Time) error {
	if externalID == "" || kind == "" || payload == "" {
		return chatapi.ErrInvalid
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO channel_outbox(channel,owner,external_user_id,kind,payload,next_try,created_at) VALUES('telegram','',?,?,?,?,?)`, externalID, kind, payload, now.UTC().UnixNano(), now.UTC().UnixNano())
	return err
}
