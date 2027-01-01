package store

import (
	"cmp"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/fx"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/report"
	"strconv"
	"strings"
	"time"
)

// Narrow by membership before reading transactions or owner-specific categories.
const visibleBooks = `SELECT l.id,l.user_id,l.month_start_day FROM ledgers l JOIN ledger_members m ON m.ledger_id=l.id
 WHERE m.user_id=?1 AND (?2='' OR l.external_id=?2)
 AND coalesce((SELECT action FROM sync_changes WHERE ledger_id=l.id AND entity_type='ledger_snapshot' ORDER BY change_id DESC LIMIT 1),'')!='delete'`

func (t *Tx) ReportDay(user, ext string) (int, error) {
	var day int
	e := t.QueryRow("SELECT CASE WHEN count(*)=1 THEN max(month_start_day) ELSE 1 END FROM ("+visibleBooks+")", user, ext).Scan(&day)
	return min(28, max(1, day)), e
}
func (t *Tx) Categories(user, ext string) (report.Categories, error) {
	cats := report.Categories{}
	rows, e := t.Query(`SELECT user_id,sync_id,coalesce(name,''),coalesce(kind,''),coalesce(parent_sync_id,'') FROM user_category_projection WHERE user_id IN (SELECT user_id FROM (`+visibleBooks+")) ORDER BY sync_id", user, ext)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var c report.Category
		var owner, kind string
		if e = rows.Scan(&owner, &c.ID, &c.Name, &kind, &c.Parent); e != nil {
			return nil, e
		}
		cats[report.CategoryKey{Owner: owner, Key: c.ID}] = c
		if c.Name != "" && kind != "" {
			cats[report.CategoryKey{Owner: owner, Kind: kind, Key: c.Name}] = c
		}
	}
	return cats, rows.Err()
}

const analyticsSQL = `SELECT b.user_id,r.tx_type,coalesce(r.native_amount,r.amount),r.happened_at,
 coalesce(r.category_name,''),coalesce(r.category_sync_id,''),coalesce(r.category_kind,'')
 FROM read_tx_projection r JOIN (` + visibleBooks + `) b ON b.id=r.ledger_id WHERE r.exclude_from_stats=0`
const windowSQL = " AND r.happened_at>=?3 AND r.happened_at<?4"

func (t *Tx) Analytics(user, ext string, p report.Period, visit func(report.Row)) error {
	query := analyticsSQL
	args := []any{user, ext}
	if p.Start != nil {
		// ISO strings may use offsets or omit them. Bound by date with padding,
		// then apply the exact instant comparison in the report builder.
		query += windowSQL
		args = append(args, p.Start.AddDate(0, 0, -1).Format(time.DateOnly), p.End.AddDate(0, 0, 2).Format(time.DateOnly))
	}
	rows, e := t.Query(query, args...)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var r report.Row
		var stamp string
		if e = rows.Scan(&r.Owner, &r.Kind, &r.Native, &stamp, &r.Category, &r.CategoryID, &r.CategoryKind); e != nil {
			return e
		}
		stamp = strings.Replace(stamp, " ", "T", 1)
		r.At, e = time.Parse(time.RFC3339Nano, stamp)
		if e != nil {
			r.At, e = time.Parse("2006-01-02T15:04:05", stamp)
		}
		if e != nil {
			r.At, e = time.Parse(time.DateOnly, stamp)
		}
		if e != nil {
			return e
		}
		r.At = r.At.UTC()
		visit(r)
	}
	return rows.Err()
}

// Only contact the provider for an accessible report with a selected base
// and at least one foreign balance lacking a user override.
func (t *Tx) MissingBase(user, ext string) (string, error) {
	var base string
	e := t.QueryRow(`SELECT coalesce((SELECT upper(trim(p.primary_currency)) FROM user_profiles p
 WHERE p.user_id=?1 AND EXISTS(SELECT 1 FROM (`+visibleBooks+`) WHERE ?2!='' OR user_id=?1)
 AND EXISTS(SELECT 1 FROM user_account_projection a WHERE a.user_id=?1 AND a.exclude_from_total=0
 AND coalesce(nullif(upper(trim(a.currency)),''),'CNY')<>upper(trim(p.primary_currency))
 AND NOT EXISTS(SELECT 1 FROM manual_rates m WHERE m.user_id=?1
 AND m.base_currency=upper(trim(p.primary_currency)) AND m.quote_currency=coalesce(nullif(upper(trim(a.currency)),''),'CNY')
 AND CAST(m.rate AS REAL)>0 AND CAST(m.rate AS REAL)<=1e50))), '')`, user, ext).Scan(&base)
	return base, e
}
func (t *Tx) Balances(user, ext string, auto fx.Quote) (map[string]*report.Account, error) {
	var base string
	var visible bool
	e := t.QueryRow("SELECT EXISTS(SELECT 1 FROM ("+visibleBooks+") WHERE ?2!='' OR user_id=?1),coalesce((SELECT primary_currency FROM user_profiles WHERE user_id=?1),'')", user, ext).Scan(&visible, &base)
	if e != nil || !visible {
		return nil, e
	}
	rows, e := t.Query("SELECT sync_id,initial_balance,account_type IN ('credit_card','loan'),currency FROM user_account_projection WHERE user_id=? AND exclude_from_total=0", user)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	accounts := map[string]*report.Account{}
	currencies := map[string]bool{}
	for rows.Next() {
		var id string
		var balance *float64
		var liability *bool
		var currency *string
		if e = rows.Scan(&id, &balance, &liability, &currency); e != nil {
			return nil, e
		}
		a := &report.Account{Currency: "CNY"}
		if balance != nil {
			a.Balance = *balance
		}
		if liability != nil {
			a.Liability = *liability
		}
		if currency != nil {
			a.Currency = cmp.Or(strings.ToUpper(strings.TrimSpace(*currency)), "CNY")
		}
		currencies[a.Currency] = true
		accounts[id] = a
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	base = strings.ToUpper(strings.TrimSpace(base))
	if base == "" && len(currencies) == 1 {
		for c := range currencies {
			base = c
		}
	}
	rates := map[string]float64{base: 1}
	if base != "" && base == auto.Base {
		for code, raw := range auto.Rates {
			if v, ok := fx.Inverse(raw); ok && code != base {
				rates[code] = v
			}
		}
	}
	rs, e := t.Query("SELECT quote_currency,CAST(rate AS REAL) FROM manual_rates WHERE user_id=? AND base_currency=? ORDER BY source_change_id,sync_id", user, base)
	if e != nil {
		return nil, e
	}
	defer rs.Close()
	for rs.Next() {
		var quote string
		var v float64
		if e = rs.Scan(&quote, &v); e != nil {
			return nil, e
		}
		if v > 0 && v <= 1e50 && strings.ToUpper(quote) != base {
			rates[strings.ToUpper(quote)] = v
		}
	}
	for _, a := range accounts {
		a.Rate = rates[a.Currency]
	}
	return accounts, rs.Err()
}

// A month-end balance depends on net flows by account. Aggregate in SQLite
// before scanning rows into Go. Strip subseconds before SQLite rounds them
// across midnight. Preserve any signed UTC offset.
const worthSQL = `SELECT strftime('%Y-%m',CASE WHEN substr(r.happened_at,20,1)='.'
 THEN substr(r.happened_at,1,19)||CASE WHEN substr(r.happened_at,-6,1) IN ('+','-') THEN substr(r.happened_at,-6) ELSE '' END
 ELSE r.happened_at END,?3) AS bucket,r.tx_type,sum(r.amount),
 coalesce(r.account_sync_id,''),coalesce(r.from_account_sync_id,''),coalesce(r.to_account_sync_id,'')
 FROM read_tx_projection r JOIN (` + visibleBooks + `) b ON b.id=r.ledger_id
 WHERE (?2!='' OR b.user_id=?1)
 GROUP BY bucket,r.tx_type,r.account_sync_id,r.from_account_sync_id,r.to_account_sync_id ORDER BY bucket`

func (t *Tx) Worth(user, ext string, offset int, visit func(report.Row)) error {
	rows, e := t.Query(worthSQL, user, ext, strconv.Itoa(offset)+" minutes")
	if e != nil {
		return e
	}
	defer rows.Close()
	loc := time.FixedZone("", offset*60)
	for rows.Next() {
		var r report.Row
		var bucket string
		if e = rows.Scan(&bucket, &r.Kind, &r.Amount, &r.Account, &r.From, &r.To); e != nil {
			return e
		}
		r.At, e = time.ParseInLocation("2006-01", bucket, loc)
		if e != nil {
			return e
		}
		visit(r)
	}
	return rows.Err()
}
