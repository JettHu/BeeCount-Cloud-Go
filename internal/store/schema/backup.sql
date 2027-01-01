CREATE TABLE IF NOT EXISTS ledger_backups(
 id TEXT PRIMARY KEY, ledger_id TEXT NOT NULL REFERENCES ledgers ON DELETE CASCADE,
 creator TEXT NOT NULL REFERENCES users, snapshot_id TEXT UNIQUE,
 kind TEXT NOT NULL CHECK(kind IN ('db','snapshot','internal')),
 info TEXT NOT NULL, data BLOB NOT NULL, created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS ledger_backup_list ON ledger_backups(ledger_id,created_at DESC);

-- No credentials or recovery keys are stored with the task metadata.
CREATE TABLE IF NOT EXISTS backup_records(
 id INTEGER PRIMARY KEY AUTOINCREMENT, owner TEXT NOT NULL REFERENCES users ON DELETE CASCADE,
 kind TEXT NOT NULL, body TEXT NOT NULL, checksum TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS backup_records_list ON backup_records(owner,kind,id);

CREATE TABLE IF NOT EXISTS ledger_restore_points(
 ledger_id TEXT PRIMARY KEY REFERENCES ledgers ON DELETE CASCADE,
 cursor INTEGER NOT NULL, restored_at TEXT NOT NULL
);
