// Package chatstore implements the chat service contract on durable SQLite.
package chatstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/vadimzharov/agenthive/internal/chatapi"
	_ "modernc.org/sqlite"
)

const schemaVersion = 6

// Store serializes writes and uses an injected clock for expiry behavior.
type Store struct {
	db     *sql.DB
	clock  func() time.Time
	write  sync.Mutex
	wakeMu sync.Mutex
	wake   map[int64]chan struct{}
}

// Open opens or creates a database. A nil clock uses time.Now.
func Open(path string, clock func() time.Time) (*Store, error) {
	if clock == nil {
		clock = time.Now
	}
	dsn := path
	if path != ":memory:" {
		u := url.URL{Scheme: "file", Path: path}
		u.RawQuery = "_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=temp_store(2)"
		dsn = u.String()
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, clock: clock, wake: make(map[int64]chan struct{})}

	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		db.Close()
		return nil, err
	}
	if version > schemaVersion {
		db.Close()
		return nil, fmt.Errorf("chat database schema version %d is newer than supported version %d", version, schemaVersion)
	}
	if version == 0 {
		tx, txErr := db.Begin()
		if txErr != nil {
			db.Close()
			return nil, txErr
		}
		statements := append([]string{
			`CREATE TABLE questions (id INTEGER PRIMARY KEY AUTOINCREMENT, kind TEXT NOT NULL, agent_id TEXT NOT NULL, agent_name TEXT NOT NULL, owner TEXT NOT NULL, origin TEXT NOT NULL, text TEXT NOT NULL, created_at INTEGER NOT NULL, status TEXT NOT NULL, answer TEXT, delivery TEXT NOT NULL, detail TEXT NOT NULL DEFAULT '', waiting_until INTEGER, parked INTEGER NOT NULL DEFAULT 0, lease_until INTEGER, due_at INTEGER)`,
			`CREATE TABLE agents (id TEXT PRIMARY KEY, name TEXT NOT NULL, owner TEXT NOT NULL)`,
			`CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
			`INSERT INTO settings(key,value) VALUES('historyDays','90')`,
			`CREATE INDEX questions_owner_status_id ON questions(owner,status,id DESC)`,
			`CREATE INDEX questions_agent_created ON questions(agent_id,created_at)`,
		}, channelTables()...)
		statements = append(statements, conversationTables()...)
		statements = append(statements, `PRAGMA user_version=5`)
		for _, q := range statements {
			if _, err := tx.Exec(q); err != nil {
				_ = tx.Rollback()
				db.Close()
				return nil, err
			}
		}
		if err := tx.Commit(); err != nil {
			db.Close()
			return nil, err
		}
		if err := migrateTeams(db); err != nil {
			db.Close()
			return nil, err
		}
	} else {
		if version == 1 {
			mtx, e := db.Begin()
			if e != nil {
				db.Close()
				return nil, e
			}
			if _, e = mtx.Exec("ALTER TABLE questions ADD COLUMN due_at TEXT"); e == nil {
				_, e = mtx.Exec("PRAGMA user_version=2")
			}
			if e == nil {
				e = mtx.Commit()
			} else {
				_ = mtx.Rollback()
			}
			if e != nil {
				db.Close()
				return nil, e
			}
			version = 2
		}
		if version == 2 {
			if err := migrateIntegerTimes(db); err != nil {
				db.Close()
				return nil, err
			}
			version = 3
		}
		if version == 3 {
			if err := migrateChannels(db); err != nil {
				db.Close()
				return nil, err
			}
			version = 4
		}
		if version == 4 {
			if err := migrateConversations(db); err != nil {
				db.Close()
				return nil, err
			}
			version = 5
		}
		if version == 5 {
			if err := migrateTeams(db); err != nil {
				db.Close()
				return nil, err
			}
		}
	}
	return s, nil
}

func migrateChannels(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	statements := append(channelTables(), `PRAGMA user_version=4`)
	for _, q := range statements {
		if _, err = tx.Exec(q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func channelTables() []string {
	return append(channelCoreTables(),
		`CREATE TABLE channel_outbox (id INTEGER PRIMARY KEY AUTOINCREMENT, channel TEXT NOT NULL, owner TEXT NOT NULL, external_user_id TEXT NOT NULL DEFAULT '', question_id INTEGER REFERENCES questions(id) ON DELETE CASCADE, kind TEXT NOT NULL, payload TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 0, next_try INTEGER NOT NULL, created_at INTEGER NOT NULL DEFAULT 0, UNIQUE(channel,question_id,kind,owner))`,
		`CREATE TABLE channel_state (channel TEXT PRIMARY KEY, update_offset INTEGER NOT NULL DEFAULT 0, bot_id TEXT NOT NULL DEFAULT '', bot_username TEXT NOT NULL DEFAULT '', state TEXT NOT NULL DEFAULT 'off', error TEXT NOT NULL DEFAULT '', token_fingerprint TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE pending_answers (channel TEXT NOT NULL, external_user_id TEXT NOT NULL, text TEXT NOT NULL, expires_at INTEGER NOT NULL, PRIMARY KEY(channel,external_user_id))`,
	)
}

func channelCoreTables() []string {
	return []string{
		`CREATE TABLE channel_links (channel TEXT NOT NULL, external_user_id TEXT NOT NULL, owner TEXT NOT NULL, display_name TEXT NOT NULL, linked_at INTEGER NOT NULL, blocked INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(channel,external_user_id), UNIQUE(channel,owner))`,
		`CREATE TABLE link_codes (channel TEXT NOT NULL, code_hash TEXT NOT NULL, owner TEXT NOT NULL, expires_at INTEGER NOT NULL, used INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(channel,code_hash))`,
		`CREATE TABLE channel_messages (channel TEXT NOT NULL, question_id INTEGER NOT NULL REFERENCES questions(id) ON DELETE CASCADE, external_user_id TEXT NOT NULL, message_id TEXT NOT NULL, PRIMARY KEY(channel,question_id,external_user_id))`,
	}
}

func migrateIntegerTimes(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`ALTER TABLE questions RENAME TO questions_v2`); err != nil {
		return err
	}
	if _, err = tx.Exec(`CREATE TABLE questions (id INTEGER PRIMARY KEY AUTOINCREMENT,kind TEXT NOT NULL,agent_id TEXT NOT NULL,agent_name TEXT NOT NULL,owner TEXT NOT NULL,origin TEXT NOT NULL,text TEXT NOT NULL,created_at INTEGER NOT NULL,status TEXT NOT NULL,answer TEXT,delivery TEXT NOT NULL,detail TEXT NOT NULL DEFAULT '',waiting_until INTEGER,parked INTEGER NOT NULL DEFAULT 0,lease_until INTEGER,due_at INTEGER)`); err != nil {
		return err
	}
	rows, err := tx.Query(`SELECT id,kind,agent_id,agent_name,owner,origin,text,created_at,status,answer,delivery,detail,waiting_until,parked,lease_until,due_at FROM questions_v2`)
	if err != nil {
		return err
	}
	type legacy struct {
		id                                                                        int64
		kind, agent, name, owner, origin, text, created, status, delivery, detail string
		answer, waiting, lease, due                                               sql.NullString
		parked                                                                    int
	}
	var all []legacy
	for rows.Next() {
		var x legacy
		if err = rows.Scan(&x.id, &x.kind, &x.agent, &x.name, &x.owner, &x.origin, &x.text, &x.created, &x.status, &x.answer, &x.delivery, &x.detail, &x.waiting, &x.parked, &x.lease, &x.due); err != nil {
			rows.Close()
			return err
		}
		all = append(all, x)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	timestamp := func(v sql.NullString) any {
		if !v.Valid {
			return nil
		}
		t, e := time.Parse(time.RFC3339Nano, v.String)
		if e != nil {
			return nil
		}
		return t.UnixNano()
	}
	for _, x := range all {
		created, e := time.Parse(time.RFC3339Nano, x.created)
		if e != nil {
			return fmt.Errorf("migrate timestamp for question %d: %w", x.id, e)
		}
		var answer any
		if x.answer.Valid {
			answer = x.answer.String
		}
		_, err = tx.Exec(`INSERT INTO questions(id,kind,agent_id,agent_name,owner,origin,text,created_at,status,answer,delivery,detail,waiting_until,parked,lease_until,due_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, x.id, x.kind, x.agent, x.name, x.owner, x.origin, x.text, created.UnixNano(), x.status, answer, x.delivery, x.detail, timestamp(x.waiting), x.parked, timestamp(x.lease), timestamp(x.due))
		if err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`DROP TABLE questions_v2; CREATE INDEX questions_owner_status_id ON questions(owner,status,id DESC); CREATE INDEX questions_agent_created ON questions(agent_id,created_at); PRAGMA user_version=3`); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Shutdown() error { return s.db.Close() }
func (s *Store) now() time.Time  { return s.clock().UTC() }
func (s *Store) signal(id int64) {
	s.wakeMu.Lock()
	if ch := s.wake[id]; ch != nil {
		close(ch)
		delete(s.wake, id)
	}
	s.wakeMu.Unlock()
}
func (s *Store) waiter(id int64) <-chan struct{} {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	ch := s.wake[id]
	if ch == nil {
		ch = make(chan struct{})
		s.wake[id] = ch
	}
	return ch
}

func (s *Store) Ask(ctx context.Context, q chatapi.NewQuestion) (chatapi.Question, error) {
	if q.Text == "" || len(q.Text) > chatapi.MaxTextBytes || q.AgentID == "" || q.Owner == "" || (q.Kind != chatapi.KindQuestion && q.Kind != chatapi.KindNote) {
		return chatapi.Question{}, chatapi.ErrInvalid
	}
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return chatapi.Question{}, err
	}
	defer tx.Rollback()
	// Only a run of this agent makes it a question of a conversation.
	q.Origin.ConversationID = 0
	if q.Origin.TaskID != "" {
		err = tx.QueryRowContext(ctx, `SELECT conversation_id FROM conversation_runs WHERE id=? AND agent_id=? AND state<>'ended'`, q.Origin.TaskID, q.AgentID).Scan(&q.Origin.ConversationID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return chatapi.Question{}, err
		}
	}
	if q.Kind == chatapi.KindQuestion {
		var id int64
		err = tx.QueryRowContext(ctx, "SELECT id FROM questions WHERE kind=? AND agent_id=? AND origin=? AND text=? AND status=? LIMIT 1", q.Kind, q.AgentID, mustJSON(q.Origin), q.Text, chatapi.StatusOpen).Scan(&id)
		if err == nil {
			return get(ctx, tx, id, s.now)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return chatapi.Question{}, err
		}
	}
	var n int
	if q.Kind == chatapi.KindQuestion {
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM questions WHERE kind='question' AND agent_id=? AND to_agent_id='' AND status='open'", q.AgentID).Scan(&n); err != nil {
			return chatapi.Question{}, err
		}
		if n >= chatapi.MaxOpenQuestions {
			return chatapi.Question{}, chatapi.ErrTooManyOpen
		}
	}
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM questions WHERE agent_id=? AND created_at>=?", q.AgentID, s.now().Add(-time.Hour).UnixNano()).Scan(&n); err != nil {
		return chatapi.Question{}, err
	}
	if n >= chatapi.MaxQuestionsPerHour {
		return chatapi.Question{}, chatapi.ErrTooManyPerHour
	}
	now := s.now()
	st, del := chatapi.StatusNote, chatapi.DeliveryNone
	if q.Kind == chatapi.KindQuestion {
		st = chatapi.StatusOpen
	}
	res, err := tx.ExecContext(ctx, "INSERT INTO questions(kind,agent_id,agent_name,owner,origin,text,created_at,updated_at,status,delivery,conversation_id,run_id) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)", q.Kind, q.AgentID, q.AgentName, q.Owner, mustJSON(q.Origin), q.Text, now.UnixNano(), now.UnixNano(), st, del, nullableID(q.Origin.ConversationID), q.Origin.TaskID)
	if err != nil {
		return chatapi.Question{}, err
	}
	id, _ := res.LastInsertId()
	if q.Origin.ConversationID != 0 {
		itemKind := chatapi.ItemQuestion
		if q.Kind == chatapi.KindNote {
			itemKind = chatapi.ItemNote
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO conversation_items(conversation_id,kind,at,question_id,run_id) VALUES(?,?,?,?,?)`, q.Origin.ConversationID, itemKind, now.UnixNano(), id, q.Origin.TaskID); err != nil {
			return chatapi.Question{}, err
		}
		if err = touchConversation(ctx, tx, q.Origin.ConversationID, now); err != nil {
			return chatapi.Question{}, err
		}
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO agents(id,name,owner) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,owner=excluded.owner", q.AgentID, q.AgentName, q.Owner); err != nil {
		return chatapi.Question{}, err
	}
	payload := mustJSON(struct {
		ID        int64        `json:"id"`
		Kind      chatapi.Kind `json:"kind"`
		AgentName string       `json:"agentName"`
		Text      string       `json:"text"`
	}{id, q.Kind, q.AgentName, q.Text})
	channelKind := "question"
	if q.Kind == chatapi.KindNote {
		channelKind = "note"
	}
	if err = queueOwnerChannelMessage(ctx, tx, q.Owner, id, channelKind, payload, now); err != nil {
		return chatapi.Question{}, err
	}
	if telegramUTF16Units(q.Text) > 4096 {
		fileKind := "question_file"
		if q.Kind == chatapi.KindNote {
			fileKind = "note_file"
		}
		if err = queueOwnerChannelMessage(ctx, tx, q.Owner, id, fileKind, q.Text, now); err != nil {
			return chatapi.Question{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return chatapi.Question{}, err
	}
	return s.Get(ctx, id)
}
func telegramUTF16Units(v string) int { return len(utf16.Encode([]rune(v))) }
func mustJSON(v any) string           { b, _ := json.Marshal(v); return string(b) }
func get(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id int64, now func() time.Time) (chatapi.Question, error) {
	return scanQuestion(q.QueryRowContext(ctx, "SELECT id,kind,agent_id,agent_name,owner,origin,text,created_at,status,coalesce(answer,''),delivery,detail,parked,waiting_until,coalesce(to_agent_id,''),coalesce(to_agent_name,''),coalesce(to_role,''),CASE WHEN to_agent_id<>'' THEN COALESCE((SELECT conversation_id FROM conversation_items WHERE id=questions.to_item_id),0) ELSE 0 END FROM questions WHERE id=?", id), now)
}

type rowScanner interface{ Scan(...any) error }

func scanQuestion(row rowScanner, now func() time.Time) (chatapi.Question, error) {
	var x chatapi.Question
	var origin, answer string
	var created int64
	var waiting sql.NullInt64
	var parked int
	var toID, toName, toRole string
	err := row.Scan(&x.ID, &x.Kind, &x.AgentID, &x.AgentName, &x.Owner, &origin, &x.Text, &created, &x.Status, &answer, &x.Delivery, &x.Detail, &parked, &waiting, &toID, &toName, &toRole, &x.BetweenID)
	if errors.Is(err, sql.ErrNoRows) {
		return x, chatapi.ErrNotFound
	}
	if err != nil {
		return x, err
	}
	_ = json.Unmarshal([]byte(origin), &x.Origin)
	x.CreatedAt = time.Unix(0, created).UTC()
	x.Parked = parked != 0
	if toID != "" {
		x.To = &chatapi.Peer{AgentID: toID, AgentName: toName, Role: toRole}
	}
	if waiting.Valid {
		until := time.Unix(0, waiting.Int64).UTC()
		x.Waiting = until.After(now())
	}
	if answer != "" {
		var a chatapi.Answer
		if json.Unmarshal([]byte(answer), &a) == nil {
			x.Answer = &a
		}
	}
	return x, nil
}
func (s *Store) Get(ctx context.Context, id int64) (chatapi.Question, error) {
	return get(ctx, s.db, id, s.now)
}
func (s *Store) List(ctx context.Context, f chatapi.Filter) (chatapi.Page, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > 200 {
		f.Limit = 200
	}
	query := "SELECT id,kind,agent_id,agent_name,owner,origin,text,created_at,status,coalesce(answer,''),delivery,detail,parked,waiting_until,coalesce(to_agent_id,''),coalesce(to_agent_name,''),coalesce(to_role,''),CASE WHEN to_agent_id<>'' THEN COALESCE((SELECT conversation_id FROM conversation_items WHERE id=questions.to_item_id),0) ELSE 0 END FROM questions WHERE 1=1"
	args := []any{}
	if f.Owner != "" {
		query += " AND owner=?"
		args = append(args, f.Owner)
	}
	if f.AgentID != "" {
		query += " AND agent_id=?"
		args = append(args, f.AgentID)
	}
	if f.Status != "" {
		query += " AND status=?"
		args = append(args, f.Status)
		if f.Status == chatapi.StatusOpen {
			query += " AND to_agent_id=''"
		}
	}
	if f.Before > 0 {
		query += " AND id<?"
		args = append(args, f.Before)
	}
	query += " ORDER BY id DESC LIMIT ?"
	args = append(args, f.Limit+1)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return chatapi.Page{}, err
	}
	defer rows.Close()
	questions := []chatapi.Question{}
	for rows.Next() {
		q, e := scanQuestion(rows, s.now)
		if e != nil {
			return chatapi.Page{}, e
		}
		questions = append(questions, q)
	}
	if err = rows.Err(); err != nil {
		return chatapi.Page{}, err
	}
	p := chatapi.Page{More: len(questions) > f.Limit}
	if p.More {
		questions = questions[:f.Limit]
	}
	p.Questions = questions
	return p, nil
}
func (s *Store) CountOpen(ctx context.Context, owner string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM questions WHERE owner=? AND status='open' AND conversation_id IS NULL AND to_agent_id='')+(SELECT count(*) FROM conversations WHERE owner=? AND state IN ('asking','paused'))`, owner, owner).Scan(&n)
	return n, err
}

func (s *Store) Take(ctx context.Context, id int64, t chatapi.Take) (chatapi.Question, error) {
	if t.WaitSeconds < 0 {
		return chatapi.Question{}, chatapi.ErrInvalid
	}
	wait := time.Duration(t.WaitSeconds) * time.Second
	if wait > chatapi.MaxWait {
		wait = chatapi.MaxWait
	}
	deadline := s.now().Add(wait)
	for {
		s.write.Lock()
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			s.write.Unlock()
			return chatapi.Question{}, err
		}
		x, err := get(ctx, tx, id, s.now)
		if err != nil {
			tx.Rollback()
			s.write.Unlock()
			return x, err
		}
		if x.Kind != chatapi.KindQuestion || x.AgentID != t.AgentID {
			tx.Rollback()
			s.write.Unlock()
			return x, chatapi.ErrNotFound
		}
		if x.Status == chatapi.StatusAnswered {
			_, err = tx.ExecContext(ctx, "UPDATE questions SET delivery='delivered',waiting_until=NULL WHERE id=?", id)
			if err == nil {
				err = refreshConversation(ctx, tx, x.Origin.ConversationID)
			}
			if err == nil {
				err = tx.Commit()
			} else {
				tx.Rollback()
			}
			s.write.Unlock()
			if err != nil {
				return x, err
			}
			return s.Get(ctx, id)
		}
		if x.Status != chatapi.StatusOpen {
			tx.Rollback()
			s.write.Unlock()
			return x, chatapi.ErrClosed
		}
		if !s.now().Before(deadline) {
			parked := t.Park
			_, err = tx.ExecContext(ctx, "UPDATE questions SET parked=?,waiting_until=CASE WHEN ? THEN NULL ELSE waiting_until END WHERE id=?", boolInt(parked), boolInt(parked), id)
			if err == nil {
				err = tx.Commit()
			} else {
				tx.Rollback()
			}
			s.write.Unlock()
			if err != nil {
				return x, err
			}
			return s.Get(ctx, id)
		}
		until := s.now().Add(chatapi.WaiterGrace)
		_, err = tx.ExecContext(ctx, "UPDATE questions SET waiting_until=? WHERE id=?", until.UnixNano(), id)
		if err == nil {
			err = tx.Commit()
		} else {
			tx.Rollback()
		}
		s.write.Unlock()
		if err != nil {
			return x, err
		}
		ch := s.waiter(id)
		timer := time.NewTimer(min(time.Second, deadline.Sub(s.now())))
		select {
		case <-ctx.Done():
			timer.Stop()
			return chatapi.Question{}, ctx.Err()
		case <-ch:
			timer.Stop()
		case <-timer.C:
		}
	}
}
func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

type alreadyAnswered struct{ q chatapi.Question }

func (e *alreadyAnswered) Error() string              { return chatapi.ErrAlreadyAnswered.Error() }
func (e *alreadyAnswered) Unwrap() error              { return chatapi.ErrAlreadyAnswered }
func (e *alreadyAnswered) Question() chatapi.Question { return e.q }

func answerQuestionTx(ctx context.Context, tx *sql.Tx, id int64, a chatapi.Answer, now time.Time) (chatapi.Question, error) {
	q, err := get(ctx, tx, id, func() time.Time { return now })
	if err != nil {
		return q, err
	}
	if a.Text == "" || len(a.Text) > chatapi.MaxTextBytes || a.By == "" || a.Channel == "" {
		return q, chatapi.ErrInvalid
	}
	if q.Status == chatapi.StatusAnswered {
		return q, &alreadyAnswered{q: q}
	}
	if q.Status != chatapi.StatusOpen {
		return q, chatapi.ErrClosed
	}
	if q.To != nil {
		return q, chatapi.ErrNotWaiting
	}
	a.At = now.UTC()
	b, _ := json.Marshal(a)
	if _, err = tx.ExecContext(ctx, "UPDATE questions SET status='answered',answer=?,delivery='pending',parked=0,updated_at=? WHERE id=?", string(b), now.UnixNano(), id); err != nil {
		return q, err
	}
	if err = queueOwnerChannelMessage(ctx, tx, q.Owner, id, "question_state", string(chatapi.StatusAnswered), now); err != nil {
		return q, err
	}
	return q, touchConversation(ctx, tx, q.Origin.ConversationID, now)
}

func (s *Store) AnswerQuestion(ctx context.Context, id int64, a chatapi.Answer) (chatapi.Question, error) {
	if a.Text == "" || len(a.Text) > chatapi.MaxTextBytes || a.By == "" || a.Channel == "" {
		return chatapi.Question{}, chatapi.ErrInvalid
	}
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return chatapi.Question{}, err
	}
	defer tx.Rollback()
	q, err := answerQuestionTx(ctx, tx, id, a, s.now())
	if err != nil {
		return q, err
	}
	if err = tx.Commit(); err != nil {
		return q, err
	}
	s.signal(id)
	return s.Get(ctx, id)
}
func (s *Store) Close(ctx context.Context, id int64) (chatapi.Question, error) {
	s.write.Lock()
	defer s.write.Unlock()
	q, err := s.Get(ctx, id)
	if err != nil {
		return q, err
	}
	if q.Status != chatapi.StatusOpen {
		return q, chatapi.ErrClosed
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return q, err
	}
	defer tx.Rollback()
	if q.To != nil {
		if err = failedPeerAnswer(ctx, tx, id, "Your owner dismissed the question.", s.now()); err != nil {
			return q, err
		}
		if err = touchConversation(ctx, tx, q.BetweenID, s.now()); err != nil {
			return q, err
		}
		if err = tx.Commit(); err != nil {
			return q, err
		}
		s.signal(id)
		return s.Get(ctx, id)
	}
	if _, err = tx.ExecContext(ctx, "UPDATE questions SET status='closed',updated_at=? WHERE id=?", s.now().UnixNano(), id); err != nil {
		return q, err
	}
	if err = queueOwnerChannelMessage(ctx, tx, q.Owner, id, "question_state", string(chatapi.StatusClosed), s.now()); err != nil {
		return q, err
	}
	if err = touchConversation(ctx, tx, q.Origin.ConversationID, s.now()); err != nil {
		return q, err
	}
	if err = tx.Commit(); err != nil {
		return q, err
	}
	s.signal(id)
	return s.Get(ctx, id)
}
func (s *Store) Redeliver(ctx context.Context, id int64) (chatapi.Question, error) {
	err := s.update(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE questions SET delivery='pending',detail='',lease_until=NULL WHERE id=? AND status='answered' AND delivery='failed'", id); err != nil {
			return err
		}
		q, err := get(ctx, tx, id, s.now)
		if err != nil {
			return err
		}
		return refreshConversation(ctx, tx, q.Origin.ConversationID)
	})
	if err != nil {
		return chatapi.Question{}, err
	}
	return s.Get(ctx, id)
}

// Deliveries hands out answers for terminals and tasks. An answer in a
// conversation starts a run instead, see Runs.
func (s *Store) Deliveries(ctx context.Context, wait time.Duration) ([]chatapi.Question, error) {
	if wait > chatapi.MaxWait {
		wait = chatapi.MaxWait
	}
	until := s.now().Add(wait)
	for {
		s.write.Lock()
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			s.write.Unlock()
			return nil, err
		}
		now := s.now().UnixNano()
		rows, err := tx.QueryContext(ctx, "SELECT id FROM questions WHERE status='answered' AND delivery='pending' AND conversation_id IS NULL AND (waiting_until IS NULL OR waiting_until<?) AND (lease_until IS NULL OR lease_until<?) AND (due_at IS NULL OR due_at<=?) ORDER BY id", now, now, now)
		ids := []int64{}
		if err == nil {
			for rows.Next() {
				var id int64
				if err = rows.Scan(&id); err != nil {
					break
				}
				ids = append(ids, id)
			}
			if e := rows.Err(); err == nil {
				err = e
			}
			rows.Close()
		}
		out := []chatapi.Question{}
		if err == nil {
			lease := s.now().Add(time.Minute).UnixNano()
			for _, id := range ids {
				if _, err = tx.ExecContext(ctx, "UPDATE questions SET lease_until=? WHERE id=?", lease, id); err != nil {
					break
				}
				q, e := get(ctx, tx, id, s.now)
				if e != nil {
					err = e
					break
				}
				out = append(out, q)
			}
		}
		if err == nil {
			err = tx.Commit()
		} else {
			_ = tx.Rollback()
		}
		s.write.Unlock()
		if err != nil {
			return nil, err
		}
		if len(out) > 0 {
			return out, nil
		}
		if !s.now().Before(until) {
			return nil, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(min(time.Second, until.Sub(s.now()))):
		}
	}
}
func (s *Store) Delivered(ctx context.Context, id int64, r chatapi.DeliveryResult) error {
	if r.State != chatapi.DeliveryDelivered && r.State != chatapi.DeliveryFailed && r.State != chatapi.DeliveryPending {
		return chatapi.ErrInvalid
	}
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q, err := get(ctx, tx, id, s.now)
	if err != nil {
		return err
	}
	if q.Status != chatapi.StatusAnswered {
		return chatapi.ErrInvalid
	}
	if q.Delivery == chatapi.DeliveryDelivered {
		return nil
	}
	var due any
	if r.State == chatapi.DeliveryPending && r.RetryAfterSeconds > 0 {
		due = s.now().Add(time.Duration(r.RetryAfterSeconds) * time.Second).UnixNano()
	}
	_, err = tx.ExecContext(ctx, "UPDATE questions SET delivery=?,detail=?,lease_until=NULL,due_at=? WHERE id=?", r.State, r.Detail, due, id)
	if err != nil {
		return err
	}
	if r.State == chatapi.DeliveryFailed {
		if err = queueOwnerChannelMessage(ctx, tx, q.Owner, id, "delivery_failure", fmt.Sprintf("Answer to question %d could not be delivered: %s", id, r.Detail), s.now()); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (s *Store) UpdateAgent(ctx context.Context, id, name, owner string) error {
	if id == "" || owner == "" {
		return chatapi.ErrInvalid
	}
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "INSERT INTO agents(id,name,owner) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,owner=excluded.owner", id, name, owner); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE questions SET agent_name=?,owner=? WHERE agent_id=? AND to_agent_id=''", name, owner, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE questions SET to_agent_name=? WHERE to_agent_id=?`, name, id); err != nil {
		return err
	}
	if err = moveConversations(ctx, tx, id, name, owner, s.now()); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE chat_directory SET name=?,owner=? WHERE agent_id=?`, name, owner, id); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) DeleteAgent(ctx context.Context, id string) error {
	s.write.Lock()
	defer s.write.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := s.now()
	peerIDs, err := queryIDs(ctx, tx, `SELECT id FROM conversations WHERE from_agent_id<>'' AND (from_agent_id=? OR agent_id=?) AND closed_at IS NULL`, id, id)
	if err != nil {
		return err
	}
	for _, conversationID := range peerIDs {
		if err = closePeerConversation(ctx, tx, conversationID, "An agent in this conversation was deleted.", now); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE questions SET delivery='failed',detail='The asking agent was deleted.',lease_until=NULL WHERE agent_id=? AND to_agent_id<>'' AND delivery='pending'`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM questions WHERE agent_id=? AND to_agent_id=''`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM conversations WHERE agent_id=? AND from_agent_id=''`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM agents WHERE id=?", id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM conversations WHERE from_agent_id<>'' AND NOT EXISTS(SELECT 1 FROM agents a WHERE a.id=conversations.from_agent_id) AND NOT EXISTS(SELECT 1 FROM agents a WHERE a.id=conversations.agent_id)`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM agent_pairs WHERE NOT EXISTS(SELECT 1 FROM agents a WHERE a.id=agent_pairs.agent_a_id) AND NOT EXISTS(SELECT 1 FROM agents a WHERE a.id=agent_pairs.agent_b_id)`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM chat_directory WHERE agent_id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetSettings(ctx context.Context) (chatapi.Settings, error) {
	var v int
	err := s.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key='historyDays'").Scan(&v)
	return chatapi.Settings{HistoryDays: v}, err
}
func (s *Store) PutSettings(ctx context.Context, v chatapi.Settings) error {
	if v.HistoryDays < 1 || v.HistoryDays > 3650 {
		return chatapi.ErrInvalid
	}
	_, err := s.db.ExecContext(ctx, "UPDATE settings SET value=? WHERE key='historyDays'", v.HistoryDays)
	return err
}

// Agents lists the known agent identities.
func (s *Store) Agents(ctx context.Context) ([]chatapi.Agent, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,name,owner FROM agents ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []chatapi.Agent{}
	for rows.Next() {
		var a chatapi.Agent
		if err = rows.Scan(&a.ID, &a.Name, &a.Owner); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

type exportLine struct {
	Version              int                           `json:"version"`
	Type                 string                        `json:"type"`
	Question             *chatapi.Question             `json:"question,omitempty"`
	Agent                *chatapi.Agent                `json:"agent,omitempty"`
	Settings             *chatapi.Settings             `json:"settings,omitempty"`
	ConversationSettings *chatapi.ConversationSettings `json:"conversationSettings,omitempty"`
	Conversation         *exportConversation           `json:"conversation,omitempty"`
	Item                 *chatapi.Item                 `json:"item,omitempty"`
	QuestionID           int64                         `json:"questionId,omitempty"`
	ToItemID             int64                         `json:"toItemId,omitempty"`
	ToAgentID            string                        `json:"toAgentId,omitempty"`
	Pair                 *exportAgentPair              `json:"pair,omitempty"`
	Link                 *ChannelLink                  `json:"link,omitempty"`
}

type exportAgentPair struct {
	AgentAID      string `json:"agentAId"`
	AgentBID      string `json:"agentBId"`
	Owner         string `json:"owner"`
	Messages      int    `json:"messages"`
	Paused        bool   `json:"paused"`
	PausedByOwner bool   `json:"pausedByOwner"`
}

type exportConversation struct {
	chatapi.Conversation
	SessionID     string `json:"sessionId,omitempty"`
	FromSessionID string `json:"fromSessionId,omitempty"`
	OriginKey     string `json:"originKey,omitempty"`
}

func (s *Store) Export(ctx context.Context, w io.Writer) error {
	if _, err := fmt.Fprintln(w, `{"version":3,"type":"header"}`); err != nil {
		return err
	}
	convRows, err := s.db.QueryContext(ctx, `SELECT c.id,c.agent_id,c.agent_name,c.owner,c.title,c.state,c.session_id,c.created_at,c.updated_at,c.from_agent_id,c.from_agent_name,c.from_role,c.agent_role,c.team_id,c.team_name,c.from_conversation_id,c.from_session_id,c.origin_key,c.closed_at,c.closed_reason,COALESCE(p.messages,0),COALESCE(p.paused,0),COALESCE(p.paused_by_owner,0),(SELECT value FROM settings WHERE key='messagesBetweenAgents') FROM conversations c LEFT JOIN agent_pairs p ON p.agent_a_id=min(c.from_agent_id,c.agent_id) AND p.agent_b_id=max(c.from_agent_id,c.agent_id) AND p.owner=c.owner ORDER BY c.id`)
	if err != nil {
		return err
	}
	var conversations []exportConversation
	for convRows.Next() {
		var c exportConversation
		var created, updated int64
		var fromID, fromName, fromRole, toRole, teamID, teamName, fromSession, originKey, closedReason string
		var fromConversation, closedAt sql.NullInt64
		var messages, paused, byOwner, limit int
		if err = convRows.Scan(&c.ID, &c.AgentID, &c.AgentName, &c.Owner, &c.Title, &c.State, &c.SessionID, &created, &updated, &fromID, &fromName, &fromRole, &toRole, &teamID, &teamName, &fromConversation, &fromSession, &originKey, &closedAt, &closedReason, &messages, &paused, &byOwner, &limit); err != nil {
			convRows.Close()
			return err
		}
		c.CreatedAt = unixTime(created)
		c.UpdatedAt = unixTime(updated)
		if fromID != "" {
			c.Between = &chatapi.Between{TeamID: teamID, TeamName: teamName, From: chatapi.Peer{AgentID: fromID, AgentName: fromName, Role: fromRole}, To: chatapi.Peer{AgentID: c.AgentID, AgentName: c.AgentName, Role: toRole}, FromConversationID: fromConversation.Int64, Messages: messages, Limit: limit, Paused: paused != 0, PausedByOwner: byOwner != 0, ClosedAt: timePointer(closedAt), ClosedReason: closedReason}
			c.FromSessionID, c.OriginKey = fromSession, originKey
		}
		conversations = append(conversations, c)
	}
	if err = convRows.Err(); err != nil {
		convRows.Close()
		return err
	}
	convRows.Close()
	enc := json.NewEncoder(w)
	for i := range conversations {
		if err = enc.Encode(exportLine{Version: 3, Type: "conversation", Conversation: &conversations[i]}); err != nil {
			return err
		}
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM questions ORDER BY id")
	if err != nil {
		return err
	}
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		q, e := s.Get(ctx, id)
		if e != nil {
			return e
		}
		var toItemID int64
		if e = s.db.QueryRowContext(ctx, `SELECT COALESCE(to_item_id,0) FROM questions WHERE id=?`, q.ID).Scan(&toItemID); e != nil {
			return e
		}
		if e = enc.Encode(exportLine{Version: 3, Type: "question", Question: &q, ToItemID: toItemID}); e != nil {
			return e
		}
	}
	agents, err := s.Agents(ctx)
	if err != nil {
		return err
	}
	for i := range agents {
		if err = enc.Encode(exportLine{Version: 3, Type: "agent", Agent: &agents[i]}); err != nil {
			return err
		}
	}
	linkRows, err := s.db.QueryContext(ctx, `SELECT channel,external_user_id,owner,display_name,linked_at,blocked FROM channel_links ORDER BY channel,owner`)
	if err != nil {
		return err
	}
	var links []ChannelLink
	for linkRows.Next() {
		var l ChannelLink
		var linked int64
		var blocked int
		if err = linkRows.Scan(&l.Channel, &l.ExternalUserID, &l.Owner, &l.DisplayName, &linked, &blocked); err != nil {
			linkRows.Close()
			return err
		}
		l.LinkedAt = time.Unix(0, linked).UTC()
		l.Blocked = blocked != 0
		links = append(links, l)
	}
	if err = linkRows.Err(); err != nil {
		linkRows.Close()
		return err
	}
	linkRows.Close()
	for i := range links {
		if err = enc.Encode(exportLine{Version: 3, Type: "link", Link: &links[i]}); err != nil {
			return err
		}
	}
	st, err := s.GetSettings(ctx)
	if err != nil {
		return err
	}
	if err = enc.Encode(exportLine{Version: 3, Type: "settings", Settings: &st}); err != nil {
		return err
	}
	items, err := s.db.QueryContext(ctx, `SELECT id,conversation_id,kind,text,at,by,channel,state,detail,question_id,agent_id,to_agent_id FROM conversation_items ORDER BY id`)
	if err != nil {
		return err
	}
	var exportedItems []exportLine
	for items.Next() {
		var it chatapi.Item
		var at int64
		var qid sql.NullInt64
		var toAgentID string
		if err = items.Scan(&it.ID, &it.ConversationID, &it.Kind, &it.Text, &at, &it.By, &it.Channel, &it.State, &it.Detail, &qid, &it.AgentID, &toAgentID); err != nil {
			items.Close()
			return err
		}
		it.At = unixTime(at)
		if it.State == chatapi.MessageWaiting || it.State == chatapi.MessageRunning {
			it.State = chatapi.MessageRejected
			it.Detail = restoredReason
		}
		var questionID int64
		if qid.Valid {
			questionID = qid.Int64
		}
		exportedItems = append(exportedItems, exportLine{Version: 3, Type: "item", Item: &it, QuestionID: questionID, ToAgentID: toAgentID})
	}
	if err = items.Err(); err != nil {
		items.Close()
		return err
	}
	items.Close()
	for i := range exportedItems {
		if err = enc.Encode(exportedItems[i]); err != nil {
			return err
		}
	}
	cSettings, err := s.GetConversationSettings(ctx)
	if err != nil {
		return err
	}
	if err = enc.Encode(exportLine{Version: 3, Type: "conversationSettings", ConversationSettings: &cSettings}); err != nil {
		return err
	}
	pairs, err := s.db.QueryContext(ctx, `SELECT agent_a_id,agent_b_id,owner,messages,paused,paused_by_owner FROM agent_pairs ORDER BY agent_a_id,agent_b_id`)
	if err != nil {
		return err
	}
	var exportedPairs []exportAgentPair
	for pairs.Next() {
		var pair exportAgentPair
		var paused, byOwner int
		if err = pairs.Scan(&pair.AgentAID, &pair.AgentBID, &pair.Owner, &pair.Messages, &paused, &byOwner); err != nil {
			pairs.Close()
			return err
		}
		pair.Paused, pair.PausedByOwner = paused != 0, byOwner != 0
		exportedPairs = append(exportedPairs, pair)
	}
	if err = pairs.Err(); err != nil {
		pairs.Close()
		return err
	}
	pairs.Close()
	for i := range exportedPairs {
		if err = enc.Encode(exportLine{Version: 3, Type: "pair", Pair: &exportedPairs[i]}); err != nil {
			return err
		}
	}
	return enc.Encode(exportLine{Version: 3, Type: "complete"})
}
func (s *Store) Import(ctx context.Context, r io.Reader) error {
	dec := json.NewDecoder(io.LimitReader(r, 256<<20))
	var lines []exportLine
	complete := false
	for {
		var l exportLine
		err := dec.Decode(&l)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if l.Version != 1 && l.Version != 2 && l.Version != 3 {
			return fmt.Errorf("unsupported chat export version %d", l.Version)
		}
		lines = append(lines, l)
		if l.Type == "complete" {
			complete = true
			break
		}
	}
	if !complete {
		return errors.New("incomplete chat export")
	}
	s.write.Lock()
	defer s.write.Unlock()
	var n int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM questions").Scan(&n); err != nil {
		return err
	}
	if n != 0 {
		return errors.New("chat import requires an empty store")
	}
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM conversations`).Scan(&n); err != nil {
		return err
	}
	if n != 0 {
		return errors.New("chat import requires an empty store")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	itemConversation := make(map[int64]int64)
	closedDuringImport := make(map[int64]bool)
	for _, l := range lines {
		if l.Type == "item" && l.Item != nil {
			itemConversation[l.Item.ID] = l.Item.ConversationID
		}
	}
	for _, l := range lines {
		switch l.Type {
		case "header", "complete":
		case "conversation":
			if l.Conversation == nil {
				return chatapi.ErrInvalid
			}
			c := l.Conversation
			var fromID, fromName, fromRole, toRole, teamID, teamName, fromSession, originKey, closedReason string
			var fromConversation, closedAt any
			if c.Between != nil {
				fromID, fromName, fromRole, toRole, teamID, teamName = c.Between.From.AgentID, c.Between.From.AgentName, c.Between.From.Role, c.Between.To.Role, c.Between.TeamID, c.Between.TeamName
				fromConversation = nullableID(c.Between.FromConversationID)
				if c.Between.ClosedAt != nil {
					closedAt = c.Between.ClosedAt.UnixNano()
					closedReason = c.Between.ClosedReason
				}
				fromSession, originKey = c.FromSessionID, c.OriginKey
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO conversations(id,agent_id,agent_name,owner,title,state,session_id,created_at,updated_at,from_agent_id,from_agent_name,from_role,agent_role,team_id,team_name,from_conversation_id,from_session_id,origin_key,closed_at,closed_reason) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, c.ID, c.AgentID, c.AgentName, c.Owner, c.Title, c.State, c.SessionID, c.CreatedAt.UnixNano(), c.UpdatedAt.UnixNano(), fromID, fromName, fromRole, toRole, teamID, teamName, fromConversation, fromSession, originKey, closedAt, closedReason)
		case "question":
			if l.Question == nil {
				return chatapi.ErrInvalid
			}
			q := l.Question
			if q.Answer != nil && q.Answer.Failed && l.ToAgentID != "" {
				if conversationID := itemConversation[l.ToItemID]; conversationID != 0 {
					closedDuringImport[conversationID] = true
				}
			}
			var a any
			if q.Answer != nil {
				b, _ := json.Marshal(q.Answer)
				a = string(b)
			}
			delivery, detail := q.Delivery, q.Detail
			if (q.Origin.ConversationID != 0 || q.BetweenID != 0) && delivery == chatapi.DeliveryPending && q.Status == chatapi.StatusAnswered {
				delivery = chatapi.DeliveryFailed
				detail = restoredReason
			}
			if q.To != nil && q.Status == chatapi.StatusOpen {
				failed := chatapi.Answer{Text: q.To.Role + " (" + q.To.AgentName + ") didn't answer: " + restoredReason, By: q.To.AgentID, Channel: chatapi.ChannelAgent, At: s.now(), Failed: true}
				b, _ := json.Marshal(failed)
				a = string(b)
				q.Status, delivery, detail = chatapi.StatusAnswered, chatapi.DeliveryPending, ""
			}
			toID, toName, toRole := "", "", ""
			if q.To != nil {
				toID, toName, toRole = q.To.AgentID, q.To.AgentName, q.To.Role
			}
			updated := q.CreatedAt
			if q.Answer != nil && q.Answer.At.After(updated) {
				updated = q.Answer.At
			}
			_, err = tx.ExecContext(ctx, "INSERT INTO questions(id,kind,agent_id,agent_name,owner,origin,text,created_at,updated_at,status,answer,delivery,detail,parked,conversation_id,run_id,to_agent_id,to_agent_name,to_role) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)", q.ID, q.Kind, q.AgentID, q.AgentName, q.Owner, mustJSON(q.Origin), q.Text, q.CreatedAt.UnixNano(), updated.UnixNano(), q.Status, a, delivery, detail, boolInt(q.Parked), nullableID(q.Origin.ConversationID), q.Origin.TaskID, toID, toName, toRole)
		case "agent":
			if l.Agent == nil {
				return chatapi.ErrInvalid
			}
			_, err = tx.ExecContext(ctx, "INSERT INTO agents(id,name,owner) VALUES(?,?,?) ON CONFLICT(id) DO NOTHING", l.Agent.ID, l.Agent.Name, l.Agent.Owner)
		case "link":
			if l.Link == nil || l.Link.Channel == "" || l.Link.Owner == "" || l.Link.ExternalUserID == "" {
				return chatapi.ErrInvalid
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO channel_links(channel,external_user_id,owner,display_name,linked_at,blocked) VALUES(?,?,?,?,?,?) ON CONFLICT(channel,external_user_id) DO NOTHING`, l.Link.Channel, l.Link.ExternalUserID, l.Link.Owner, l.Link.DisplayName, l.Link.LinkedAt.UTC().UnixNano(), boolInt(l.Link.Blocked))
		case "settings":
			if l.Settings == nil || l.Settings.HistoryDays < 1 || l.Settings.HistoryDays > 3650 {
				return chatapi.ErrInvalid
			}
			_, err = tx.ExecContext(ctx, "UPDATE settings SET value=? WHERE key='historyDays'", l.Settings.HistoryDays)
		case "item":
			if l.Item == nil {
				return chatapi.ErrInvalid
			}
			it := l.Item
			if it.State == chatapi.MessageRejected {
				closedDuringImport[it.ConversationID] = true
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO conversation_items(id,conversation_id,kind,text,at,by,channel,state,detail,question_id,agent_id,to_agent_id) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, it.ID, it.ConversationID, it.Kind, it.Text, it.At.UnixNano(), it.By, it.Channel, it.State, it.Detail, nullableID(l.QuestionID), it.AgentID, l.ToAgentID)
		case "pair":
			if l.Pair == nil {
				return chatapi.ErrInvalid
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO agent_pairs(agent_a_id,agent_b_id,owner,messages,paused,paused_by_owner) VALUES(?,?,?,?,?,?)`, l.Pair.AgentAID, l.Pair.AgentBID, l.Pair.Owner, l.Pair.Messages, boolInt(l.Pair.Paused), boolInt(l.Pair.PausedByOwner))
		case "conversationSettings":
			if l.ConversationSettings == nil {
				return chatapi.ErrInvalid
			}
			if !validConversationSettings(*l.ConversationSettings) {
				return chatapi.ErrInvalid
			}
			err = writeConversationSettings(ctx, tx, *l.ConversationSettings)
		default:
			return chatapi.ErrInvalid
		}
		if err != nil {
			return err
		}
	}
	for _, l := range lines {
		if l.Type == "question" && l.Question != nil && l.ToItemID != 0 {
			if _, err = tx.ExecContext(ctx, `UPDATE questions SET to_item_id=? WHERE id=?`, l.ToItemID, l.Question.ID); err != nil {
				return err
			}
		}
	}
	for id := range closedDuringImport {
		if _, err = tx.ExecContext(ctx, `UPDATE conversations SET closed_at=COALESCE(closed_at,?),closed_reason=?,state='closed' WHERE id=? AND from_agent_id<>''`, s.now().UnixNano(), restoredReason, id); err != nil {
			return err
		}
	}
	if err = refreshAllConversations(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// CleanHistory removes eligible history older than the configured retention.
func (s *Store) CleanHistory(ctx context.Context) error {
	st, err := s.GetSettings(ctx)
	if err != nil {
		return err
	}
	cut := s.now().Add(-time.Duration(st.HistoryDays) * 24 * time.Hour).UnixNano()
	_, err = s.db.ExecContext(ctx, "DELETE FROM questions WHERE created_at<? AND conversation_id IS NULL AND (kind='note' OR status IN ('answered','closed')) AND NOT (status='answered' AND delivery!='delivered')", cut)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM conversations WHERE updated_at<? AND state NOT IN ('waiting','working','asking','asking-agent','paused') AND NOT EXISTS(SELECT 1 FROM questions q WHERE q.status='open' AND (q.conversation_id=conversations.id OR q.to_item_id IN(SELECT i.id FROM conversation_items i WHERE i.conversation_id=conversations.id))) AND NOT EXISTS(SELECT 1 FROM conversation_runs r WHERE r.conversation_id=conversations.id AND r.state<>'ended')`, cut)
	return err
}

var _ chatapi.Service = (*Store)(nil)
