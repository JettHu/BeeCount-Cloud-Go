package store

import (
	"encoding/json"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/transaction"
	"strings"
)

// Workspace always restricts the input to current memberships. The caller
// cannot choose another user's workspace, even with a user_id query parameter.
type Workspace struct {
	User, Ledger string
	Owned        bool
}

func (w Workspace) books() (string, []any) {
	books := visibleBooks
	if w.Owned {
		books += " AND l.user_id=?1"
	}
	return books, []any{w.User, w.Ledger}
}
func (t *Tx) WorkspaceCounts(w Workspace) (int64, int64, int64, *string, error) {
	books, args := w.books()
	var n, days, distinct int64
	var at *string
	e := t.QueryRow("SELECT count(*),coalesce(cast(julianday(date('now'))-julianday(date(min(julianday(happened_at)))) as integer)+1,0),count(distinct date(happened_at)),(SELECT happened_at FROM read_tx_projection WHERE ledger_id IN (SELECT id FROM ("+books+")) ORDER BY julianday(happened_at) LIMIT 1) FROM read_tx_projection WHERE ledger_id IN (SELECT id FROM ("+books+"))", args...).Scan(&n, &days, &distinct, &at)
	return n, days, distinct, at, e
}

type Filter struct {
	MCPOrder, SkipExcluded bool
	CategoryIDs            []string
	CategoryName           string
	Workspace
	Type, Account, Text, ID, Tag, Category, AccountID, Start, End string
	Min, Max                                                      *float64
	Children                                                      bool
	IDs                                                           []string
}

func (f Filter) where() (string, []any) {
	books, args := f.books()
	q := " FROM read_tx_projection r JOIN ledgers l ON l.id=r.ledger_id WHERE r.ledger_id IN (SELECT id FROM (" + books + "))"
	add := func(cond string, v any) { q += " AND " + cond; args = append(args, v) }
	if len(f.IDs) > 0 {
		add("r.sync_id IN (SELECT value FROM json_each(?))", mustJSON(f.IDs))
		return q, args
	}
	if f.SkipExcluded {
		q += " AND r.exclude_from_stats=0"
	}
	if f.MCPOrder && f.Account != "" {
		add("? IN (r.account_name,r.from_account_name,r.to_account_name)", f.Account)
		f.Account = ""
	}
	if f.MCPOrder {
		for _, spec := range []struct {
			match    string
			value    string
			fallback string
			enabled  bool
		}{
			{"c.sync_id IN (SELECT value FROM json_each(?))", mustJSON(f.CategoryIDs), "r.category_sync_id IN (SELECT value FROM json_each(?))", len(f.CategoryIDs) > 0},
			{"c.name=?", f.CategoryName, "r.category_name=?", f.CategoryName != ""},
		} {
			if !spec.enabled {
				continue
			}
			clause := spec.fallback + " OR EXISTS(SELECT 1 FROM user_category_projection c WHERE c.user_id=l.user_id AND " + spec.match + " AND ("
			args = append(args, spec.value, spec.value)
			clause += "r.category_sync_id=c.sync_id OR (coalesce(r.category_sync_id,'')='' AND r.category_name=c.name AND r.category_kind=c.kind)"
			if f.Children {
				clause += " OR r.category_sync_id IN (SELECT sync_id FROM user_category_projection child WHERE child.user_id=c.user_id AND child.parent_sync_id=c.sync_id)"
			}
			q += " AND (" + clause + ")))"
		}
	}
	if f.Type != "" {
		add("r.tx_type=?", f.Type)
	}
	if f.ID != "" {
		add("r.sync_id=?", f.ID)
	}
	if f.Tag != "" {
		add("EXISTS(SELECT 1 FROM json_each(r.tag_sync_ids_json) WHERE value=?)", f.Tag)
	}
	if f.Category != "" {
		cond := "r.category_sync_id=?"
		if f.Children {
			cond = "(" + cond + " OR r.category_sync_id IN (SELECT sync_id FROM user_category_projection WHERE user_id=l.user_id AND parent_sync_id=?))"
			args = append(args, f.Category)
		}
		add(cond, f.Category)
	}
	if f.AccountID != "" {
		add("? IN (r.account_sync_id,r.from_account_sync_id,r.to_account_sync_id)", f.AccountID)
	}
	if f.Min != nil {
		add("abs(r.amount)>=?", *f.Min)
	}
	if f.Max != nil {
		add("abs(r.amount)<=?", *f.Max)
	}
	if f.Start != "" {
		add("julianday(r.happened_at)>=julianday(?)", f.Start)
	}
	if f.End != "" {
		add("julianday(r.happened_at)<julianday(?)", f.End)
	}
	for key, fields := range []string{"account_name,from_account_name,to_account_name", "note,category_name,account_name,from_account_name,to_account_name,tags_csv"} {
		v := []string{f.Account, f.Text}[key]
		if v == "" {
			continue
		}
		if f.MCPOrder {
			var clauses []string
			for col := range strings.SplitSeq(fields, ",") {
				clauses = append(clauses, "instr(lower(r."+col+"),lower(?))>0")
				args = append(args, v)
			}
			clauses = append(clauses, "EXISTS(SELECT 1 FROM json_each(r.tag_sync_ids_json) j JOIN user_tag_projection ut ON ut.sync_id=j.value WHERE ut.user_id=l.user_id AND instr(lower(ut.name),lower(?))>0)")
			args = append(args, v)
			q += " AND (" + strings.Join(clauses, " OR ") + ")"
			continue
		}
		var parts []string
		for col := range strings.SplitSeq(fields, ",") {
			parts = append(parts, "r."+col+" LIKE ?")
			args = append(args, "%"+v+"%")
		}
		q += " AND (" + strings.Join(parts, " OR ") + ")"
	}
	return q, args
}
func mustJSON(ids []string) string { v, _ := json.Marshal(ids); return string(v) }
func (t *Tx) WorkspaceTotal(f Filter) (int, error) {
	q, args := f.where()
	var n int
	e := t.QueryRow("SELECT count(*)"+q, args...).Scan(&n)
	return n, e
}
func (t *Tx) WorkspaceTransactions(f Filter, limit, offset int, visit func(map[string]any) error) error {
	q, args := f.where()
	cols := "r." + strings.ReplaceAll(TransactionColumns, ",", ",r.")
	cols += `,l.external_id,l.name,l.currency,(SELECT max(change_id) FROM sync_changes WHERE ledger_id=l.id),
 coalesce(r.created_by_user_id,l.user_id),coalesce(r.last_edited_by_user_id,r.created_by_user_id,l.user_id),
 (SELECT parent_name FROM user_category_projection WHERE user_id=l.user_id AND sync_id=r.category_sync_id)`
	names := strings.Split(transaction.MobileFields+",ledger_id,ledger_name,ledger_currency,last_change_id,created_by_user_id,last_edited_by_user_id,parent_name", ",")
	for _, actor := range []string{"created_by", "last_edited_by"} {
		uid := "coalesce(r.created_by_user_id,l.user_id)"
		if actor == "last_edited_by" {
			uid = "coalesce(r.last_edited_by_user_id,r.created_by_user_id,l.user_id)"
		}
		cols += ",(SELECT email FROM users WHERE id=" + uid + "),(SELECT display_name FROM user_profiles WHERE user_id=" + uid + "),(SELECT avatar_version FROM user_profiles WHERE user_id=" + uid + " AND avatar_file_id IS NOT NULL)"
		names = append(names, actor+"_email", actor+"_display_name", actor+"_avatar_version")
	}
	order := " ORDER BY julianday(r.happened_at) DESC,r.tx_index DESC,r.sync_id,r.ledger_id"
	if f.MCPOrder {
		order = " ORDER BY julianday(r.happened_at) DESC,r.sync_id DESC,r.ledger_id"
		cols += ",r.source_change_id"
		names = append(names, "revision")
	}
	rows, e := t.Query("SELECT "+cols+q+order+" LIMIT ? OFFSET ?", append(args, limit, offset)...)
	if e != nil {
		return e
	}
	defer rows.Close()
	vals := make([]any, len(names))
	ptrs := make([]any, len(names))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if e = rows.Scan(ptrs...); e != nil {
			return e
		}
		m := map[string]any{}
		for i, k := range names {
			v := vals[i]
			if k == "tag_ids" || k == "attachments" {
				if raw, ok := v.(string); ok {
					if e = json.Unmarshal([]byte(raw), &v); e != nil {
						return e
					}
				}
			}
			m[k] = v
		}
		delete(m, "updated_by_user_id")
		if e = visit(m); e != nil {
			return e
		}
	}
	return rows.Err()
}

type Movement struct {
	Type, Account, From, To, Category, Tags string
	IDs                                     []string
	Amount                                  float64
	Excluded                                bool
}

func (t *Tx) Movements(w Workspace, visit func(Movement)) error {
	books, args := w.books()
	rows, e := t.Query(`SELECT tx_type,amount,coalesce(account_sync_id,''),coalesce(from_account_sync_id,''),coalesce(to_account_sync_id,''),coalesce(category_sync_id,''),coalesce(tags_csv,''),coalesce(tag_sync_ids_json,'[]'),exclude_from_stats FROM read_tx_projection WHERE ledger_id IN (SELECT id FROM (`+books+"))", args...)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var r Movement
		var raw string
		if e = rows.Scan(&r.Type, &r.Amount, &r.Account, &r.From, &r.To, &r.Category, &r.Tags, &raw, &r.Excluded); e != nil {
			return e
		}
		if raw != "" {
			if e = json.Unmarshal([]byte(raw), &r.IDs); e != nil {
				return e
			}
		}
		visit(r)
	}
	return rows.Err()
}
func (t *Tx) HasBooks(w Workspace) (bool, error) {
	books, args := w.books()
	var ok bool
	e := t.QueryRow("SELECT EXISTS("+books+")", args...).Scan(&ok)
	return ok, e
}
