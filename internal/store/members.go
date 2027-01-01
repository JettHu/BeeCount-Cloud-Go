package store

import (
	"database/sql"
	"errors"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/ledger"
)

func (t *Tx) OwnedID(ext, user string) (string, error) {
	var id string
	err := t.QueryRow("SELECT l.id FROM ledgers l JOIN ledger_members m ON m.ledger_id=l.id AND m.user_id=l.user_id WHERE l.external_id=? AND l.user_id=? AND m.role='owner'", ext, user).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ledger.ErrMissing
	}
	return id, err
}
func (t *Tx) Eligible(id, user, ext string) (bool, bool, error) {
	var member, conflict bool
	err := t.QueryRow(`SELECT EXISTS(SELECT 1 FROM ledger_members m JOIN users u ON m.user_id=u.id WHERE m.ledger_id=? AND m.user_id=? AND u.is_enabled=1),EXISTS(SELECT 1 FROM ledgers WHERE user_id=? AND external_id=?)`, id, user, user, ext).Scan(&member, &conflict)
	return member, conflict, err
}
func (t *Tx) Reassign(id, owner, target string) error {
	if _, e := t.Exec("UPDATE ledger_members SET role='editor' WHERE ledger_id=? AND user_id=?", id, owner); e != nil {
		return e
	}
	if _, e := t.Exec("UPDATE ledger_members SET role='owner' WHERE ledger_id=? AND user_id=?", id, target); e != nil {
		return e
	}
	for _, q := range []string{"UPDATE ledgers SET user_id=? WHERE id=?", "UPDATE read_tx_projection SET user_id=? WHERE ledger_id=?", "UPDATE read_budget_projection SET user_id=? WHERE ledger_id=?"} {
		if _, e := t.Exec(q, target, id); e != nil {
			return e
		}
	}
	_, e := t.Exec("DELETE FROM ledger_invites WHERE ledger_id=? AND used_at IS NULL", id)
	return e
}
func (t *Tx) Members(id, viewer string) ([]ledger.Member, error) {
	rows, err := t.Query(`SELECT m.user_id,email,display_name,role,joined_at,invited_by,coalesce(avatar_version,0) FROM ledger_members m JOIN users u ON u.id=m.user_id LEFT JOIN user_profiles p ON p.user_id=u.id WHERE m.ledger_id=? ORDER BY joined_at`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ledger.Member{}
	for rows.Next() {
		var m ledger.Member
		if err = rows.Scan(&m.ID, &m.Email, &m.Display, &m.Role, &m.Joined, &m.Inviter, &m.Version); err != nil {
			return nil, err
		}
		m.Self = m.ID == viewer
		out = append(out, m)
	}
	return out, rows.Err()
}
