package server

import "github.com/JettHu/BeeCount-Cloud-Go/internal/store"

// Keep a shell for the deletion cursor. Archived recipients have no live
// membership and can read only the deletion event, never previous content.
func removeLedger(t *store.Tx, l ledger, user, device, stamp string) int64 {
	require(l.owner == user && l.role == "owner", 404)
	cursor := exec(t, `INSERT INTO sync_changes(user_id,ledger_id,entity_type,entity_sync_id,action,payload_json,updated_at,updated_by_user_id,updated_by_device_id)
 VALUES(?,?,'ledger_snapshot',?,'delete','{}',?,?,?)`, user, l.id, l.external, stamp, user, device)
	exec(t, `INSERT INTO archived_members(ledger_id,user_id,role,joined_at,deleted_at,delete_cursor)
 SELECT ledger_id,user_id,role,joined_at,?,? FROM ledger_members WHERE ledger_id=?`, stamp, cursor, l.id)
	for _, table := range []string{"mcp_operations", "ledger_backups", "ledger_restore_points", "ledger_invites", "rule_state", "read_tx_projection", "read_budget_projection", "ledger_members"} {
		exec(t, "DELETE FROM "+table+" WHERE ledger_id=?", l.id)
	}
	exec(t, "DELETE FROM attachment_files WHERE ledger_id=? AND attachment_kind='transaction'", l.id)
	exec(t, "DELETE FROM sync_changes WHERE ledger_id=? AND change_id<>?", l.id, cursor)
	exec(t, "UPDATE ledgers SET name=NULL WHERE id=?", l.id)
	exec(t, "INSERT INTO audit_logs(user_id,ledger_id,action,metadata_json) VALUES(?,?,'ledger_delete',?)", user, l.id, encoded(M{"newChangeId": cursor}))
	return cursor
}
func (q *request) deleteLedger() (any, error) {
	var l ledger
	var out writeResult
	q.tx(func(t *store.Tx) {
		var ok bool
		l, ok = findLedger(t, q.param("ledger_id"), q.u.uid)
		require(ok, 404)
		stamp := now()
		n := removeLedger(t, l, q.u.uid, q.u.device, stamp)
		out = writeResult{Ledger: l.external, Entity: l.external, Timestamp: stamp, Change: n}
	})
	q.broadcast(l, out.Change)
	return out, nil
}
