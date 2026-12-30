package chatstore

import "database/sql"

// conversationTables is schema version 5.
//
// A run is about one message (item_id) or one answered question (question_id).
// Its state is leased, retry, accepted, started or ended. Everything but ended
// is unfinished, and an agent has at most one unfinished run.
func conversationTables() []string {
	return []string{
		`CREATE TABLE conversations (id INTEGER PRIMARY KEY AUTOINCREMENT, agent_id TEXT NOT NULL, agent_name TEXT NOT NULL, owner TEXT NOT NULL, title TEXT NOT NULL DEFAULT '', state TEXT NOT NULL, session_id TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL)`,
		`CREATE INDEX conversations_owner_updated ON conversations(owner,updated_at DESC,id DESC)`,
		`CREATE INDEX conversations_agent_owner ON conversations(agent_id,owner)`,
		`CREATE TABLE conversation_items (id INTEGER PRIMARY KEY AUTOINCREMENT, conversation_id INTEGER NOT NULL REFERENCES conversations(id) ON DELETE CASCADE, kind TEXT NOT NULL, text TEXT NOT NULL DEFAULT '', at INTEGER NOT NULL, by TEXT NOT NULL DEFAULT '', channel TEXT NOT NULL DEFAULT '', state TEXT NOT NULL DEFAULT '', detail TEXT NOT NULL DEFAULT '', question_id INTEGER REFERENCES questions(id) ON DELETE CASCADE, run_id TEXT)`,
		`CREATE INDEX conversation_items_conversation_id ON conversation_items(conversation_id,id)`,
		`CREATE TABLE conversation_runs (id TEXT PRIMARY KEY, conversation_id INTEGER NOT NULL REFERENCES conversations(id) ON DELETE CASCADE, item_id INTEGER REFERENCES conversation_items(id) ON DELETE SET NULL, question_id INTEGER REFERENCES questions(id) ON DELETE SET NULL, agent_id TEXT NOT NULL, owner TEXT NOT NULL, state TEXT NOT NULL, first_tried_at INTEGER NOT NULL, lease_until INTEGER, accepted_at INTEGER, started_at INTEGER, ended_at INTEGER, timeout_seconds INTEGER NOT NULL, outcome TEXT NOT NULL DEFAULT '', reason TEXT NOT NULL DEFAULT '', session_id TEXT NOT NULL DEFAULT '', handoff TEXT NOT NULL DEFAULT '', output TEXT NOT NULL DEFAULT '', retry_at INTEGER)`,
		`CREATE INDEX conversation_runs_agent_state ON conversation_runs(agent_id,state,first_tried_at)`,
		`CREATE INDEX conversation_runs_conversation ON conversation_runs(conversation_id)`,
		`CREATE INDEX conversation_items_waiting ON conversation_items(conversation_id) WHERE kind='message' AND state='waiting'`,
		`CREATE TABLE chat_directory (agent_id TEXT PRIMARY KEY, name TEXT NOT NULL, owner TEXT NOT NULL, state TEXT NOT NULL)`,
		// The bot's messages that belong to a conversation, to know what a Reply
		// is about. Like channel_messages, they aren't exported: another
		// install has another bot, with other messages.
		`CREATE TABLE conversation_channel_messages (channel TEXT NOT NULL, external_user_id TEXT NOT NULL, message_id TEXT NOT NULL, conversation_id INTEGER NOT NULL REFERENCES conversations(id) ON DELETE CASCADE, PRIMARY KEY(channel,external_user_id,message_id))`,
		`ALTER TABLE channel_outbox ADD COLUMN conversation_id INTEGER REFERENCES conversations(id) ON DELETE CASCADE`,
		`ALTER TABLE questions ADD COLUMN conversation_id INTEGER REFERENCES conversations(id) ON DELETE CASCADE`,
		`ALTER TABLE questions ADD COLUMN run_id TEXT`,
		`ALTER TABLE questions ADD COLUMN updated_at INTEGER NOT NULL DEFAULT 0`,
		`UPDATE questions SET updated_at=created_at`,
		`CREATE INDEX questions_owner_updated ON questions(owner,updated_at DESC,id DESC)`,
		`CREATE INDEX questions_conversation_status_id ON questions(conversation_id,status,id)`,
		`INSERT INTO settings(key,value) VALUES('maxRunsPerUser','5'),('maxRuns','0'),('messagesPerHour','60'),('runMinutes','60')`,
	}
}

func migrateConversations(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT OR IGNORE INTO settings(key,value) VALUES('historyDays','90')`); err != nil {
		return err
	}
	for _, q := range conversationTables() {
		if _, err = tx.Exec(q); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`PRAGMA user_version=5`); err != nil {
		return err
	}
	return tx.Commit()
}
