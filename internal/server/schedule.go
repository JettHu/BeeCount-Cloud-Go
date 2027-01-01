package server

import (
	"encoding/json"
	"math"
	"sort"
	"time"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/schedule"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

func localTime(v any, loc *time.Location) time.Time {
	raw, _ := v.(string)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02"} {
		if d, e := time.ParseInLocation(layout, raw, loc); e == nil {
			return d.In(loc)
		}
	}
	panic(problem(422))
}
func parseCalendar(rule M) schedule.Calendar {
	tz, _ := rule["time_zone"].(string)
	loc, e := time.LoadLocation(tz)
	require(e == nil && tz != "", 422)
	a := localTime(rule["starts_at"], loc)
	freq, _ := rule["frequency"].(string)
	policy, _ := rule["dst_policy"].(string)
	if policy == "" {
		policy = "skip"
	}
	require(policy == "skip" || policy == "first" || policy == "second", 422)
	c := schedule.Calendar{Anchor: a, Frequency: freq, Policy: policy, Interval: number(rule["interval"], 1), Month: number(rule["month_of_year"], int(a.Month())), Day: number(rule["day_of_month"], a.Day()), Weekday: number(rule["day_of_week"], (int(a.Weekday())+6)%7+1)}
	require(c.Interval >= 1 && c.Interval <= 365 && c.Month >= 1 && c.Month <= 12 && c.Day >= 1 && c.Day <= 31 && c.Weekday >= 1 && c.Weekday <= 7, 422)
	require(freq == "monthly" || freq == "weekly" || freq == "daily" || freq == "yearly", 422)
	if rule["ends_at"] != nil {
		c.End = localTime(rule["ends_at"], loc)
		if len(rule["ends_at"].(string)) == 10 {
			c.End = c.End.AddDate(0, 0, 1).Add(-time.Nanosecond)
		}
		require(!c.End.Before(a), 422)
	}
	return c
}

func reserve(t *store.Tx, l ledger, start, end time.Time) (total any, items any) {
	defer func() {
		if v := recover(); v != nil {
			if _, ok := v.(problem); !ok {
				panic(v)
			}
			total, items = nil, nil
		}
	}()
	rows, e := t.Query("SELECT status,data_json FROM rule_state WHERE ledger_id=? AND kind='recurring_rule' AND status IN ('active','executing')", l.id)
	check(e)
	defer rows.Close()
	sum := 0.0
	list := []M{}
	for rows.Next() {
		var status, raw string
		check(rows.Scan(&status, &raw))
		var data M
		if status == "executing" || json.Unmarshal([]byte(raw), &data) != nil {
			return nil, nil
		}
		rule, _ := data["rule"].(M)
		tx, _ := rule["transaction"].(M)
		if rule["enabled"] == false || tx["exclude_from_budget"] == true || tx["tx_type"] != nil && tx["tx_type"] != "expense" {
			continue
		}
		cal := parseCalendar(rule)
		i := number(data["next_index"], 0)
		for {
			j, d := cal.Next(i, start)
			if d.IsZero() || !d.Before(end) {
				break
			}
			amount, ok := tx["native_amount"].(float64)
			if !ok {
				if cur, _ := tx["currency"].(string); cur != "" && cur != l.currency {
					return nil, nil
				}
				amount, ok = tx["amount"].(float64)
			}
			if !ok || amount <= 0 {
				return nil, nil
			}
			sum += amount
			list = append(list, M{"name": rule["name"], "due_date": d.In(start.Location()).Format("2006-01-02"), "amount": amount})
			i = j + 1
		}
	}
	check(rows.Err())
	sort.SliceStable(list, func(i, j int) bool { return list[i]["due_date"].(string) < list[j]["due_date"].(string) })
	return math.Round(sum*1e8) / 1e8, list
}
