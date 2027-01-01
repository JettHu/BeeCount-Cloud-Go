-- Only the digest and display prefix survive issuance.
CREATE TABLE access_keys(
 id TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users ON DELETE CASCADE,
 name TEXT NOT NULL, prefix TEXT NOT NULL, digest TEXT UNIQUE NOT NULL,
 scopes TEXT NOT NULL, created TEXT NOT NULL, expires TEXT, last_used TEXT
);
CREATE INDEX keys_by_user ON access_keys(user_id,created DESC);
CREATE TABLE tool_calls(
 id INTEGER PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users ON DELETE CASCADE,
 key_id TEXT NOT NULL, prefix TEXT NOT NULL, label TEXT NOT NULL,
 tool TEXT NOT NULL, status TEXT NOT NULL, elapsed_ms INTEGER NOT NULL, called_at TEXT NOT NULL
);
CREATE INDEX calls_by_user ON tool_calls(user_id,id DESC);
