package server

import (
	"cmp"
	"encoding/csv"
	"fmt"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func (s *server) registerWorkspace() {
	s.bind("GET /api/v1/web-config", true, func(*request) (any, error) {
		return M{"project_partnerships_enabled": true, "ai_domestic_only": false}, nil
	})
	s.api("GET read/summary", (*request).summary)
	for _, path := range []string{"ledger-counts", "transactions", "transactions.csv", "accounts", "categories", "tags", "attachments"} {
		s.api("GET read/workspace/"+path, (*request).workspaceRead)
	}
}
func (q *request) summary() (any, error) {
	ext := q.r.URL.Query().Get("ledger_id")
	require(ext != "", 422)
	var out M
	q.view(func(t *store.Tx) {
		l, ok := findLedger(t, ext, q.u.uid)
		require(ok, 404)
		m := ledgerInfo(t, l)
		out = M{}
		for _, k := range []string{"ledger_id", "transaction_count", "income_total", "expense_total", "balance"} {
			out[k] = m[k]
		}
		var latest *string
		check(t.QueryRow("SELECT (SELECT happened_at FROM read_tx_projection WHERE ledger_id=? ORDER BY julianday(happened_at) DESC LIMIT 1)", l.id).Scan(&latest))
		out["latest_happened_at"] = latest
	})
	return out, nil
}
func workspaceFilter(w store.Workspace, p url.Values) store.Filter {
	f := store.Filter{Workspace: w, Type: p.Get("tx_type"), Account: p.Get("account_name"), Text: p.Get("q"), ID: p.Get("tx_sync_id"), Tag: p.Get("tag_sync_id"), Category: p.Get("category_sync_id"), AccountID: p.Get("account_sync_id"), Start: p.Get("date_from"), End: p.Get("date_to")}
	for _, at := range []string{f.Start, f.End} {
		if at != "" {
			_, e := time.Parse(time.RFC3339Nano, at)
			require(e == nil, 422)
		}
	}
	for k, dst := range map[string]**float64{"amount_min": &f.Min, "amount_max": &f.Max} {
		if p.Has(k) {
			v, e := strconv.ParseFloat(p.Get(k), 64)
			require(e == nil && !math.IsNaN(v) && !math.IsInf(v, 0), 422)
			*dst = &v
		}
	}
	children, e := strconv.ParseBool(cmp.Or(p.Get("include_children"), "true"))
	require(e == nil, 422)
	direct, e := strconv.ParseBool(cmp.Or(p.Get("direct_only"), "false"))
	require(e == nil, 422)
	f.Children = children && !direct
	return f
}
func (q *request) workspaceRead() (any, error) {
	p := q.r.URL.Query()
	w := store.Workspace{User: q.u.uid, Ledger: p.Get("ledger_id")}
	path := q.parts()[2]
	var out any
	e := store.Within(q.ctx, q.reads, func(t *store.Tx) error {
		switch path {
		case "ledger-counts":
			n, days, distinct, at, e := t.WorkspaceCounts(w)
			out = M{"tx_count": n, "days_since_first_tx": days, "distinct_days": distinct, "first_tx_at": at}
			return e
		case "accounts", "categories", "tags":
			out = workspaceResources(t, w, p, path)
			return nil
		case "attachments":
			out = gallery(t, w, p)
			return nil
		}
		f := workspaceFilter(w, p)
		if path == "transactions.csv" {
			f.IDs = p["tx_ids"]
			return q.exportCSV(t, f, p)
		}
		if !p.Has("limit") {
			p.Set("limit", "20")
		}
		limit, offset := page(p)
		require(limit <= 2000, 422)
		n, e := t.WorkspaceTotal(f)
		if e != nil {
			return e
		}
		items := []M{}
		e = t.WorkspaceTransactions(f, limit, offset, func(m M) error {
			delete(m, "parent_name")
			delete(m, "ledger_currency")
			for _, k := range []string{"created_by", "last_edited_by"} {
				uid, _ := m[k+"_user_id"].(string)
				ver, _ := m[k+"_avatar_version"].(int64)
				m[k+"_avatar_url"] = avatarURL(uid, int(ver))
			}
			tags, _ := m["tags"].(string)
			m["tags_list"] = strings.FieldsFunc(tags, func(r rune) bool { return r == ',' })
			if tags == "" {
				m["tags"] = nil
				m["tags_list"] = []string{}
			}
			items = append(items, m)
			return nil
		})
		out = M{"items": items, "total": n, "limit": limit, "offset": offset}
		return e
	})
	return out, e
}

func (q *request) exportCSV(t *store.Tx, f store.Filter, p url.Values) error {
	offset, e := strconv.Atoi(cmp.Or(p.Get("tz_offset_minutes"), "0"))
	require(e == nil && offset >= -720 && offset <= 840, 422)
	loc := time.FixedZone("", offset*60)
	header := "Type,Category,Subcategory,Amount,Currency,Account,From Account,To Account,Note,Time,Tags,Attachments"
	labels := map[string]string{"income": "Income", "expense": "Expense", "transfer": "Transfer"}
	lang := strings.ToLower(p.Get("lang"))
	if strings.HasPrefix(lang, "zh") {
		header = "类型,分类,二级分类,金额,币种,账户,转出账户,转入账户,备注,时间,标签,附件"
		labels = map[string]string{"income": "收入", "expense": "支出", "transfer": "转账"}
		if lang == "zh-tw" || lang == "zh-hant" {
			header = "類型,分類,二級分類,金額,幣種,帳戶,轉出帳戶,轉入帳戶,備註,時間,標籤,附件"
			labels["transfer"] = "轉帳"
		}
	}
	q.w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	q.w.Header().Set("Content-Disposition", "attachment; filename=transactions.csv")
	q.w.Header().Set("Cache-Control", "private, no-store")
	writer := csv.NewWriter(q.w)
	if e = writer.Write(strings.Split("\ufeff"+header, ",")); e != nil {
		return e
	}
	e = t.WorkspaceTransactions(f, -1, 0, func(m M) error {
		value := func(k string) string { v, _ := m[k].(string); return v }
		at, err := time.Parse(time.RFC3339Nano, value("happened_at"))
		if err != nil {
			at, err = time.Parse("2006-01-02T15:04:05", value("happened_at"))
			if err != nil {
				return err
			}
		}
		cat, sub := value("category_name"), ""
		if parent := value("parent_name"); parent != "" {
			cat, sub = parent, cat
		}
		names := []string{}
		files, _ := m["attachments"].([]any)
		for _, file := range files {
			a, _ := file.(M)
			name, _ := a["originalName"].(string)
			if name == "" {
				name, _ = a["fileName"].(string)
			}
			if name != "" {
				names = append(names, name)
			}
		}
		row := []string{labels[value("tx_type")], cat, sub, fmt.Sprintf("%.2f", m["amount"]), cmp.Or(value("currency_code"), value("ledger_currency")), value("account_name"), value("from_account_name"), value("to_account_name"), value("note"), "  " + at.In(loc).Format("2006-01-02 15:04:05") + "  ", value("tags"), strings.Join(names, ",")}
		for i, v := range row {
			trim := strings.TrimSpace(v)
			if i != 3 && trim != "" && strings.ContainsAny(trim[:1], "=+-@") {
				row[i] = "'" + v
			}
		}
		return writer.Write(row)
	})
	if e != nil {
		return e
	}
	writer.Flush()
	return writer.Error()
}
