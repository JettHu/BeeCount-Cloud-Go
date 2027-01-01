package server

import (
	"cmp"
	"strings"
	"time"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/report"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

type balanceArgs struct {
	Ledger string `json:"ledger_id,omitempty"`
	At     string `json:"at,omitempty"`
	Zone   string `json:"time_zone,omitempty"`
	Scope  string `json:"scope,omitempty"`
}

// Personal financial reports never include a shared owner's opening balances.
func personalBooks(t *store.Tx, user, ext string) ([]string, int64) {
	if ext != "" {
		require(lookup(t, ext, user).role == "owner", 403)
	}
	ids := []string{}
	var revision int64
	for _, book := range catalog(t, user) {
		key := book["id"].(string)
		if book["owner_user_id"] == user && (ext == "" || ext == key) {
			ids = append(ids, key)
		}
	}
	check(t.QueryRow(`SELECT coalesce(max(change_id),0) FROM sync_changes WHERE (scope='user' AND user_id=?1) OR ledger_id IN (SELECT id FROM ledgers WHERE user_id=?1 AND (?2='' OR external_id=?2))`, user, ext).Scan(&revision))
	return ids, revision
}
func personalRows(t *store.Tx, user, ext string, visit func(report.Row)) {
	rows, e := t.Query(`SELECT r.happened_at,r.tx_type,r.amount,coalesce(r.account_sync_id,''),coalesce(r.from_account_sync_id,''),coalesce(r.to_account_sync_id,'')
 FROM read_tx_projection r JOIN ledgers l ON r.ledger_id=l.id JOIN ledger_members m ON m.ledger_id=l.id
 WHERE l.user_id=?1 AND m.user_id=?1 AND (?2='' OR l.external_id=?2) ORDER BY julianday(r.happened_at),r.sync_id`, user, ext)
	check(e)
	defer rows.Close()
	for rows.Next() {
		var r report.Row
		var stamp string
		check(rows.Scan(&stamp, &r.Kind, &r.Amount, &r.Account, &r.From, &r.To))
		stamp = strings.Replace(stamp, " ", "T", 1)
		r.At, e = time.Parse(time.RFC3339Nano, stamp)
		if e != nil {
			r.At, e = time.Parse("2006-01-02T15:04:05", stamp)
		}
		if e != nil {
			r.At, e = time.Parse(time.DateOnly, stamp)
		}
		check(e)
		visit(r)
	}
	check(rows.Err())
}

func balancesTool(s *server, u session, b balanceArgs) (any, error) {
	b.Scope = cmp.Or(b.Scope, "personal")
	require(b.Scope == "personal" || b.Scope == "visible", 422)
	var out M
	s.view(func(t *store.Tx) { out = accountSnapshot(t, u, b) })
	delete(out["coverage"].(M), "revision")
	return out, nil
}
func accountSnapshot(t *store.Tx, u session, b balanceArgs) M {
	var until time.Time
	if b.At != "" {
		var e error
		until, e = time.Parse(time.RFC3339Nano, boundary(b.At, mcpZone(b.Zone), true))
		check(e)
	}
	ids, revision := personalBooks(t, u.uid, b.Ledger)
	slots := map[string]M{}
	accounts := []M{}
	for _, a := range resourceItems(t, "account", ledger{owner: u.uid, role: "owner"}) {
		key := textValue(a["syncId"])
		opening, _ := a["initialBalance"].(float64)
		item := M{"account_id": key, "owner_user_id": u.uid, "name": a["name"], "account_type": a["type"], "currency": cmp.Or(strings.ToUpper(strings.TrimSpace(textValue(a["currency"]))), "CNY"), "initial_balance": opening, "income": 0.0, "expense": 0.0, "transfer_in": 0.0, "transfer_out": 0.0, "hidden": a["hidden"], "exclude_from_total": a["excludeFromTotal"]}
		slots[key] = item
		accounts = append(accounts, item)
	}
	personalRows(t, u.uid, b.Ledger, func(r report.Row) {
		if !until.IsZero() && !r.At.Before(until) {
			return
		}
		add := func(key, field string) {
			if a := slots[key]; a != nil {
				a[field] = a[field].(float64) + r.Amount
			}
		}
		switch r.Kind {
		case "transfer":
			add(r.From, "transfer_out")
			add(r.To, "transfer_in")
		case "income", "expense":
			add(r.Account, r.Kind)
		}
	})
	totals := map[string]map[string]float64{}
	for _, a := range accounts {
		balance := a["initial_balance"].(float64) + a["income"].(float64) - a["expense"].(float64) + a["transfer_in"].(float64) - a["transfer_out"].(float64)
		a["balance"] = balance
		if a["exclude_from_total"] == true {
			continue
		}
		code := a["currency"].(string)
		if totals[code] == nil {
			totals[code] = map[string]float64{"assets": 0, "liabilities": 0}
		}
		sum := totals[code]
		if balance < 0 && (a["account_type"] == "credit_card" || a["account_type"] == "loan") {
			sum["liabilities"] -= balance
		} else {
			sum["assets"] += balance
		}
		sum["net_worth"] = sum["assets"] - sum["liabilities"]
	}
	out := M{"accounts": accounts, "totals_by_currency": totals, "at": nil, "coverage": M{"revision": revision, "ledger_ids": ids, "partial": b.Ledger != "", "scope": b.Scope, "opening_balance_effective_date": "Legacy opening balances are undated"}}
	if b.At != "" {
		out["at"] = b.At
	}
	return out
}
