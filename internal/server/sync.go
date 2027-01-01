package server

import (
	"database/sql"
	"encoding/json"
	"maps"
	"net/http"
	"time"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/push"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/feed"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

type delta = push.Delta
type change = push.Change
type receipt = push.Receipt

func fail(reason string) receipt { return receipt{Status: "rejected", Reason: &reason} }

const insertChangeSQL = `INSERT INTO sync_changes(user_id,ledger_id,entity_type,entity_sync_id,action,payload_json,updated_at,updated_by_device_id,updated_by_user_id,scope) VALUES(?,?,?,?,?,?,?,?,?,?)`

const fetchChange = `SELECT c.change_id,l.external_id,c.entity_type,c.entity_sync_id,c.action,c.payload_json,c.updated_at,c.updated_by_device_id,c.scope FROM sync_changes c LEFT JOIN ledgers l ON l.id=c.ledger_id `

func readChange(row interface{ Scan(...any) error }) *change {
	var c change
	var payload string
	e := row.Scan(&c.ID, &c.Ledger, &c.Entity, &c.Key, &c.Action, &payload, &c.Updated, &c.Device, &c.Scope)
	if e == sql.ErrNoRows {
		return nil
	}
	check(e)
	check(json.Unmarshal([]byte(payload), &c.Payload))
	return &c
}
func (s *server) pull(r *http.Request, u session) (feed.Page, error) {
	query, e := feed.Parse(u.uid, r.URL.Query())
	if e == feed.ErrBoth {
		return feed.Page{}, problem(400)
	}
	if e != nil {
		return feed.Page{}, problem(422)
	}
	db := s.reads
	if query.Device != "" {
		db = s.db
	}
	var page feed.Page
	err := store.Within(s.ctx, db, func(tx *store.Tx) error {
		var err error
		page, err = feed.Pull(tx, query, now())
		if err == nil && query.Device != "" {
			return tx.RecoverSync(query.Device, "pull")
		}
		return err
	})
	if err == feed.ErrDevice {
		return feed.Page{}, problem(401)
	}
	return page, err
}
func (s *server) push(b input, u session) (*push.Batch, error) {
	if b.Device == "" || b.Changes == nil {
		return nil, problem(422)
	}
	batch := push.NewBatch(b.Results)
	notices := map[ledger]int64{}
	err := store.Within(s.ctx, s.db, func(t *store.Tx) error {
		valid, e := t.ActiveDevice(b.Device, u.uid)
		if e != nil {
			return e
		}
		if !valid {
			return problem(401)
		}
		for _, d := range b.Changes {
			batch.Record(d, applyDelta(t, u.uid, b.Device, d, notices))
		}
		if batch.Rejected > batch.Conflicts {
			e = t.FailSync(u.uid, b.Device, "push", "changes_rejected", id(), now())
		} else if batch.Accepted > 0 {
			e = t.RecoverSync(b.Device, "push")
		}
		if e != nil {
			return e
		}
		batch.Cursor, e = t.AccessibleCursor(u.uid)
		return e
	})
	if err != nil {
		return nil, err
	}
	for l, n := range notices {
		s.broadcast(l, n)
	}
	batch.Timestamp = now()
	return batch, nil
}
func applyDelta(t *store.Tx, user, device string, d delta, notices map[ledger]int64) receipt {
	if d.Entity == "ledger_snapshot" {
		return importSnapshot(t, user, device, d, notices)
	}
	if d.ID == "" || (d.Action != "upsert" && d.Action != "delete") {
		return fail("invalid_change")
	}
	incoming, e := time.Parse(time.RFC3339Nano, d.Updated)
	if e != nil {
		return fail("invalid_timestamp")
	}
	incoming = incoming.UTC().Truncate(time.Millisecond)
	capTime := time.Now().UTC().Truncate(time.Millisecond).Add(5 * time.Second)
	if incoming.After(capTime) {
		incoming = capTime
	}
	var l ledger
	var lid, ext *string
	scope := "ledger"
	createLedger := false
	if d.Entity == "transaction" || d.Entity == "budget" || d.Entity == "ledger" {
		if d.Ledger == "" {
			return fail("missing_ledger")
		}
		if d.Entity == "ledger" {
			if d.Action != "upsert" || d.ID != d.Ledger {
				return fail("unsupported_ledger_change")
			}
			var ok bool
			l, ok = findLedger(t, d.Ledger, user)
			if !ok {
				var n int
				check(t.QueryRow("SELECT count(*) FROM ledgers WHERE external_id=?", d.Ledger).Scan(&n))
				if n != 0 {
					return fail("ledger_owner_required")
				}
				l = ledger{id(), d.Ledger, user, d.Ledger, "CNY", "owner"}
				createLedger = true
			}
			if l.role != "owner" {
				return fail("ledger_owner_required")
			}
		} else {
			l = lookup(t, d.Ledger, user)
		}
		require(l.role == "owner" || l.role == "editor", 403)
		lid = &l.id
		ext = &l.external
	} else if resources[d.Entity].table != "" {
		scope = "user"
	} else {
		return fail("unsupported_entity")
	}
	last := readChange(t.QueryRow(fetchChange+`WHERE c.ledger_id IS ? AND (c.ledger_id IS NOT NULL OR c.user_id=?) AND c.entity_type=? AND c.entity_sync_id=? ORDER BY c.change_id DESC LIMIT 1`, lid, user, d.Entity, d.ID))
	// A restore replaces all transaction and budget state, including deleted
	// rows. Old operation winners must no longer override that baseline.
	if d.Entity == "transaction" || d.Entity == "budget" {
		var cursor int64
		var stamp string
		err := t.QueryRow("SELECT cursor,restored_at FROM ledger_restore_points WHERE ledger_id=?", l.id).Scan(&cursor, &stamp)
		if err == nil {
			at, e := time.Parse(time.RFC3339Nano, stamp)
			check(e)
			if !d.LocalWrite && !incoming.After(at.Truncate(time.Millisecond)) {
				return fail("older_than_restore")
			}
			if last != nil && last.ID < cursor {
				last = nil
			}
		} else if err != sql.ErrNoRows {
			check(err)
		}
	}
	winner := func() *change {
		if last != nil && last.Action == "upsert" && d.Entity == "transaction" {
			c := *last
			c.Payload = maps.Clone(last.Payload)
			maps.Copy(c.Payload, projection(t, l.id, d.ID))
			return &c
		}
		return last
	}
	decision := resolveDelta(t, l, device, d, last, incoming, winner)
	if decision != nil {
		return *decision
	}
	p, material, rejection := prepareEntity(t, l, user, d, last, incoming)
	if rejection.Status != "" {
		return rejection
	}
	if createLedger {
		exec(t, "INSERT INTO ledgers(id,user_id,external_id,name,currency) VALUES(?,?,?,?,?)", l.id, user, l.external, l.name, l.currency)
		exec(t, "INSERT INTO ledger_members(ledger_id,user_id,role) VALUES(?,?,'owner')", l.id, user)
	}
	stamp := incoming.Format(time.RFC3339Nano)
	n := exec(t, insertChangeSQL, user, lid, d.Entity, d.ID, d.Action, encoded(p), stamp, device, user, scope)
	applyEntity(t, l, user, d, p, material, n, notices)
	if d.Action == "delete" {
		// Retain tombstones and operation receipts so old clients cannot resurrect a deleted item.
		exec(t, `DELETE FROM sync_changes WHERE ledger_id IS ? AND (ledger_id IS NOT NULL OR user_id=?) AND entity_type=? AND entity_sync_id=? AND action!='delete'`, lid, user, d.Entity, d.ID)
	}
	if d.Op != "" {
		check(t.SaveOperation(device, d.Op, store.Operation{ChangeID: n, Ledger: l.id, Entity: d.Entity, Key: d.ID, Action: d.Action}))
	}
	r := receipt{Status: "accepted", ID: &n}
	if len(d.Fields) > 0 {
		last = &change{ID: n, Ledger: ext, Entity: d.Entity, Key: d.ID, Action: d.Action, Payload: p, Updated: stamp, Device: &device, Scope: scope}
		r.Winner = winner()
	}
	return r
}

// A moved transaction stays retired even if an old operation is retried.
// Replay comes before version conflict checks for all other operations.
func resolveDelta(t *store.Tx, l ledger, device string, d delta, last *change, incoming time.Time, winner func() *change) *receipt {
	if d.Entity == "transaction" && last != nil && last.Action == "delete" {
		moved, e := t.Moved(l.id, d.ID)
		check(e)
		if moved {
			reason := "transaction_moved"
			return &receipt{Status: "conflict", ID: &last.ID, Reason: &reason, Winner: last}
		}
	}
	if d.Op != "" {
		o, found, e := t.Operation(device, d.Op)
		check(e)
		if found {
			if o.Ledger != l.id || o.Entity != d.Entity || o.Key != d.ID || o.Action != d.Action {
				r := fail("operation_identity_mismatch")
				return &r
			}
			r := receipt{Status: "accepted", ID: &o.ChangeID}
			if last != nil && (o.ChangeID != last.ID || len(d.Fields) > 0) {
				r.Winner = winner()
			}
			return &r
		}
	}
	// The web form replaces the current pair under the writer lock.
	// Client clock skew from an earlier mobile push must not veto this edit.
	if d.LocalWrite && d.Entity == "exchange_rate_override" {
		return nil
	}
	decision, e := push.Decide(d, last, incoming, device, winner)
	check(e)
	return decision
}
