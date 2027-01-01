package server

import (
	"database/sql"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

type ledger struct{ id, external, owner, name, currency, role string }

func findLedger(t *store.Tx, ext, user string) (ledger, bool) {
	var l ledger
	e := t.QueryRow("SELECT l.id,l.external_id,l.user_id,l.name,l.currency,m.role FROM ledgers l JOIN ledger_members m ON m.ledger_id=l.id WHERE l.external_id=? AND m.user_id=?", ext, user).Scan(&l.id, &l.external, &l.owner, &l.name, &l.currency, &l.role)
	if e == sql.ErrNoRows {
		return l, false
	}
	check(e)
	return l, true
}

// A nonmember must not be able to distinguish a private book from a missing one.
func lookupForRead(t *store.Tx, ext, user string, read bool) ledger {
	if !read {
		return lookup(t, ext, user)
	}
	l, ok := findLedger(t, ext, user)
	ensure(ok, 404, "Ledger not found")
	return l
}
func lookup(t *store.Tx, ext, user string) ledger {
	l, ok := findLedger(t, ext, user)
	require(ok, 403)
	return l
}
