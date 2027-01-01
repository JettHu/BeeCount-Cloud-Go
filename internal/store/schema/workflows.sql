CREATE TABLE IF NOT EXISTS mcp_operations(
 id TEXT PRIMARY KEY, ledger_id TEXT NOT NULL REFERENCES ledgers ON DELETE CASCADE,
 user_id TEXT NOT NULL REFERENCES users ON DELETE CASCADE, request_key TEXT, fingerprint TEXT NOT NULL,
 kind TEXT NOT NULL, plan TEXT NOT NULL, result TEXT NOT NULL, created_at TEXT NOT NULL,
 UNIQUE(user_id,request_key)
);
CREATE INDEX IF NOT EXISTS ix_mcp_operations_user ON mcp_operations(user_id,ledger_id,created_at);
CREATE INDEX IF NOT EXISTS ix_workflow_page ON rule_state(user_id,ledger_id,kind,created_at DESC,id);
CREATE INDEX IF NOT EXISTS ix_recurring_ledger ON rule_state(ledger_id,kind,status);
CREATE INDEX IF NOT EXISTS ix_recurring_due ON rule_state(datetime(next_due_at)) WHERE kind='recurring_rule' AND status='active';
CREATE TABLE IF NOT EXISTS mcp_sources(
 id TEXT PRIMARY KEY, ledger_id TEXT NOT NULL, sync_id TEXT NOT NULL,
 system TEXT NOT NULL, external_id TEXT NOT NULL, metadata TEXT NOT NULL, plan_id TEXT,
 FOREIGN KEY(ledger_id,sync_id) REFERENCES read_tx_projection(ledger_id,sync_id) ON DELETE CASCADE,
 UNIQUE(ledger_id,system,external_id)
);
CREATE INDEX IF NOT EXISTS ix_sources_transaction ON mcp_sources(ledger_id,sync_id);
