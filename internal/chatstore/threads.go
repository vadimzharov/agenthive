package chatstore

import (
	"context"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

func (s *Store) Threads(ctx context.Context, f chatapi.ThreadFilter) (chatapi.ThreadPage, error) {
	if f.Owner == "" || f.Limit < 0 || f.Limit > 200 {
		return chatapi.ThreadPage{}, chatapi.ErrInvalid
	}
	limit := f.Limit
	if limit == 0 {
		limit = 50
	}
	page := chatapi.ThreadPage{Waiting: []chatapi.Thread{}, Recent: []chatapi.Thread{}}
	if f.Before == "" {
		q := `SELECT id,agent_id,agent_name,owner,text,created_at,status,delivery FROM questions WHERE owner=? AND kind='question' AND status='open' AND conversation_id IS NULL`
		args := []any{f.Owner}
		if f.AgentID != "" {
			q += ` AND agent_id=?`
			args = append(args, f.AgentID)
		}
		q += ` ORDER BY created_at,id`
		rows, err := s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return page, err
		}
		for rows.Next() {
			var t chatapi.Thread
			var at int64
			var status chatapi.Status
			var delivery chatapi.Delivery
			t.Kind = chatapi.ThreadQuestion
			t.State = chatapi.ThreadAsking
			if err = rows.Scan(&t.ID, &t.AgentID, &t.AgentName, &t.Owner, &t.Title, &at, &status, &delivery); err != nil {
				rows.Close()
				return page, err
			}
			t.UpdatedAt = unixTime(at)
			t.QuestionStatus = status
			page.Waiting = append(page.Waiting, t)
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return page, err
		}
		rows.Close()
	}
	var cursorAt int64
	var cursorID int64
	var cursorKind string
	if f.Before != "" {
		var err error
		cursorAt, cursorID, cursorKind, err = decodeThreadCursor(f.Before)
		if err != nil {
			return page, chatapi.ErrInvalid
		}
	}
	query := `SELECT kind,id,agent_id,agent_name,owner,title,state,question_status,updated_at FROM (
SELECT 'conversation' AS kind,c.id,c.agent_id,c.agent_name,c.owner,c.title,c.state,'' AS question_status,c.updated_at FROM conversations c WHERE c.owner=?
UNION ALL
SELECT q.kind AS kind,q.id,q.agent_id,q.agent_name,q.owner,q.text AS title,CASE WHEN q.delivery='failed' THEN 'failed' WHEN q.status='answered' AND q.delivery='pending' THEN 'waiting' ELSE 'done' END AS state,q.status AS question_status,q.created_at AS updated_at FROM questions q WHERE q.owner=? AND q.conversation_id IS NULL AND q.status!='open'
) t WHERE (?='' OR t.agent_id=?) AND (?=0 OR t.updated_at<? OR (t.updated_at=? AND (t.id<? OR (t.id=? AND t.kind<?)))) ORDER BY t.updated_at DESC,t.id DESC,t.kind DESC LIMIT ?`
	args := []any{f.Owner, f.Owner, f.AgentID, f.AgentID, cursorAt, cursorAt, cursorAt, cursorID, cursorID, cursorKind, limit + 1}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return page, err
	}
	for rows.Next() {
		var t chatapi.Thread
		var kind, status string
		var at int64
		if err = rows.Scan(&kind, &t.ID, &t.AgentID, &t.AgentName, &t.Owner, &t.Title, &status, &t.QuestionStatus, &at); err != nil {
			rows.Close()
			return page, err
		}
		t.Kind = chatapi.ThreadKind(kind)
		t.State = chatapi.ThreadState(status)
		t.UpdatedAt = unixTime(at)
		page.Recent = append(page.Recent, t)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return page, err
	}
	rows.Close()
	more := len(page.Recent) > limit
	if more {
		page.Recent = page.Recent[:limit]
	}
	if len(page.Recent) > 0 && more {
		last := page.Recent[len(page.Recent)-1]
		page.Next = encodeThreadCursor(last.UpdatedAt.UnixNano(), last.ID, string(last.Kind))
	}
	return page, nil
}

func encodeThreadCursor(at, id int64, kind string) string {
	raw := fmt.Sprintf("%d:%d:%s", at, id, kind)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}
func decodeThreadCursor(v string) (int64, int64, string, error) {
	b, err := base64.RawURLEncoding.DecodeString(v)
	if err != nil {
		return 0, 0, "", err
	}
	parts := strings.SplitN(string(b), ":", 3)
	if len(parts) != 3 {
		return 0, 0, "", fmt.Errorf("invalid cursor")
	}
	at, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, 0, "", err
	}
	id, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || id < 1 {
		return 0, 0, "", fmt.Errorf("invalid cursor")
	}
	if parts[2] != string(chatapi.ThreadQuestion) && parts[2] != string(chatapi.ThreadNote) && parts[2] != string(chatapi.ThreadConversation) {
		return 0, 0, "", fmt.Errorf("invalid cursor kind")
	}
	return at, id, parts[2], nil
}
