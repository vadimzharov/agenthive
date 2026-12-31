package chatstore

import (
	"context"
	"encoding/base64"
	"fmt"
	"math"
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
		// Its time is that of the oldest open question.
		waiting, err := queryThreads(ctx, s.db, `SELECT * FROM (
SELECT 'conversation' AS kind,c.id,c.agent_id,c.agent_name,c.owner,c.title,c.state,'',0,COALESCE((SELECT min(created_at) FROM questions q WHERE q.conversation_id=c.id AND q.status='open'),c.updated_at) AS since,c.team_id FROM conversations c WHERE c.owner=? AND c.state IN ('asking','paused')
UNION ALL
SELECT 'question',id,agent_id,agent_name,owner,substr(text,1,2000),'asking',status,COALESCE(json_extract(origin,'$.taskId'),'')<>'',created_at,'' FROM questions WHERE owner=? AND status='open' AND conversation_id IS NULL AND to_agent_id=''
) AS waiting_threads WHERE (?='' OR team_id=?) AND (?='' OR agent_id=? OR (kind='conversation' AND EXISTS(SELECT 1 FROM conversations c WHERE c.id=waiting_threads.id AND c.from_agent_id=?))) ORDER BY since,id`, f.Owner, f.Owner, f.TeamID, f.TeamID, f.AgentID, f.AgentID, f.AgentID)
		if err != nil {
			return page, err
		}
		page.Waiting = waiting
	}
	at, id, kind := int64(math.MaxInt64), int64(0), ""
	if f.Before != "" {
		var err error
		if at, id, kind, err = decodeThreadCursor(f.Before); err != nil {
			return page, chatapi.ErrInvalid
		}
	}
	// Each half stops after a page, so that only the indexes are read.
	recent, err := queryThreads(ctx, s.db, `SELECT * FROM (
SELECT 'conversation' AS kind,id,agent_id,agent_name,owner,title,state,'',0,updated_at,team_id FROM conversations
WHERE owner=?1 AND state NOT IN ('asking','paused') AND (?2='' OR agent_id=?2 OR from_agent_id=?2) AND (?7='' OR team_id=?7) AND (updated_at<?3 OR (updated_at=?3 AND (id<?4 OR (id=?4 AND 'conversation'<?5)))) ORDER BY updated_at DESC,id DESC LIMIT ?6)
UNION ALL SELECT * FROM (
SELECT kind,id,agent_id,agent_name,owner,substr(text,1,2000),CASE WHEN delivery='failed' THEN 'failed' WHEN status='answered' AND delivery='pending' THEN 'waiting' ELSE 'done' END,status,COALESCE(json_extract(origin,'$.taskId'),'')<>'',updated_at,'' FROM questions
WHERE owner=?1 AND conversation_id IS NULL AND to_agent_id='' AND status<>'open' AND (?2='' OR agent_id=?2) AND ?7='' AND (updated_at<?3 OR (updated_at=?3 AND (id<?4 OR (id=?4 AND kind<?5)))) ORDER BY updated_at DESC,id DESC LIMIT ?6)
ORDER BY updated_at DESC,id DESC,kind DESC LIMIT ?6`, f.Owner, f.AgentID, at, id, kind, limit+1, f.TeamID)
	if err != nil {
		return page, err
	}
	page.Recent = recent
	if len(recent) > limit {
		page.Recent = recent[:limit]
		last := page.Recent[limit-1]
		page.Next = encodeThreadCursor(last.UpdatedAt.UnixNano(), last.ID, string(last.Kind))
	}
	for i := range page.Waiting {
		if page.Waiting[i].Kind == chatapi.ThreadConversation {
			if err = loadBetween(ctx, s.db, page.Waiting[i].ID, &page.Waiting[i].Between); err != nil {
				return chatapi.ThreadPage{}, err
			}
		}
	}
	for i := range page.Recent {
		if page.Recent[i].Kind == chatapi.ThreadConversation {
			if err = loadBetween(ctx, s.db, page.Recent[i].ID, &page.Recent[i].Between); err != nil {
				return chatapi.ThreadPage{}, err
			}
		}
	}
	return page, nil
}

func queryThreads(ctx context.Context, q querier, query string, args ...any) ([]chatapi.Thread, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []chatapi.Thread{}
	for rows.Next() {
		var t chatapi.Thread
		var at int64
		var teamID string
		if err = rows.Scan(&t.Kind, &t.ID, &t.AgentID, &t.AgentName, &t.Owner, &t.Title, &t.State, &t.QuestionStatus, &t.FromTask, &at, &teamID); err != nil {
			return nil, err
		}
		t.Title = firstLine(t.Title)
		t.UpdatedAt = unixTime(at)
		out = append(out, t)
	}
	return out, rows.Err()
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
