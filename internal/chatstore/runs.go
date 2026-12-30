package chatstore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

func (s *Store) Runs(ctx context.Context, wait time.Duration) ([]chatapi.Run, error) {
	if wait < 0 {
		return nil, chatapi.ErrInvalid
	}
	deadline := s.now().Add(wait)
	for {
		runs, err := s.leaseRuns(ctx)
		if err != nil || len(runs) > 0 || !s.now().Before(deadline) {
			return runs, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(min(time.Second, deadline.Sub(s.now()))):
		}
	}
}

func (s *Store) leaseRuns(ctx context.Context) ([]chatapi.Run, error) {
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := s.now().UnixNano()
	var maxUser, maxInstall int
	if err = tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='maxRunsPerUser'`).Scan(&maxUser); err != nil {
		return nil, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='maxRuns'`).Scan(&maxInstall); err != nil {
		return nil, err
	}
	var timeout int
	if err = tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='runMinutes'`).Scan(&timeout); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT i.id,i.conversation_id,i.text,i.by,i.channel,i.question_id,c.agent_id,c.agent_name,c.owner,c.session_id FROM conversation_items i JOIN conversations c ON c.id=i.conversation_id WHERE i.kind='message' AND i.state='waiting' AND (i.run_id IS NULL OR EXISTS(SELECT 1 FROM conversation_runs r WHERE r.id=i.run_id AND (r.state='retry' AND (r.retry_at IS NULL OR r.retry_at<=?) OR r.state='leased' AND r.lease_until<=?))) AND NOT EXISTS(SELECT 1 FROM conversation_runs r WHERE r.agent_id=c.agent_id AND (r.state IN ('accepted','started') OR r.state='leased' AND r.lease_until>?)) ORDER BY COALESCE((SELECT q.created_at FROM questions q WHERE q.id=i.question_id),i.at),COALESCE(i.question_id,i.id)`, now, now, now)
	if err != nil {
		return nil, err
	}
	type candidate struct {
		item, conv                                     int64
		question                                       sql.NullInt64
		text, by, channel, agent, name, owner, session string
	}
	var candidates []candidate
	for rows.Next() {
		var c candidate
		if err = rows.Scan(&c.item, &c.conv, &c.text, &c.by, &c.channel, &c.question, &c.agent, &c.name, &c.owner, &c.session); err != nil {
			rows.Close()
			return nil, err
		}
		candidates = append(candidates, c)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	users := map[string]int{}
	agentBusy := map[string]bool{}
	var activeInstall int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM conversation_runs WHERE state IN ('leased','accepted','started')`).Scan(&activeInstall); err != nil {
		return nil, err
	}
	for _, c := range candidates {
		if _, ok := users[c.owner]; !ok {
			var count int
			if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM conversation_runs WHERE owner=? AND state IN ('leased','accepted','started')`, c.owner).Scan(&count); err != nil {
				return nil, err
			}
			users[c.owner] = count
		}
	}
	var out []chatapi.Run
	for _, c := range candidates {
		if agentBusy[c.agent] {
			continue
		}
		if users[c.owner] >= maxUser || (maxInstall > 0 && activeInstall >= maxInstall) {
			continue
		}
		var runID string
		var existing sql.NullString
		if err = tx.QueryRowContext(ctx, `SELECT run_id FROM conversation_items WHERE id=?`, c.item).Scan(&existing); err != nil {
			return nil, err
		}
		if existing.Valid {
			runID = existing.String
			if _, err = tx.ExecContext(ctx, `UPDATE conversation_runs SET state='leased',lease_until=?,retry_at=NULL WHERE id=? AND (state='retry' OR state='leased')`, now+int64(chatapi.RunLease), runID); err != nil {
				return nil, err
			}
		} else {
			b := make([]byte, 8)
			if _, err = rand.Read(b); err != nil {
				return nil, err
			}
			runID = hex.EncodeToString(b)
			if _, err = tx.ExecContext(ctx, `INSERT INTO conversation_runs(id,conversation_id,item_id,agent_id,owner,state,first_tried_at,lease_until,timeout_seconds) VALUES(?,?,?,?,?,'leased',?,?,?)`, runID, c.conv, c.item, c.agent, c.owner, now, now+int64(chatapi.RunLease), timeout*60); err != nil {
				return nil, err
			}
			if _, err = tx.ExecContext(ctx, `UPDATE conversation_items SET run_id=? WHERE id=?`, runID, c.item); err != nil {
				return nil, err
			}
		}
		var first int64
		if err = tx.QueryRowContext(ctx, `SELECT first_tried_at FROM conversation_runs WHERE id=?`, runID).Scan(&first); err != nil {
			return nil, err
		}
		item := chatapi.Item{ID: c.item, ConversationID: c.conv, Kind: chatapi.ItemMessage, Text: c.text, By: c.by, Channel: c.channel, State: chatapi.MessageWaiting, At: s.now()}
		run := chatapi.Run{ID: runID, ConversationID: c.conv, AgentID: c.agent, AgentName: c.name, Owner: c.owner, SessionID: c.session, Message: &item, TimeoutSeconds: timeout * 60, FirstTriedAt: unixTime(first)}
		if c.question.Valid {
			question, e := get(ctx, tx, c.question.Int64, s.now)
			if e != nil {
				return nil, e
			}
			run.Question = &question
			run.Message = nil
		}
		out = append(out, run)
		users[c.owner]++
		agentBusy[c.agent] = true
		activeInstall++
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) UpdateRun(ctx context.Context, id string, u chatapi.RunUpdate) error {
	if id == "" {
		return chatapi.ErrInvalid
	}
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var item sql.NullInt64
	var conversationID int64
	var state string
	var ended sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT item_id,conversation_id,state,ended_at FROM conversation_runs WHERE id=?`, id).Scan(&item, &conversationID, &state, &ended)
	if errors.Is(err, sql.ErrNoRows) {
		return chatapi.ErrRunNotFound
	}
	if err != nil {
		return err
	}
	if ended.Valid {
		return nil
	}
	switch u.State {
	case chatapi.RunAccepted:
		var changed int64
		var res sql.Result
		res, err = tx.ExecContext(ctx, `UPDATE conversation_runs SET state='accepted',accepted_at=COALESCE(accepted_at,?),lease_until=NULL WHERE id=? AND state IN ('leased','accepted')`, s.now().UnixNano(), id)
		if err == nil {
			changed, err = res.RowsAffected()
		}
		if err == nil && changed > 0 && item.Valid {
			_, err = tx.ExecContext(ctx, `UPDATE conversation_items SET state='running' WHERE id=? AND state='waiting'`, item.Int64)
			if err == nil {
				_, err = tx.ExecContext(ctx, `UPDATE questions SET delivery='delivered',waiting_until=NULL WHERE id=(SELECT question_id FROM conversation_items WHERE id=?) AND status='answered'`, item.Int64)
			}
		}
		if err == nil && changed > 0 {
			_, err = tx.ExecContext(ctx, `UPDATE conversations SET state='working',updated_at=? WHERE id=?`, s.now().UnixNano(), conversationID)
		}
	case chatapi.RunStarted:
		_, err = tx.ExecContext(ctx, `UPDATE conversation_runs SET state='started',started_at=COALESCE(started_at,?) WHERE id=? AND state IN ('leased','accepted','started')`, s.now().UnixNano(), id)
	case chatapi.RunRetry:
		delay := u.RetryAfterSeconds
		if delay < 1 {
			delay = 1
		}
		_, err = tx.ExecContext(ctx, `UPDATE conversation_runs SET state='retry',lease_until=NULL,retry_at=?,reason=? WHERE id=? AND state IN ('leased','retry')`, s.now().Add(time.Duration(delay)*time.Second).UnixNano(), u.Detail, id)
	case chatapi.RunRejected:
		_, err = tx.ExecContext(ctx, `UPDATE conversation_runs SET state='rejected',ended_at=?,reason=? WHERE id=? AND state NOT IN ('finished','rejected')`, s.now().UnixNano(), u.Detail, id)
		if err == nil && item.Valid {
			_, err = tx.ExecContext(ctx, `UPDATE conversation_items SET state='rejected',detail=? WHERE id=?`, u.Detail, item.Int64)
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, `UPDATE conversations SET state=CASE WHEN EXISTS(SELECT 1 FROM conversation_items WHERE conversation_id=? AND kind='message' AND state='waiting') THEN 'waiting' ELSE 'rejected' END,updated_at=? WHERE id=?`, conversationID, s.now().UnixNano(), conversationID)
		}
	default:
		return chatapi.ErrInvalid
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) FinishRun(ctx context.Context, id string, r chatapi.RunResult) error {
	if id == "" || (r.Outcome != chatapi.RunSucceeded && r.Outcome != chatapi.RunFailed && r.Outcome != chatapi.RunCancelled) || len(r.Handoff) > chatapi.MaxReplyBytes || len(r.Output) > chatapi.MaxRunOutputBytes {
		return chatapi.ErrInvalid
	}
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var conv int64
	var item sql.NullInt64
	var ended sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT conversation_id,item_id,ended_at FROM conversation_runs WHERE id=?`, id).Scan(&conv, &item, &ended)
	if errors.Is(err, sql.ErrNoRows) {
		return chatapi.ErrRunNotFound
	}
	if err != nil {
		return err
	}
	if ended.Valid {
		return nil
	}
	now := r.EndedAt
	if now.IsZero() {
		now = s.now()
	}
	if r.Outcome == chatapi.RunSucceeded && r.Handoff == "" {
		r.Outcome = chatapi.RunFailed
		r.Reason = "The agent finished without an answer."
	}
	if _, err = tx.ExecContext(ctx, `UPDATE conversation_runs SET state='finished',outcome=?,reason=?,session_id=?,handoff=?,output=?,started_at=COALESCE(started_at,?),ended_at=? WHERE id=?`, r.Outcome, r.Reason, r.SessionID, r.Handoff, r.Output, nullableTime(r.StartedAt), now.UTC().UnixNano(), id); err != nil {
		return err
	}
	var open, pending int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM questions WHERE conversation_id=? AND status='open'`, conv).Scan(&open); err != nil {
		return err
	}
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM questions WHERE conversation_id=? AND status='answered' AND delivery!='delivered'`, conv).Scan(&pending); err != nil {
		return err
	}
	stateNow := "done"
	if open > 0 {
		stateNow = "asking"
	} else if pending > 0 {
		stateNow = "waiting"
	}
	if item.Valid {
		if _, err = tx.ExecContext(ctx, `UPDATE conversation_items SET state='done' WHERE id=?`, item.Int64); err != nil {
			return err
		}
	}
	if open == 0 && pending == 0 {
		kind, text := chatapi.ItemReply, r.Handoff
		if r.Outcome != chatapi.RunSucceeded {
			kind, text = chatapi.ItemFailure, r.Reason
		}
		if text != "" {
			if _, err = tx.ExecContext(ctx, `INSERT INTO conversation_items(conversation_id,kind,text,at,run_id) VALUES(?,?,?,?,?)`, conv, kind, text, now.UTC().UnixNano(), id); err != nil {
				return err
			}
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE conversations SET state=?,session_id=CASE WHEN ?<>'' THEN ? ELSE session_id END,updated_at=? WHERE id=?`, stateNow, r.SessionID, r.SessionID, now.UTC().UnixNano(), conv); err != nil {
		return err
	}
	return tx.Commit()
}

func nullableTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().UnixNano()
}

func (s *Store) ActiveRuns(ctx context.Context) ([]chatapi.ActiveRun, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,agent_id,COALESCE(accepted_at,first_tried_at) FROM conversation_runs WHERE state IN ('leased','accepted','started') ORDER BY first_tried_at,id`)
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
	var info chatapi.RunInfo
	var c chatapi.Conversation
	var output string
	var started, ended sql.NullInt64
	var created, updated int64
	err := s.db.QueryRowContext(ctx, `SELECT r.id,r.output,r.started_at,r.ended_at,c.id,c.agent_id,c.agent_name,c.owner,c.title,c.state,c.created_at,c.updated_at FROM conversation_runs r JOIN conversations c ON c.id=r.conversation_id WHERE r.id=?`, id).Scan(&info.ID, &output, &started, &ended, &c.ID, &c.AgentID, &c.AgentName, &c.Owner, &c.Title, &c.State, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return info, c, "", chatapi.ErrRunNotFound
	}
	if err != nil {
		return info, c, "", err
	}
	if started.Valid {
		t := unixTime(started.Int64)
		info.StartedAt = &t
	}
	if ended.Valid {
		t := unixTime(ended.Int64)
		info.EndedAt = &t
	}
	c.CreatedAt = unixTime(created)
	c.UpdatedAt = unixTime(updated)
	return info, c, output, nil
}

func (s *Store) Resend(ctx context.Context, id int64) (chatapi.Item, error) {
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return chatapi.Item{}, err
	}
	defer tx.Rollback()
	var conv int64
	var state chatapi.MessageState
	var runID sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT conversation_id,state,run_id FROM conversation_items WHERE id=? AND kind='message'`, id).Scan(&conv, &state, &runID)
	if errors.Is(err, sql.ErrNoRows) {
		return chatapi.Item{}, chatapi.ErrMessageNotFound
	}
	if err != nil {
		return chatapi.Item{}, err
	}
	if state != chatapi.MessageRejected && state != chatapi.MessageDone {
		return chatapi.Item{}, chatapi.ErrNotWaiting
	}
	if state == chatapi.MessageDone {
		if !runID.Valid {
			return chatapi.Item{}, chatapi.ErrNotWaiting
		}
		var newest, outcome string
		if err = tx.QueryRowContext(ctx, `SELECT id,outcome FROM conversation_runs WHERE conversation_id=? ORDER BY rowid DESC LIMIT 1`, conv).Scan(&newest, &outcome); err != nil || newest != runID.String || outcome != string(chatapi.RunFailed) {
			return chatapi.Item{}, chatapi.ErrNotWaiting
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE conversation_items SET state='waiting',detail='',run_id=NULL WHERE id=?`, id); err != nil {
		return chatapi.Item{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE conversations SET state='waiting',updated_at=? WHERE id=?`, s.now().UnixNano(), conv); err != nil {
		return chatapi.Item{}, err
	}
	if err = tx.Commit(); err != nil {
		return chatapi.Item{}, err
	}
	return s.item(ctx, id)
}
