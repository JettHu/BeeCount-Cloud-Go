-- Per-book read models. source_change_id points at the materialized revision.
CREATE TABLE read_tx_projection(
 ledger_id TEXT NOT NULL REFERENCES ledgers ON DELETE CASCADE, sync_id TEXT NOT NULL,
 user_id TEXT NOT NULL REFERENCES users ON DELETE CASCADE, source_change_id INTEGER NOT NULL DEFAULT 0,
 happened_at TEXT NOT NULL, tx_index INTEGER NOT NULL DEFAULT 0, tx_type TEXT NOT NULL,
 amount REAL NOT NULL DEFAULT 0.0, currency_code TEXT, native_amount REAL,
 exclude_from_stats BOOLEAN NOT NULL DEFAULT 0, exclude_from_budget BOOLEAN NOT NULL DEFAULT 0,
 account_sync_id TEXT, from_account_sync_id TEXT, to_account_sync_id TEXT,
 account_name TEXT, from_account_name TEXT, to_account_name TEXT,
 category_sync_id TEXT, category_kind TEXT, category_name TEXT, tag_sync_ids_json TEXT, tags_csv TEXT,
 note TEXT, created_by_user_id TEXT, last_edited_by_user_id TEXT,
 attachments_json TEXT, attachment_gc_after TEXT, pending_attachment_gc_json TEXT,
 PRIMARY KEY(ledger_id,sync_id)
);
CREATE TABLE read_budget_projection(
 ledger_id TEXT NOT NULL REFERENCES ledgers ON DELETE CASCADE, sync_id TEXT NOT NULL,
 user_id TEXT NOT NULL REFERENCES users ON DELETE CASCADE, source_change_id INTEGER NOT NULL DEFAULT 0,
 enabled BOOLEAN NOT NULL DEFAULT 1, period TEXT, start_day INTEGER, amount REAL,
 budget_type TEXT, category_sync_id TEXT, PRIMARY KEY(ledger_id,sync_id)
);
-- Resources are shared through the ledger owner, independent of book membership.
CREATE TABLE user_account_projection(
 user_id TEXT NOT NULL REFERENCES users ON DELETE CASCADE, sync_id TEXT NOT NULL,
 source_change_id INTEGER NOT NULL DEFAULT 0, name TEXT, note TEXT, account_type TEXT,
 currency TEXT, initial_balance REAL, exclude_from_total INTEGER NOT NULL DEFAULT 0,
 hidden INTEGER NOT NULL DEFAULT 0, bank_name TEXT, card_last_four TEXT, credit_limit REAL,
 billing_day INTEGER, billing_day_rule TEXT, payment_due_day INTEGER, PRIMARY KEY(user_id,sync_id)
);
CREATE TABLE user_category_projection(
 user_id TEXT NOT NULL REFERENCES users ON DELETE CASCADE, sync_id TEXT NOT NULL,
 source_change_id INTEGER NOT NULL DEFAULT 0, kind TEXT, name TEXT, parent_sync_id TEXT,
 parent_name TEXT, level INTEGER, sort_order INTEGER, icon_type TEXT, icon TEXT,
 custom_icon_path TEXT, icon_cloud_sha256 TEXT, icon_cloud_file_id TEXT, PRIMARY KEY(user_id,sync_id)
);
CREATE TABLE user_tag_projection(
 user_id TEXT NOT NULL REFERENCES users ON DELETE CASCADE, sync_id TEXT NOT NULL,
 source_change_id INTEGER NOT NULL DEFAULT 0, color TEXT, name TEXT, PRIMARY KEY(user_id,sync_id)
);
CREATE TABLE manual_rates(
 user_id TEXT NOT NULL REFERENCES users ON DELETE CASCADE, sync_id TEXT NOT NULL,
 source_change_id INTEGER NOT NULL DEFAULT 0, updated_at TEXT NOT NULL,
 base_currency TEXT NOT NULL, quote_currency TEXT NOT NULL, rate TEXT NOT NULL,
 PRIMARY KEY(user_id,sync_id)
);
