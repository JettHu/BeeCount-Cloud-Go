-- The client addresses a book by external_id. Relations use the internal id.
CREATE TABLE ledgers(
 id TEXT PRIMARY KEY, external_id TEXT NOT NULL,
 user_id TEXT NOT NULL REFERENCES users ON DELETE CASCADE,
 name TEXT, month_start_day INTEGER NOT NULL DEFAULT 1, currency TEXT NOT NULL DEFAULT 'CNY',
 created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
 UNIQUE(user_id,external_id)
);
CREATE TABLE ledger_members(
 ledger_id TEXT NOT NULL REFERENCES ledgers ON DELETE CASCADE,
 user_id TEXT NOT NULL REFERENCES users ON DELETE CASCADE,
 role TEXT NOT NULL DEFAULT 'editor', joined_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
 invited_by TEXT REFERENCES users ON DELETE SET NULL, PRIMARY KEY(ledger_id,user_id)
);
CREATE TABLE ledger_invites(
 code TEXT PRIMARY KEY, ledger_id TEXT NOT NULL REFERENCES ledgers ON DELETE CASCADE,
 target_role TEXT NOT NULL DEFAULT 'editor', invited_by TEXT NOT NULL REFERENCES users ON DELETE CASCADE,
 created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')), expires_at TEXT NOT NULL,
 used_by TEXT REFERENCES users ON DELETE SET NULL, used_at TEXT
);
CREATE TABLE attachment_files(
 id TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users ON DELETE CASCADE,
 ledger_id TEXT REFERENCES ledgers ON DELETE CASCADE, attachment_kind TEXT NOT NULL DEFAULT 'transaction',
 storage_path TEXT NOT NULL, mime_type TEXT, file_name TEXT, sha256 TEXT NOT NULL,
 size_bytes INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE TABLE audit_logs(
 id INTEGER PRIMARY KEY AUTOINCREMENT, action TEXT NOT NULL, metadata_json TEXT NOT NULL,
 ledger_id TEXT REFERENCES ledgers ON DELETE CASCADE, user_id TEXT REFERENCES users ON DELETE SET NULL,
 created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE TABLE rule_state(
 id TEXT PRIMARY KEY, ledger_id TEXT NOT NULL REFERENCES ledgers ON DELETE CASCADE,
 user_id TEXT NOT NULL REFERENCES users ON DELETE CASCADE, kind TEXT NOT NULL,
 status TEXT NOT NULL, next_due_at TEXT, revision INTEGER NOT NULL, data_json TEXT NOT NULL,
 created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
 updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
