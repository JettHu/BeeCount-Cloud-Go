package store

import "database/sql"

func (t *Tx) ActiveDevice(device, user string) (bool, error) {
	var valid bool
	e := t.QueryRow("SELECT EXISTS(SELECT 1 FROM devices WHERE id=? AND user_id=? AND revoked_at IS NULL)", device, user).Scan(&valid)
	return valid, e
}
func (t *Tx) AccessibleCursor(uid string) (int64, error) {
	var n int64
	e := t.QueryRow(`SELECT coalesce(max(change_id),0) FROM sync_changes WHERE (scope='user' AND user_id=?) OR ledger_id IN(SELECT ledger_id FROM ledger_members WHERE user_id=?) OR change_id IN (SELECT delete_cursor FROM archived_members WHERE user_id=?)`, uid, uid, uid).Scan(&n)
	return n, e
}

type Operation struct {
	ChangeID                    int64
	Ledger, Entity, Key, Action string
}

func (t *Tx) Operation(device, op string) (Operation, bool, error) {
	var o Operation
	err := t.QueryRow("SELECT change_id,coalesce(ledger_id,''),entity_type,entity_sync_id,action FROM sync_operation_receipts WHERE device_id=? AND operation_id=?", device, op).Scan(&o.ChangeID, &o.Ledger, &o.Entity, &o.Key, &o.Action)
	if err == sql.ErrNoRows {
		return o, false, nil
	}
	return o, err == nil, err
}
func (t *Tx) SaveOperation(device, op string, o Operation) error {
	_, e := t.Exec("INSERT INTO sync_operation_receipts(device_id,operation_id,change_id,ledger_id,entity_type,entity_sync_id,action) VALUES(?,?,?,nullif(?,''),?,?,?)", device, op, o.ChangeID, o.Ledger, o.Entity, o.Key, o.Action)
	return e
}
func (t *Tx) Moved(ledger, key string) (bool, error) {
	var retired bool
	e := t.QueryRow("SELECT EXISTS(SELECT 1 FROM moved_entries WHERE book=? AND prior_id=?)", ledger, key).Scan(&retired)
	return retired, e
}
