package server

import (
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

func operation(id, kind string, steps int) M {
	return M{"operation_id": id, "kind": kind, "status": "pending", "completed_steps": 0, "total_steps": steps, "results": []M{}, "sync_ids": []string{}, "error": nil, "transaction_boundary": "Each step is atomic. Completed steps are retained."}
}
func journal(t *store.Tx, l ledger, u session, key, hash string, plan any, result M) {
	exec(t, `INSERT INTO mcp_operations(id,ledger_id,user_id,request_key,fingerprint,kind,plan,result,created_at) VALUES(?,?,?,nullif(?,''),?,?,?,?,?)`, result["operation_id"], l.id, u.uid, key, hash, result["kind"], encoded(plan), encoded(result), now())
}
func previous(t *store.Tx, l ledger, u session, key, hash string) M {
	if key == "" {
		return nil
	}
	var lid, prior, raw string
	e := t.QueryRow("SELECT ledger_id,fingerprint,result FROM mcp_operations WHERE user_id=? AND request_key=?", u.uid, key).Scan(&lid, &prior, &raw)
	if e == sql.ErrNoRows {
		return nil
	}
	check(e)
	require(lid == l.id && prior == hash, 409)
	return objectJSON(raw)
}
func objectJSON(raw string) M { var out M; check(json.Unmarshal([]byte(raw), &out)); return out }
func (c *command) loadOp(t *store.Tx, key string, write bool) (ledger, M, string) {
	var ext, raw, plan, lid string
	check(t.QueryRow("SELECT l.external_id,o.result,o.plan,l.id FROM mcp_operations o JOIN ledgers l ON l.id=o.ledger_id WHERE o.id=? AND o.user_id=?", key, c.user.uid).Scan(&ext, &raw, &plan, &lid))
	l := lookup(t, ext, c.user.uid)
	require(l.id == lid && (!write || l.role == "owner" || l.role == "editor"), 403)
	return l, objectJSON(raw), plan
}

func (c *command) operations() any {
	switch c.name {
	case "get_operation":
		var out M
		c.view(func(t *store.Tx) { _, out, _ = c.loadOp(t, c.str("operation_id"), false) })
		return out
	case "list_operations":
		out := []M{}
		c.view(func(t *store.Tx) {
			l := c.book(t, false)
			rows, e := t.Query("SELECT result FROM mcp_operations WHERE user_id=? AND ledger_id=? ORDER BY created_at DESC LIMIT ?", c.user.uid, l.id, min(100, max(1, number(c.args["limit"], 30))))
			check(e)
			defer rows.Close()
			for rows.Next() {
				var raw string
				check(rows.Scan(&raw))
				out = append(out, objectJSON(raw))
			}
			check(rows.Err())
		})
		return out
	case "retry_operation":
		return c.resume(c.str("operation_id"))
	case "delete_transaction", "update_transaction":
		return c.changeTransaction()
	}
	var items []createArgs
	decode(c.args["transactions"], &items)
	require(len(items) > 0 && len(items) <= 200, 422)
	var key string
	c.tx(func(t *store.Tx) {
		l := c.book(t, true)
		hash := digest(encoded(c.args))
		if prior := previous(t, l, c.user, c.str("idempotency_key"), hash); prior != nil {
			key = textValue(prior["operation_id"])
			return
		}
		stamp := now()
		for i := range items {
			b := &items[i]
			b.Zone = c.str("time_zone")
			b.At = orString(boundary(b.At, mcpZone(b.Zone), false), stamp)
		}
		key = id()
		journal(t, l, c.user, c.str("idempotency_key"), hash, items, operation(key, c.name, (len(items)+49)/50))
	})
	out := c.resume(key)
	if out["status"] == "completed" {
		out["status"] = "created"
	}
	return out
}

// Read the checkpoint under the writer lock for every step. Even concurrent
// retries cannot advance a batch twice. Persist receipts in the same commit.
func (c *command) resume(key string) M {
	var out M
	for {
		notices := map[ledger]int64{}
		stop := false
		c.tx(func(t *store.Tx) {
			l, r, raw := c.loadOp(t, key, true)
			out = r
			if r["status"] == "completed" {
				stop = true
				return
			}
			require(r["kind"] == "create_transactions", 409)
			var items []createArgs
			check(json.Unmarshal([]byte(raw), &items))
			step := number(r["completed_steps"], 0)
			ids := []string{}
			var cursor int64
			exec(t, "SAVEPOINT mcp_chunk")
			// Roll back the entire chunk on a failed projection, preserving
			// previous successful chunks and never including SQL errors in the API.
			err := attemptStep(func() {
				for _, b := range items[step*50 : min(len(items), (step+1)*50)] {
					k, n := c.create(t, l, b, notices)
					ids = append(ids, k)
					cursor = n
				}
			})
			if err != nil {
				exec(t, "ROLLBACK TO mcp_chunk")
				clear(notices)
				out["status"] = "failed"
				if step > 0 {
					out["status"] = "partial"
				}
				out["error"] = M{"step": step, "code": "write_failed", "retryable": true}
				stop = true
			} else {
				out["error"] = nil
				results := r["results"].([]any)
				out["results"] = append(results, M{"created_sync_ids": ids, "ledger_id": l.external, "new_change_id": cursor, "server_timestamp": now()})
				all := r["sync_ids"].([]any)
				for _, k := range ids {
					all = append(all, k)
				}
				out["sync_ids"] = all
				out["completed_steps"] = step + 1
				stop = len(all) == len(items)
				out["status"] = "running"
				if stop {
					out["status"] = "completed"
				}
			}
			exec(t, "RELEASE mcp_chunk")
			out["ledger_id"] = l.external
			out["ledger"] = l.name
			out["created_count"] = len(out["sync_ids"].([]any))
			// Finished batches replay from the receipt. Release the duplicate
			// transaction payload only in the same commit as the final checkpoint.
			exec(t, "UPDATE mcp_operations SET result=?,plan=CASE WHEN ? THEN 'null' ELSE plan END WHERE id=?", encoded(out), out["status"] == "completed", key)
		})
		for l, n := range notices {
			c.broadcast(l, n)
		}
		if stop {
			return out
		}
	}
}
func attemptStep(fn func()) (err error) {
	defer func() {
		if v := recover(); v != nil {
			var ok bool
			err, ok = v.(error)
			if !ok {
				panic(v)
			}
		}
	}()
	fn()
	return nil
}
func checkRevision(t *store.Tx, l ledger, key string, want any) int64 {
	var n int64
	check(t.QueryRow("SELECT source_change_id FROM read_tx_projection WHERE ledger_id=? AND sync_id=?", l.id, key).Scan(&n))
	require(want == nil || int64(number(want, 0)) == n, 409)
	return n
}
func (c *command) changeTransaction() any {
	remove := c.name == "delete_transaction"
	if remove && !c.confirmed() {
		return confirmation()
	}
	key := c.str("sync_id")
	if c.str("ledger_id") == "" {
		c.view(func(t *store.Tx) {
			var ext string
			var count int
			check(t.QueryRow("SELECT coalesce(min(l.external_id),''),count(*) FROM read_tx_projection r JOIN ledgers l ON l.id=r.ledger_id JOIN ledger_members m ON m.ledger_id=l.id WHERE m.user_id=? AND r.sync_id=?", c.user.uid, key).Scan(&ext, &count))
			require(count == 1, 409)
			c.args["ledger_id"] = ext
		})
	}
	return c.write(func(t *store.Tx, l ledger, notices map[ledger]int64) any {
		return c.mutate(t, l, notices, key, remove)
	})
}
func (c *command) mutate(t *store.Tx, l ledger, notices map[ledger]int64, key string, remove bool) M {
	checkRevision(t, l, key, c.args["expected_revision"])
	d := delta{Entity: "transaction", ID: key, Action: "delete"}
	var patch M
	if !remove {
		d.Action = "upsert"
		old, e := t.Transaction(l.id, key)
		check(e)
		base := M{}
		for i, k := range strings.Split(mobileFields, ",") {
			if old[fields[i]] != nil {
				base[k] = old[fields[i]]
			}
		}
		patch = subset(c.args, "note amount tx_type exclude_from_stats exclude_from_budget native_amount")
		for k, v := range patch {
			if v == nil {
				delete(patch, k)
			}
		}
		if c.str("happened_at") != "" {
			patch["happened_at"] = boundary(c.str("happened_at"), mcpZone(c.str("time_zone")), false)
		}
		if c.str("currency") != "" {
			patch["currency_code"] = strings.ToUpper(c.str("currency"))
		}
		if base["native_amount"] != nil && patch["amount"] != nil && patch["native_amount"] == nil {
			patch["native_amount"] = base["native_amount"].(float64) * patch["amount"].(float64) / base["amount"].(float64)
		}
		data := sharedResources(t, l)
		kind := orString(c.str("tx_type"), textValue(base["tx_type"]))
		for _, prefix := range []string{"category", "account", "from_account", "to_account"} {
			table, k := "accounts", ""
			if prefix == "category" {
				table, k = "categories", kind
			}
			if entry := matchEntry(data[table].([]M), c.str(prefix+"_id"), c.str(prefix), k); entry != nil {
				require(l.role == "owner" || entry["hidden"] != true && entry["exclude_from_total"] != true, 403)
				patch[prefix+"_id"], patch[prefix+"_name"] = entry["sync_id"], entry["name"]
				if k != "" {
					patch["category_kind"] = k
				}
			}
		}
		if kind == "transfer" {
			from := orString(textValue(patch["from_account_id"]), textValue(base["from_account_id"]))
			to := orString(textValue(patch["to_account_id"]), textValue(base["to_account_id"]))
			require(from != "" && to != "" && from != to, 422)
			require(matchEntry(data["accounts"].([]M), from, "", "")["currency"] == matchEntry(data["accounts"].([]M), to, "", "")["currency"], 422)
		}
		if c.args["tags"] != nil {
			patch["tags"] = c.args["tags"]
			patch["tag_ids"] = []string{}
			known := map[string]string{}
			for _, tag := range data["tags"].([]M) {
				known[textValue(tag["name"])] = textValue(tag["sync_id"])
			}
			check((batchInput{existingOnly: true}).annotate(patch, known, l, func(x delta) error { c.apply(t, l, x, notices); return nil }))
		}
		if c.args["attachments"] != nil {
			var files []string
			decode(c.args["attachments"], &files)
			patch["attachments"] = resolveFiles(t, l, files)
		}
	}
	check(editTransaction(t, l, &d, patch, false))
	n := c.apply(t, l, d, notices)
	if remove {
		exec(t, "DELETE FROM mcp_sources WHERE ledger_id=? AND sync_id=?", l.id, key)
	}
	out := operation(id(), c.name, 1)
	out["completed_steps"] = 1
	out["status"] = "completed"
	out["sync_ids"] = []string{key}
	out["results"] = []M{{"entity_id": key, "new_change_id": n, "ledger_id": l.external}}
	journal(t, l, c.user, "", "", nil, out)
	out["status"] = "updated"
	if remove {
		out["status"] = "deleted"
	}
	out["sync_id"] = key
	out["ledger_id"] = l.external
	out["revision"] = n
	return out
}
