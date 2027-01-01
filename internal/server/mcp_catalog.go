package server

import (
	"cmp"
	"slices"
	"strings"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type optionalBook struct {
	Ledger string `json:"ledger_id,omitempty"`
}
type categoryArgs struct {
	Ledger string `json:"ledger_id,omitempty"`
	Kind   string `json:"kind,omitempty"`
}
type accountArgs struct {
	Ledger string `json:"ledger_id,omitempty"`
	Kind   string `json:"account_type,omitempty"`
}

func catalog(t *store.Tx, user string) []M {
	rows, e := t.Query(`SELECT l.external_id,l.name,l.currency,l.month_start_day,l.user_id,l.created_at
 FROM ledgers l JOIN ledger_members m ON m.ledger_id=l.id WHERE m.user_id=?
 ORDER BY l.created_at,l.id`, user)
	check(e)
	defer rows.Close()
	result := []M{}
	for rows.Next() {
		var key, name, currency, owner, created string
		var day int
		check(rows.Scan(&key, &name, &currency, &day, &owner, &created))
		result = append(result, M{"id": key, "name": name, "currency": currency, "month_start_day": day, "owner_user_id": owner, "shared": owner != user, "created_at": created})
	}
	check(rows.Err())
	return result
}
func selectBook(t *store.Tx, user, ext string, write bool) ledger {
	if ext == "" {
		books := catalog(t, user)
		require(len(books) > 0 && (!write || len(books) == 1), 422)
		ext = books[0]["id"].(string)
	}
	return lookup(t, ext, user)
}
func bookRevision(t *store.Tx, l ledger) int64 {
	var revision int64
	check(t.QueryRow("SELECT coalesce(max(change_id),0) FROM sync_changes WHERE ledger_id=? OR (scope='user' AND user_id=?)", l.id, l.owner).Scan(&revision))
	return revision
}
func subset(row M, fields string) M {
	out := M{}
	for f := range strings.FieldsSeq(fields) {
		out[f] = row[f]
	}
	return out
}
func dictionary(s *server, u session, ext, kind, filter string) ([]M, error) {
	out := []M{}
	s.view(func(t *store.Tx) {
		l := ledger{owner: u.uid, role: "owner"}
		if ext != "" {
			l = lookup(t, ext, u.uid)
		}
		data := sharedResources(t, l)[kind].([]M)
		slices.SortStableFunc(data, func(a, b M) int {
			if kind == "categories" {
				if c := cmp.Compare(textValue(a["kind"]), textValue(b["kind"])); c != 0 {
					return c
				}
				x, _ := a["sort_order"].(int64)
				y, _ := b["sort_order"].(int64)
				if x != y {
					return cmp.Compare(x, y)
				}
			}
			return cmp.Compare(strings.ToLower(textValue(a["name"])), strings.ToLower(textValue(b["name"])))
		})
		for _, row := range data {
			var item M
			switch kind {
			case "accounts":
				if filter != "" && row["account_type"] != filter || l.role != "owner" && (row["hidden"] == true || row["exclude_from_total"] == true) {
					continue
				}
				item = subset(row, "name account_type currency initial_balance hidden exclude_from_total bank_name card_last_four credit_limit billing_day payment_due_day billing_day_rule")
				if l.role != "owner" {
					for _, field := range []string{"bank_name", "card_last_four", "credit_limit", "billing_day", "payment_due_day", "billing_day_rule"} {
						item[field] = nil
					}
				}
				if item["initial_balance"] == nil {
					item["initial_balance"] = 0
				}
			case "categories":
				if filter != "" && row["kind"] != filter {
					continue
				}
				item = subset(row, "name kind level parent_name icon")
				item["parent_id"] = row["parent_sync_id"]
			default:
				item = subset(row, "name color")
			}
			item["id"] = row["sync_id"]
			out = append(out, item)
		}
	})
	return out, nil
}
func textValue(v any) string { s, _ := v.(string); return s }
func registerCatalog(s *server, srv *mcp.Server) {
	tool(s, srv, "list_ledgers", "List accessible ledgers, oldest first.", func(a *server, u session, _ struct{}) (any, error) {
		var result []M
		a.view(func(t *store.Tx) { result = catalog(t, u.uid) })
		return result, nil
	})
	tool(s, srv, "list_tags", "List personal tags or the specified ledger's tags.", func(a *server, u session, b optionalBook) (any, error) { return dictionary(a, u, b.Ledger, "tags", "") })
	tool(s, srv, "list_categories", "List categories filtered by income or expense.", func(a *server, u session, b categoryArgs) (any, error) {
		return dictionary(a, u, b.Ledger, "categories", b.Kind)
	})
	tool(s, srv, "list_accounts", "List accounts by type. Shared opening balances are redacted.", func(a *server, u session, b accountArgs) (any, error) {
		return dictionary(a, u, b.Ledger, "accounts", b.Kind)
	})
	tool(s, srv, "get_ledger_stats", "Count transactions and resources in one ledger.", func(a *server, u session, b optionalBook) (any, error) {
		var out M
		a.view(func(t *store.Tx) {
			l := selectBook(t, u.uid, b.Ledger, false)
			out = subset(ledgerStats(t, l, u.uid), "transaction_count budget_count")
			out["ledger"] = l.name
			for _, k := range []string{"category", "tag", "account"} {
				var count int
				check(t.QueryRow("SELECT count(*) FROM "+resources[k].table+" WHERE user_id=?", l.owner).Scan(&count))
				out[k+"_count"] = count
			}
		})
		return out, nil
	})
	tool(s, srv, "list_members", "Legacy member list.", func(a *server, u session, b bookArgs) (any, error) { return a.members(u, b.Ledger), nil })
}
