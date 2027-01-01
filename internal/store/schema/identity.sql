-- Account and session persistence. Preserve the on-disk column vocabulary for
-- existing databases. Session IDs survive a token rotation.
CREATE TABLE users(
 id TEXT PRIMARY KEY, email TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL,
 is_enabled BOOLEAN NOT NULL DEFAULT 1, is_admin BOOLEAN NOT NULL DEFAULT 0,
 totp_enabled BOOLEAN NOT NULL DEFAULT 0, totp_enabled_at TEXT, totp_secret_encrypted TEXT,
 created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE TABLE devices(
 id TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users ON DELETE CASCADE,
 platform TEXT NOT NULL DEFAULT 'unknown', name TEXT NOT NULL DEFAULT 'Unknown Device',
 device_model TEXT, os_version TEXT, app_version TEXT, last_ip TEXT, revoked_at TEXT,
 created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
 last_seen_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE TABLE refresh_tokens(
 id TEXT PRIMARY KEY, token_hash TEXT NOT NULL UNIQUE,
 user_id TEXT NOT NULL REFERENCES users ON DELETE CASCADE, device_id TEXT,
 created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
 expires_at TEXT NOT NULL, revoked_at TEXT
);
CREATE TABLE user_profiles(
 id INTEGER PRIMARY KEY AUTOINCREMENT, user_id TEXT NOT NULL UNIQUE REFERENCES users ON DELETE CASCADE,
 display_name TEXT, primary_currency TEXT, income_is_red BOOLEAN DEFAULT 1,
 theme_primary_color TEXT, appearance_json TEXT, ai_config_json TEXT,
 avatar_file_id TEXT, avatar_version INTEGER NOT NULL DEFAULT 0,
 updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE TABLE annual_reminders(
 user_id TEXT PRIMARY KEY REFERENCES users ON DELETE CASCADE, muted BOOLEAN NOT NULL DEFAULT 0,
 shown_at INTEGER NOT NULL DEFAULT 0, shown_year INTEGER NOT NULL DEFAULT 0,
 viewed_year INTEGER NOT NULL DEFAULT 0, hidden_year INTEGER NOT NULL DEFAULT 0
);
