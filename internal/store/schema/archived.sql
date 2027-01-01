-- Keep archived deletion recipients out of every live membership check.
CREATE TABLE IF NOT EXISTS archived_members (
 ledger_id TEXT NOT NULL REFERENCES ledgers(id) ON DELETE CASCADE,
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 role TEXT NOT NULL, joined_at TEXT, deleted_at TEXT NOT NULL,
 delete_cursor INTEGER NOT NULL REFERENCES sync_changes(change_id) ON DELETE CASCADE,
 PRIMARY KEY(ledger_id,user_id)
);
CREATE INDEX IF NOT EXISTS archived_recipient ON archived_members(user_id,delete_cursor);
