package server

import (
	"encoding/csv"
	"fmt"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"slices"
	"strings"
	"time"
)

func (c *command) report() any {
	export := c.name == "export_transactions"
	var out M
	c.transaction(!export, func(t *store.Tx) {
		l := c.book(t, false)
		loc := mcpZone(c.str("time_zone"))
		rev := bookRevision(t, l)
		filters, _ := c.args["filters"].(M)
		if export {
			filters = c.args
		}
		collect := func(d M) M {
			f := store.Filter{Workspace: store.Workspace{User: c.user.uid, Ledger: l.external}, MCPOrder: true, Type: textValue(d["tx_type"]), Start: boundary(textValue(d["date_from"]), loc, false), End: boundary(textValue(d["date_to"]), loc, true), Children: d["direct_only"] != true && d["include_children"] != false, SkipExcluded: !export && d["include_excluded"] != true}
			require(slices.Contains([]string{"", "expense", "income", "transfer"}, f.Type), 422)
			decode(d["category_ids"], &f.CategoryIDs)
			if export {
				if k := c.str("category_id"); k != "" {
					f.CategoryIDs = []string{k}
				}
				f.AccountID = c.str("account_id")
				f.Tag = c.str("tag_id")
				return c.exportCSV(t, l, f, rev)
			}
			return c.aggregate(t, l, f, d, loc)
		}
		out = collect(filters)
		if export {
			return
		}
		if comp, ok := c.args["comparison"].(M); ok {
			other := collect(comp)
			diff := M{}
			for _, key := range []string{"expense", "income", "transfer", "balance", "transaction_count"} {
				diff[key] = out["totals"].(M)[key].(float64) - other["totals"].(M)[key].(float64)
			}
			out["comparison"] = other
			out["difference"] = diff
		}
		out["ledger_id"] = l.external
		out["currency"] = l.currency
		out["revision"] = rev
		out["time_zone"] = loc.String()
		out["filters"] = filters
		out["group_by"] = orString(c.str("group_by"), "month")
		out["category_level"] = orString(c.str("category_level"), "leaf")
		drill := subset(filters, "date_from date_to tx_type category_ids include_children direct_only include_excluded")
		drill["tool"] = "list_transactions"
		drill["ledger_id"] = l.external
		drill["revision"] = rev
		drill["time_zone"] = loc.String()
		out["drill_down"] = drill
	})
	return out
}
func (c *command) exportCSV(t *store.Tx, l ledger, f store.Filter, rev int64) M {
	var buf strings.Builder
	buf.WriteRune('\ufeff')
	w := csv.NewWriter(&buf)
	w.UseCRLF = true
	cols := strings.Fields("sync_id tx_type amount happened_at note category_id category_name account_id account_name from_account_id from_account_name to_account_id to_account_name tags currency_code native_amount exclude_from_stats exclude_from_budget")
	check(w.Write(cols))
	count := 0
	check(t.WorkspaceTransactions(f, 50001, 0, func(row M) error {
		count++
		require(count <= 50000 && buf.Len() < 32<<20, 422)
		item := mcpTx(row, false)
		cells := make([]string, len(cols))
		for i, col := range cols {
			if v := item[col]; v != nil {
				cells[i] = fmt.Sprint(v)
				if str, ok := v.(string); ok {
					trim := strings.TrimSpace(str)
					if len(trim) > 0 && strings.ContainsAny(trim[:1], "=+-@") {
						cells[i] = "'" + str
					}
				}
			}
		}
		return w.Write(cells)
	}))
	w.Flush()
	check(w.Error())
	data := buf.String()
	r := c.saveRecord(t, l, "export", "ready", M{"csv": data, "row_count": count, "dataset_revision": rev}, "")
	return M{"export_id": r.ID, "row_count": count, "revision": rev, "sha256": digest(data), "resource_uri": "beecount://exports/" + r.ID}
}
func emptyStats() M {
	return M{"income": 0.0, "expense": 0.0, "transfer": 0.0, "transaction_count": 0.0, "transfer_by_currency": map[string]float64{}}
}
func tally(m M, row M, l ledger) {
	k := textValue(row["tx_type"])
	v, _ := row["amount"].(float64)
	native, has := row["native_amount"].(float64)
	if k == "transfer" {
		code := orString(textValue(row["currency_code"]), l.currency)
		m["transfer_by_currency"].(map[string]float64)[code] += v
		if code != l.currency {
			v = 0
		}
	}
	if has {
		v = native
	}
	m[k] = m[k].(float64) + v
	m["transaction_count"] = m["transaction_count"].(float64) + 1
}
func orderedGroups(groups map[string]M, calendar bool) []M {
	out := []M{}
	for _, g := range groups {
		out = append(out, g)
	}
	slices.SortFunc(out, func(a, b M) int {
		if !calendar && a["expense"] != b["expense"] {
			if a["expense"].(float64) > b["expense"].(float64) {
				return -1
			}
			return 1
		}
		return strings.Compare(textValue(a["key"]), textValue(b["key"]))
	})
	return out
}
func (c *command) aggregate(t *store.Tx, l ledger, f store.Filter, d M, loc *time.Location) M {
	by := orString(c.str("group_by"), "month")
	require(slices.Contains(strings.Fields("day week month category account tag member type none"), by), 422)
	var accounts, tags, members []string
	decode(d["account_ids"], &accounts)
	decode(d["tag_ids"], &tags)
	decode(d["member_user_ids"], &members)
	lo, _ := d["min_amount"].(float64)
	hi, has := d["max_amount"].(float64)
	require(lo >= 0 && (!has || hi >= lo), 422)
	groups := map[string]M{}
	total := emptyStats()
	top := by == "category" && c.str("category_level") == "top"
	parents := map[string]string{}
	subs := map[string]map[string]M{}
	if top {
		for _, cat := range sharedResources(t, l)["categories"].([]M) {
			parents[textValue(cat["sync_id"])] = textValue(cat["parent_sync_id"])
		}
	}
	var first, last any
	check(t.WorkspaceTransactions(f, -1, 0, func(row M) error {
		var ids []string
		decode(row["tag_ids"], &ids)
		account, from, to := textValue(row["account_id"]), textValue(row["from_account_id"]), textValue(row["to_account_id"])
		member := textValue(row["created_by_user_id"])
		v, _ := row["amount"].(float64)
		if v < lo || has && v > hi || len(members) > 0 && !slices.Contains(members, member) || len(accounts) > 0 && !slices.Contains(accounts, account) && !slices.Contains(accounts, from) && !slices.Contains(accounts, to) || len(tags) > 0 && slices.ContainsFunc(tags, func(tag string) bool { return !slices.Contains(ids, tag) }) || !strings.Contains(strings.ToLower(textValue(row["note"])), strings.ToLower(textValue(d["note_contains"]))) {
			return nil
		}
		stamp, e := time.Parse(time.RFC3339Nano, textValue(row["happened_at"]))
		check(e)
		stamp = stamp.In(loc)
		first = stamp.Format(time.RFC3339Nano)
		if last == nil {
			last = first
		}
		tally(total, row, l)
		keys := []string{"all"}
		cat := orString(textValue(row["category_id"]), "(uncategorized)")
		var label any
		switch by {
		case "day":
			keys[0] = stamp.Format(time.DateOnly)
		case "week":
			y, w := stamp.ISOWeek()
			keys[0] = fmt.Sprintf("%04d-W%02d", y, w)
		case "month":
			keys[0] = stamp.Format("2006-01")
		case "category":
			keys[0] = cat
			label = row["category_name"]
			if top && parents[cat] != "" {
				keys[0] = parents[cat]
				label = row["parent_name"]
			}
		case "member":
			keys[0] = member
		case "account":
			keys[0] = orString(account, orString(from, "(unassigned)"))
		case "type":
			keys[0] = textValue(row["tx_type"])
		case "tag":
			keys = ids
			if len(keys) == 0 {
				keys = []string{"(untagged)"}
			}
		}
		for _, k := range keys {
			g := groups[k]
			if g == nil {
				g = emptyStats()
				groups[k] = g
				g["key"] = k
				g["category_name"] = label
				g["sample_sync_ids"] = []string{}
				if top {
					subs[k] = map[string]M{}
					g["direct_income"] = 0.0
					g["direct_expense"] = 0.0
					g["direct_tx_count"] = 0
				}
			}
			tally(g, row, l)
			if samples := g["sample_sync_ids"].([]string); len(samples) < 10 {
				g["sample_sync_ids"] = append(samples, textValue(row["id"]))
			}
			if top {
				if cat != k {
					sub := subs[k][cat]
					if sub == nil {
						sub = emptyStats()
						sub["key"] = cat
						sub["category_id"] = cat
						sub["category_name"] = row["category_name"]
						subs[k][cat] = sub
					}
					tally(sub, row, l)
				} else {
					g["direct_tx_count"] = g["direct_tx_count"].(int) + 1
					if row["tx_type"] != "transfer" {
						field := "direct_" + textValue(row["tx_type"])
						if a, ok := row["native_amount"].(float64); ok {
							v = a
						}
						g[field] = g[field].(float64) + v
					}
				}
			}
		}
		return nil
	}))
	for k, s := range subs {
		groups[k]["sub_categories"] = orderedGroups(s, false)
	}
	list := orderedGroups(groups, by == "month" || by == "week" || by == "day")
	total["balance"] = total["income"].(float64) - total["expense"].(float64)
	limit := min(500, max(1, number(c.args["top_n"], 100)))
	return M{"totals": total, "groups": list[:min(len(list), limit)], "total_groups": len(list), "groups_truncated": len(list) > limit, "recorded_coverage": M{"first_transaction": first, "last_transaction": last, "completeness": "Only recorded transactions"}}
}
