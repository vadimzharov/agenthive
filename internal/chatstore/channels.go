package chatstore

import (
	"context"
	"database/sql"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

// ChannelLink is one owner's account on a chat channel.
type ChannelLink struct {
	Channel        string    `json:"channel"`
	ExternalUserID string    `json:"externalUserId"`
	Owner          string    `json:"owner"`
	DisplayName    string    `json:"displayName"`
	LinkedAt       time.Time `json:"linkedAt"`
	Blocked        bool      `json:"blocked"`
}

// LinkCode stores only a digest of a short lived one-use code.
type LinkCode struct {
	Channel string
	Hash    string
	Owner   string
	Expires time.Time
	Used    bool
}

// OutboxMessage is durable work for a channel sender.
type OutboxMessage struct {
	ID         int64
	Channel    string
	Owner      string
	QuestionID sql.NullInt64
	Kind       string
	Payload    string
	Attempts   int
	NextTry    time.Time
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
	_, err := s.db.ExecContext(ctx, `DELETE FROM channel_links WHERE channel=? AND external_user_id=?`, channel, externalID)
	return err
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
	_, err = s.db.ExecContext(ctx, `INSERT INTO link_codes(channel,code_hash,owner,expires_at,used) VALUES(?,?,?,?,?)`, c.Channel, c.Hash, c.Owner, c.Expires.UTC().UnixNano(), boolInt(c.Used))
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
func (s *Store) SaveBotState(ctx context.Context, channel string, offset int64, botID string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO channel_state(channel,update_offset,bot_id) VALUES(?,?,?) ON CONFLICT(channel) DO UPDATE SET update_offset=excluded.update_offset,bot_id=excluded.bot_id`, channel, offset, botID)
	return err
}

// BotState reads the last Telegram update offset and bot identity.
func (s *Store) BotState(ctx context.Context, channel string) (int64, string, error) {
	var offset int64
	var botID string
	err := s.db.QueryRowContext(ctx, `SELECT update_offset,bot_id FROM channel_state WHERE channel=?`, channel).Scan(&offset, &botID)
	if err == sql.ErrNoRows {
		return 0, "", nil
	}
	return offset, botID, err
}

// QueueChannelMessage durably queues a send or state update.
func (s *Store) QueueChannelMessage(ctx context.Context, m OutboxMessage) error {
	if m.Channel == "" || m.Owner == "" || m.Kind == "" || m.Payload == "" {
		return chatapi.ErrInvalid
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO channel_outbox(channel,owner,question_id,kind,payload,attempts,next_try) VALUES(?,?,?,?,?,0,?) ON CONFLICT(channel,question_id,kind,owner) DO UPDATE SET payload=excluded.payload,next_try=excluded.next_try`, m.Channel, m.Owner, m.QuestionID, m.Kind, m.Payload, m.NextTry.UTC().UnixNano())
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
	rows, err := tx.QueryContext(ctx, `SELECT id,channel,owner,question_id,kind,payload,attempts,next_try FROM channel_outbox WHERE next_try<=? ORDER BY id LIMIT ?`, now.UTC().UnixNano(), limit)
	if err != nil {
		return nil, err
	}
	var out []OutboxMessage
	for rows.Next() {
		var m OutboxMessage
		var next int64
		if err = rows.Scan(&m.ID, &m.Channel, &m.Owner, &m.QuestionID, &m.Kind, &m.Payload, &m.Attempts, &next); err != nil {
			rows.Close()
			return nil, err
		}
		m.NextTry = time.Unix(0, next).UTC()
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
func (s *Store) FinishChannelMessage(ctx context.Context, id int64, retryAt *time.Time) error {
	if retryAt == nil {
		_, err := s.db.ExecContext(ctx, `DELETE FROM channel_outbox WHERE id=?`, id)
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE channel_outbox SET next_try=? WHERE id=?`, retryAt.UTC().UnixNano(), id)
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
