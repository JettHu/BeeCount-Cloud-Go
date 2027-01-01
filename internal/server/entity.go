package server

import (
	"database/sql"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"maps"
	"strconv"
	"strings"
	"time"
)

// Validate and merge the projection before appending the change log.
func prepareEntity(t *store.Tx, l ledger, user string, d delta, last *change, incoming time.Time) (M, M, receipt) {
	p := d.Payload
	if p == nil {
		p = M{}
	}
	var material M
	if d.Entity == "transaction" {
		material = projection(t, l.id, d.ID)
		if last == nil && len(material) > 0 {
			var stamp string
			if err := t.QueryRow("SELECT updated_at FROM sync_changes WHERE ledger_id=? AND entity_type='ledger_snapshot' ORDER BY change_id DESC LIMIT 1", l.id).Scan(&stamp); err == nil {
				prev, e := time.Parse(time.RFC3339Nano, stamp)
				check(e)
				if incoming.Before(prev.Truncate(time.Millisecond)) {
					return nil, nil, fail("older_than_snapshot")
				}
			} else if err != sql.ErrNoRows {
				check(err)
			}
		}
		if len(d.Fields) > 0 && last != nil && last.Action != "delete" && d.Action != "delete" {
			patch := maps.Clone(material)
			for _, key := range d.Fields {
				if v, ok := p[key]; ok {
					patch[key] = v
				}
			}
			p = patch
		}
		author := material["createdByUserId"]
		if author == nil {
			author = user
		}
		p["createdByUserId"] = author
		p["updatedByUserId"] = user
		maps.Copy(material, p)
		for i, col := range strings.Split(cols, ",") {
			if v, ok := p[col]; ok && fields[i] != "createdByUserId" && fields[i] != "updatedByUserId" {
				material[fields[i]] = v
			}
		}
		if material["type"] == "transfer" {
			material["accountId"] = nil
			material["accountName"] = nil
		} else {
			for _, f := range []string{"fromAccountId", "fromAccountName", "toAccountId", "toAccountName"} {
				material[f] = nil
			}
		}
		if d.Action == "upsert" && !validTransaction(material) {
			return nil, nil, fail("invalid_transaction")
		}
	}
	if d.Entity == "budget" && d.Action == "upsert" {
		p = normalizeBudget(l, d.ID, p)
	}
	if d.Entity == "exchange_rate_override" && d.Action == "upsert" {
		for _, k := range []string{"baseCurrency", "quoteCurrency"} {
			v, _ := p[k].(string)
			if !currencyCode.MatchString(v) {
				return nil, nil, fail("invalid_currency")
			}
			p[k] = strings.ToUpper(v)
		}
		rate, _ := p["rate"].(string)
		value, e := strconv.ParseFloat(strings.TrimSpace(rate), 64)
		if e != nil || !(value > 0) || value > 1e50 {
			return nil, nil, fail("invalid_rate")
		}
		if p["updatedAt"] == nil {
			p["updatedAt"] = d.Updated
		}
	}
	if d.Entity == "ledger" && !d.LocalWrite {
		if x, ok := p["monthStartDay"].(float64); ok {
			p["monthStartDay"] = min(28.0, max(1.0, x))
		} else {
			delete(p, "monthStartDay")
		}
	}
	return p, material, receipt{}
}
func applyEntity(t *store.Tx, l ledger, user string, d delta, p, material M, n int64, notices map[ledger]int64) {
	if d.Entity == "transaction" {
		if d.Action == "delete" {
			exec(t, "DELETE FROM read_tx_projection WHERE ledger_id=? AND sync_id=?", l.id, d.ID)
		} else {
			storeProjection(t, l, d.ID, material, n)
		}
		notices[l] = n
	} else if d.Entity == "budget" {
		if d.Action == "delete" {
			exec(t, "DELETE FROM read_budget_projection WHERE ledger_id=? AND sync_id=?", l.id, d.ID)
		} else {
			storeBudget(t, l, p, n)
		}
		notices[l] = n
	} else if d.Entity == "ledger" {
		exec(t, "UPDATE ledgers SET name=coalesce(?,name),currency=coalesce(?,currency),month_start_day=coalesce(?,month_start_day) WHERE id=?", p["ledgerName"], p["currency"], monthStart(p), l.id)
		notices[l] = n
	} else {
		storeResource(t, user, d, p, n)
	}
}
