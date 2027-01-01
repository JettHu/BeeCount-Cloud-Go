package server

import (
	"cmp"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"net/url"
	"slices"
	"strings"
)

type resourceTotals struct {
	count                     int
	income, expense, transfer float64
}

func workspaceResources(t *store.Tx, w store.Workspace, p url.Values, path string) []M {
	if !p.Has("limit") {
		p.Set("limit", "500")
	}
	limit, offset := page(p)
	entity := map[string]string{"accounts": "account", "categories": "category", "tags": "tag"}[path]
	w.Owned = entity == "account" && w.Ledger == ""
	ok, e := t.HasBooks(w)
	check(e)
	if !ok && entity != "tag" {
		return []M{}
	}
	var email string
	var cursor int64
	check(t.QueryRow("SELECT email,(SELECT coalesce(max(change_id),0) FROM sync_changes WHERE user_id=?1 AND scope='user' AND entity_type=?2) FROM users WHERE id=?1", w.User, entity).Scan(&email, &cursor))
	spec := resources[entity]
	keys := strings.Split(spec.keys, ",")
	cols := strings.Split(spec.columns, ",")
	items := []M{}
	totals := map[string]*resourceTotals{}
	byName := map[string]string{}
	for _, raw := range resourceItems(t, entity, ledger{owner: w.User, role: "owner"}) {
		name, _ := raw["name"].(string)
		id, _ := raw["syncId"].(string)
		if name == "" || !strings.Contains(strings.ToLower(name), strings.ToLower(p.Get("q"))) {
			continue
		}
		m := M{"id": id, "last_change_id": cursor, "created_by_user_id": w.User, "created_by_email": email, "ledger_id": "", "ledger_name": ""}
		for i, k := range keys {
			m[cols[i]] = raw[k]
		}
		if entity == "category" {
			if m["level"] == nil {
				m["level"] = int64(1)
			}
			if m["sort_order"] == nil {
				m["sort_order"] = int64(0)
			}
			if m["kind"] == nil {
				m["kind"] = "expense"
			}
		}
		items = append(items, m)
		byName[strings.ToLower(name)] = id
		totals[id] = &resourceTotals{}
	}
	slices.SortStableFunc(items, func(a, b M) int {
		if entity == "category" {
			if n := cmp.Compare(a["kind"].(string), b["kind"].(string)); n != 0 {
				return n
			}
			if n := cmp.Compare(a["sort_order"].(int64), b["sort_order"].(int64)); n != 0 {
				return n
			}
		}
		return strings.Compare(strings.ToLower(a["name"].(string)), strings.ToLower(b["name"].(string)))
	})
	items = items[min(offset, len(items)):min(offset+limit, len(items))]
	if len(items) == 0 {
		return items
	}
	check(t.Movements(w, func(r store.Movement) {
		add := func(id string) {
			if v := totals[id]; v != nil {
				v.count++
				switch r.Type {
				case "expense":
					v.expense += r.Amount
				case "income":
					v.income += r.Amount
				}
			}
		}
		switch entity {
		case "category":
			add(r.Category)
		case "account":
			if r.Type != "transfer" {
				add(r.Account)
				return
			}
			if v := totals[r.From]; v != nil {
				v.count++
				v.transfer -= r.Amount
			}
			if v := totals[r.To]; v != nil {
				v.count++
				v.transfer += r.Amount
			}
		case "tag":
			if r.Excluded {
				return
			}
			matched := map[string]bool{}
			for _, id := range r.IDs {
				if totals[id] != nil {
					matched[id] = true
				}
			}
			if len(matched) == 0 {
				for tag := range strings.SplitSeq(r.Tags, ",") {
					matched[byName[strings.ToLower(strings.TrimSpace(tag))]] = true
				}
			}
			for id := range matched {
				add(id)
			}
		}
	}))
	for _, m := range items {
		v := totals[m["id"].(string)]
		m["tx_count"] = v.count
		if entity != "category" {
			m["income_total"] = v.income
			m["expense_total"] = v.expense
		}
		if entity == "account" {
			initial, _ := m["initial_balance"].(float64)
			m["initial_balance"] = initial
			m["balance"] = initial + v.income - v.expense + v.transfer
		}
	}
	return items
}
