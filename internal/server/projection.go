package server

import (
	"strings"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/transaction"
)

// The same column mapping serves partial writes, conflict winners and full snapshots.
var fields = transaction.Fields

const cols = store.TransactionColumns

var insertProjectionSQL = "INSERT INTO read_tx_projection(ledger_id,user_id,source_change_id," + cols + ") VALUES(?,?,?" + strings.Repeat(",?", len(fields)) + ")"
var upsertSQL = func() string {
	names := strings.Split(cols, ",")
	var updates []string
	for _, col := range names[1:] {
		updates = append(updates, col+"=excluded."+col)
	}
	return insertProjectionSQL + " ON CONFLICT(ledger_id,sync_id) DO UPDATE SET source_change_id=excluded.source_change_id," + strings.Join(updates, ",")
}()

func storeProjection(t *store.Tx, l ledger, key string, m M, n int64) {
	exec(t, upsertSQL, projectionArgs(l, key, m, n)...)
}
func projectionArgs(l ledger, key string, m M, n int64) []any {
	args := make([]any, 3, len(fields)+3)
	args[0], args[1], args[2] = l.id, l.owner, n
	for _, f := range fields {
		v := m[f]
		switch f {
		case "syncId":
			v = key
		case "tagIds", "attachments":
			if v != nil {
				v = encoded(v)
			}
		case "txIndex":
			if v == nil {
				v = 0
			}
		case "excludeFromStats", "excludeFromBudget":
			if v == nil {
				v = false
			}
		}
		args = append(args, v)
	}
	return args
}

func validTransaction(m M) bool { return transaction.Valid(m) }
func projection(t *store.Tx, lid, key string) M {
	item, e := t.Transaction(lid, key)
	check(e)
	if item == nil {
		return M{}
	}
	return item
}
