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

var _ chatapi.ConversationService = (*Store)(nil)

const (
	maxTitle        = 200
	restoredReason  = "AgentHive was restored from a backup."
	newOwnerReason  = "The agent has another owner now."
	noAnswerReason  = "The agent finished without an answer."
	failedReason    = "The run failed."
	cancelledReason = "The run was stopped."
	rejectedReason  = "The agent couldn't start on it."
)

type querier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func unixTime(n int64) time.Time { return time.Unix(0, n).UTC() }

func nullableID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// update runs f in a transaction, with the lock that serializes writes.
func (s *Store) update(ctx context.Context, f func(tx *sql.Tx) error) error {
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// view runs f in a transaction that changes nothing.
func (s *Store) view(ctx context.Context, f func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return f(tx)
}

// refreshConversation derives the state of a conversation from its questions,
// runs and messages. Call it after every change to one of them. ID 0 is no
// conversation.
func refreshConversation(ctx context.Context, tx *sql.Tx, id int64) error {
	if id == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE conversations SET state=CASE
WHEN closed_at IS NOT NULL THEN 'closed'
WHEN EXISTS(SELECT 1 FROM questions WHERE conversation_id=conversations.id AND status='open' AND to_agent_id='') THEN 'asking'
WHEN EXISTS(SELECT 1 FROM conversation_items i WHERE i.conversation_id=conversations.id AND i.kind='message' AND i.state='waiting' AND EXISTS(SELECT 1 FROM agent_pairs p WHERE p.agent_a_id=min(conversations.from_agent_id,conversations.agent_id) AND p.agent_b_id=max(conversations.from_agent_id,conversations.agent_id) AND p.owner=conversations.owner AND p.paused<>0)) THEN 'paused'
WHEN EXISTS(SELECT 1 FROM conversation_runs WHERE conversation_id=conversations.id AND state IN ('accepted','started')) THEN 'working'
WHEN EXISTS(SELECT 1 FROM conversation_items WHERE conversation_id=conversations.id AND kind='message' AND state='waiting') THEN 'waiting'
WHEN EXISTS(SELECT 1 FROM questions WHERE conversation_id=conversations.id AND status='answered' AND delivery='pending') THEN 'waiting'
WHEN EXISTS(SELECT 1 FROM questions WHERE conversation_id=conversations.id AND status='open' AND to_agent_id<>'') THEN 'asking-agent'
ELSE COALESCE((SELECT CASE
	WHEN i.kind='message' AND i.state='rejected' THEN 'rejected'
	WHEN i.kind='question' AND q.delivery='failed' THEN 'failed'
	WHEN i.kind='failure' AND COALESCE(r.outcome,'')<>'cancelled' THEN 'failed'
	ELSE 'done' END
	FROM conversation_items i LEFT JOIN questions q ON q.id=i.question_id LEFT JOIN conversation_runs r ON r.id=i.run_id
	WHERE i.conversation_id=conversations.id AND i.kind<>'note' AND i.state<>'cancelled' ORDER BY i.id DESC LIMIT 1),'done')
END WHERE id=?`, id)
	return err
}

// touchConversation also moves it to the top of the list.
func touchConversation(ctx context.Context, tx *sql.Tx, id int64, now time.Time) error {
	if id == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE conversations SET updated_at=? WHERE id=?`, now.UnixNano(), id); err != nil {
		return err
	}
	return refreshConversation(ctx, tx, id)
}

func queryIDs(ctx context.Context, q querier, query string, args ...any) ([]int64, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func refreshAllConversations(ctx context.Context, tx *sql.Tx) error {
	ids, err := queryIDs(ctx, tx, `SELECT id FROM conversations`)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err = refreshConversation(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

// moveConversations follows a new name or owner of an agent. What the old
// owner wrote and no run has started for is rejected.
func moveConversations(ctx context.Context, tx *sql.Tx, agentID, name, owner string, now time.Time) error {
	moved, err := queryIDs(ctx, tx, `SELECT id FROM conversations WHERE from_agent_id='' AND agent_id=? AND owner<>?`, agentID, owner)
	if err != nil {
		return err
	}
	peerMoved, err := queryIDs(ctx, tx, `SELECT id FROM conversations WHERE from_agent_id<>'' AND (agent_id=? OR from_agent_id=?) AND owner<>?`, agentID, agentID, owner)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE conversations SET agent_name=?,owner=? WHERE from_agent_id='' AND agent_id=? AND (agent_name<>? OR owner<>?)`, name, owner, agentID, name, owner); err != nil {
		return err
	}
	for _, id := range moved {
		if _, err = tx.ExecContext(ctx, `UPDATE conversation_runs SET state='ended',outcome='rejected',reason=?,ended_at=? WHERE conversation_id=? AND state IN ('leased','retry')`, newOwnerReason, now.UnixNano(), id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE conversation_items SET state='rejected',detail=? WHERE conversation_id=? AND kind='message' AND state='waiting'`, newOwnerReason, id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE questions SET delivery='failed',detail=? WHERE conversation_id=? AND status='answered' AND delivery='pending'`, newOwnerReason, id); err != nil {
			return err
		}
		if err = refreshConversation(ctx, tx, id); err != nil {
			return err
		}
	}
	for _, id := range peerMoved {
		if err = closePeerConversation(ctx, tx, id, newOwnerReason, now); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE conversations SET agent_name=? WHERE from_agent_id<>'' AND agent_id=?`, name, agentID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE conversations SET from_agent_name=? WHERE from_agent_id<>'' AND from_agent_id=?`, name, agentID); err != nil {
		return err
	}
	peerChanged, err := queryIDs(ctx, tx, `SELECT id FROM conversations WHERE from_agent_id<>'' AND (agent_id=? OR from_agent_id=?)`, agentID, agentID)
	if err != nil {
		return err
	}
	for _, id := range peerChanged {
		if err = refreshPeerQuestionNames(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

// firstLine is the first line with text, as a title.
func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	line = strings.TrimSpace(line)
	if r := []rune(line); len(r) > maxTitle {
		return string(r[:maxTitle-1]) + "…"
	}
	return line
}

func setting(ctx context.Context, q querier, key string) (int, error) {
	var v int
	err := q.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, key).Scan(&v)
	return v, err
}

func (s *Store) SendMessage(ctx context.Context, m chatapi.NewMessage) (chatapi.Item, error) {
	if m.AgentID == "" || m.Owner == "" || strings.TrimSpace(m.Text) == "" || len(m.Text) > chatapi.MaxTextBytes || !utf8.ValidString(m.Text) {
		return chatapi.Item{}, chatapi.ErrInvalid
	}
	if m.AgentName == "" {
		m.AgentName = m.AgentID
	}
	var item chatapi.Item
	err := s.update(ctx, func(tx *sql.Tx) error {
		var e error
		item, e = s.sendMessageTx(ctx, tx, m, s.now())
		return e
	})
	return item, err
}

func (s *Store) sendMessageTx(ctx context.Context, tx *sql.Tx, m chatapi.NewMessage, now time.Time) (chatapi.Item, error) {
	if m.AgentID == "" || m.Owner == "" || strings.TrimSpace(m.Text) == "" || len(m.Text) > chatapi.MaxTextBytes || !utf8.ValidString(m.Text) {
		return chatapi.Item{}, chatapi.ErrInvalid
	}
	if m.AgentName == "" {
		m.AgentName = m.AgentID
	}
	var waiting, recent int
	err := tx.QueryRowContext(ctx, `SELECT count(CASE WHEN i.state='waiting' THEN 1 END),count(CASE WHEN i.at>? THEN 1 END) FROM conversations c JOIN conversation_items i ON i.conversation_id=c.id WHERE c.agent_id=? AND i.kind='message'`, now.Add(-time.Hour).UnixNano(), m.AgentID).Scan(&waiting, &recent)
	if err != nil {
		return chatapi.Item{}, err
	}
	perHour, err := setting(ctx, tx, "messagesPerHour")
	if err != nil {
		return chatapi.Item{}, err
	}
	conversationID := m.ConversationID
	if conversationID != 0 {
		err = tx.QueryRowContext(ctx, `SELECT id FROM conversations WHERE id=? AND agent_id=? AND owner=? AND from_agent_id=''`, conversationID, m.AgentID, m.Owner).Scan(&conversationID)
		if errors.Is(err, sql.ErrNoRows) {
			return chatapi.Item{}, chatapi.ErrConversationNotFound
		}
		if err != nil {
			return chatapi.Item{}, err
		}
	}
	if waiting >= chatapi.MaxWaitingMessages {
		return chatapi.Item{}, chatapi.ErrTooManyWaiting
	}
	if recent >= perHour {
		return chatapi.Item{}, chatapi.ErrTooManyMessages
	}
	if conversationID == 0 {
		res, err := tx.ExecContext(ctx, `INSERT INTO conversations(agent_id,agent_name,owner,title,state,created_at,updated_at) VALUES(?,?,?,?,'waiting',?,?)`, m.AgentID, m.AgentName, m.Owner, firstLine(m.Text), now.UnixNano(), now.UnixNano())
		if err != nil {
			return chatapi.Item{}, err
		}
		if conversationID, err = res.LastInsertId(); err != nil {
			return chatapi.Item{}, err
		}
	}
	// AgentHive asks for the known agents to notice deleted ones.
	if _, err = tx.ExecContext(ctx, `INSERT INTO agents(id,name,owner) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,owner=excluded.owner`, m.AgentID, m.AgentName, m.Owner); err != nil {
		return chatapi.Item{}, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO conversation_items(conversation_id,kind,text,at,by,channel,state) VALUES(?,'message',?,?,?,?,'waiting')`, conversationID, m.Text, now.UnixNano(), m.By, m.Channel)
	if err != nil {
		return chatapi.Item{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return chatapi.Item{}, err
	}
	if err = touchConversation(ctx, tx, conversationID, now); err != nil {
		return chatapi.Item{}, err
	}
	item, err := s.loadItem(ctx, tx, id)
	return item, err
}

const conversationColumns = `id,agent_id,agent_name,owner,title,state,created_at,updated_at`

func loadConversation(ctx context.Context, q querier, id int64) (chatapi.Conversation, error) {
	var c chatapi.Conversation
	var created, updated int64
	err := q.QueryRowContext(ctx, `SELECT `+conversationColumns+` FROM conversations WHERE id=?`, id).Scan(&c.ID, &c.AgentID, &c.AgentName, &c.Owner, &c.Title, &c.State, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return c, chatapi.ErrConversationNotFound
	}
	c.CreatedAt, c.UpdatedAt = unixTime(created), unixTime(updated)
	if err == nil {
		err = loadBetween(ctx, q, id, &c.Between)
	}
	return c, err
}

// loadItems returns entries of one conversation, with their question, run and
// place in the queue. The query selects item IDs.
func (s *Store) loadItems(ctx context.Context, q querier, query string, args ...any) ([]chatapi.Item, error) {
	rows, err := q.QueryContext(ctx, `SELECT i.id,i.conversation_id,i.kind,i.text,i.at,i.by,i.channel,i.state,i.detail,COALESCE(i.question_id,0),COALESCE(r.id,''),r.started_at,r.ended_at,COALESCE(c.agent_id,''),COALESCE(NULLIF(i.agent_id,''),CASE WHEN i.kind<>'message' THEN r.agent_id END,''),c.from_agent_id,COALESCE(r.agent_id,'')
FROM conversation_items i JOIN conversations c ON c.id=i.conversation_id LEFT JOIN conversation_runs r ON r.id=i.run_id WHERE i.id IN (`+query+`) ORDER BY i.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []chatapi.Item{}
	questions := map[int]int64{}
	peerConversation := map[int]bool{}
	agentID := ""
	waiting := false
	for rows.Next() {
		var it chatapi.Item
		var at, questionID int64
		var runID, itemAgentID, betweenAgentID, runAgentID string
		var started, ended sql.NullInt64
		if err = rows.Scan(&it.ID, &it.ConversationID, &it.Kind, &it.Text, &at, &it.By, &it.Channel, &it.State, &it.Detail, &questionID, &runID, &started, &ended, &agentID, &itemAgentID, &betweenAgentID, &runAgentID); err != nil {
			return nil, err
		}
		it.At = unixTime(at)
		it.AgentID = itemAgentID
		if runID != "" {
			it.Run = &chatapi.RunInfo{ID: runID, AgentID: runAgentID, StartedAt: timePointer(started), EndedAt: timePointer(ended)}
		}
		if questionID != 0 {
			questions[len(items)] = questionID
		}
		peerConversation[len(items)] = betweenAgentID != ""
		waiting = waiting || it.State == chatapi.MessageWaiting
		items = append(items, it)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows.Close() // the database has one connection
	for i, id := range questions {
		question, err := get(ctx, q, id, s.now)
		if err != nil {
			return nil, err
		}
		items[i].Question = &question
	}
	var ahead map[int64]int
	if waiting {
		if ahead, err = messagesAhead(ctx, q, agentID); err != nil {
			return nil, err
		}
	}
	for i := range items {
		it := &items[i]
		it.Ahead = ahead[it.ID]
		mayResend := it.Kind == chatapi.ItemFailure || it.State == chatapi.MessageRejected || (it.Kind == chatapi.ItemQuestion && it.Question != nil && it.Question.Delivery == chatapi.DeliveryFailed)
		mayResend = mayResend && !peerConversation[i]
		if mayResend {
			_, _, err = resendTarget(ctx, q, *it)
			if err != nil && !errors.Is(err, chatapi.ErrNotWaiting) {
				return nil, err
			}
			it.CanResend = err == nil
		}
	}
	return items, nil
}

func (s *Store) loadItem(ctx context.Context, q querier, id int64) (chatapi.Item, error) {
	items, err := s.loadItems(ctx, q, `?`, id)
	if err != nil {
		return chatapi.Item{}, err
	}
	if len(items) == 0 {
		return chatapi.Item{}, chatapi.ErrMessageNotFound
	}
	return items[0], nil
}

func timePointer(n sql.NullInt64) *time.Time {
	if !n.Valid {
		return nil
	}
	t := unixTime(n.Int64)
	return &t
}

func (s *Store) GetItem(ctx context.Context, id int64) (chatapi.Item, chatapi.Conversation, error) {
	var item chatapi.Item
	var c chatapi.Conversation
	err := s.view(ctx, func(tx *sql.Tx) (err error) {
		if item, err = s.loadItem(ctx, tx, id); err != nil {
			return err
		}
		c, err = loadConversation(ctx, tx, item.ConversationID)
		return err
	})
	return item, c, err
}

func (s *Store) GetConversation(ctx context.Context, id, before int64, limit int) (chatapi.ConversationDetail, error) {
	var d chatapi.ConversationDetail
	if id < 1 || before < 0 || limit < 0 || limit > 200 {
		return d, chatapi.ErrInvalid
	}
	if limit == 0 {
		limit = 100
	}
	err := s.view(ctx, func(tx *sql.Tx) (err error) {
		if d.Conversation, err = loadConversation(ctx, tx, id); err != nil {
			return err
		}
		var run chatapi.RunInfo
		var started sql.NullInt64
		switch err = tx.QueryRowContext(ctx, `SELECT id,started_at,agent_id FROM conversation_runs WHERE conversation_id=? AND state IN ('accepted','started') LIMIT 1`, id).Scan(&run.ID, &started, &run.AgentID); {
		case err == nil:
			run.StartedAt = timePointer(started)
			d.Run = &run
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		d.Items, err = s.loadItems(ctx, tx, `SELECT id FROM conversation_items WHERE conversation_id=? AND (?=0 OR id<?) ORDER BY id DESC LIMIT ?`, id, before, before, limit+1)
		return err
	})
	if err != nil {
		return chatapi.ConversationDetail{}, err
	}
	if len(d.Items) > limit {
		d.Items, d.More = d.Items[len(d.Items)-limit:], true
	}
	return d, nil
}

func (s *Store) CancelMessage(ctx context.Context, id int64) (chatapi.Item, error) {
	var item chatapi.Item
	err := s.update(ctx, func(tx *sql.Tx) (err error) {
		if item, err = s.loadItem(ctx, tx, id); err != nil {
			return err
		}
		// A run that is to be tried again later isn't with AgentHive now.
		var handedOut int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM conversation_runs WHERE item_id=? AND state NOT IN ('ended','retry')`, id).Scan(&handedOut); err != nil {
			return err
		}
		if item.Kind != chatapi.ItemMessage || item.State != chatapi.MessageWaiting || handedOut > 0 {
			return chatapi.ErrNotWaiting
		}
		now := s.now()
		var questionID int64
		if err = tx.QueryRowContext(ctx, `SELECT COALESCE(question_id,0) FROM conversation_items WHERE id=?`, id).Scan(&questionID); err != nil {
			return err
		}
		if questionID != 0 {
			if err = failedPeerAnswer(ctx, tx, questionID, "The message was cancelled.", now); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE conversation_runs SET state='ended',outcome='cancelled',ended_at=? WHERE item_id=? AND state='retry'`, now.UnixNano(), id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE conversation_items SET state='cancelled',detail='',run_id=NULL WHERE id=?`, id); err != nil {
			return err
		}
		if err = touchConversation(ctx, tx, item.ConversationID, now); err != nil {
			return err
		}
		item, err = s.loadItem(ctx, tx, id)
		return err
	})
	if err != nil {
		return chatapi.Item{}, err
	}
	return item, nil
}

func (s *Store) DeleteConversation(ctx context.Context, id int64) error {
	return s.update(ctx, func(tx *sql.Tx) error {
		c, err := loadConversation(ctx, tx, id)
		if err != nil {
			return err
		}
		var active int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM conversation_runs WHERE conversation_id=? AND state NOT IN ('ended','retry')`, id).Scan(&active); err != nil {
			return err
		}
		if active > 0 {
			return chatapi.ErrRunActive
		}
		if c.Between != nil {
			if err := closePeerConversation(ctx, tx, id, "Your owner deleted this conversation.", s.now()); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE questions SET conversation_id=NULL WHERE conversation_id=? AND to_agent_id<>'' AND to_item_id IN(SELECT id FROM conversation_items WHERE conversation_id=?)`, id, id); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM conversations WHERE id=?`, id)
		return err
	})
}

func (s *Store) PutDirectory(ctx context.Context, agents []chatapi.DirectoryAgent) error {
	seen := map[string]bool{}
	for _, a := range agents {
		if a.ID == "" || a.Name == "" || a.Owner == "" || seen[a.ID] || (a.State != chatapi.DirectoryRunning && a.State != chatapi.DirectoryBusy && a.State != chatapi.DirectoryStarting && a.State != chatapi.DirectoryStopped) {
			return chatapi.ErrInvalid
		}
		seen[a.ID] = true
	}
	return s.update(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM chat_directory`); err != nil {
			return err
		}
		for _, a := range agents {
			if _, err := tx.ExecContext(ctx, `INSERT INTO chat_directory(agent_id,name,owner,state) VALUES(?,?,?,?)`, a.ID, a.Name, a.Owner, a.State); err != nil {
				return err
			}
		}
		return nil
	})
}

func validConversationSettings(v chatapi.ConversationSettings) bool {
	return v.MaxRunsPerUser >= 1 && v.MaxRuns >= 0 && v.MessagesPerHour >= 1 && v.RunMinutes >= 1 && v.RunMinutes <= 1440 && (v.MessagesBetweenAgents == 0 || v.MessagesBetweenAgents >= 2 && v.MessagesBetweenAgents <= 1000)
}

func (s *Store) GetConversationSettings(ctx context.Context) (chatapi.ConversationSettings, error) {
	var v chatapi.ConversationSettings
	var err error
	for key, dst := range map[string]*int{"maxRunsPerUser": &v.MaxRunsPerUser, "maxRuns": &v.MaxRuns, "messagesPerHour": &v.MessagesPerHour, "runMinutes": &v.RunMinutes} {
		if *dst, err = setting(ctx, s.db, key); err != nil {
			return v, err
		}
	}
	if v.MessagesBetweenAgents, err = setting(ctx, s.db, "messagesBetweenAgents"); err != nil {
		return v, err
	}
	return v, nil
}

func (s *Store) PutConversationSettings(ctx context.Context, v chatapi.ConversationSettings) error {
	if !validConversationSettings(v) {
		return chatapi.ErrInvalid
	}
	return s.update(ctx, func(tx *sql.Tx) error { return writeConversationSettings(ctx, tx, v) })
}

func writeConversationSettings(ctx context.Context, tx *sql.Tx, v chatapi.ConversationSettings) error {
	for key, value := range map[string]int{"maxRunsPerUser": v.MaxRunsPerUser, "maxRuns": v.MaxRuns, "messagesPerHour": v.MessagesPerHour, "runMinutes": v.RunMinutes} {
		if _, err := tx.ExecContext(ctx, `UPDATE settings SET value=? WHERE key=?`, value, key); err != nil {
			return err
		}
	}
	if v.MessagesBetweenAgents > 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE settings SET value=? WHERE key='messagesBetweenAgents'`, v.MessagesBetweenAgents); err != nil {
			return err
		}
	}
	return nil
}
