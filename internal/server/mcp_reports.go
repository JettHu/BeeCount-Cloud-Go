package server

import (
	"cmp"
	"encoding/json"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/fx"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/report"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

type reportArgs struct {
	Ledger string `json:"ledger_id,omitempty"`
	Scope  string `json:"scope,omitempty"`
	Period string `json:"period,omitempty"`
	Offset int    `json:"tz_offset_minutes,omitempty"`
}
type worthArgs struct {
	Zone   string `json:"time_zone,omitempty"`
	Ledger string `json:"ledger_id,omitempty"`
	Offset int    `json:"tz_offset_minutes,omitempty"`
	Base   string `json:"base_currency,omitempty"`
}

func registerReportTools(s *server, srv *mcp.Server) {
	tool(s, srv, "get_analytics_summary", "Income, expenses, balance and top expense categories. Specify ledger_id or use first ledger. Scope month (YYYY-MM), year (YYYY) or all.", analyticsTool)
	tool(s, srv, "get_member_stats", "Income and expenses by transaction creator. Requires ledger_id. Scope month (YYYY-MM), year (YYYY) or all.", membersTool)
	tool(s, srv, "get_net_worth_history", "Monthly balances for owned ledgers, by currency. Accepts an IANA time zone or fixed offset. Conversion uses current rates only.", worthTool)
}
func (b reportArgs) params() url.Values {
	require(b.Offset >= -720 && b.Offset <= 840, 422)
	return url.Values{"scope": {cmp.Or(b.Scope, "month")}, "period": {b.Period}, "tz_offset_minutes": {strconv.Itoa(b.Offset)}}
}
func membersTool(s *server, u session, b reportArgs) (any, error) {
	var out M
	s.view(func(t *store.Tx) { out = memberStats(t, lookup(t, b.Ledger, u.uid), b.params()) })
	return out, nil
}
func analyticsTool(s *server, u session, b reportArgs) (any, error) {
	var out M
	err := store.Within(s.ctx, s.reads, func(t *store.Tx) error {
		if b.Ledger == "" {
			if e := t.QueryRow("SELECT external_id FROM ledgers l JOIN ledger_members m ON l.id=m.ledger_id WHERE m.user_id=? ORDER BY l.created_at,l.id LIMIT 1", u.uid).Scan(&b.Ledger); e != nil {
				return e
			}
		}
		l := lookup(t, b.Ledger, u.uid)
		a, e := analytics(t, u.uid, l.external, b.params(), time.FixedZone("", b.Offset*60), time.Now())
		if e != nil {
			return e
		}
		ranks := []M{}
		for _, r := range a.Ranks[:min(10, len(a.Ranks))] {
			ranks = append(ranks, M{"category_id": r.ID, "name": r.Name, "total": r.Total, "tx_count": r.Count, "direct_total": r.Direct, "direct_tx_count": r.DirectCount, "sub_categories": r.Children})
		}
		out = M{"ledger": l.name, "ledger_id": l.external, "currency": l.currency, "scope": a.Range.Scope, "period": a.Range.Label, "income": a.Summary.Income, "expense": a.Summary.Expense, "balance": a.Summary.Balance, "transaction_count": a.Summary.Count, "top_categories": ranks, "series": a.Series, "anomaly_months": a.Anomalies, "range": a.Range, "calculation": M{"exclude_from_stats": true, "month_start_day": a.Range.Day, "tz_offset_minutes": b.Offset, "currency": "ledger base", "refund_policy": "income and expenses reported separately"}}
		return nil
	})
	return out, err
}

func worthTool(s *server, u session, b worthArgs) (any, error) {
	require(b.Offset >= -720 && b.Offset <= 840, 422)
	base := strings.ToUpper(strings.TrimSpace(b.Base))
	require(base == "" || fx.Valid(base), 422)
	var out M
	s.view(func(t *store.Tx) {
		ids, revision := personalBooks(t, u.uid, b.Ledger)
		if base == "" {
			check(t.QueryRow("SELECT coalesce((SELECT upper(trim(primary_currency)) FROM user_profiles WHERE user_id=?),'')", u.uid).Scan(&base))
		}
		accounts, e := t.Balances(u.uid, b.Ledger, fx.Quote{})
		check(e)
		groups := map[string]map[string]*report.Account{}
		for id, a := range accounts {
			if groups[a.Currency] == nil {
				groups[a.Currency] = map[string]*report.Account{}
			}
			a.Rate = 1
			groups[a.Currency][id] = a
		}
		codes := slices.Sorted(maps.Keys(groups))
		if base == "" && len(codes) == 1 {
			base = codes[0]
		}
		rates := map[string]float64{base: 1}
		var raw string
		check(t.QueryRow("SELECT coalesce((SELECT quotes FROM fx_latest WHERE base=?),'{}')", base).Scan(&raw))
		var quote fx.Quote
		check(json.Unmarshal([]byte(raw), &quote.Rates))
		missing := []string{}
		histories := map[string]*report.History{}
		loc := time.FixedZone("", b.Offset*60)
		if b.Zone != "" || b.Offset == 0 {
			loc = mcpZone(b.Zone)
		}
		for _, code := range codes {
			histories[code] = report.NewHistory(groups[code], loc)
			if code == base {
				continue
			}
			var manual float64
			check(t.QueryRow("SELECT coalesce((SELECT CAST(rate AS REAL) FROM manual_rates WHERE user_id=? AND base_currency=? AND quote_currency=? AND CAST(rate AS REAL)>0 ORDER BY source_change_id DESC,sync_id DESC LIMIT 1),0)", u.uid, base, code).Scan(&manual))
			if manual > 0 && manual <= 1e50 {
				rates[code] = manual
			} else if v, ok := fx.Inverse(quote.Rates[code]); ok {
				rates[code] = v
			} else {
				missing = append(missing, code)
			}
		}
		personalRows(t, u.uid, b.Ledger, func(row report.Row) {
			for _, h := range histories {
				h.Add(row)
			}
		})
		clock := time.Now()
		for _, h := range histories {
			h.Finish(clock)
		}
		original, converted := []M{}, []M{}
		complete := base != "" && len(missing) == 0
		if len(codes) > 0 {
			for i, m := range histories[codes[0]].Series {
				by := M{}
				var assets, debt float64
				for _, code := range codes {
					v := histories[code].Series[i]
					by[code] = M{"assets": v.Assets, "liabilities": -v.Debts, "net_worth": v.Net}
					assets += v.Assets * rates[code]
					debt -= v.Debts * rates[code]
				}
				original = append(original, M{"bucket": m.Bucket, "by_currency": by})
				if complete {
					converted = append(converted, M{"bucket": m.Bucket, "assets": assets, "liabilities": debt, "net_worth": assets - debt})
				}
			}
		}
		out = M{"series": converted, "series_by_currency": original, "currency": base, "multi_currency": len(codes) > 1, "missing_conversion_currencies": missing, "conversion_complete": complete, "conversion_policy": "Current configured or cached rates only", "coverage": M{"ledger_ids": ids, "opening_balance_effective_date": "Legacy opening balances are undated", "partial": b.Ledger != ""}, "revision": revision, "liability_convention": "positive debts"}
	})
	return out, nil
}
