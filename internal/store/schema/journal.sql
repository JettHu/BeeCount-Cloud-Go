-- Acknowledgement keys are scoped to the receiving account. Preserve the
-- first acknowledgement across retries and keep the compound key as storage.
CREATE TABLE notice_acks (
    recipient TEXT REFERENCES users(id) ON DELETE CASCADE,
    receipt_key TEXT,
    seen_at TEXT,
    PRIMARY KEY (recipient, receipt_key)
) WITHOUT ROWID;

-- Replaying a move must return the exact original response after compaction.
CREATE TABLE move_replays (
    actor TEXT REFERENCES users(id) ON DELETE CASCADE,
    request_id TEXT,
    finished_at TEXT,
    fingerprint TEXT NOT NULL,
    response TEXT NOT NULL CHECK (json_valid(response)),
    PRIMARY KEY (actor, request_id)
) WITHOUT ROWID;

-- A compacted delete still blocks stale writes. The cursor is evidence, not
-- a foreign key to a transient change log entry.
CREATE TABLE moved_entries (
    book TEXT REFERENCES ledgers(id) ON DELETE CASCADE,
    prior_id TEXT,
    tombstone_cursor INTEGER CHECK (tombstone_cursor > 0),
    PRIMARY KEY (book, prior_id)
) WITHOUT ROWID;

-- Resolve equal timestamps and equal client positions deterministically.
CREATE INDEX snapshot_order ON read_tx_projection
    (ledger_id, happened_at DESC, tx_index DESC, sync_id);
