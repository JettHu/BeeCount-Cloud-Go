package server

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/schedule"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

func (r *workflowRecord) advance(c schedule.Calendar, i int, from time.Time) []string {
	index, d := c.Next(i, from)
	r.Data["next_index"] = float64(index)
	r.Next = nil
	if d.IsZero() {
		r.Status = "completed"
		return []string{}
	}
	stamp := d.UTC().Format(time.RFC3339Nano)
	r.Next = &stamp
	return c.Preview(index)
}
func ruleList(t *store.Tx, l ledger, user string) M {
	rows, e := t.Query(selectRule+"AND ledger_id=? AND status!='deleted' ORDER BY created_at,id", l.id)
	check(e)
	defer rows.Close()
	list := []M{}
	for rows.Next() {
		r := readRecord(rows)
		var m M
		check(json.Unmarshal([]byte(encoded(r)), &m))
		m["can_edit"] = r.User == user && l.role != "viewer"
		m["next_local"] = nil
		m["last_generated_local_date"] = r.Data["last_local_generated_date"]
		rule, _ := r.Data["rule"].(M)
		tz, _ := rule["time_zone"].(string)
		if r.Next != nil {
			if d, e := time.Parse(time.RFC3339Nano, *r.Next); e == nil {
				if loc, e := time.LoadLocation(tz); e == nil {
					m["next_local"] = d.In(loc).Format(time.RFC3339)
				}
			}
		}
		list = append(list, m)
	}
	check(rows.Err())
	return M{"items": list, "can_create": l.role != "viewer", "scheduler_enabled": true, "tag_ids_supported": true, "time_zone": "UTC"}
}
func (s *server) rules(u session, ext string, b M, write bool) any {
	var result any
	s.transaction(!write, func(t *store.Tx) {
		l, found := findLedger(t, ext, u.uid)
		ensure(found, 404, "Ledger not found")
		if !write {
			result = ruleList(t, l, u.uid)
			return
		}
		require(l.role != "viewer", 403)
		action, _ := b["action"].(string)
		key, _ := b["record_id"].(string)
		ensure(b["migrate"] != true, 422, "Local history migration is unavailable")
		var r *workflowRecord
		if action == "create" {
			client, _ := b["client_id"].(string)
			require(uuidPattern.MatchString(client), 422)
			hash := digest(encoded(b["data"]))
			prior := readRecord(t.QueryRow(selectRule+"AND user_id=? AND ledger_id=? AND json_extract(data_json,'$.client_id')=?", u.uid, l.id, client))
			if prior != nil {
				require(prior.Data["creation_hash"] == hash, 409)
				result = prior
				return
			}
			r = &workflowRecord{ID: id(), Ledger: l.id, Kind: "recurring_rule", User: u.uid, Status: "active", Data: M{"client_id": client, "creation_hash": hash, "execution_owner": "cloud", "executed_count": float64(0)}}
		} else {
			require(uuidPattern.MatchString(key) && number(b["expected_revision"], 0) > 0, 422)
			r = readRecord(t.QueryRow(selectRule+"AND id=? AND ledger_id=? AND status!='deleted'", key, l.id))
			require(r != nil, 404)
			require(r.User == u.uid, 403)
			require(r.Revision == number(b["expected_revision"], 0), 409)
		}
		dates := []string{}
		switch action {
		case "create", "update":
			rule, _ := b["data"].(M)
			tx, _ := rule["transaction"].(M)
			amount, _ := tx["amount"].(float64)
			name, _ := rule["name"].(string)
			require(strings.TrimSpace(name) != "" && amount > 0, 422)
			if tx["tx_type"] == nil {
				tx["tx_type"] = "expense"
			}
			require(tx["tx_type"] == "expense" || tx["tx_type"] == "income" || tx["tx_type"] == "transfer", 422)
			if tx["tx_type"] == "transfer" {
				require(tx["from_account_id"] != nil && tx["to_account_id"] != nil && tx["from_account_id"] != tx["to_account_id"], 422)
			}
			for k, v := range (M{"interval": float64(1), "enabled": true, "allow_backfill": false, "dst_policy": "skip"}) {
				if rule[k] == nil {
					rule[k] = v
				}
			}
			c := parseCalendar(rule)
			r.Data["rule"] = rule
			r.Data["anchor_local"] = c.Anchor.Format(time.RFC3339)
			from := time.Now()
			if rule["allow_backfill"] == true {
				from = time.Time{}
			}
			if last, ok := r.Data["last_due_at"].(string); ok {
				prev := localTime(last, c.Anchor.Location())
				if !prev.Before(from) {
					from = prev.Add(time.Second)
				}
			}
			r.Status = "active"
			dates = r.advance(c, 0, from)
			if rule["enabled"] == false {
				r.Status = "paused"
				r.Next = nil
			}
		case "pause", "delete":
			r.Status = map[string]string{"pause": "paused", "delete": "deleted"}[action]
			r.Next = nil
		case "resume":
			rule := r.Data["rule"].(M)
			rule["enabled"] = true
			r.Status = "active"
			dates = r.advance(parseCalendar(rule), number(r.Data["next_index"], 0), time.Now())
		default:
			panic(problem(422))
		}
		rule := r.Data["rule"].(M)
		if b["confirm"] != true {
			result = M{"status": "confirmation_required", "next_occurrences": dates, "local_transactions": M{}, "deleted_transactions": []any{}, "reviewed_mapping": nil, "execution_owner": "cloud", "backfill": rule["allow_backfill"], "dst_policy": rule["dst_policy"]}
			return
		}
		r.Revision++
		r.save(t)
		result = struct {
			*workflowRecord
			Dates []string `json:"next_occurrences"`
		}{r, dates}
	})
	return result
}

// Advance the cursor and insert the transaction under the same SQLite lock.
func (s *server) postDue(key string, clock time.Time) {
	notices := map[ledger]int64{}
	s.tx(func(t *store.Tx) {
		r := readRecord(t.QueryRow(selectRule+"AND id=? AND status='active' AND next_due_at IS NOT NULL", key))
		if r == nil {
			return
		}
		var ext string
		check(t.QueryRow("SELECT external_id FROM ledgers WHERE id=?", r.Ledger).Scan(&ext))
		l, ok := findLedger(t, ext, r.User)
		if !ok || l.id != r.Ledger || l.role == "viewer" {
			return
		}
		var enabled bool
		check(t.QueryRow("SELECT is_enabled FROM users WHERE id=?", r.User).Scan(&enabled))
		if !enabled {
			return
		}
		rule := r.Data["rule"].(M)
		c := parseCalendar(rule)
		tx := rule["transaction"].(M)
		if rule["enabled"] == false {
			return
		}
		for j := 0; j < 32 && r.Next != nil; j++ {
			d := localTime(*r.Next, c.Anchor.Location())
			if d.After(clock) {
				break
			}
			i := number(r.Data["next_index"], 0)
			p := M{"type": tx["tx_type"], "amount": tx["amount"], "happenedAt": d.UTC().Format(time.RFC3339)}
			for src, dst := range map[string]string{"note": "note", "category_id": "categoryId", "category": "categoryName", "account_id": "accountId", "account": "accountName", "from_account_id": "fromAccountId", "to_account_id": "toAccountId", "currency": "currencyCode", "native_amount": "nativeAmount", "tag_ids": "tagIds", "exclude_from_budget": "excludeFromBudget", "exclude_from_stats": "excludeFromStats"} {
				if tx[src] != nil {
					p[dst] = tx[src]
				}
			}
			syncID := fmt.Sprintf("rule-%s-%s", r.ID, d.Format("20060102"))
			p["syncId"] = syncID
			res := applyDelta(t, r.User, "server-recurring", delta{Ledger: ext, Entity: "transaction", ID: syncID, Action: "upsert", Payload: p, Updated: now()}, notices)
			require(res.Status == "accepted", 409)
			r.Data["last_due_at"] = *r.Next
			r.Data["last_local_generated_date"] = d.Format("2006-01-02")
			r.Data["executed_count"] = float64(number(r.Data["executed_count"], 0) + 1)
			r.advance(c, i+1, time.Time{})
		}
		if len(notices) > 0 {
			r.save(t)
		}
	})
	for l, n := range notices {
		s.broadcast(l, n)
	}
}
func (s *server) sweep(clock time.Time) {
	s.draftImages.expire(clock)
	rows, e := s.reads.QueryContext(s.ctx, "SELECT id FROM rule_state WHERE kind='recurring_rule' AND status='active' AND datetime(next_due_at)<=datetime(?)", clock.UTC().Format(time.RFC3339))
	if e != nil {
		log.Print(e)
		return
	}
	var keys []string
	for rows.Next() {
		var key string
		if rows.Scan(&key) == nil {
			keys = append(keys, key)
		}
	}
	rows.Close()
	for _, k := range keys {
		func() {
			defer func() {
				if v := recover(); v != nil {
					log.Print("schedule deferred: ", v)
				}
			}()
			s.postDue(k, clock)
		}()
	}
}
