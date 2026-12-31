package chatstore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

func (s *Store) Runs(ctx context.Context, wait time.Duration) ([]chatapi.Run, error) {
	if wait < 0 {
		return nil, chatapi.ErrInvalid
	}
	deadline := s.now().Add(min(wait, chatapi.MaxWait))
	for {
		var runs []chatapi.Run
		err := s.update(ctx, func(tx *sql.Tx) (err error) {
			runs, err = s.leaseRuns(ctx, tx)
			return err
		})
		if err != nil {
			return nil, err
		}
		if len(runs) > 0 || !s.now().Before(deadline) {
			return runs, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(min(time.Second, deadline.Sub(s.now()))):
		}
	}
}

// queued is a message or an answered question that needs a run.
type queued struct {
	conversationID, itemID, questionID int64
	agentID, owner                     string
}

// queue lists what waits for a run, in the order it gets one, for one agent or
// for all. The oldest message or answer goes first. Answers of a conversation
// stay together, in the order of their questions.
func queue(ctx context.Context, q querier, agentID string) ([]queued, error) {
	rows, err := q.QueryContext(ctx, `SELECT conversation_id,item_id,question_id,agent_id,owner FROM (
SELECT i.conversation_id,i.id AS item_id,0 AS question_id,CASE WHEN i.to_agent_id<>'' THEN i.to_agent_id ELSE c.agent_id END AS agent_id,c.owner,i.at AS since,i.id AS place FROM conversation_items i JOIN conversations c ON c.id=i.conversation_id WHERE i.kind='message' AND i.state='waiting' AND c.closed_at IS NULL AND (c.from_agent_id='' OR NOT EXISTS(SELECT 1 FROM agent_pairs p WHERE p.agent_a_id=min(c.from_agent_id,c.agent_id) AND p.agent_b_id=max(c.from_agent_id,c.agent_id) AND p.owner=c.owner AND p.paused<>0))
UNION ALL
SELECT q.conversation_id,0,q.id,q.agent_id,q.owner,(SELECT min(p.updated_at) FROM questions p WHERE p.conversation_id=q.conversation_id AND p.agent_id=q.agent_id AND p.status='answered' AND p.delivery='pending'),q.id FROM questions q JOIN conversations c ON c.id=q.conversation_id WHERE q.status='answered' AND q.delivery='pending' AND c.closed_at IS NULL
) WHERE ?='' OR agent_id=? ORDER BY since,place`, agentID, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []queued
	for rows.Next() {
		var x queued
		if err = rows.Scan(&x.conversationID, &x.itemID, &x.questionID, &x.agentID, &x.owner); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// unfinishedRun has the owner of when it was created: the limit is theirs.
type unfinishedRun struct {
	queued
	id string
	// active: AgentHive has it. Otherwise it's due to be handed out again, or
	// waits for that.
	active, due bool
}

func unfinishedRuns(ctx context.Context, q querier, agentID string, now time.Time) ([]unfinishedRun, error) {
	n := now.UnixNano()
	rows, err := q.QueryContext(ctx, `SELECT id,conversation_id,COALESCE(item_id,0),COALESCE(question_id,0),agent_id,owner,
state IN ('accepted','started') OR (state='leased' AND lease_until>?),
(state='leased' AND lease_until<=?) OR (state='retry' AND retry_at<=?)
FROM conversation_runs WHERE state<>'ended' AND (?='' OR agent_id=?) ORDER BY first_tried_at,rowid`, n, n, n, agentID, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []unfinishedRun
	for rows.Next() {
		var r unfinishedRun
		if err = rows.Scan(&r.id, &r.conversationID, &r.itemID, &r.questionID, &r.agentID, &r.owner, &r.active, &r.due); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// messagesAhead says for each waiting message of an agent how many runs come
// before it.
func messagesAhead(ctx context.Context, q querier, agentID string) (map[int64]int, error) {
	unfinished, err := unfinishedRuns(ctx, q, agentID, time.Unix(0, 0))
	if err != nil {
		return nil, err
	}
	waiting, err := queue(ctx, q, agentID)
	if err != nil {
		return nil, err
	}
	out := map[int64]int{}
	n := len(unfinished)
	for _, w := range waiting {
		if len(unfinished) > 0 && w.itemID == unfinished[0].itemID && w.questionID == unfinished[0].questionID {
			continue // it's the next one, just not started yet
		}
		if w.itemID != 0 {
			out[w.itemID] = n
		}
		n++
	}
	return out, nil
}

func (s *Store) leaseRuns(ctx context.Context, tx *sql.Tx) ([]chatapi.Run, error) {
	now := s.now()
	perUser, err := setting(ctx, tx, "maxRunsPerUser")
	if err != nil {
		return nil, err
	}
	perInstall, err := setting(ctx, tx, "maxRuns")
	if err != nil {
		return nil, err
	}
	minutes, err := setting(ctx, tx, "runMinutes")
	if err != nil {
		return nil, err
	}
	unfinished, err := unfinishedRuns(ctx, tx, "", now)
	if err != nil {
		return nil, err
	}
	busy := map[string]bool{}
	byUser := map[string]int{}
	total := 0
	for _, r := range unfinished {
		busy[r.agentID] = true
		if r.active {
			byUser[r.owner]++
			total++
		}
	}
	// reserve counts a run against the limits. A user at their limit doesn't
	// keep others from getting one.
	reserve := func(owner string) bool {
		if byUser[owner] >= perUser || (perInstall > 0 && total >= perInstall) {
			return false
		}
		byUser[owner]++
		total++
		return true
	}
	lease := now.Add(chatapi.RunLease).UnixNano()
	var ids []string
	for _, r := range unfinished {
		if !r.due || !reserve(r.owner) {
			continue
		}
		if _, err = tx.ExecContext(ctx, `UPDATE conversation_runs SET state='leased',lease_until=?,retry_at=NULL WHERE id=?`, lease, r.id); err != nil {
			return nil, err
		}
		ids = append(ids, r.id)
	}
	waiting, err := queue(ctx, tx, "")
	if err != nil {
		return nil, err
	}
	for _, w := range waiting {
		if busy[w.agentID] || !reserve(w.owner) {
			continue
		}
		busy[w.agentID] = true
		b := make([]byte, 8)
		if _, err = rand.Read(b); err != nil {
			return nil, err
		}
		id := hex.EncodeToString(b)
		if _, err = tx.ExecContext(ctx, `INSERT INTO conversation_runs(id,conversation_id,item_id,question_id,agent_id,owner,state,first_tried_at,lease_until,timeout_seconds) VALUES(?,?,?,?,?,?,'leased',?,?,?)`, id, w.conversationID, nullableID(w.itemID), nullableID(w.questionID), w.agentID, w.owner, now.UnixNano(), lease, minutes*60); err != nil {
			return nil, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE conversation_items SET run_id=? WHERE id=?`, id, w.itemID); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	var out []chatapi.Run
	for _, id := range ids {
		run, err := s.loadRun(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, nil
}

func (s *Store) loadRun(ctx context.Context, tx *sql.Tx, id string) (chatapi.Run, error) {
	run := chatapi.Run{ID: id}
	var itemID, questionID sql.NullInt64
	var first int64
	err := tx.QueryRowContext(ctx, `SELECT r.conversation_id,r.item_id,r.question_id,r.timeout_seconds,r.first_tried_at,r.agent_id,CASE WHEN r.agent_id=c.agent_id THEN c.agent_name ELSE c.from_agent_name END,c.owner,CASE WHEN r.agent_id=c.agent_id THEN c.session_id ELSE c.from_session_id END FROM conversation_runs r JOIN conversations c ON c.id=r.conversation_id WHERE r.id=?`, id).
		Scan(&run.ConversationID, &itemID, &questionID, &run.TimeoutSeconds, &first, &run.AgentID, &run.AgentName, &run.Owner, &run.SessionID)
	if err != nil {
		return run, err
	}
	run.FirstTriedAt = unixTime(first)
	if err = loadBetween(ctx, tx, run.ConversationID, &run.Between); err != nil {
		return run, err
	}
	if run.Between != nil && run.AgentID == run.Between.From.AgentID {
		run.SessionID, err = agentSession(ctx, tx, run.ConversationID, run.AgentID)
		if err != nil {
			return run, err
		}
		run.SeparateSession = run.Between.FromConversationID == 0
	}
	if questionID.Valid {
		q, err := get(ctx, tx, questionID.Int64, s.now)
		run.Question = &q
		return run, err
	}
	item, err := s.loadItem(ctx, tx, itemID.Int64)
	run.Message = &item
	return run, err
}

func agentSession(ctx context.Context, q querier, conversationID int64, agentID string) (string, error) {
	for conversationID != 0 {
		var toID, toSession, fromSession string
		var parent sql.NullInt64
		if err := q.QueryRowContext(ctx, `SELECT agent_id,session_id,from_session_id,from_conversation_id FROM conversations WHERE id=?`, conversationID).Scan(&toID, &toSession, &fromSession, &parent); err != nil {
			return "", err
		}
		if toID == agentID {
			return toSession, nil
		}
		if !parent.Valid {
			return fromSession, nil
		}
		conversationID = parent.Int64
	}
	return "", nil
}

func loadBetween(ctx context.Context, q querier, id int64, between **chatapi.Between) error {
	var b chatapi.Between
	var fromID, fromName, fromRole, toID, toName, toRole string
	var fromConversation, closedAt sql.NullInt64
	var closedReason string
	var messages, paused, pausedByOwner int
	err := q.QueryRowContext(ctx, `SELECT c.team_id,c.team_name,c.from_agent_id,c.from_agent_name,c.from_role,c.agent_id,c.agent_name,c.agent_role,COALESCE(c.from_conversation_id,0),COALESCE(p.messages,0),COALESCE(p.paused,0),COALESCE(p.paused_by_owner,0),c.closed_at,c.closed_reason FROM conversations c LEFT JOIN agent_pairs p ON p.agent_a_id=min(c.from_agent_id,c.agent_id) AND p.agent_b_id=max(c.from_agent_id,c.agent_id) WHERE c.id=? AND c.from_agent_id<>''`, id).Scan(&b.TeamID, &b.TeamName, &fromID, &fromName, &fromRole, &toID, &toName, &toRole, &fromConversation, &messages, &paused, &pausedByOwner, &closedAt, &closedReason)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	b.From = chatapi.Peer{AgentID: fromID, AgentName: fromName, Role: fromRole}
	b.To = chatapi.Peer{AgentID: toID, AgentName: toName, Role: toRole}
	b.FromConversationID = fromConversation.Int64
	b.Messages, b.Paused, b.PausedByOwner = messages, paused != 0, pausedByOwner != 0
	b.ClosedAt, b.ClosedReason = timePointer(closedAt), closedReason
	b.Limit, err = setting(ctx, q, "messagesBetweenAgents")
	if err != nil {
		return err
	}
	*between = &b
	return nil
}

// runRow is what reports about a run need.
type runRow struct {
	conversationID     int64
	itemID, questionID sql.NullInt64
	agentID            string
	state              string
}

func getRunRow(ctx context.Context, tx *sql.Tx, id string) (runRow, error) {
	var r runRow
	err := tx.QueryRowContext(ctx, `SELECT conversation_id,item_id,question_id,agent_id,state FROM conversation_runs WHERE id=?`, id).Scan(&r.conversationID, &r.itemID, &r.questionID, &r.agentID, &r.state)
	if errors.Is(err, sql.ErrNoRows) {
		return r, chatapi.ErrRunNotFound
	}
	return r, err
}

// setSubject changes the message or the answer a run is about.
func (r runRow) setSubject(ctx context.Context, tx *sql.Tx, message chatapi.MessageState, delivery chatapi.Delivery, detail string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE conversation_items SET state=?,detail=? WHERE id=?`, message, detail, r.itemID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE questions SET delivery=?,detail=? WHERE id=?`, delivery, detail, r.questionID)
	return err
}

func (s *Store) UpdateRun(ctx context.Context, id string, u chatapi.RunUpdate) error {
	return s.update(ctx, func(tx *sql.Tx) error {
		r, err := getRunRow(ctx, tx, id)
		if err != nil {
			return err
		}
		waiting := r.state == "leased" || r.state == "retry"
		now := s.now()
		switch u.State {
		case chatapi.RunAccepted, chatapi.RunStarted:
			if r.state == "ended" || r.state == "started" || r.state == string(u.State) {
				return nil
			}
			started := u.State == chatapi.RunStarted
			if _, err = tx.ExecContext(ctx, `UPDATE conversation_runs SET state=?,accepted_at=COALESCE(accepted_at,?),started_at=CASE WHEN ? THEN ? END,lease_until=NULL,retry_at=NULL WHERE id=?`, u.State, now.UnixNano(), started, now.UnixNano(), id); err != nil {
				return err
			}
			if !waiting {
				return nil
			}
			if err = r.setSubject(ctx, tx, chatapi.MessageRunning, chatapi.DeliveryDelivered, ""); err != nil {
				return err
			}
			return touchConversation(ctx, tx, r.conversationID, now)
		case chatapi.RunRetry:
			if !waiting {
				return nil
			}
			at := now.Add(time.Duration(max(u.RetryAfterSeconds, 1)) * time.Second)
			if _, err = tx.ExecContext(ctx, `UPDATE conversation_runs SET state='retry',lease_until=NULL,retry_at=? WHERE id=?`, at.UnixNano(), id); err != nil {
				return err
			}
			return r.setSubject(ctx, tx, chatapi.MessageWaiting, chatapi.DeliveryPending, u.Detail)
		case chatapi.RunRejected:
			if r.state == "ended" {
				return nil
			}
			if u.Detail == "" {
				u.Detail = rejectedReason
			}
			if _, err = tx.ExecContext(ctx, `UPDATE conversation_runs SET state='ended',outcome='rejected',reason=?,ended_at=? WHERE id=?`, u.Detail, now.UnixNano(), id); err != nil {
				return err
			}
			if err = r.setSubject(ctx, tx, chatapi.MessageRejected, chatapi.DeliveryFailed, u.Detail); err != nil {
				return err
			}
			if r.itemID.Valid {
				if err = resolveMessageQuestion(ctx, tx, r.itemID.Int64, r.agentID, chatapi.RunFailed, "", u.Detail, now); err != nil {
					return err
				}
			}
			if err = resolveIncomingPeerQuestions(ctx, tx, r.conversationID, r.agentID, chatapi.RunFailed, "", u.Detail, now); err != nil {
				return err
			}
			if r.questionID.Valid {
				q, err := get(ctx, tx, r.questionID.Int64, s.now)
				if err != nil {
					return err
				}
				if err = queueOwnerChannelMessage(ctx, tx, q.Owner, q.ID, "delivery_failure", fmt.Sprintf("Answer to question %d could not be delivered: %s", q.ID, u.Detail), now); err != nil {
					return err
				}
			} else if err = queueRunOutcome(ctx, tx, r.conversationID, "rejected", u.Detail, now); err != nil {
				return err
			}
			return touchConversation(ctx, tx, r.conversationID, now)
		default:
			return chatapi.ErrInvalid
		}
	})
}

func (s *Store) FinishRun(ctx context.Context, id string, res chatapi.RunResult) error {
	if (res.Outcome != chatapi.RunSucceeded && res.Outcome != chatapi.RunFailed && res.Outcome != chatapi.RunCancelled) || len(res.Handoff) > chatapi.MaxReplyBytes || len(res.Output) > chatapi.MaxRunOutputBytes {
		return chatapi.ErrInvalid
	}
	return s.update(ctx, func(tx *sql.Tx) error {
		r, err := getRunRow(ctx, tx, id)
		if err != nil {
			return err
		}
		if r.state == "ended" {
			return nil
		}
		now := s.now()
		if res.EndedAt.IsZero() {
			res.EndedAt = now
		}
		if err = r.setSubject(ctx, tx, chatapi.MessageDone, chatapi.DeliveryDelivered, ""); err != nil {
			return err
		}
		// With a question open, or an answer the agent hasn't got, it isn't
		// done: another run follows, and its handoff is the reply. A run about
		// an answer also waits for the other questions of the conversation.
		var unfinished int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM questions WHERE conversation_id=? AND (?<>0 OR run_id=?) AND agent_id=? AND id<>COALESCE((SELECT question_id FROM conversation_items WHERE id=?),0) AND (status='open' OR (status='answered' AND delivery='pending'))`, r.conversationID, r.questionID.Int64, id, r.agentID, r.itemID).Scan(&unfinished); err != nil {
			return err
		}
		kind, text := chatapi.ItemReply, res.Handoff
		switch {
		case res.Outcome == chatapi.RunSucceeded && unfinished > 0:
			kind = ""
		case res.Outcome == chatapi.RunSucceeded && res.Handoff == "":
			res.Outcome, res.Reason = chatapi.RunFailed, noAnswerReason
		case res.Outcome == chatapi.RunFailed && res.Reason == "":
			res.Reason = failedReason
		case res.Outcome == chatapi.RunCancelled && res.Reason == "":
			res.Reason = cancelledReason
		}
		if res.Outcome != chatapi.RunSucceeded {
			kind, text = chatapi.ItemFailure, ""
		}
		var started any
		if res.StartedAt != nil {
			started = res.StartedAt.UnixNano()
		}
		if _, err = tx.ExecContext(ctx, `UPDATE conversation_runs SET state='ended',outcome=?,reason=?,session_id=?,handoff=?,output=?,started_at=COALESCE(?,started_at),ended_at=? WHERE id=?`, res.Outcome, res.Reason, res.SessionID, res.Handoff, res.Output, started, res.EndedAt.UnixNano(), id); err != nil {
			return err
		}
		if r.itemID.Valid && (res.Outcome != chatapi.RunSucceeded || unfinished == 0) {
			if err = resolveMessageQuestion(ctx, tx, r.itemID.Int64, r.agentID, res.Outcome, res.Handoff, res.Reason, now); err != nil {
				return err
			}
		}
		if r.questionID.Valid && (res.Outcome != chatapi.RunSucceeded || unfinished == 0) {
			if err = resolveIncomingPeerQuestions(ctx, tx, r.conversationID, r.agentID, res.Outcome, res.Handoff, res.Reason, now); err != nil {
				return err
			}
		}
		if kind != "" {
			if _, err = tx.ExecContext(ctx, `INSERT INTO conversation_items(conversation_id,kind,text,detail,at,run_id) VALUES(?,?,?,?,?,?)`, r.conversationID, kind, text, res.Reason, now.UnixNano(), id); err != nil {
				return err
			}
			if text == "" {
				text = res.Reason
			}
			if err = queueRunOutcome(ctx, tx, r.conversationID, string(res.Outcome), text, now); err != nil {
				return err
			}
		}
		if res.SessionID != "" {
			if err = setAgentSession(ctx, tx, r.conversationID, r.agentID, res.SessionID); err != nil {
				return err
			}
		}
		return touchConversation(ctx, tx, r.conversationID, now)
	})
}

func setAgentSession(ctx context.Context, tx *sql.Tx, conversationID int64, agentID, sessionID string) error {
	var toID string
	var parent sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT agent_id,from_conversation_id FROM conversations WHERE id=?`, conversationID).Scan(&toID, &parent); err != nil {
		return err
	}
	if toID == agentID {
		_, err := tx.ExecContext(ctx, `UPDATE conversations SET session_id=? WHERE id=?`, sessionID, conversationID)
		return err
	}
	if parent.Valid {
		return setAgentSession(ctx, tx, parent.Int64, agentID, sessionID)
	}
	_, err := tx.ExecContext(ctx, `UPDATE conversations SET from_session_id=? WHERE id=?`, sessionID, conversationID)
	return err
}

func (s *Store) ActiveRuns(ctx context.Context) ([]chatapi.ActiveRun, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,agent_id,accepted_at FROM conversation_runs WHERE state IN ('accepted','started') ORDER BY accepted_at,rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []chatapi.ActiveRun{}
	for rows.Next() {
		var r chatapi.ActiveRun
		var at int64
		if err = rows.Scan(&r.ID, &r.AgentID, &at); err != nil {
			return nil, err
		}
		r.AcceptedAt = unixTime(at)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetRun(ctx context.Context, id string) (chatapi.RunInfo, chatapi.Conversation, string, error) {
	info := chatapi.RunInfo{ID: id}
	var c chatapi.Conversation
	var output string
	err := s.view(ctx, func(tx *sql.Tx) error {
		var started, ended sql.NullInt64
		var conversationID int64
		err := tx.QueryRowContext(ctx, `SELECT conversation_id,output,started_at,ended_at FROM conversation_runs WHERE id=?`, id).Scan(&conversationID, &output, &started, &ended)
		if errors.Is(err, sql.ErrNoRows) {
			return chatapi.ErrRunNotFound
		}
		if err != nil {
			return err
		}
		info.StartedAt, info.EndedAt = timePointer(started), timePointer(ended)
		c, err = loadConversation(ctx, tx, conversationID)
		return err
	})
	return info, c, output, err
}

// resendTarget returns the message or the question a new run would be about.
// It's ErrNotWaiting if there's nothing to send again: only what was rejected,
// and what the newest run of the conversation failed at.
func resendTarget(ctx context.Context, q querier, it chatapi.Item) (itemID, questionID int64, err error) {
	if it.Kind == chatapi.ItemMessage && it.State == chatapi.MessageRejected {
		return it.ID, 0, nil
	}
	if it.Kind == chatapi.ItemQuestion && it.Question != nil && it.Question.Delivery == chatapi.DeliveryFailed {
		return 0, it.Question.ID, nil
	}
	if it.Run == nil || (it.Kind != chatapi.ItemFailure && it.Kind != chatapi.ItemMessage) {
		return 0, 0, chatapi.ErrNotWaiting
	}
	var newest, state, outcome string
	err = q.QueryRowContext(ctx, `SELECT id,COALESCE(item_id,0),COALESCE(question_id,0),state,outcome FROM conversation_runs WHERE conversation_id=? ORDER BY rowid DESC LIMIT 1`, it.ConversationID).Scan(&newest, &itemID, &questionID, &state, &outcome)
	if err != nil {
		return 0, 0, err
	}
	if newest != it.Run.ID || state != "ended" || (outcome != string(chatapi.RunFailed) && outcome != string(chatapi.RunCancelled)) {
		return 0, 0, chatapi.ErrNotWaiting
	}
	// Not if it was sent again already and waits.
	var again int
	err = q.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM conversation_items WHERE id=? AND state='done')+(SELECT count(*) FROM questions WHERE id=? AND delivery='delivered')`, itemID, questionID).Scan(&again)
	if err == nil && again == 0 {
		err = chatapi.ErrNotWaiting
	}
	return itemID, questionID, err
}

func (s *Store) Resend(ctx context.Context, id int64) (chatapi.Item, error) {
	var item chatapi.Item
	err := s.update(ctx, func(tx *sql.Tx) (err error) {
		if item, err = s.loadItem(ctx, tx, id); err != nil {
			return err
		}
		itemID, questionID, err := resendTarget(ctx, tx, item)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE conversation_items SET state='waiting',detail='',run_id=NULL WHERE id=?`, itemID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE questions SET delivery='pending',detail='' WHERE id=?`, questionID); err != nil {
			return err
		}
		if err = touchConversation(ctx, tx, item.ConversationID, s.now()); err != nil {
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
