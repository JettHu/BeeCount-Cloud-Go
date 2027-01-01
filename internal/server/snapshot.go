package server

import (
	"database/sql"
	"encoding/json"
	"time"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/feed"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

// Whole-file clients only check the HTTP status. Never acknowledge a snapshot
// that we cannot materialize or that could discard an incremental edit.
func importSnapshot(t *store.Tx, user, device string, d delta, notices map[ledger]int64) receipt {
	require(d.ID != "" && d.ID == d.Ledger && (d.Action == "delete" || d.Action == "upsert"), 422)
	stamp, e := time.Parse(time.RFC3339Nano, d.Updated)
	require(e == nil && !stamp.After(time.Now().Add(5*time.Minute)), 422)
	l, found := findLedger(t, d.Ledger, user)
	if found {
		require(l.role == "owner", 403)
		last := readChange(t.QueryRow(fetchChange+"WHERE c.ledger_id=? ORDER BY c.change_id DESC LIMIT 1", l.id))
		if last != nil {
			prev, e := time.Parse(time.RFC3339Nano, last.Updated)
			check(e)
			if last.Entity == "ledger_snapshot" && last.Action == d.Action && prev.Equal(stamp) && encoded(last.Payload) == encoded(d.Payload) {
				return receipt{Status: "accepted", ID: &last.ID}
			}
			require(stamp.After(prev), 409)
		}
		if d.Action == "delete" {
			n := removeLedger(t, l, user, device, d.Updated)
			notices[l] = n
			return receipt{Status: "accepted", ID: &n}
		}
		var dirty bool
		check(t.QueryRow("SELECT EXISTS(SELECT 1 FROM sync_changes WHERE ledger_id=? AND entity_type IN ('transaction','budget'))", l.id).Scan(&dirty))
		require(!dirty, 409)
	} else {
		if d.Action == "delete" {
			var cursor int64
			check(t.QueryRow("SELECT coalesce(max(a.delete_cursor),0) FROM archived_members a JOIN ledgers l ON l.id=a.ledger_id WHERE l.external_id=? AND a.user_id=? AND a.role='owner'", d.ID, user).Scan(&cursor))
			if cursor > 0 {
				return receipt{Status: "accepted", ID: &cursor}
			}
		}
		var exists bool
		check(t.QueryRow("SELECT EXISTS(SELECT 1 FROM ledgers WHERE external_id=?)", d.ID).Scan(&exists))
		require(!exists, 403)
		if d.Action == "delete" {
			return receipt{Status: "accepted"}
		}
		l = ledger{id(), d.ID, user, d.ID, "CNY", "owner"}
		exec(t, "INSERT INTO ledgers(id,user_id,external_id,name) VALUES(?,?,?,?)", l.id, user, l.external, l.name)
		exec(t, "INSERT INTO ledger_members(ledger_id,user_id,role) VALUES(?,?,'owner')", l.id, user)
	}
	return applySnapshot(t, l, user, device, d, notices, false)
}

// Only a server-generated backup can supply historical transaction authors.
func applySnapshot(t *store.Tx, l ledger, user, device string, d delta, notices map[ledger]int64, trusted bool) receipt {
	raw, _ := d.Payload["content"].(string)
	var snap M
	require(json.Unmarshal([]byte(raw), &snap) == nil && snap != nil, 422)
	items, ok := snap["items"].([]any)
	require(ok && (snap["ledgerSyncId"] == nil || snap["ledgerSyncId"] == d.ID) && (snap["count"] == nil || snap["count"] == float64(len(items))), 422)
	seen := map[string]bool{}
	for _, v := range items {
		m, _ := v.(M)
		key, _ := m["syncId"].(string)
		require(key != "" && !seen[key] && validTransaction(m), 422)
		seen[key] = true
		if !trusted {
			m["createdByUserId"] = user
			m["updatedByUserId"] = user
		}
	}
	name, _ := snap["ledgerName"].(string)
	currency, _ := snap["currency"].(string)
	exec(t, "UPDATE ledgers SET name=coalesce(nullif(?,''),name),currency=coalesce(nullif(?,''),currency),month_start_day=coalesce(?,month_start_day) WHERE id=?", name, currency, monthStart(snap), l.id)
	n := exec(t, `INSERT INTO sync_changes(user_id,ledger_id,entity_type,entity_sync_id,action,payload_json,updated_at,updated_by_device_id,updated_by_user_id) VALUES(?,?,'ledger_snapshot',?,'upsert',?,?,?,?)`, user, l.id, d.ID, encoded(d.Payload), d.Updated, device, user)
	// Keep source references for surviving transaction IDs. Replacing the
	// entire projection first would cascade-delete those foreign keys.
	// All rows in this snapshot receive the same fresh change ID.
	for _, v := range items {
		m := v.(M)
		storeProjection(t, l, m["syncId"].(string), m, n)
	}
	exec(t, "DELETE FROM read_tx_projection WHERE ledger_id=? AND source_change_id IS NOT ?", l.id, n)
	exec(t, "DELETE FROM read_budget_projection WHERE ledger_id=?", l.id)
	if v := snap["budgets"]; v != nil {
		budgets, ok := v.([]any)
		require(ok, 422)
		for _, raw := range budgets {
			m, _ := raw.(M)
			key, _ := m["syncId"].(string)
			require(key != "", 422)
			storeBudget(t, l, normalizeBudget(l, key, m), n)
		}
	}
	notices[l] = n
	return receipt{Status: "accepted", ID: &n}
}

func snapshotMetadata(t *store.Tx, l ledger) M {
	snap := M{"monthStartDay": 1, "budgets": []M{}}
	var raw, author string
	e := t.QueryRow("SELECT user_id, CASE WHEN action='delete' THEN '{}' ELSE json_extract(payload_json,'$.content') END FROM sync_changes WHERE ledger_id=? AND entity_type='ledger_snapshot' ORDER BY change_id DESC LIMIT 1", l.id).Scan(&author, &raw)
	if e == nil {
		check(json.Unmarshal([]byte(raw), &snap))
	} else if e != sql.ErrNoRows {
		check(e)
	}
	var day int
	check(t.QueryRow("SELECT month_start_day FROM ledgers WHERE id=?", l.id).Scan(&day))
	snap["monthStartDay"] = day
	snap["budgets"] = budgetRows(t, l, true)
	snap["ledgerSyncId"], snap["ledgerName"], snap["currency"] = l.external, l.name, l.currency
	delete(snap, "items")
	for kind, key := range map[string]string{"account": "accounts", "category": "categories", "tag": "tags"} {
		current := resourceItems(t, kind, l)
		if saved, ok := snap[key].([]any); ok {
			seen := map[any]bool{}
			for _, v := range current {
				seen[v["syncId"]] = true
			}
			for _, v := range saved {
				m, _ := v.(M)
				key, _ := m["syncId"].(string)
				if m != nil && !seen[key] {
					if kind == "account" && (l.role != "owner" || author != l.owner) {
						feed.RedactAccount(m)

					}
					current = append(current, m)
				}
			}
		}
		snap[key] = current
	}
	return snap
}
