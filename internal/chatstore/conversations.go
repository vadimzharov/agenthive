package chatstore

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

func (s *Store) SendMessage(ctx context.Context, m chatapi.NewMessage) (chatapi.Item, error) {
	if m.AgentID == "" || m.Owner == "" || m.Text == "" || len(m.Text) > chatapi.MaxTextBytes || !utf8.ValidString(m.Text) {
		return chatapi.Item{}, chatapi.ErrInvalid
	}
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return chatapi.Item{}, err
	}
	defer tx.Rollback()
	var d chatapi.DirectoryAgent
	err = tx.QueryRowContext(ctx, `SELECT agent_id,name,owner,state FROM chat_directory WHERE agent_id=?`, m.AgentID).Scan(&d.ID, &d.Name, &d.Owner, &d.State)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && d.Owner != m.Owner) {
		return chatapi.Item{}, chatapi.ErrConversationNotFound
	}
	if err != nil {
		return chatapi.Item{}, err
	}
	if m.AgentName == "" {
		m.AgentName = d.Name
	}
	maxWaiting := chatapi.MaxWaitingMessages
	var perHour int
	if err = tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='messagesPerHour'`).Scan(&perHour); err != nil {
		return chatapi.Item{}, err
	}
	var conversationID int64
	if m.ConversationID != 0 {
		err = tx.QueryRowContext(ctx, `SELECT id FROM conversations WHERE id=? AND agent_id=? AND owner=?`, m.ConversationID, m.AgentID, m.Owner).Scan(&conversationID)
		if errors.Is(err, sql.ErrNoRows) {
			return chatapi.Item{}, chatapi.ErrConversationNotFound
		}
		if err != nil {
			return chatapi.Item{}, err
		}
	} else {
		now := s.now().UnixNano()
		result, execErr := tx.ExecContext(ctx, `INSERT INTO conversations(agent_id,agent_name,owner,state,created_at,updated_at) VALUES(?,?,?,'waiting',?,?)`, m.AgentID, m.AgentName, m.Owner, now, now)
		if err = execErr; err != nil {
			return chatapi.Item{}, err
		}
		conversationID, err = result.LastInsertId()
		if err != nil {
			return chatapi.Item{}, err
		}
	}
	var waiting int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM conversation_items i JOIN conversations c ON c.id=i.conversation_id WHERE c.agent_id=? AND i.kind='message' AND i.state IN ('waiting','running')`, m.AgentID).Scan(&waiting); err != nil {
		return chatapi.Item{}, err
	}
	if waiting >= maxWaiting {
		return chatapi.Item{}, chatapi.ErrTooManyWaiting
	}
	var recent int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM conversation_items i JOIN conversations c ON c.id=i.conversation_id WHERE c.agent_id=? AND i.kind='message' AND i.at>?`, m.AgentID, s.now().Add(-60*60*1e9).UnixNano()).Scan(&recent); err != nil {
		return chatapi.Item{}, err
	}
	if recent >= perHour {
		return chatapi.Item{}, chatapi.ErrTooManyMessages
	}
	now := s.now().UnixNano()
	result, execErr := tx.ExecContext(ctx, `INSERT INTO conversation_items(conversation_id,kind,text,at,by,channel,state) VALUES(?,'message',?,?,?,?, 'waiting')`, conversationID, m.Text, now, m.By, m.Channel)
	if err = execErr; err != nil {
		return chatapi.Item{}, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return chatapi.Item{}, err
	}
	var title string
	if err = tx.QueryRowContext(ctx, `SELECT title FROM conversations WHERE id=?`, conversationID).Scan(&title); err != nil {
		return chatapi.Item{}, err
	}
	if title == "" {
		first := strings.SplitN(m.Text, "\n", 2)[0]
		runes := []rune(first)
		if len(runes) > 200 {
			first = string(runes[:200])
		}
		if _, err = tx.ExecContext(ctx, `UPDATE conversations SET title=?,updated_at=?,state='waiting' WHERE id=?`, first, now, conversationID); err != nil {
			return chatapi.Item{}, err
		}
	} else if _, err = tx.ExecContext(ctx, `UPDATE conversations SET updated_at=?,state='waiting' WHERE id=?`, now, conversationID); err != nil {
		return chatapi.Item{}, err
	}
	if err = tx.Commit(); err != nil {
		return chatapi.Item{}, err
	}
	return chatapi.Item{ID: id, ConversationID: conversationID, Kind: chatapi.ItemMessage, Text: m.Text, At: s.now(), By: m.By, Channel: m.Channel, State: chatapi.MessageWaiting}, nil
}

func (s *Store) GetItem(ctx context.Context, id int64) (chatapi.Item, chatapi.Conversation, error) {
	var it chatapi.Item
	var c chatapi.Conversation
	var at, created, updated int64
	var questionID sql.NullInt64
	var runID sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT i.id,i.conversation_id,i.kind,i.text,i.at,i.by,i.channel,i.state,i.detail,i.question_id,i.run_id,c.agent_id,c.agent_name,c.owner,c.title,c.state,c.created_at,c.updated_at FROM conversation_items i JOIN conversations c ON c.id=i.conversation_id WHERE i.id=?`, id).Scan(&it.ID, &it.ConversationID, &it.Kind, &it.Text, &at, &it.By, &it.Channel, &it.State, &it.Detail, &questionID, &runID, &c.AgentID, &c.AgentName, &c.Owner, &c.Title, &c.State, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return it, c, chatapi.ErrMessageNotFound
	}
	if err != nil {
		return it, c, err
	}
	c.ID = it.ConversationID
	c.CreatedAt = unixTime(created)
	c.UpdatedAt = unixTime(updated)
	it.At = unixTime(at)
	if questionID.Valid {
		q, e := s.Get(ctx, questionID.Int64)
		if e == nil {
			it.Question = &q
		} else if !errors.Is(e, chatapi.ErrNotFound) {
			return it, c, e
		}
	}
	if runID.Valid {
		info, _, _, e := s.GetRun(ctx, runID.String)
		if e == nil {
			it.Run = &info
		} else if !errors.Is(e, chatapi.ErrRunNotFound) {
			return it, c, e
		}
	}
	return it, c, nil
}

func (s *Store) CancelMessage(ctx context.Context, id int64) (chatapi.Item, error) {
	s.write.Lock()
	defer s.write.Unlock()
	res, err := s.db.ExecContext(ctx, `UPDATE conversation_items SET state='cancelled',detail='' WHERE id=? AND kind='message' AND state='waiting' AND run_id IS NULL`, id)
	if err != nil {
		return chatapi.Item{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return chatapi.Item{}, err
	}
	if n == 0 {
		_, _, e := s.GetItem(ctx, id)
		if e != nil {
			return chatapi.Item{}, e
		}
		return chatapi.Item{}, chatapi.ErrNotWaiting
	}
	return s.item(ctx, id)
}

func (s *Store) DeleteConversation(ctx context.Context, id int64) error {
	s.write.Lock()
	defer s.write.Unlock()
	res, err := s.db.ExecContext(ctx, `DELETE FROM conversations WHERE id=? AND NOT EXISTS(SELECT 1 FROM conversation_runs r WHERE r.conversation_id=conversations.id AND r.state IN ('leased','accepted','started'))`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	var exists int
	if err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM conversations WHERE id=?`, id).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return chatapi.ErrConversationNotFound
	}
	return chatapi.ErrRunActive
}

func (s *Store) item(ctx context.Context, id int64) (chatapi.Item, error) {
	var it chatapi.Item
	var at int64
	var qid sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT id,conversation_id,kind,text,at,by,channel,state,detail,question_id FROM conversation_items WHERE id=?`, id).Scan(&it.ID, &it.ConversationID, &it.Kind, &it.Text, &at, &it.By, &it.Channel, &it.State, &it.Detail, &qid)
	if errors.Is(err, sql.ErrNoRows) {
		return it, chatapi.ErrMessageNotFound
	}
	if err != nil {
		return it, err
	}
	it.At = unixTime(at)
	if qid.Valid {
		q, e := s.Get(ctx, qid.Int64)
		if e == nil {
			it.Question = &q
		} else if !errors.Is(e, chatapi.ErrNotFound) {
			return it, e
		}
	}
	return it, nil
}

func unixTime(n int64) time.Time { return time.Unix(0, n).UTC() }

func nullableInt64(n sql.NullInt64) any {
	if n.Valid {
		return n.Int64
	}
	return nil
}

func nullableConversation(id int64) any {
	if id > 0 {
		return id
	}
	return nil
}
func nullableQuestion(id int64) any {
	if id > 0 {
		return id
	}
	return nil
}

func (s *Store) PutDirectory(ctx context.Context, agents []chatapi.DirectoryAgent) error {
	seen := map[string]bool{}
	for _, a := range agents {
		if a.ID == "" || a.Name == "" || a.Owner == "" || seen[a.ID] || (a.State != chatapi.DirectoryRunning && a.State != chatapi.DirectoryBusy && a.State != chatapi.DirectoryStarting && a.State != chatapi.DirectoryStopped) {
			return chatapi.ErrInvalid
		}
		seen[a.ID] = true
	}
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `DELETE FROM chat_directory`); err != nil {
		return err
	}
	for _, a := range agents {
		if _, err = tx.ExecContext(ctx, `INSERT INTO chat_directory(agent_id,name,owner,state) VALUES(?,?,?,?)`, a.ID, a.Name, a.Owner, a.State); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) GetConversationSettings(ctx context.Context) (chatapi.ConversationSettings, error) {
	var v chatapi.ConversationSettings
	for key, dst := range map[string]*int{"maxRunsPerUser": &v.MaxRunsPerUser, "maxRuns": &v.MaxRuns, "messagesPerHour": &v.MessagesPerHour, "runMinutes": &v.RunMinutes} {
		if err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, key).Scan(dst); err != nil {
			return v, err
		}
	}
	return v, nil
}

func (s *Store) PutConversationSettings(ctx context.Context, v chatapi.ConversationSettings) error {
	if v.MaxRunsPerUser < 1 || v.MaxRuns < 0 || v.MessagesPerHour < 1 || v.RunMinutes < 1 || v.RunMinutes > 1440 {
		return chatapi.ErrInvalid
	}
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	values := []struct {
		key   string
		value int
	}{{"maxRunsPerUser", v.MaxRunsPerUser}, {"maxRuns", v.MaxRuns}, {"messagesPerHour", v.MessagesPerHour}, {"runMinutes", v.RunMinutes}}
	for _, x := range values {
		if _, err = tx.ExecContext(ctx, `UPDATE settings SET value=? WHERE key=?`, x.value, x.key); err != nil {
			return err
		}
	}
	return tx.Commit()
}

var _ chatapi.ConversationService = (*Store)(nil)

func (s *Store) GetConversation(ctx context.Context, id, before int64, limit int) (chatapi.ConversationDetail, error) {
	if id < 1 || before < 0 || limit < 0 || limit > 200 {
		return chatapi.ConversationDetail{}, chatapi.ErrInvalid
	}
	if limit == 0 {
		limit = 100
	}
	var c chatapi.Conversation
	var createdAt, updatedAt int64
	err := s.db.QueryRowContext(ctx, `SELECT id,agent_id,agent_name,owner,title,state,created_at,updated_at FROM conversations WHERE id=?`, id).Scan(&c.ID, &c.AgentID, &c.AgentName, &c.Owner, &c.Title, &c.State, &createdAt, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return chatapi.ConversationDetail{}, chatapi.ErrConversationNotFound
	}
	if err != nil {
		return chatapi.ConversationDetail{}, err
	}
	c.CreatedAt, c.UpdatedAt = unixTime(createdAt), unixTime(updatedAt)
	q := `SELECT id,conversation_id,kind,text,at,by,channel,state,detail,question_id,run_id FROM conversation_items WHERE conversation_id=?`
	args := []any{id}
	if before > 0 {
		q += ` AND id<?`
		args = append(args, before)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return chatapi.ConversationDetail{}, err
	}
	items := make([]chatapi.Item, 0, limit+1)
	type itemRefs struct {
		question sql.NullInt64
		run      sql.NullString
	}
	refs := make([]itemRefs, 0, limit+1)
	for rows.Next() {
		var it chatapi.Item
		var at int64
		var qid sql.NullInt64
		var runID sql.NullString
		if err = rows.Scan(&it.ID, &it.ConversationID, &it.Kind, &it.Text, &at, &it.By, &it.Channel, &it.State, &it.Detail, &qid, &runID); err != nil {
			return chatapi.ConversationDetail{}, err
		}
		it.At = unixTime(at)
		items = append(items, it)
		refs = append(refs, itemRefs{question: qid, run: runID})
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return chatapi.ConversationDetail{}, err
	}
	rows.Close()
	more := len(items) > limit
	if more {
		items = items[:limit]
		refs = refs[:limit]
	}
	for i, ref := range refs {
		if ref.question.Valid {
			question, e := s.Get(ctx, ref.question.Int64)
			if e == nil {
				items[i].Question = &question
			} else if !errors.Is(e, chatapi.ErrNotFound) {
				return chatapi.ConversationDetail{}, e
			}
		}
		if ref.run.Valid {
			info, _, _, e := s.GetRun(ctx, ref.run.String)
			if e == nil {
				items[i].Run = &info
			} else if !errors.Is(e, chatapi.ErrRunNotFound) {
				return chatapi.ConversationDetail{}, e
			}
		}
		items[i].CanResend = items[i].State == chatapi.MessageRejected
	}
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
	return chatapi.ConversationDetail{Conversation: c, Items: items, More: more}, nil
}
