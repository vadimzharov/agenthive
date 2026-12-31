package chatstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

// AskAgent creates a peer question and the message that starts its run in one
// transaction. Caller supplied team membership is recorded as conversation
// metadata; AgentHive rechecks membership before every run starts.
func (s *Store) AskAgent(ctx context.Context, q chatapi.NewAgentQuestion) (chatapi.AgentQuestion, error) {
	if q.Owner == "" || q.From.AgentID == "" || q.To.AgentID == "" || q.From.AgentID == q.To.AgentID || q.TeamID == "" || strings.TrimSpace(q.Text) == "" || len(q.Text) > chatapi.MaxTextBytes || !utf8.ValidString(q.Text) {
		return chatapi.AgentQuestion{}, chatapi.ErrInvalid
	}
	if q.From.AgentName == "" {
		q.From.AgentName = q.From.AgentID
	}
	if q.To.AgentName == "" {
		q.To.AgentName = q.To.AgentID
	}
	var result chatapi.AgentQuestion
	err := s.update(ctx, func(tx *sql.Tx) error {
		now := s.now()
		var fromConversation int64
		var runAgent string
		if q.Origin.TaskID != "" {
			err := tx.QueryRowContext(ctx, `SELECT conversation_id,agent_id FROM conversation_runs WHERE id=? AND state<>'ended'`, q.Origin.TaskID).Scan(&fromConversation, &runAgent)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if runAgent != "" && runAgent != q.From.AgentID {
				return chatapi.ErrInvalid
			}
		}
		q.Origin.ConversationID = fromConversation
		originKey := ""
		if fromConversation != 0 {
			originKey = fmt.Sprintf("conversation:%d", fromConversation)
		} else if q.Origin.SessionID != "" {
			originKey = "session:" + q.Origin.SessionID
		} else if q.Origin.TaskID != "" {
			originKey = "task:" + q.Origin.TaskID
		}
		var conversationID int64
		if fromConversation != 0 {
			var a, b string
			if err := tx.QueryRowContext(ctx, `SELECT from_agent_id,agent_id FROM conversations WHERE id=?`, fromConversation).Scan(&a, &b); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			} else if (a == q.From.AgentID && b == q.To.AgentID) || (a == q.To.AgentID && b == q.From.AgentID) {
				conversationID = fromConversation
			}
		}
		if conversationID == 0 && !q.New && originKey != "" {
			_ = tx.QueryRowContext(ctx, `SELECT id FROM conversations WHERE owner=? AND from_agent_id=? AND agent_id=? AND team_id=? AND origin_key=? AND closed_at IS NULL ORDER BY updated_at DESC LIMIT 1`, q.Owner, q.From.AgentID, q.To.AgentID, q.TeamID, originKey).Scan(&conversationID)
			if conversationID == 0 {
				_ = tx.QueryRowContext(ctx, `SELECT id FROM conversations WHERE owner=? AND from_agent_id=? AND agent_id=? AND team_id=? AND origin_key=? AND closed_at IS NULL ORDER BY updated_at DESC LIMIT 1`, q.Owner, q.To.AgentID, q.From.AgentID, q.TeamID, originKey).Scan(&conversationID)
			}
		}
		var pairMessages, pairPaused int
		pairA, pairB := q.From.AgentID, q.To.AgentID
		if pairA > pairB {
			pairA, pairB = pairB, pairA
		}
		if err := tx.QueryRowContext(ctx, `SELECT messages,paused FROM agent_pairs WHERE agent_a_id=? AND agent_b_id=? AND owner=?`, pairA, pairB, q.Owner).Scan(&pairMessages, &pairPaused); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		waiting, recent := 0, 0
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM conversation_items WHERE kind='message' AND state='waiting' AND to_agent_id=?`, q.To.AgentID).Scan(&waiting); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM conversation_items WHERE kind='message' AND at>? AND to_agent_id=?`, now.Add(-time.Hour).UnixNano(), q.To.AgentID).Scan(&recent); err != nil {
			return err
		}
		perHour, err := setting(ctx, tx, "messagesPerHour")
		if err != nil {
			return err
		}
		if waiting >= chatapi.MaxWaitingMessages {
			return chatapi.ErrTooManyWaiting
		}
		if recent >= perHour {
			return chatapi.ErrTooManyMessages
		}
		var open int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM questions WHERE kind='question' AND to_agent_id=? AND status='open'`, q.To.AgentID).Scan(&open); err != nil {
			return err
		}
		if open >= chatapi.MaxOpenQuestions {
			return chatapi.ErrTooManyOpen
		}
		origin := mustJSON(q.Origin)
		var existing int64
		err = tx.QueryRowContext(ctx, `SELECT id FROM questions WHERE kind='question' AND agent_id=? AND to_agent_id=? AND origin=? AND text=? AND status='open' ORDER BY id LIMIT 1`, q.From.AgentID, q.To.AgentID, origin, q.Text).Scan(&existing)
		if err == nil {
			question, e := get(ctx, tx, existing, s.now)
			result.Question = question
			result.Paused = pairPaused != 0
			return e
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if conversationID == 0 {
			res, e := tx.ExecContext(ctx, `INSERT INTO conversations(agent_id,agent_name,owner,title,state,created_at,updated_at,from_agent_id,from_agent_name,from_role,agent_role,team_id,team_name,from_conversation_id,from_session_id,origin_key) VALUES(?,?,?,?,'waiting',?,?,?,?,?,?,?,?,?,?,?)`, q.To.AgentID, q.To.AgentName, q.Owner, firstLine(q.Text), now.UnixNano(), now.UnixNano(), q.From.AgentID, q.From.AgentName, q.From.Role, q.To.Role, q.TeamID, q.TeamName, nullableID(fromConversation), q.Origin.SessionID, originKey)
			if e != nil {
				return e
			}
			conversationID, e = res.LastInsertId()
			if e != nil {
				return e
			}
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO agents(id,name,owner) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,owner=excluded.owner`, q.From.AgentID, q.From.AgentName, q.Owner); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO agents(id,name,owner) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,owner=excluded.owner`, q.To.AgentID, q.To.AgentName, q.Owner); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO conversation_items(conversation_id,kind,text,at,by,channel,state,agent_id,to_agent_id) VALUES(?,'message',?,?,'','agent','waiting',?,?)`, conversationID, q.Text, now.UnixNano(), q.From.AgentID, q.To.AgentID)
		if err != nil {
			return err
		}
		itemID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		res, err = tx.ExecContext(ctx, `INSERT INTO questions(kind,agent_id,agent_name,owner,origin,text,created_at,updated_at,status,delivery,conversation_id,run_id,to_agent_id,to_agent_name,to_role,to_item_id) VALUES('question',?,?,?,?,?,?,?,'open','pending',?,?,?,?,?,?)`, q.From.AgentID, q.From.AgentName, q.Owner, origin, q.Text, now.UnixNano(), now.UnixNano(), conversationID, q.Origin.TaskID, q.To.AgentID, q.To.AgentName, q.To.Role, itemID)
		if err != nil {
			return err
		}
		questionID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE conversation_items SET question_id=? WHERE id=?`, questionID, itemID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO agent_pairs(agent_a_id,agent_b_id,owner,messages,paused) VALUES(?,?,?,0,0) ON CONFLICT(agent_a_id,agent_b_id) DO UPDATE SET owner=excluded.owner`, pairA, pairB, q.Owner); err != nil {
			return err
		}
		question, err := get(ctx, tx, questionID, s.now)
		if err != nil {
			return err
		}
		result.Question = question
		result.Paused = pairPaused != 0
		result.SeparateSession = fromConversation == 0
		return touchConversation(ctx, tx, conversationID, now)
	})
	return result, err
}
