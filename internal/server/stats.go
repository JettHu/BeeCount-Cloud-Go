package server

import (
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"net/url"
	"strconv"
	"time"
)

func periodBounds(q url.Values, day int) M {
	scope := q.Get("scope")
	if scope == "" {
		scope = "month"
	}
	out := M{"scope": scope, "start_at": nil, "end_at": nil, "period": nil}
	if scope == "all" {
		return out
	}
	require(scope == "month" || scope == "year", 422)
	offset := 0
	if q.Has("tz_offset_minutes") {
		n, e := strconv.Atoi(q.Get("tz_offset_minutes"))
		require(e == nil && n >= -720 && n <= 840, 422)
		offset = n
	}
	zone := time.FixedZone("", offset*60)
	day = min(28, max(1, day))
	period := q.Get("period")
	layout, months := "2006-01", 1
	if scope == "year" {
		layout, months = "2006", 12
	}
	if period == "" {
		today := time.Now().In(zone)
		if today.Day() < day {
			today = today.AddDate(0, -1, 0)
		}
		period = today.Format(layout)
	}
	start, e := time.ParseInLocation(layout, period, zone)
	require(e == nil, 400)
	start = start.AddDate(0, 0, day-1)
	out["start_at"] = start.UTC().Format(time.RFC3339)
	out["end_at"] = start.AddDate(0, months, 0).UTC().Format(time.RFC3339)
	out["period"] = period
	return out
}
func memberStats(t *store.Tx, l ledger, q url.Values) M {
	var day int
	check(t.QueryRow("SELECT month_start_day FROM ledgers WHERE id=?", l.id).Scan(&day))
	out := periodBounds(q, day)
	out["ledger_id"], out["ledger_currency"] = l.external, l.currency
	rows, e := t.Query(`WITH totals AS (
 SELECT created_by_user_id AS uid,
 sum(CASE WHEN tx_type='income' THEN coalesce(native_amount,amount) ELSE 0 END) AS income,
 sum(CASE WHEN tx_type='expense' THEN coalesce(native_amount,amount) ELSE 0 END) AS expense,count(*) AS n
 FROM read_tx_projection WHERE ledger_id=?1 AND exclude_from_stats=0 AND tx_type IN ('income','expense')
 AND (?2 IS NULL OR (datetime(happened_at)>=datetime(?2) AND datetime(happened_at)<datetime(?3))) GROUP BY created_by_user_id
 ), actors AS (SELECT user_id FROM ledger_members WHERE ledger_id=?1 UNION SELECT uid FROM totals)
 SELECT u.id,u.email,p.display_name,coalesce(m.role,'removed'),coalesce(income,0),coalesce(expense,0),coalesce(n,0),coalesce(p.avatar_version,0)
 FROM actors a JOIN users u ON u.id=a.user_id LEFT JOIN user_profiles p ON p.user_id=u.id
 LEFT JOIN ledger_members m ON m.user_id=u.id AND m.ledger_id=?1 LEFT JOIN totals ON totals.uid=u.id
 ORDER BY 6 DESC,5 DESC,7 DESC,1`, l.id, out["start_at"], out["end_at"])
	check(e)
	defer rows.Close()
	items := []M{}
	for rows.Next() {
		var user, email, role string
		var name *string
		var income, expense float64
		var n, version int
		check(rows.Scan(&user, &email, &name, &role, &income, &expense, &n, &version))
		items = append(items, M{"user_id": user, "email": email, "display_name": name, "role": role, "avatar_url": avatarURL(user, version), "avatar_version": version, "income_total": income, "expense_total": expense, "tx_count": n})
	}
	check(rows.Err())
	out["items"] = items
	return out
}

func monthStart(p M) any {
	if p["monthStartDay"] == nil {
		return nil
	}
	day, ok := p["monthStartDay"].(float64)
	require(ok && day >= 1 && day <= 28 && day == float64(int(day)), 422)
	return int(day)
}
