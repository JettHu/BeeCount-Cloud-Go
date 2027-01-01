-- Composite UNIQUE keys already cover owner lookups on ledgers, cursors
-- and replay receipts. Membership also needs the reverse direction.
CREATE INDEX member_books ON ledger_members(user_id, ledger_id);
CREATE INDEX external_book_owner ON ledgers(external_id, user_id);
CREATE INDEX device_sessions ON refresh_tokens(user_id, device_id, revoked_at);
CREATE INDEX device_revocation ON refresh_tokens(device_id, revoked_at);
CREATE INDEX account_devices ON devices(user_id, last_seen_at DESC);
CREATE INDEX audit_history ON audit_logs(user_id, id DESC);
CREATE INDEX audit_book ON audit_logs(ledger_id);

-- change_id is the rowid, appended implicitly to ordinary SQLite indexes.
-- Keep the two branches of pull and the entity compaction path independent.
CREATE INDEX book_changes ON sync_changes(ledger_id);
CREATE INDEX account_changes ON sync_changes(user_id, scope);
CREATE INDEX entity_revisions ON sync_changes(ledger_id, entity_type, entity_sync_id);
CREATE INDEX latest_ledger_snapshot ON sync_changes(ledger_id, entity_type, change_id DESC) WHERE entity_type='ledger_snapshot';

-- Dedupe is scoped to the destination book or the icon owner.
CREATE INDEX book_files ON attachment_files(ledger_id, attachment_kind, sha256);
CREATE INDEX account_files ON attachment_files(user_id, attachment_kind, sha256);

-- Reports and snapshots use ISO strings. Interactive pages sort by instant.
-- The stable snapshot ordering index is defined in journal.sql.
CREATE INDEX book_page ON read_tx_projection(ledger_id, julianday(happened_at) DESC, tx_index DESC, sync_id);
CREATE INDEX account_history ON read_tx_projection(user_id, happened_at DESC);
CREATE INDEX category_history ON read_tx_projection(ledger_id, category_sync_id, happened_at);
CREATE INDEX budget_owner ON read_budget_projection(user_id);
CREATE INDEX budget_category ON read_budget_projection(ledger_id, category_sync_id);
CREATE INDEX current_quote ON manual_rates(user_id, base_currency, quote_currency, source_change_id DESC, sync_id DESC);
