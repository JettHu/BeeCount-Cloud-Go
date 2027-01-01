package server

import (
	"cmp"
	"encoding/json"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/report"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"strconv"
	"strings"
	"time"
)

func (q *request) annualStory() (any, error) {
	q.w.Header().Set("Cache-Control", "private, no-store")
	p := q.r.URL.Query()
	var absent []string
	for _, name := range []string{"year", "zone"} {
		if !p.Has(name) {
			absent = append(absent, name)
		}
	}
	if len(absent) > 0 {
		return nil, missing("query", nil, absent...)
	}
	year, e := strconv.Atoi(p.Get("year"))
	require(e == nil && year >= 1901 && year <= 9997, 422)
	name := p.Get("zone")
	require(name != "" && name != "Local" && len(name) <= 80, 422)
	zone, e := time.LoadLocation(name)
	require(e == nil, 422)
	preview, e := strconv.ParseBool(cmp.Or(p.Get("preview"), "false"))
	require(e == nil, 422)
	var out any = json.RawMessage("null")
	q.view(func(t *store.Tx) {
		l, ok := findLedger(t, q.param("ledger_external_id"), q.u.uid)
		require(ok, 404)
		day, e := t.ReportDay(q.u.uid, l.external)
		check(e)
		currency := strings.ToUpper(l.currency)
		require(len(currency) == 3 && currencyCode.MatchString(currency), 422)
		y := report.NewYear(year, day, zone, currency, time.Now())
		if !y.End.After(y.Begin) || preview && !y.Full {
			return
		}
		var cats report.Categories
		start := y.Begin
		fields := "happened_at"
		if !preview {
			start = start.AddDate(-1, 0, 0)
			cats, e = t.Categories(q.u.uid, l.external)
			check(e)
			fields += ",tx_type,coalesce(native_amount,amount),native_amount IS NULL AND coalesce(nullif(upper(currency_code),''),?)<>?,coalesce(category_sync_id,''),coalesce(category_name,''),coalesce(category_kind,tx_type)"
		}
		args := []any{}
		if !preview {
			args = append(args, currency, currency)
		}
		args = append(args, l.id, start.AddDate(0, 0, -2).Format(time.DateOnly), y.End.AddDate(0, 0, 2).Format(time.DateOnly))
		rows, e := t.Query("SELECT "+fields+" FROM read_tx_projection WHERE ledger_id=? AND happened_at>=? AND happened_at<? AND exclude_from_stats=0 AND tx_type IN ('income','expense')", args...)
		check(e)
		defer rows.Close()
		for rows.Next() {
			var stamp, kind, cid, label, catKind string
			var amount float64
			var missing bool
			if preview {
				check(rows.Scan(&stamp))
			} else {
				check(rows.Scan(&stamp, &kind, &amount, &missing, &cid, &label, &catKind))
				cat, ok := cats[report.CategoryKey{Owner: l.owner, Key: cid}]
				if !ok {
					cat = cats[report.CategoryKey{Owner: l.owner, Kind: catKind, Key: label}]
				}
				parent := cats[report.CategoryKey{Owner: l.owner, Key: cat.Parent}]
				label = cmp.Or(parent.Name, cat.Name, label)
			}
			stamp = strings.Replace(stamp, " ", "T", 1)
			at, e := time.Parse(time.RFC3339Nano, stamp)
			if e != nil {
				at, e = time.Parse("2006-01-02T15:04:05", stamp)
			}
			if e != nil {
				at, e = time.Parse(time.DateOnly, stamp)
			}
			require(e == nil, 422)
			require(y.Add(at, kind == "expense", amount, missing, label) == nil, 422)
		}
		check(rows.Err())
		if y.Entries == 0 {
			return
		}
		if preview {
			out = M{"active": y.Active, "entries": y.Entries}
		} else {
			out = y.Result()
		}
	})
	return out, nil
}
