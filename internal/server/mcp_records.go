package server

import (
	"database/sql"
	"encoding/json"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"math"
	"slices"
	"strings"
	"time"
)

type workflowRecord struct {
	ID       string  `json:"id"`
	Ledger   string  `json:"ledger_internal_id"`
	Kind     string  `json:"kind"`
	User     string  `json:"-"`
	Revision int     `json:"revision"`
	Status   string  `json:"status"`
	Data     M       `json:"data"`
	Next     *string `json:"next_due_at"`
	Created  *string `json:"created_at"`
	Updated  *string `json:"updated_at"`
}

const recordsSQL = "SELECT id,ledger_id,kind,user_id,revision,status,data_json,next_due_at,nullif(created_at,''),nullif(updated_at,'') FROM rule_state WHERE 1=1 "
const selectRule = recordsSQL + "AND kind='recurring_rule' "

func readRecord(row interface{ Scan(...any) error }) *workflowRecord {
	r := new(workflowRecord)
	var raw string
	e := row.Scan(&r.ID, &r.Ledger, &r.Kind, &r.User, &r.Revision, &r.Status, &raw, &r.Next, &r.Created, &r.Updated)
	if e == sql.ErrNoRows {
		return nil
	}
	check(e)
	check(json.Unmarshal([]byte(raw), &r.Data))
	return r
}
func (r *workflowRecord) save(t *store.Tx) {
	stamp := now()
	if r.Created == nil {
		r.Created = &stamp
	}
	r.Updated = &stamp
	exec(t, `INSERT INTO rule_state(id,ledger_id,kind,user_id,revision,status,data_json,next_due_at,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,status=excluded.status,data_json=excluded.data_json,next_due_at=excluded.next_due_at,updated_at=excluded.updated_at`, r.ID, r.Ledger, r.Kind, r.User, r.Revision, r.Status, encoded(r.Data), r.Next, r.Created, r.Updated)
}
func (c *command) load(t *store.Tx, key, kind string, write bool) (*workflowRecord, ledger) {
	r := readRecord(t.QueryRow(recordsSQL+"AND id=? AND user_id=?", key, c.user.uid))
	require(r != nil && (kind == "" || r.Kind == kind), 404)
	var ext string
	check(t.QueryRow("SELECT external_id FROM ledgers WHERE id=?", r.Ledger).Scan(&ext))
	l := lookup(t, ext, c.user.uid)
	require(l.id == r.Ledger && (!write || l.role == "owner" || l.role == "editor"), 403)
	return r, l
}
func (c *command) saveRecord(t *store.Tx, l ledger, kind, status string, data M, key string) *workflowRecord {
	stamp := now()
	if key == "" {
		key = id()
		exec(t, "INSERT INTO rule_state(id,ledger_id,user_id,kind,revision,status,data_json,created_at,updated_at) VALUES(?,?,?,?,1,?,?,?,?)", key, l.id, c.user.uid, kind, status, encoded(data), stamp, stamp)
	} else {
		prior, _ := c.load(t, key, kind, true)
		require(prior.Ledger == l.id && prior.Revision == number(c.args["expected_revision"], 0), 409)
		require(kind != "import_plan" || prior.Status == "ready" || prior.Status == "needs_review", 409)
		exec(t, "UPDATE rule_state SET revision=revision+1,status=?,data_json=?,updated_at=? WHERE id=?", status, encoded(data), stamp, key)
	}
	return readRecord(t.QueryRow(recordsSQL+"AND id=?", key))
}
func (c *command) records() any {
	var out any
	c.view(func(t *store.Tx) {
		if c.name == "get_workflow_record" {
			out, _ = c.load(t, c.str("record_id"), "", false)
			return
		}
		l := c.book(t, false)
		q := recordsSQL
		// Export pages carry metadata only. Read one CSV via its authenticated URI.
		if c.str("kind") == "export" {
			q = strings.Replace(q, ",data_json,next_due_at", ",json_remove(data_json,'$.csv'),next_due_at", 1)
		}
		q += "AND ledger_id=? AND user_id=? AND kind=? AND (?='' OR status=?)"
		args := []any{l.id, c.user.uid, c.str("kind"), c.str("status"), c.str("status")}
		var total int
		check(t.QueryRow("SELECT count(*) FROM ("+q+")", args...).Scan(&total))
		rows, e := t.Query(q+" ORDER BY created_at DESC,id LIMIT ? OFFSET ?", append(args, max(1, min(number(c.args["limit"], 50), 100)), max(0, number(c.args["offset"], 0)))...)
		check(e)
		defer rows.Close()
		list := []*workflowRecord{}
		for rows.Next() {
			list = append(list, readRecord(rows))
		}
		check(rows.Err())
		out = M{"total": total, "items": list}
	})
	return out
}
func (c *command) recurring() any {
	if c.name == "manage_recurring_rule" {
		c.args["client_id"] = id()
		return c.rules(c.user, c.str("ledger_id"), c.args, true)
	}
	keys := []string{}
	clock := time.Now()
	c.view(func(t *store.Tx) {
		l := c.book(t, true)
		rows, e := t.Query("SELECT id FROM rule_state WHERE ledger_id=? AND user_id=? AND kind='recurring_rule' AND status='active' AND julianday(next_due_at)<=julianday(?)", l.id, c.user.uid, clock.UTC().Format(time.RFC3339Nano))
		check(e)
		defer rows.Close()
		for rows.Next() {
			var k string
			check(rows.Scan(&k))
			keys = append(keys, k)
		}
		check(rows.Err())
	})
	results := []any{}
	for _, k := range keys {
		c.postDue(k, clock)
		c.view(func(t *store.Tx) { r, _ := c.load(t, k, "", false); results = append(results, r) })
	}
	return M{"results": results}
}
func (c *command) reconcile() any {
	save := c.name == "save_reconciliation_checkpoint"
	if save && !c.confirmed() {
		return confirmation()
	}
	loc := mcpZone(c.str("time_zone"))
	end := boundary(c.str("at"), loc, true)
	require(end != "" && boundary(c.str("coverage_from"), loc, false) < end, 422)
	var result M
	c.transaction(!save, func(t *store.Tx) {
		l := c.book(t, save)
		require(l.role == "owner", 403)
		b := accountSnapshot(t, c.user, balanceArgs{At: c.str("at"), Zone: c.str("time_zone"), Scope: "personal"})
		for _, a := range b["accounts"].([]M) {
			if a["account_id"] == c.str("account_id") {
				v := c.args["actual_balance"].(float64)
				diff := v - a["balance"].(float64)
				candidates := []M{}
				check(t.WorkspaceTransactions(store.Filter{Workspace: store.Workspace{User: c.user.uid, Owned: true}, End: end, MCPOrder: true}, -1, 0, func(row M) error {
					if len(candidates) < 20 && textValue(row["account_id"]) == "" && row["tx_type"] != "transfer" {
						candidates = append(candidates, mcpTx(row, false))
					}
					return nil
				}))
				result = M{"account": a, "calculated_balance": a["balance"], "actual_balance": v, "difference": diff, "reconciled": math.Abs(diff) < 0.005, "coverage": b["coverage"], "at": c.str("at"), "cutoff_exclusive": end, "time_zone": loc.String(), "unassigned_candidates": candidates}
			}
		}
		require(result != nil, 404)
		if save {
			result["source_system"] = c.str("source_system")
			result["coverage_from"] = c.args["coverage_from"]
			result["confirmed_by_user_id"] = c.user.uid
			r := c.saveRecord(t, l, "checkpoint", "confirmed", result, "")
			result = objectJSON(encoded(r))
		}
	})
	return result
}
func (c *command) classify() any {
	if c.name == "execute_classification_preview" && !c.confirmed() {
		return confirmation()
	}
	var out any
	notices := map[ledger]int64{}
	c.tx(func(t *store.Tx) {
		switch c.name {
		case "save_review_item", "save_classification_rule":
			l := c.book(t, true)
			d := c.args["data"].(M)
			if c.name == "save_review_item" {
				require(strings.TrimSpace(textValue(d["question"])) != "", 422)
				var keys []string
				decode(d["transaction_ids"], &keys)
				require(len(keys) <= 200, 422)
				for _, k := range keys {
					checkRevision(t, l, k, nil)
				}
				status := orString(textValue(d["status"]), "open")
				require(slices.Contains([]string{"open", "answered", "resolved", "dismissed"}, status), 422)
				d["status"] = status
				out = c.saveRecord(t, l, "review_item", status, d, c.str("record_id"))
				return
			}
			if d["confirmed"] == true && !c.confirmed() {
				out = confirmation()
				return
			}
			require(textValue(d["name"]) != "" && (textValue(d["note_contains"]) != "" || textValue(d["account_id"]) != "" || d["min_amount"] != nil || d["max_amount"] != nil), 422)
			minVal, _ := d["min_amount"].(float64)
			maxVal, ok := d["max_amount"].(float64)
			require(minVal >= 0 && (!ok || maxVal >= minVal), 422)
			kind := orString(textValue(d["tx_type"]), "expense")
			d["tx_type"] = kind
			data := sharedResources(t, l)
			require(matchEntry(data["categories"].([]M), textValue(d["category_id"]), "", kind) != nil, 422)
			if a := textValue(d["account_id"]); a != "" {
				require(matchEntry(data["accounts"].([]M), a, "", "") != nil, 422)
			}
			status := "active"
			if d["enabled"] == false {
				status = "paused"
			}
			out = c.saveRecord(t, l, "classification_rule", status, d, c.str("record_id"))
		case "apply_classification_rule":
			r, l := c.load(t, c.str("rule_id"), "classification_rule", true)
			d := r.Data
			require(!c.confirmed() && r.Revision == number(c.args["expected_revision"], 0) && r.Status == "active" && d["confirmed"] == true, 409)
			var except []string
			decode(d["except_sync_ids"], &except)
			items := []M{}
			f := store.Filter{Workspace: store.Workspace{User: c.user.uid, Ledger: l.external}, Type: textValue(d["tx_type"])}
			check(t.WorkspaceTransactions(f, -1, 0, func(row M) error {
				a, _ := row["amount"].(float64)
				if d["account_id"] != nil && row["account_id"] != d["account_id"] || d["min_amount"] != nil && a < d["min_amount"].(float64) || d["max_amount"] != nil && a > d["max_amount"].(float64) || slices.Contains(except, textValue(row["id"])) || !strings.Contains(strings.ToLower(textValue(row["note"])), strings.ToLower(textValue(d["note_contains"]))) {
					return nil
				}
				require(len(items) < 200, 422)
				items = append(items, M{"sync_id": row["id"], "expected_revision": checkRevision(t, l, textValue(row["id"]), nil), "before": mcpTx(row, false), "after": subset(d, "category_id tags")})
				return nil
			}))
			p := c.saveRecord(t, l, "classification_preview", "ready", M{"preview": items, "rule_id": r.ID, "rule_revision": r.Revision}, "")
			out = M{"status": "confirmation_required", "preview_id": p.ID, "items": items}
		default:
			p, l := c.load(t, c.str("preview_id"), "classification_preview", true)
			if p.Status == "completed" {
				out = p.Data["result"]
				return
			}
			r, _ := c.load(t, textValue(p.Data["rule_id"]), "classification_rule", true)
			require(r.Status == "active" && r.Revision == number(p.Data["rule_revision"], 0), 409)
			var items []M
			decode(p.Data["preview"], &items)
			keys := []string{}
			for _, item := range items {
				cmd := *c
				cmd.name = "update_transaction"
				cmd.args = item["after"].(M)
				cmd.args["expected_revision"] = item["expected_revision"]
				key := textValue(item["sync_id"])
				cmd.mutate(t, l, notices, key, false)
				keys = append(keys, key)
			}
			out = c.complete(t, l, p, keys, "completed")
		}
	})
	for l, n := range notices {
		c.broadcast(l, n)
	}
	return out
}
func (c *command) complete(t *store.Tx, l ledger, r *workflowRecord, keys []string, status string) M {
	out := operation(id(), c.name, 1)
	out["completed_steps"] = 1
	out["status"] = "completed"
	out["sync_ids"] = keys
	if r.Kind == "import_plan" {
		out["plan_id"] = r.ID
		out["plan_revision"] = r.Revision
		out["sources_linked"] = status == "completed"
	}
	journal(t, l, c.user, "", "", nil, out)
	r.Data["result"] = out
	exec(t, "UPDATE rule_state SET status=?,data_json=?,updated_at=? WHERE id=?", status, encoded(r.Data), now(), r.ID)
	return out
}
