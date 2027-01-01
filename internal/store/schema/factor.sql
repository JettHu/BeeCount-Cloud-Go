-- Independent of the retired upstream recovery_codes table.
CREATE TABLE factor_state (
 user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 pending_until INTEGER NOT NULL,
 last_step INTEGER NOT NULL DEFAULT -1,
 recovery TEXT NOT NULL DEFAULT '[]',
 challenge_hash TEXT UNIQUE,
 challenge_until INTEGER,
 challenge_web INTEGER,
 attempts INTEGER NOT NULL DEFAULT 0
);
