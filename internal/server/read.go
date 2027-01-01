package server

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/transaction"
)

func page(q url.Values) (int, int) {
	value := func(k string, def, min, max int) int {
		if !q.Has(k) {
			return def
		}
		v, e := strconv.Atoi(q.Get(k))
		require(e == nil && v >= min && v <= max, 422)
		return v
	}
	return value("limit", 200, 1, 5000), value("offset", 0, 0, 1<<31)
}
func ledgerInfo(t *store.Tx, l ledger) M {
	var n, count, day int
	var income, expense, balance float64
	var cursor int64
	var updated *string
	check(t.QueryRow(`SELECT count(*),coalesce(sum(iif(tx_type='income' AND exclude_from_stats=0,coalesce(native_amount,amount),0)),0),
 coalesce(sum(iif(tx_type='expense' AND exclude_from_stats=0,coalesce(native_amount,amount),0)),0),
 coalesce(sum((CASE tx_type WHEN 'income' THEN 1 WHEN 'expense' THEN -1 ELSE 0 END)*coalesce(native_amount,amount)),0)
 FROM read_tx_projection WHERE ledger_id=?`, l.id).Scan(&n, &income, &expense, &balance))
	check(t.QueryRow(`SELECT month_start_day,(SELECT count(*) FROM ledger_members WHERE ledger_id=?1),
 coalesce((SELECT max(change_id) FROM sync_changes WHERE ledger_id=?1),0),(SELECT updated_at FROM sync_changes WHERE ledger_id=?1 ORDER BY change_id DESC LIMIT 1)
 FROM ledgers WHERE id=?1`, l.id).Scan(&day, &count, &cursor, &updated))
	return M{"ledger_id": l.external, "ledger_name": l.name, "currency": l.currency, "month_start_day": day, "role": l.role, "transaction_count": n, "income_total": income, "expense_total": expense, "balance": balance, "member_count": count, "is_shared": count > 1, "exported_at": now(), "updated_at": updated, "source_change_id": cursor}
}
func ledgerStats(t *store.Tx, l ledger, user string) M {
	out := M{}
	count := func(query string, args ...any) int {
		var n int
		check(t.QueryRow("SELECT count(*) FROM "+query, args...).Scan(&n))
		return n
	}
	for name, table := range map[string]string{"transaction": "read_tx_projection", "attachment": "attachment_files", "budget": "read_budget_projection"} {
		filter := ""
		if name == "attachment" {
			filter = " AND attachment_kind='transaction'"
		}
		out[name+"_count"] = count(table+" WHERE ledger_id=?"+filter, l.id)
		out[name+"_total"] = count(table+" WHERE ledger_id IN (SELECT ledger_id FROM ledger_members WHERE user_id=?)"+filter, user)
	}
	for _, name := range []string{"category", "account", "tag"} {
		n := count(resources[name].table+" WHERE user_id=?", user)
		out[name+"_count"] = n
		out[name+"_total"] = n
	}
	out["category_attachment_total"] = count("attachment_files WHERE user_id=? AND attachment_kind='category_icon'", user)
	return out
}

const mobileFields = transaction.MobileFields

func readTransactions(t *store.Tx, l ledger, q url.Values) []M {
	limit, offset := page(q)
	args := []any{l.id}
	var query strings.Builder
	query.WriteString("SELECT " + cols + ",source_change_id,(SELECT email FROM users WHERE id=created_by_user_id),(SELECT display_name FROM user_profiles WHERE user_id=created_by_user_id),coalesce((SELECT avatar_version FROM user_profiles WHERE user_id=created_by_user_id),0) FROM read_tx_projection WHERE ledger_id=?")
	for k, op := range map[string]string{"start_at": ">=", "end_at": "<"} {
		if q.Has(k) {
			_, e := time.Parse(time.RFC3339Nano, q.Get(k))
			require(e == nil, 422)
			query.WriteString(" AND julianday(happened_at)" + op + "julianday(?)")
			args = append(args, q.Get(k))
		}
	}
	if kind := q.Get("tx_type"); kind != "" {
		query.WriteString(" AND tx_type=?")
		args = append(args, kind)
	}
	if v := q.Get("q"); v != "" {
		query.WriteString(" AND instr(lower(coalesce(note,'')||' '||coalesce(category_name,'')||' '||coalesce(account_name,'')||' '||coalesce(tags_csv,'')),lower(?))>0")
		args = append(args, v)
	}
	rows, e := t.Query(query.String()+" ORDER BY julianday(happened_at) DESC,tx_index DESC,sync_id LIMIT ? OFFSET ?", append(args, limit, offset)...)
	check(e)
	defer rows.Close()
	out := []M{}
	names := strings.Split(mobileFields+",last_change_id,created_by_email,created_by_display_name,created_by_avatar_version", ",")
	for rows.Next() {
		vals := make([]any, len(names))
		ptrs := make([]any, len(names))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		check(rows.Scan(ptrs...))
		m := M{"ledger_id": l.external, "ledger_name": l.name}
		for i, k := range names {
			v := vals[i]
			if k == "tag_ids" || k == "attachments" {
				if s, ok := v.(string); ok {
					check(json.Unmarshal([]byte(s), &v))
				}
			}
			m[k] = v
		}
		uid, _ := m["created_by_user_id"].(string)
		ver, _ := m["created_by_avatar_version"].(int64)
		m["created_by_avatar_url"] = avatarURL(uid, int(ver))
		tags, _ := m["tags"].(string)
		m["tags_list"] = strings.FieldsFunc(tags, func(r rune) bool { return r == ',' })
		out = append(out, m)
	}
	check(rows.Err())
	return out
}
func (s *server) read(u session, p []string, q url.Values) any {
	var out any
	s.view(func(t *store.Tx) {
		if len(p) == 2 {
			rows, e := t.Query("SELECT external_id FROM ledgers JOIN ledger_members m ON m.ledger_id=ledgers.id WHERE m.user_id=? ORDER BY created_at DESC", u.uid)
			check(e)
			defer rows.Close()
			list := []M{}
			for rows.Next() {
				var ext string
				check(rows.Scan(&ext))
				list = append(list, ledgerInfo(t, lookup(t, ext, u.uid)))
			}
			check(rows.Err())
			out = list
			return
		}
		l, ok := findLedger(t, p[2], u.uid)
		ensure(ok, 404, "Ledger not found")
		if len(p) == 3 {
			out = ledgerInfo(t, l)
			return
		}
		require(len(p) == 4, 404)
		switch p[3] {
		case "stats":
			out = ledgerStats(t, l, u.uid)
		case "transactions":
			out = readTransactions(t, l, q)
		case "accounts", "categories", "tags":
			data := sharedResources(t, l)[p[3]].([]M)
			var cursor int64
			check(t.QueryRow("SELECT coalesce(max(change_id),0) FROM sync_changes WHERE ledger_id=?", l.id).Scan(&cursor))
			for _, m := range data {
				m["id"] = m["sync_id"]
				m["ledger_id"] = l.external
				m["ledger_name"] = l.name
				m["last_change_id"] = cursor
				m["created_by_user_id"] = l.owner
			}
			out = data
		default:
			panic(problem(404))
		}
	})
	return out
}
