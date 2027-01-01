package store

import "github.com/JettHu/BeeCount-Cloud-Go/internal/feed"

func (t *Tx) ReadFeed(r feed.Request) ([]feed.Item, error) {
	if r.Device != "" {
		valid, e := t.ActiveDevice(r.Device, r.User)
		if e != nil {
			return nil, e
		}
		if !valid {
			return nil, feed.ErrDevice
		}
	}
	q := `SELECT c.change_id,l.external_id,c.entity_type,c.entity_sync_id,c.action,c.payload_json,c.updated_at,c.updated_by_device_id,c.scope,
 CASE WHEN c.entity_type='ledger_snapshot' AND c.action='upsert' THEN (l.user_id IS NOT ? OR c.user_id IS NOT ?) ELSE 0 END
 FROM sync_changes c LEFT JOIN ledgers l ON l.id=c.ledger_id
 WHERE c.change_id>? AND ((c.scope='user' AND c.user_id=?) OR
 (c.scope='ledger' AND EXISTS (SELECT 1 FROM ledger_members m WHERE m.user_id=? AND m.ledger_id=c.ledger_id)) OR c.change_id IN (SELECT delete_cursor FROM archived_members WHERE user_id=?))`
	args := []any{r.User, r.User, r.Since, r.User, r.User, r.User}
	if r.Device != "" && r.Since > 0 && !r.Restore {
		q += " AND (c.updated_by_device_id IS NULL OR c.updated_by_device_id<>?)"
		args = append(args, r.Device)
	}
	rows, e := t.Query(q+" ORDER BY c.change_id LIMIT ?", append(args, r.Limit+1)...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	items := make([]feed.Item, 0, min(r.Limit+1, 32))
	var c feed.Item
	var raw string
	var redact bool
	for rows.Next() {
		if int64(len(items)) == r.Limit {
			items = append(items, feed.Item{})
			break
		}
		if e = rows.Scan(&c.ID, &c.Ledger, &c.Entity, &c.Key, &c.Action, &raw, &c.Updated, &c.Device, &c.Scope, &redact); e != nil {
			return nil, e
		}
		c.Payload = []byte(raw)
		if redact {
			c.Payload, e = feed.Redact(c.Payload)
			if e != nil {
				return nil, e
			}
		}
		items = append(items, c)
	}
	return items, rows.Err()
}
func (t *Tx) SaveProgress(r feed.Request, ext string, id int64, stamp string) error {
	_, e := t.Exec(`INSERT INTO sync_cursors(user_id,device_id,ledger_external_id,last_cursor,updated_at) VALUES(?,?,?,?,?) ON CONFLICT(user_id,device_id,ledger_external_id) DO UPDATE SET last_cursor=max(last_cursor,excluded.last_cursor),updated_at=excluded.updated_at`, r.User, r.Device, ext, id, stamp)
	return e
}
