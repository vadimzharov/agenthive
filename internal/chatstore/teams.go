package chatstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

var _ chatapi.TeamService = (*Store)(nil)

func refreshPeerPairState(ctx context.Context, tx *sql.Tx, a, b, owner string) error {
	if a > b {
		a, b = b, a
	}
	ids, err := queryIDs(ctx, tx, `SELECT id FROM conversations WHERE from_agent_id<>'' AND closed_at IS NULL AND owner=? AND min(from_agent_id,agent_id)=? AND max(from_agent_id,agent_id)=?`, owner, a, b)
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

func failedPeerAnswer(ctx context.Context, tx *sql.Tx, questionID int64, reason string, nowTime interface{ UnixNano() int64 }) error {
	var status, toID string
	var sourceConversation sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT status,to_agent_id,conversation_id FROM questions WHERE id=?`, questionID).Scan(&status, &toID, &sourceConversation); err != nil {
		return err
	}
	if toID == "" || status != string(chatapi.StatusOpen) {
		return nil
	}
	if reason == "" {
		reason = "The run ended without an answer."
	}
	// Reasons of runs are written for the owner. This one is for the agent.
	if rest, ok := strings.CutPrefix(reason, "You stopped it"); ok {
		reason = "Your owner stopped it" + rest
	}
	answer := chatapi.Answer{Text: reason, By: toID, Channel: chatapi.ChannelAgent, At: unixTime(nowTime.UnixNano()), Failed: true}
	b, err := json.Marshal(answer)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE questions SET status='answered',answer=?,delivery='pending',detail='',updated_at=? WHERE id=? AND status='open'`, string(b), nowTime.UnixNano(), questionID)
	if err == nil && sourceConversation.Valid {
		err = touchConversation(ctx, tx, sourceConversation.Int64, unixTime(nowTime.UnixNano()))
	}
	return err
}

func successfulPeerAnswer(ctx context.Context, tx *sql.Tx, questionID int64, agentID, text string, nowTime interface{ UnixNano() int64 }) error {
	if text == "" {
		return nil
	}
	answer := chatapi.Answer{Text: text, By: agentID, Channel: chatapi.ChannelAgent, At: unixTime(nowTime.UnixNano())}
	b, err := json.Marshal(answer)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE questions SET status='answered',answer=?,delivery='pending',detail='',updated_at=? WHERE id=? AND to_agent_id<>'' AND status='open'`, string(b), nowTime.UnixNano(), questionID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	var fromID, toID, owner string
	var sourceConversation sql.NullInt64
	if err = tx.QueryRowContext(ctx, `SELECT agent_id,to_agent_id,owner,conversation_id FROM questions WHERE id=?`, questionID).Scan(&fromID, &toID, &owner, &sourceConversation); err != nil {
		return err
	}
	a, bID := fromID, toID
	if a > bID {
		a, bID = bID, a
	}
	limit, err := setting(ctx, tx, "messagesBetweenAgents")
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE agent_pairs SET messages=messages+1,paused=CASE WHEN paused<>0 OR paused_by_owner<>0 OR messages+1>=? THEN 1 ELSE 0 END WHERE agent_a_id=? AND agent_b_id=? AND owner=?`, limit, a, bID, owner)
	if err == nil {
		err = refreshPeerPairState(ctx, tx, a, bID, owner)
	}
	if err == nil && sourceConversation.Valid {
		err = touchConversation(ctx, tx, sourceConversation.Int64, unixTime(nowTime.UnixNano()))
	}
	return err
}

func resolveMessageQuestion(ctx context.Context, tx *sql.Tx, itemID int64, agentID string, outcome chatapi.RunOutcome, handoff, reason string, nowTime interface{ UnixNano() int64 }) error {
	var questionID int64
	err := tx.QueryRowContext(ctx, `SELECT question_id FROM conversation_items WHERE id=? AND question_id IS NOT NULL`, itemID).Scan(&questionID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if outcome == chatapi.RunSucceeded {
		return successfulPeerAnswer(ctx, tx, questionID, agentID, handoff, nowTime)
	}
	return failedPeerAnswer(ctx, tx, questionID, reason, nowTime)
}

func resolveIncomingPeerQuestions(ctx context.Context, tx *sql.Tx, conversationID int64, agentID string, outcome chatapi.RunOutcome, handoff, reason string, nowTime interface{ UnixNano() int64 }) error {
	rows, err := tx.QueryContext(ctx, `SELECT q.id FROM questions q JOIN conversation_items i ON i.id=q.to_item_id JOIN conversation_runs r ON r.item_id=i.id WHERE i.conversation_id=? AND q.to_agent_id=? AND q.status='open' AND r.state='ended' ORDER BY q.id`, conversationID, agentID)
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
		if outcome == chatapi.RunSucceeded {
			err = successfulPeerAnswer(ctx, tx, id, agentID, handoff, nowTime)
		} else {
			err = failedPeerAnswer(ctx, tx, id, reason, nowTime)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func closePeerConversation(ctx context.Context, tx *sql.Tx, id int64, reason string, nowTime interface{ UnixNano() int64 }) error {
	if _, err := tx.ExecContext(ctx, `UPDATE conversation_runs SET state='ended',outcome='rejected',reason=?,ended_at=? WHERE conversation_id=? AND state IN ('leased','retry')`, reason, nowTime.UnixNano(), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE conversation_items SET state='rejected',detail=? WHERE conversation_id=? AND kind='message' AND state='waiting'`, reason, id); err != nil {
		return err
	}
	ids, err := queryIDs(ctx, tx, `SELECT q.id FROM questions q JOIN conversation_items i ON i.id=q.to_item_id WHERE i.conversation_id=? AND q.to_agent_id<>'' AND q.status='open'`, id)
	if err != nil {
		return err
	}
	for _, qid := range ids {
		if err = failedPeerAnswer(ctx, tx, qid, reason, nowTime); err != nil {
			return err
		}
	}
	// Answers to questions asked in this conversation cannot be delivered after
	// it closes. Answers to questions asked elsewhere must remain deliverable,
	// including answers just generated above and real answers already waiting.
	if _, err = tx.ExecContext(ctx, `UPDATE questions SET delivery='failed',detail=?,lease_until=NULL WHERE to_agent_id<>'' AND conversation_id=? AND status='answered' AND delivery='pending'`, reason, id); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE conversations SET closed_at=?,closed_reason=?,state='closed',updated_at=? WHERE id=? AND closed_at IS NULL`, nowTime.UnixNano(), reason, nowTime.UnixNano(), id)
	return err
}

func refreshPeerQuestionNames(ctx context.Context, tx *sql.Tx, conversationID int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE questions SET agent_name=(SELECT CASE WHEN questions.agent_id=c.from_agent_id THEN c.from_agent_name ELSE c.agent_name END FROM conversation_items i JOIN conversations c ON c.id=i.conversation_id WHERE i.id=questions.to_item_id),to_agent_name=(SELECT CASE WHEN questions.to_agent_id=c.from_agent_id THEN c.from_agent_name ELSE c.agent_name END FROM conversation_items i JOIN conversations c ON c.id=i.conversation_id WHERE i.id=questions.to_item_id),to_role=(SELECT CASE WHEN questions.to_agent_id=c.from_agent_id THEN c.from_role ELSE c.agent_role END FROM conversation_items i JOIN conversations c ON c.id=i.conversation_id WHERE i.id=questions.to_item_id) WHERE to_agent_id<>'' AND status='open' AND to_item_id IN(SELECT id FROM conversation_items WHERE conversation_id=?)`, conversationID)
	return err
}

func (s *Store) PutTeams(ctx context.Context, teams []chatapi.TeamAgents, asOf time.Time) error {
	byID := make(map[string]chatapi.TeamAgents, len(teams))
	for _, team := range teams {
		if team.ID == "" || team.Owner == "" {
			return chatapi.ErrInvalid
		}
		if _, exists := byID[team.ID]; exists {
			return chatapi.ErrInvalid
		}
		byID[team.ID] = team
	}
	return s.update(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id,from_agent_id,from_agent_name,from_role,agent_id,agent_name,agent_role,owner,team_id,team_name FROM conversations WHERE from_agent_id<>'' AND closed_at IS NULL AND updated_at<=?`, asOf.UnixNano())
		if err != nil {
			return err
		}
		type peerConversation struct {
			id                                                                        int64
			fromID, fromName, fromRole, toID, toName, toRole, owner, teamID, teamName string
		}
		var conversations []peerConversation
		for rows.Next() {
			var c peerConversation
			if err = rows.Scan(&c.id, &c.fromID, &c.fromName, &c.fromRole, &c.toID, &c.toName, &c.toRole, &c.owner, &c.teamID, &c.teamName); err != nil {
				rows.Close()
				return err
			}
			conversations = append(conversations, c)
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		now := s.now()
		for _, c := range conversations {
			team, ok := byID[c.teamID]
			if !ok {
				if err = closePeerConversation(ctx, tx, c.id, "The team "+c.teamName+" was deleted.", now); err != nil {
					return err
				}
				continue
			}
			members := make(map[string]chatapi.Peer, len(team.Agents))
			for _, a := range team.Agents {
				members[a.AgentID] = a
			}
			from, fromOK := members[c.fromID]
			to, toOK := members[c.toID]
			if from.AgentName == "" {
				from.AgentName = c.fromName
			}
			if to.AgentName == "" {
				to.AgentName = c.toName
			}
			reason := ""
			switch {
			case team.Owner != c.owner:
				reason = "The agents no longer have the same owner."
			case !fromOK:
				reason = c.fromName + " left the team " + team.Name + "."
			case !toOK:
				reason = c.toName + " left the team " + team.Name + "."
			}
			if reason != "" {
				if err = closePeerConversation(ctx, tx, c.id, reason, now); err != nil {
					return err
				}
				continue
			}
			if _, err = tx.ExecContext(ctx, `UPDATE conversations SET team_name=?,from_agent_name=?,from_role=?,agent_name=?,agent_role=? WHERE id=?`, team.Name, from.AgentName, from.Role, to.AgentName, to.Role, c.id); err != nil {
				return err
			}
			if err = refreshPeerQuestionNames(ctx, tx, c.id); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) PauseConversation(ctx context.Context, id int64) (chatapi.Conversation, error) {
	var c chatapi.Conversation
	err := s.update(ctx, func(tx *sql.Tx) error {
		var err error
		c, err = loadConversation(ctx, tx, id)
		if err != nil {
			return err
		}
		if c.Between == nil {
			return chatapi.ErrNotBetweenAgents
		}
		if c.Between.ClosedAt != nil {
			return chatapi.ErrConversationClosed
		}
		a, b := c.Between.From.AgentID, c.Between.To.AgentID
		if a > b {
			a, b = b, a
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO agent_pairs(agent_a_id,agent_b_id,owner,messages,paused,paused_by_owner) VALUES(?,?,?,0,1,1) ON CONFLICT(agent_a_id,agent_b_id) DO UPDATE SET paused=1,paused_by_owner=1`, a, b, c.Owner); err != nil {
			return err
		}
		if err = refreshPeerPairState(ctx, tx, a, b, c.Owner); err != nil {
			return err
		}
		c, err = loadConversation(ctx, tx, id)
		if err != nil {
			return err
		}
		return loadBetween(ctx, tx, id, &c.Between)
	})
	return c, err
}

func (s *Store) ContinueConversation(ctx context.Context, id int64) (chatapi.Conversation, error) {
	var c chatapi.Conversation
	err := s.update(ctx, func(tx *sql.Tx) error {
		var err error
		c, err = loadConversation(ctx, tx, id)
		if err != nil {
			return err
		}
		if c.Between == nil {
			return chatapi.ErrNotBetweenAgents
		}
		if c.Between.ClosedAt != nil {
			return chatapi.ErrConversationClosed
		}
		a, b := c.Between.From.AgentID, c.Between.To.AgentID
		if a > b {
			a, b = b, a
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO agent_pairs(agent_a_id,agent_b_id,owner,messages,paused,paused_by_owner) VALUES(?,?,?,0,0,0) ON CONFLICT(agent_a_id,agent_b_id) DO UPDATE SET messages=0,paused=0,paused_by_owner=0`, a, b, c.Owner); err != nil {
			return err
		}
		if err = refreshPeerPairState(ctx, tx, a, b, c.Owner); err != nil {
			return err
		}
		c, err = loadConversation(ctx, tx, id)
		if err != nil {
			return err
		}
		return loadBetween(ctx, tx, id, &c.Between)
	})
	return c, err
}

func (s *Store) StopConversation(ctx context.Context, id int64) ([]chatapi.ActiveRun, error) {
	var active []chatapi.ActiveRun
	err := s.update(ctx, func(tx *sql.Tx) error {
		c, err := loadConversation(ctx, tx, id)
		if err != nil {
			return err
		}
		if c.Between == nil {
			return chatapi.ErrNotBetweenAgents
		}
		if c.Between.ClosedAt != nil {
			return chatapi.ErrConversationClosed
		}
		now := s.now()
		reason := "Your owner stopped this conversation."
		rows, err := tx.QueryContext(ctx, `SELECT id,agent_id,COALESCE(accepted_at,first_tried_at) FROM conversation_runs WHERE conversation_id=? AND state IN ('accepted','started') ORDER BY accepted_at,rowid`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var run chatapi.ActiveRun
			var at int64
			if err = rows.Scan(&run.ID, &run.AgentID, &at); err != nil {
				rows.Close()
				return err
			}
			run.AcceptedAt = unixTime(at)
			active = append(active, run)
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if _, err = tx.ExecContext(ctx, `UPDATE conversation_runs SET state='ended',outcome='cancelled',reason=?,ended_at=? WHERE conversation_id=? AND state IN ('leased','retry')`, reason, now.UnixNano(), id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE conversation_items SET state='rejected',detail=? WHERE conversation_id=? AND kind='message' AND state='waiting'`, reason, id); err != nil {
			return err
		}
		ids, err := queryIDs(ctx, tx, `SELECT q.id FROM questions q JOIN conversation_items i ON i.id=q.to_item_id WHERE i.conversation_id=? AND q.to_agent_id<>'' AND q.status='open'`, id)
		if err != nil {
			return err
		}
		for _, qid := range ids {
			if err = failedPeerAnswer(ctx, tx, qid, reason, now); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE conversations SET closed_at=?,closed_reason=?,state='closed',updated_at=? WHERE id=?`, now.UnixNano(), reason, now.UnixNano(), id); err != nil {
			return err
		}
		return nil
	})
	return active, err
}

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
		var err error
		now := s.now()
		var fromConversation int64
		if q.Origin.TaskID != "" {
			var runAgent string
			err := tx.QueryRowContext(ctx, `SELECT r.conversation_id,r.agent_id FROM conversation_runs r WHERE r.id=?`, q.Origin.TaskID).Scan(&fromConversation, &runAgent)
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
			holder, err := sessionHolder(ctx, tx, fromConversation, q.From.AgentID)
			if err != nil {
				return err
			}
			if holder == 0 {
				return chatapi.ErrInvalid
			}
			var closed sql.NullInt64
			if err = tx.QueryRowContext(ctx, `SELECT closed_at FROM conversations WHERE id=?`, fromConversation).Scan(&closed); err != nil {
				return err
			}
			if closed.Valid {
				return chatapi.ErrConversationClosed
			}
			originKey = fmt.Sprintf("conversation:%d", holder)
		} else if q.Origin.SessionID != "" {
			originKey = "session:" + q.Origin.SessionID
		} else if q.Origin.TaskID != "" {
			originKey = "task:" + q.Origin.TaskID
		}
		var conversationID int64
		if fromConversation != 0 {
			var fromID, toID string
			if err := tx.QueryRowContext(ctx, `SELECT from_agent_id,agent_id FROM conversations WHERE id=?`, fromConversation).Scan(&fromID, &toID); err != nil {
				return err
			}
			if (fromID == q.From.AgentID && toID == q.To.AgentID) || (fromID == q.To.AgentID && toID == q.From.AgentID) {
				conversationID = fromConversation
			}
		}
		if conversationID == 0 && !q.New && originKey != "" {
			err = tx.QueryRowContext(ctx, `SELECT id FROM conversations WHERE owner=? AND from_agent_id=? AND agent_id=? AND team_id=? AND origin_key=? AND closed_at IS NULL ORDER BY updated_at DESC LIMIT 1`, q.Owner, q.From.AgentID, q.To.AgentID, q.TeamID, originKey).Scan(&conversationID)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		origin := mustJSON(q.Origin)
		var existing int64
		err = tx.QueryRowContext(ctx, `SELECT id FROM questions WHERE kind='question' AND agent_id=? AND to_agent_id=? AND origin=? AND text=? AND status='open' ORDER BY id LIMIT 1`, q.From.AgentID, q.To.AgentID, origin, q.Text).Scan(&existing)
		if err == nil {
			question, e := get(ctx, tx, existing, s.now)
			if e != nil {
				return e
			}
			result.Question = question
			result.Paused, e = pairPausedFor(ctx, tx, q.From.AgentID, q.To.AgentID, q.Owner)
			if e != nil {
				return e
			}
			result.SeparateSession, e = separateSessionForTarget(ctx, tx, question.BetweenID, q.To.AgentID)
			return e
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var pairMessages, pairPaused, pairByOwner int
		pairA, pairB := q.From.AgentID, q.To.AgentID
		if pairA > pairB {
			pairA, pairB = pairB, pairA
		}
		if err = tx.QueryRowContext(ctx, `SELECT messages,paused,paused_by_owner FROM agent_pairs WHERE agent_a_id=? AND agent_b_id=? AND owner=?`, pairA, pairB, q.Owner).Scan(&pairMessages, &pairPaused, &pairByOwner); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		waiting, recent := 0, 0
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM conversation_items WHERE kind='message' AND state='waiting' AND to_agent_id=?`, q.To.AgentID).Scan(&waiting); err != nil {
			return err
		}
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM conversation_items WHERE kind='message' AND at>? AND to_agent_id=?`, now.Add(-time.Hour).UnixNano(), q.To.AgentID).Scan(&recent); err != nil {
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
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM questions WHERE kind='question' AND agent_id=? AND to_agent_id<>'' AND status='open'`, q.From.AgentID).Scan(&open); err != nil {
			return err
		}
		if open >= chatapi.MaxOpenQuestions {
			return chatapi.ErrTooManyOpen
		}
		if conversationID == 0 {
			res, e := tx.ExecContext(ctx, `INSERT INTO conversations(agent_id,agent_name,owner,title,state,created_at,updated_at,from_agent_id,from_agent_name,from_role,agent_role,team_id,team_name,from_conversation_id,from_session_id,origin_key) VALUES(?,?,?,?,'waiting',?,?,?,?,?,?,?,?,?,?,?)`, q.To.AgentID, q.To.AgentName, q.Owner, firstLine(q.Text), now.UnixNano(), now.UnixNano(), q.From.AgentID, q.From.AgentName, q.From.Role, q.To.Role, q.TeamID, q.TeamName, nullableID(fromConversation), "", originKey)
			if e != nil {
				return e
			}
			conversationID, e = res.LastInsertId()
			if e != nil {
				return e
			}
		}
		for _, peer := range []chatapi.Peer{q.From, q.To} {
			if _, err = tx.ExecContext(ctx, `INSERT INTO agents(id,name,owner) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,owner=excluded.owner`, peer.AgentID, peer.AgentName, q.Owner); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO conversation_items(conversation_id,kind,text,at,by,channel,state,agent_id,to_agent_id) VALUES(?,'message',?,? ,?,'agent','waiting',?,?)`, conversationID, q.Text, now.UnixNano(), q.From.AgentID, q.From.AgentID, q.To.AgentID)
		if err != nil {
			return err
		}
		itemID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		res, err = tx.ExecContext(ctx, `INSERT INTO questions(kind,agent_id,agent_name,owner,origin,text,created_at,updated_at,status,delivery,conversation_id,run_id,to_agent_id,to_agent_name,to_role,to_item_id) VALUES('question',?,?,?,?,?,?,?,'open','none',?,?,?,?,?,?)`, q.From.AgentID, q.From.AgentName, q.Owner, origin, q.Text, now.UnixNano(), now.UnixNano(), nullableID(fromConversation), q.Origin.TaskID, q.To.AgentID, q.To.AgentName, q.To.Role, itemID)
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
		if fromConversation != 0 && fromConversation != conversationID {
			if _, err = tx.ExecContext(ctx, `INSERT INTO conversation_items(conversation_id,kind,text,at,by,channel,question_id,run_id,agent_id) VALUES(?,'question',?,?,?,'agent',?,?,?)`, fromConversation, q.Text, now.UnixNano(), q.From.AgentID, questionID, q.Origin.TaskID, q.From.AgentID); err != nil {
				return err
			}
			if err = touchConversation(ctx, tx, fromConversation, now); err != nil {
				return err
			}
		}
		limit, err := setting(ctx, tx, "messagesBetweenAgents")
		if err != nil {
			return err
		}
		pairMessages++
		pairPaused = boolInt(pairPaused != 0 || pairByOwner != 0 || pairMessages >= limit)
		if _, err = tx.ExecContext(ctx, `INSERT INTO agent_pairs(agent_a_id,agent_b_id,owner,messages,paused,paused_by_owner) VALUES(?,?,?,?,?,?) ON CONFLICT(agent_a_id,agent_b_id) DO UPDATE SET owner=excluded.owner,messages=excluded.messages,paused=excluded.paused,paused_by_owner=excluded.paused_by_owner`, pairA, pairB, q.Owner, pairMessages, pairPaused, pairByOwner); err != nil {
			return err
		}
		if err = refreshPeerPairState(ctx, tx, pairA, pairB, q.Owner); err != nil {
			return err
		}
		question, err := get(ctx, tx, questionID, s.now)
		if err != nil {
			return err
		}
		result.Question, result.Paused = question, pairPaused != 0
		result.SeparateSession, err = separateSessionForTarget(ctx, tx, conversationID, q.To.AgentID)
		if err != nil {
			return err
		}
		return touchConversation(ctx, tx, conversationID, now)
	})
	return result, err
}

func pairPausedFor(ctx context.Context, q querier, a, b, owner string) (bool, error) {
	if a > b {
		a, b = b, a
	}
	var paused int
	err := q.QueryRowContext(ctx, `SELECT paused FROM agent_pairs WHERE agent_a_id=? AND agent_b_id=? AND owner=?`, a, b, owner).Scan(&paused)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return paused != 0, err
}

func separateSessionForTarget(ctx context.Context, q querier, conversationID int64, agentID string) (bool, error) {
	var fromID string
	var parent sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT from_agent_id,from_conversation_id FROM conversations WHERE id=? AND from_agent_id<>''`, conversationID).Scan(&fromID, &parent)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return agentID == fromID && !parent.Valid, err
}

func sessionHolder(ctx context.Context, q querier, conversationID int64, agentID string) (int64, error) {
	for conversationID != 0 {
		var toID string
		var parent sql.NullInt64
		if err := q.QueryRowContext(ctx, `SELECT agent_id,from_conversation_id FROM conversations WHERE id=?`, conversationID).Scan(&toID, &parent); err != nil {
			return 0, err
		}
		if toID == agentID || !parent.Valid {
			return conversationID, nil
		}
		conversationID = parent.Int64
	}
	return 0, nil
}
