package server

import (
	"encoding/json"
	"fmt"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/csvimport"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

type importCache struct {
	sync.Mutex
	jobs map[string]*importJob
}
type importOptions struct {
	Mapping  csvimport.Mapping `json:"mapping"`
	Ledger   string            `json:"target_ledger_id"`
	Strategy string            `json:"dedup_strategy"`
	Tags     []string          `json:"auto_tag_names"`
}
type importJob struct {
	mu          sync.Mutex
	user, token string
	expires     time.Time
	sheet       csvimport.Sheet
	opt         importOptions
}

func (s *server) registerImports() {
	s.api("POST import/upload", (*request).stageCSV)
	s.api("POST import/{token}/preview", (*request).importCSV)
	s.api("POST import/{token}/execute", (*request).importCSV)
	s.api("DELETE import/{token}", (*request).importCSV)
}
func (c *importCache) remove(token string) {
	c.Lock()
	defer c.Unlock()
	delete(c.jobs, token)
}
func (c *importCache) add(j *importJob) {
	c.Lock()
	defer c.Unlock()
	if c.jobs == nil {
		c.jobs = map[string]*importJob{}
	}
	n := 0
	for _, other := range c.jobs {
		if other.user == j.user {
			n++
		}
	}
	require(n < 2 && len(c.jobs) < 8, 429)
	c.jobs[j.token] = j
	token := j.token
	time.AfterFunc(time.Until(j.expires), func() { c.remove(token) })
}
func (q *request) stageCSV() (any, error) {
	q.r.Body = http.MaxBytesReader(q.w, q.r.Body, (1<<20)+65536)
	require(q.r.ParseMultipartForm(1<<21) == nil, 400)
	defer q.r.MultipartForm.RemoveAll()
	f, h, e := q.r.FormFile("file")
	require(e == nil, 422)
	defer f.Close()
	require(h.Size <= 1<<20, 413)
	data, e := io.ReadAll(f)
	require(e == nil, 400)
	offset := 0
	if s := q.r.FormValue("tz_offset_minutes"); s != "" {
		offset, e = strconv.Atoi(s)
		require(e == nil, 422)
	}
	sheet, e := csvimport.Parse(data, offset)
	require(e == nil, 422)
	j := &importJob{sheet: sheet, user: q.u.uid, token: "imp_" + id(), expires: time.Now().UTC().Add(30 * time.Minute), opt: importOptions{sheet.Suggested, q.r.FormValue("target_ledger_id"), "skip_duplicates", []string{}}}
	out := q.processCSV(j, j.opt, false)
	q.imports.add(j)
	return out, nil
}
func (q *request) importCSV() (any, error) {
	token := q.param("token")
	c := &q.imports
	c.Lock()
	j := c.jobs[token]
	c.Unlock()
	require(j != nil && j.user == q.u.uid, 410)
	j.mu.Lock()
	defer j.mu.Unlock()
	c.Lock()
	valid := c.jobs[token] == j
	c.Unlock()
	require(valid && time.Now().Before(j.expires), 410)
	if q.r.Method == "DELETE" {
		c.remove(token)
		return M{"cancelled": true}, nil
	}
	if q.parts()[2] == "preview" {
		opt := j.opt
		raw := encoded(q.b.Raw)
		require(len(raw) < 16384, 413)
		// Decode into a copy so an invalid edit cannot mutate a prior preview.
		opt.Tags = append([]string{}, opt.Tags...)
		opt.Mapping.Tags = append([]string{}, opt.Mapping.Tags...)
		if q.b.Raw["mapping"] != nil {
			opt.Mapping = csvimport.Mapping{Strip: true, Offset: j.opt.Mapping.Offset, Tags: []string{}}
		}
		require(json.Unmarshal([]byte(raw), &opt) == nil && (opt.Strategy == "insert_all" || opt.Strategy == "skip_duplicates"), 422)
		out := q.processCSV(j, opt, false)
		j.opt = opt
		return out, nil
	}
	require(j.opt.Ledger != "", 400)
	out := q.processCSV(j, j.opt, true)
	event := "complete"
	if out["code"] != nil {
		event = "error"
	} else {
		c.remove(token)
	}
	q.w.Header().Set("Content-Type", "text/event-stream")
	q.w.Header().Set("Cache-Control", "no-store")
	fmt.Fprintf(q.w, "event: %s\ndata: %s\n\n", event, encoded(out))
	return nil, nil
}

// Re-evaluate access and duplicates inside the write transaction. No sync
// notification or completion event can escape before commit.
func (q *request) processCSV(j *importJob, opt importOptions, write bool) M {
	notices := map[ledger]int64{}
	var out M
	q.transaction(!write, func(t *store.Tx) {
		var l ledger
		if opt.Ledger != "" {
			l = lookup(t, opt.Ledger, q.u.uid)
			require(l.role == "owner", 403)
		}
		rows := []csvimport.Row{}
		samples, issues := []M{}, []M{}
		seen := map[struct {
			typ, at string
			cents   int64
		}]bool{}
		var income, expense int64
		var first, last string
		counts := M{"income_count": 0, "expense_count": 0, "transfer_count": 0}
		skipped := 0
		for i, raw := range j.sheet.Rows {
			r, field := opt.Mapping.Decode(raw, l.currency, opt.Tags)
			if field != "" {
				issues = append(issues, M{"code": "IMPORT_PARSE_ERROR", "row_number": i + 2, "field_name": field, "message": "Invalid or unsupported field", "raw_line": ""})
				continue
			}
			if len(samples) < 10 {
				samples = append(samples, M{"source_row_number": i + 2, "tx_type": r.Type, "amount": csvimport.Money(r.Cents), "happened_at": r.At, "category_name": r.Category, "account_name": r.Account, "from_account_name": r.From, "to_account_name": r.To, "parent_category_name": nil, "note": r.Note, "tag_names": r.Tags})
			}
			if first == "" || r.At < first {
				first = r.At
			}
			if last < r.At {
				last = r.At
			}
			k := r.Type + "_count"
			counts[k] = counts[k].(int) + 1
			switch r.Type {
			case "income":
				income += r.Cents
			case "expense":
				expense += r.Cents
			}
			if opt.Strategy == "skip_duplicates" {
				key := struct {
					typ, at string
					cents   int64
				}{r.Type, r.At, r.Cents}
				existing := seen[key]
				if !existing && l.id != "" {
					check(t.QueryRow("SELECT EXISTS(SELECT 1 FROM read_tx_projection WHERE ledger_id=? AND happened_at=? AND tx_type=? AND amount=?)", l.id, r.At, r.Type, float64(r.Cents)/100).Scan(&existing))
				}
				seen[key] = true
				if existing {
					skipped++
					continue
				}
			}
			rows = append(rows, r)
		}
		if write && len(issues) > 0 {
			out = issues[0]
			out["total_errors"] = len(issues)
			return
		}
		stats := M{"total_rows": len(j.sheet.Rows), "time_range_start": first, "time_range_end": last, "total_signed_amount": csvimport.Money(income - expense), "by_type": counts, "parse_errors": issues[:min(10, len(issues))], "parse_errors_total": len(issues), "parse_warnings": []string{}, "parse_warnings_total": 0, "skipped_dedup": skipped}
		counts["income_total"] = csvimport.Money(income)
		counts["expense_total"] = csvimport.Money(expense)
		q.importRows(t, l, rows, stats, write, notices)
		if write {
			var cursor int64
			check(t.QueryRow("SELECT coalesce(max(change_id),0) FROM sync_changes WHERE ledger_id=?", l.id).Scan(&cursor))
			out = M{"new_change_id": cursor, "created_tx_count": len(rows), "skipped_count": skipped}
			exec(t, "INSERT INTO audit_logs(user_id,ledger_id,action,metadata_json) VALUES(?,?,?,?)", q.u.uid, l.id, "import_execute", encoded(out))
			return
		}
		out = M{"import_token": j.token, "expires_at": j.expires, "headers": j.sheet.Headers, "source_format": "generic", "suggested_mapping": j.sheet.Suggested, "current_mapping": opt.Mapping, "target_ledger_id": opt.Ledger, "dedup_strategy": opt.Strategy, "auto_tag_names": opt.Tags, "sample_rows": j.sheet.Rows[:min(5, len(j.sheet.Rows))], "sample_transactions": samples, "stats": stats}
	})
	for l, n := range notices {
		q.broadcast(l, n)
	}
	return out
}

func (q *request) importRows(t *store.Tx, l ledger, rows []csvimport.Row, stats M, write bool, notices map[ledger]int64) {
	type ref struct{ entity, kind, name string }
	known := map[ref]string{}
	used := map[ref]bool{}
	groups := map[string]string{"account": "accounts", "tag": "tags", "category": "categories"}
	for entity, group := range groups {
		stats[group] = M{"new_names": []string{}, "matched_names": []string{}}
		if l.id == "" {
			continue
		}
		for _, m := range resourceItems(t, entity, l) {
			if parent, _ := m["parentSyncId"].(string); parent != "" {
				continue
			}
			kind, _ := m["kind"].(string)
			name, _ := m["name"].(string)
			k := ref{entity, kind, name}
			if _, ok := known[k]; ok {
				known[k] = ""
			} else {
				known[k], _ = m["syncId"].(string)
			}
		}
	}
	apply := func(d delta) {
		d.LocalWrite = true
		d.Updated = now()
		d.Ledger = l.external
		require(applyDelta(t, q.u.uid, q.u.device, d, notices).Status == "accepted", 409)
	}
	resolve := func(entity, kind, name string) string {
		k := ref{entity, kind, name}
		if used[k] {
			return known[k]
		}
		used[k] = true
		group := stats[groups[entity]].(M)
		key, exists := known[k]
		field := "matched_names"
		if !exists {
			field = "new_names"
			if write {
				d := delta{ID: id(), Entity: entity, Action: "upsert"}
				editResource(t, l, &d, M{"name": name, "kind": kind, "level": 1, "account_type": "bank_card", "currency": l.currency, "initial_balance": 0}, true)
				apply(d)
				key = d.ID
				known[k] = key
			}
		} else {
			ensure(key != "", 409, "ambiguous resource name")
		}
		group[field] = append(group[field].([]string), name)
		return key
	}
	for _, r := range rows {
		patch := M{"amount": float64(r.Cents) / 100, "tx_type": r.Type, "happened_at": r.At, "note": r.Note}
		if r.Category != "" {
			patch["category_name"] = r.Category
			patch["category_kind"] = r.Type
			patch["category_id"] = resolve("category", r.Type, r.Category)
		}
		for _, a := range []struct{ k, name string }{{"account", r.Account}, {"from_account", r.From}, {"to_account", r.To}} {
			if a.name != "" {
				patch[a.k+"_name"] = a.name
				patch[a.k+"_id"] = resolve("account", "", a.name)
			}
		}
		ids := []string{}
		for _, tag := range r.Tags {
			ids = append(ids, resolve("tag", "", tag))
		}
		patch["tags"] = r.Tags
		patch["tag_ids"] = ids
		if write {
			d := delta{ID: id(), Entity: "transaction", Action: "upsert"}
			check(editTransaction(t, l, &d, patch, true))
			apply(d)
		}
	}
}
