-- The monotonic cursor must never be reused after tombstone compaction.
CREATE TABLE sync_changes(
 change_id INTEGER PRIMARY KEY AUTOINCREMENT, scope TEXT NOT NULL DEFAULT 'ledger',
 ledger_id TEXT REFERENCES ledgers ON DELETE CASCADE, user_id TEXT NOT NULL REFERENCES users ON DELETE CASCADE,
 entity_type TEXT NOT NULL, entity_sync_id TEXT NOT NULL, action TEXT NOT NULL,
 updated_by_user_id TEXT, updated_by_device_id TEXT, updated_at TEXT NOT NULL, payload_json TEXT NOT NULL
);
CREATE TABLE sync_cursors(
 id INTEGER PRIMARY KEY AUTOINCREMENT, user_id TEXT NOT NULL REFERENCES users ON DELETE CASCADE,
 ledger_external_id TEXT NOT NULL, device_id TEXT NOT NULL,
 updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')), last_cursor INTEGER NOT NULL DEFAULT 0,
 UNIQUE(user_id,device_id,ledger_external_id)
);
CREATE TABLE device_sync_failures(
 device_id TEXT NOT NULL REFERENCES devices ON DELETE CASCADE, direction TEXT NOT NULL,
 reason TEXT NOT NULL, incident_id TEXT NOT NULL, first_failed_at TEXT NOT NULL, last_failed_at TEXT NOT NULL,
 failure_count INTEGER NOT NULL, PRIMARY KEY(device_id,direction)
);
-- REST replay expires. Operation and move receipts must outlive deleted changes.
CREATE TABLE sync_push_idempotency(
 id INTEGER PRIMARY KEY AUTOINCREMENT, user_id TEXT NOT NULL REFERENCES users ON DELETE CASCADE,
 device_id TEXT NOT NULL, idempotency_key TEXT NOT NULL,
 created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')), expires_at TEXT NOT NULL,
 request_hash TEXT NOT NULL, response_json TEXT NOT NULL, UNIQUE(user_id,device_id,idempotency_key)
);
CREATE TABLE sync_operation_receipts(
 device_id TEXT NOT NULL REFERENCES devices ON DELETE CASCADE, operation_id TEXT NOT NULL,
 ledger_id TEXT, entity_type TEXT NOT NULL, entity_sync_id TEXT NOT NULL, action TEXT NOT NULL,
 change_id INTEGER NOT NULL, PRIMARY KEY(device_id,operation_id)
);
