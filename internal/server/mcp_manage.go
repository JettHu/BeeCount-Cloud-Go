package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"net/http"
	"strings"
)

func (c *command) manage() any {
	kind := strings.TrimPrefix(c.name, "manage_")
	action := c.str("action")
	data, _ := c.args["data"].(M)
	if c.name == "create_category" {
		kind = "category"
		action = "create"
		data = c.args
		data["kind"] = orString(c.str("kind"), "expense")
	}
	if c.name == "update_budget" {
		kind = "budget"
		action = "update"
		data = c.args
		var ext string
		check(c.reads.QueryRowContext(c.ctx, "SELECT l.external_id FROM read_budget_projection b JOIN ledgers l ON b.ledger_id=l.id WHERE b.sync_id=? AND l.user_id=?", c.str("budget_id"), c.user.uid).Scan(&ext))
		c.args["ledger_id"] = ext
	}
	require(action == "create" || action == "update" || action == "delete", 422)
	if action == "delete" && !c.confirmed() {
		return confirmation()
	}
	if kind == "ledger" && action == "create" {
		r, _ := http.NewRequestWithContext(c.ctx, "POST", "/ledgers", nil)
		r.Header.Set("Idempotency-Key", c.str("idempotency_key"))
		raw := M{"ledger_id": c.str("ledger_id"), "data": data}
		result, e := c.edit(r, []string{"write", "ledgers"}, input{Ledger: c.str("ledger_id"), Name: textValue(data["ledger_name"]), Currency: orString(textValue(data["currency"]), "CNY"), Raw: raw}, c.user)
		check(e)
		return result
	}
	return c.write(func(t *store.Tx, l ledger, notices map[ledger]int64) any {
		require(l.role == "owner", 403)
		hash := digest(encoded([]any{c.name, c.args}))
		if prior := previous(t, l, c.user, c.str("idempotency_key"), hash); prior != nil {
			return prior
		}
		key := c.str(kind + "_id")
		if action == "create" {
			key = id()
		}
		require(key != "", 422)
		d := delta{ID: key, Entity: kind, Action: "upsert", Payload: M{}}
		if action == "delete" {
			d.Action = "delete"
		}
		var n int64
		switch kind {
		case "ledger":
			if action == "delete" {
				n = removeLedger(t, l, c.user.uid, c.user.device, now())
				notices[l] = n
			} else {
				var day int
				check(t.QueryRow("SELECT month_start_day FROM ledgers WHERE id=?", l.id).Scan(&day))
				currency := strings.ToUpper(orString(textValue(data["currency"]), l.currency))
				require(currencyCode.MatchString(currency), 422)
				day = number(data["month_start_day"], day)
				require(day >= 1 && day <= 28, 422)
				d.Payload = M{"ledgerName": orString(textValue(data["ledger_name"]), l.name), "currency": currency, "monthStartDay": float64(day)}
			}
		case "budget":
			p := M{"syncId": key}
			if action != "create" {
				var existing M
				for _, v := range budgetRows(t, l, true) {
					if v["syncId"] == key {
						existing = v
						break
					}
				}
				require(existing != nil, 404)
				p = existing
				p["startDay"] = float64(p["startDay"].(int))
			}
			if action != "delete" {
				for _, k := range []string{"amount", "type", "period", "enabled"} {
					if data[k] != nil {
						p[k] = data[k]
					}
				}
				if v, ok := data["category_id"]; ok {
					p["categoryId"] = v
				}
				var conflict bool
				check(t.QueryRow("SELECT EXISTS(SELECT 1 FROM read_budget_projection WHERE ledger_id=? AND sync_id<>? AND budget_type=? AND category_sync_id IS ?)", l.id, key, p["type"], p["categoryId"]).Scan(&conflict))
				require(!conflict, 409)
				d.Payload = p
			}
		default:
			editResource(t, l, &d, data, action == "create")
		}
		if n == 0 {
			n = c.apply(t, l, d, notices)
		}
		result := M{"ledger_id": l.external, "entity_id": key, "base_change_id": 0, "new_change_id": n, "server_timestamp": now(), "idempotency_replayed": false}
		if c.name == "create_category" {
			return M{"sync_id": key, "name": data["name"], "kind": data["kind"], "_meta": result}
		}
		if c.name == "update_budget" {
			return M{"sync_id": key, "amount": data["amount"], "_meta": result}
		}
		label := map[string]string{"ledger": "ledger", "budget": "budgets", "category": "categories", "account": "accounts", "tag": "tags"}[kind]
		out := operation(id(), action+"_"+label, 1)
		out["results"] = []M{result}
		out["sync_ids"] = []string{key}
		out["completed_steps"] = 1
		out["status"] = "completed"
		if !(kind == "ledger" && action == "delete") {
			journal(t, l, c.user, c.str("idempotency_key"), hash, nil, out)
		}
		return out
	})
}

func (c *command) changes() any {
	var result M
	c.view(func(t *store.Tx) {
		l := c.book(t, false)
		after := 0
		scope := digest(encoded([]string{"changes", c.user.uid, l.id, l.owner, l.role}))
		if token := c.str("cursor"); token != "" {
			raw, e := base64.RawURLEncoding.DecodeString(token)
			require(e == nil && len(raw) > sha256.Size && json.Unmarshal(raw[:len(raw)-sha256.Size], &after) == nil && after >= 0 && hmac.Equal([]byte(pageToken(c.key, scope, after)), []byte(token)), 422)
		}
		limit := max(1, min(500, number(c.args["limit"], 100)))
		rows, e := t.Query(`SELECT change_id,entity_type,entity_sync_id,action,payload_json,updated_at FROM sync_changes WHERE change_id>? AND (ledger_id=? OR (scope='user' AND user_id=?)) AND entity_type IN ('transaction','ledger','budget','account','category','tag') ORDER BY change_id LIMIT ?`, after, l.id, l.owner, limit+1)
		check(e)
		defer rows.Close()
		items := []M{}
		more := false
		for rows.Next() {
			if len(items) == limit {
				more = true
				break
			}
			var kind, key, action, p, stamp string
			check(rows.Scan(&after, &kind, &key, &action, &p, &stamp))
			body := objectJSON(p)
			if kind == "account" && l.owner != c.user.uid {
				body = subset(body, "syncId name type currency hidden excludeFromTotal")
				body["initialBalance"] = 0
			}
			items = append(items, M{"change_id": after, "entity_type": kind, "sync_id": key, "action": action, "payload": body, "updated_at": stamp})
		}
		check(rows.Err())
		result = M{"items": items, "has_more": more, "next_cursor": pageToken(c.key, scope, after)}
	})
	return result
}
