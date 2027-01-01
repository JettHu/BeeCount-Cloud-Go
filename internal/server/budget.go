package server

import (
	"math"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

func number(v any, defaultVal int) int {
	if v == nil {
		return defaultVal
	}
	n, ok := v.(float64)
	require(ok && float64(int(n)) == n, 422)
	return int(n)
}
func normalizeBudget(l ledger, key string, p M) M {
	kind := p["type"]
	cat, _ := p["categoryId"].(string)
	require(kind == "category" && cat != "" || kind == "total" && cat == "", 422)
	amount, ok := p["amount"].(float64)
	require(ok && amount > 0, 422)
	require(p["ledgerSyncId"] == nil || p["ledgerSyncId"] == l.external, 422)
	p["ledgerSyncId"], p["syncId"] = l.external, key
	day := number(p["startDay"], 1)
	require(day >= 1 && day <= 28, 422)
	p["startDay"] = day
	if p["enabled"] == nil {
		p["enabled"] = true
	}
	_, ok = p["enabled"].(bool)
	require(ok, 422)
	if p["period"] == nil {
		p["period"] = "monthly"
	}
	require(p["period"] == "monthly" || p["period"] == "yearly", 422)
	return p
}
func storeBudget(t *store.Tx, l ledger, p M, n int64) {
	exec(t, `INSERT INTO read_budget_projection(ledger_id,sync_id,user_id,budget_type,category_sync_id,amount,period,start_day,enabled,source_change_id)
 VALUES(?,?,?,?,?,?,?,?,?,?) ON CONFLICT(ledger_id,sync_id) DO UPDATE SET budget_type=excluded.budget_type,category_sync_id=excluded.category_sync_id,amount=excluded.amount,period=excluded.period,start_day=excluded.start_day,enabled=excluded.enabled,source_change_id=excluded.source_change_id`, l.id, p["syncId"], l.owner, p["type"], p["categoryId"], p["amount"], p["period"], p["startDay"], p["enabled"], n)
}
func budgetRows(t *store.Tx, l ledger, snapshot bool) []M {
	rows, e := t.Query(`SELECT b.sync_id,coalesce(b.budget_type,'total'),b.category_sync_id,c.name,coalesce(b.amount,0),coalesce(b.period,'monthly'),coalesce(b.start_day,1),b.enabled,coalesce((SELECT max(change_id) FROM sync_changes WHERE ledger_id=b.ledger_id),0)
 FROM read_budget_projection b LEFT JOIN user_category_projection c ON c.user_id=b.user_id AND c.sync_id=b.category_sync_id WHERE b.ledger_id=? ORDER BY b.sync_id DESC`, l.id)
	check(e)
	defer rows.Close()
	out := []M{}
	seen := map[string]bool{}
	for rows.Next() {
		var key, kind, period string
		var cat, name *string
		var amount float64
		var start int
		var enabled bool
		var cursor int64
		check(rows.Scan(&key, &kind, &cat, &name, &amount, &period, &start, &enabled, &cursor))
		if snapshot {
			m := M{"syncId": key, "type": kind, "amount": amount, "period": period, "enabled": enabled, "startDay": start, "ledgerSyncId": l.external}
			if cat != nil {
				m["categoryId"] = *cat
			}
			out = append(out, m)
			continue
		}
		k := kind
		if cat != nil {
			k += ":" + *cat
		}
		if seen[k] || kind == "category" && (cat == nil || *cat == "") {
			continue
		}
		seen[k] = true
		out = append(out, M{"id": key, "type": kind, "category_id": cat, "category_name": name, "amount": amount, "period": period, "start_day": start, "enabled": enabled, "ledger_id": l.external, "ledger_name": l.name, "last_change_id": cursor})
	}
	check(rows.Err())
	return out
}
func (s *server) budgets(u session, r *http.Request, path []string, b input) any {
	var out any
	notices := map[ledger]int64{}
	s.transaction(path[0] == "read" && r.Method == "GET", func(t *store.Tx) {
		l := lookupForRead(t, path[2], u.uid, r.Method == "GET")
		if path[0] == "read" && r.Method == "GET" {
			if len(path) == 4 {
				out = budgetRows(t, l, false)
				return
			}
			require(len(path) == 5 && path[4] == "usage", 404)
			out = budgetUsage(t, l, r.URL.Query(), time.Now())
			return
		}
		require(path[0] == "write" && (len(path) == 4 && r.Method == "POST" || len(path) == 5 && (r.Method == "PATCH" || r.Method == "DELETE")), 404)
		require(l.role == "owner" || l.role == "editor", 403)
		key := id()
		p := M{}
		if len(path) == 5 {
			key = path[4]
			for _, row := range budgetRows(t, l, true) {
				if row["syncId"] == key {
					p = row
					break
				}
			}
			require(len(p) > 0, 404)
			p["startDay"] = float64(p["startDay"].(int))
		}
		action := "upsert"
		if r.Method == "DELETE" {
			action = "delete"
			p = M{}
		} else {
			for k, v := range b.Raw {
				switch k {
				case "type", "period", "amount", "enabled":
					p[k] = v
				case "category_id":
					p["categoryId"] = v
				case "start_day":
					p["startDay"] = v
				}
			}
			var conflict bool
			check(t.QueryRow("SELECT EXISTS(SELECT 1 FROM read_budget_projection WHERE ledger_id=? AND sync_id<>? AND budget_type=? AND category_sync_id IS ?)", l.id, key, p["type"], p["categoryId"]).Scan(&conflict))
			ensure(!conflict, 400, "total budget already exists or duplicate category budget")
		}
		res := applyDelta(t, u.uid, u.device, delta{Ledger: l.external, Entity: "budget", ID: key, Action: action, Payload: p, Updated: now(), LocalWrite: true}, notices)
		require(res.Status == "accepted", 409)
		out = M{"ledger_id": l.external, "entity_id": key, "new_change_id": res.ID, "base_change_id": b.Base, "server_timestamp": now(), "idempotency_replayed": false}
	})
	for l, n := range notices {
		s.broadcast(l, n)
	}
	return out
}
func usagePeriod(t *store.Tx, l ledger, q url.Values, clock time.Time) (time.Time, time.Time) {
	var day int
	check(t.QueryRow("SELECT month_start_day FROM ledgers WHERE id=?", l.id).Scan(&day))
	zone := time.UTC
	if q.Has("tz_offset_minutes") {
		offset, e := strconv.Atoi(q.Get("tz_offset_minutes"))
		require(e == nil && offset >= -720 && offset <= 840, 422)
		zone = time.FixedZone("", offset*60)
	}
	if tz := q.Get("time_zone"); tz != "" {
		loc, e := time.LoadLocation(tz)
		require(e == nil, 422)
		zone = loc
	}
	local := clock.In(zone)
	start := time.Date(local.Year(), local.Month(), min(28, max(1, day)), 0, 0, 0, 0, zone)
	if local.Before(start) {
		start = start.AddDate(0, -1, 0)
	}
	return start, start.AddDate(0, 1, 0)
}
func budgetUsage(t *store.Tx, l ledger, q url.Values, clock time.Time) M {
	start, end := usagePeriod(t, l, q, clock)
	items := []M{}
	for _, b := range budgetRows(t, l, false) {
		var used float64
		check(t.QueryRow(`WITH RECURSIVE cats(id) AS (SELECT ?1 UNION SELECT c.sync_id FROM user_category_projection c JOIN cats ON c.parent_sync_id=cats.id WHERE c.user_id=?2)
 SELECT coalesce(sum(coalesce(native_amount,amount)),0) FROM read_tx_projection WHERE ledger_id=?3 AND tx_type='expense' AND exclude_from_budget=0 AND datetime(happened_at)>=datetime(?4) AND datetime(happened_at)<datetime(?5) AND (?1 IS NULL OR category_sync_id IN (SELECT id FROM cats))`, b["category_id"], l.owner, l.id, start.UTC().Format(time.RFC3339), end.UTC().Format(time.RFC3339)).Scan(&used))
		scale := 100.0
		switch l.currency {
		case "JPY", "KRW", "VND":
			scale = 1
		case "KWD", "BHD", "OMR":
			scale = 1000
		}
		items = append(items, M{"budget_id": b["id"], "used": math.Abs(math.Round(used*scale) / scale)})
	}
	out := M{"items": items}
	if q.Get("include_recurring") == "true" {
		out["period_start"], out["period_end"] = start.UTC().Format(time.RFC3339), end.UTC().Format(time.RFC3339)
		out["recurring_reserve"], out["recurring_reserve_items"] = reserve(t, l, start, end)
	}
	return out
}
