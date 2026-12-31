package chatstore

import "database/sql"

// teamTables upgrades the conversation schema for conversations between agents.
func teamTables() []string {
	return []string{
		`ALTER TABLE conversations ADD COLUMN from_agent_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE conversations ADD COLUMN from_agent_name TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE conversations ADD COLUMN from_role TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE conversations ADD COLUMN agent_role TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE conversations ADD COLUMN team_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE conversations ADD COLUMN team_name TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE conversations ADD COLUMN from_conversation_id INTEGER REFERENCES conversations(id) ON DELETE SET NULL`,
		`ALTER TABLE conversations ADD COLUMN from_session_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE conversations ADD COLUMN origin_key TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE conversations ADD COLUMN closed_at INTEGER`,
		`ALTER TABLE conversations ADD COLUMN closed_reason TEXT NOT NULL DEFAULT ''`,
		`CREATE INDEX conversations_between_owner ON conversations(owner,from_agent_id,agent_id,team_id,origin_key)`,
		`ALTER TABLE conversation_items ADD COLUMN agent_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE conversation_items ADD COLUMN to_agent_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE questions ADD COLUMN to_agent_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE questions ADD COLUMN to_agent_name TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE questions ADD COLUMN to_role TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE questions ADD COLUMN to_item_id INTEGER REFERENCES conversation_items(id) ON DELETE SET NULL`,
		`CREATE INDEX questions_to_agent_status ON questions(to_agent_id,status,id)`,
		`CREATE INDEX conversation_items_waiting_to_agent ON conversation_items(to_agent_id,at,id) WHERE kind='message' AND state='waiting'`,
		`CREATE TABLE agent_pairs (agent_a_id TEXT NOT NULL, agent_b_id TEXT NOT NULL, owner TEXT NOT NULL, messages INTEGER NOT NULL DEFAULT 0, paused INTEGER NOT NULL DEFAULT 0, paused_by_owner INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(agent_a_id,agent_b_id))`,
		`INSERT OR IGNORE INTO settings(key,value) VALUES('messagesBetweenAgents','20')`,
	}
}

func migrateTeams(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, statement := range teamTables() {
		if _, err = tx.Exec(statement); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`PRAGMA user_version=6`); err != nil {
		return err
	}
	return tx.Commit()
}
