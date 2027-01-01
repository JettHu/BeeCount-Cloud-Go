package server

import (
	"encoding/json"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"net/url"
	"strings"
)

func gallery(t *store.Tx, w store.Workspace, p url.Values) M {
	require(w.Ledger != "" && len([]rune(p.Get("q"))) <= 200, 422)
	l, ok := findLedger(t, w.Ledger, w.User)
	require(ok, 404)
	if !p.Has("limit") {
		p.Set("limit", "40")
	}
	limit, offset := page(p)
	require(limit <= 100, 422)
	f := workspaceFilter(w, p)
	const refs = `WITH refs AS (SELECT r.*,j.value AS ref,
 nullif(json_extract(j.value,'$.cloudFileId'),'') AS cloud,
 coalesce(nullif(json_extract(j.value,'$.cloudFileId'),''),'local:'||r.sync_id||':'||j.key) AS file_key
 FROM read_tx_projection r JOIN json_each(CASE WHEN json_valid(r.attachments_json) THEN r.attachments_json ELSE '[]' END) j
 WHERE r.ledger_id=?1 AND CASE WHEN j.type='object' THEN json_extract(j.value,'$.fileName') END IS NOT NULL),
 matched AS (SELECT * FROM refs WHERE
 (?2='' OR julianday(happened_at)>=julianday(?2)) AND (?3='' OR julianday(happened_at)<julianday(?3))
 AND (?4='' OR category_sync_id=?4 OR (?5 AND category_sync_id IN (SELECT sync_id FROM user_category_projection WHERE user_id=?6 AND parent_sync_id=?4)))
 AND (?7='' OR instr(lower(coalesce(json_extract(ref,'$.originalName'),'')||' '||json_extract(ref,'$.fileName')||' '||coalesce(note,'')||' '||coalesce(category_name,'')||' '||coalesce(account_name,'')||' '||amount),lower(?7))>0)) `
	args := []any{l.id, f.Start, f.End, f.Category, f.Children, l.owner, strings.TrimSpace(f.Text)}
	var total, n int
	check(t.QueryRow(refs+"SELECT count(distinct file_key),count(distinct sync_id) FROM matched", args...).Scan(&total, &n))
	rows, e := t.Query(refs+`, selected AS (SELECT file_key,max(julianday(happened_at)) dt,happened_at latest FROM matched GROUP BY file_key ORDER BY dt DESC,file_key LIMIT ?8 OFFSET ?9)
 SELECT r.file_key,r.ref,s.latest,f.mime_type,CASE WHEN r.cloud IS NULL THEN 'pending' WHEN f.id IS NULL THEN 'missing' ELSE 'ready' END,
 r.sync_id,r.note,r.category_name,r.category_sync_id,r.amount,r.tx_type,r.currency_code,r.native_amount,r.happened_at
 FROM refs r JOIN selected s ON r.file_key=s.file_key LEFT JOIN attachment_files f ON f.id=r.cloud AND f.ledger_id=?1 AND f.attachment_kind='transaction'
 ORDER BY s.dt DESC,r.file_key,julianday(r.happened_at) DESC,r.sync_id`, append(args, limit, offset)...)
	check(e)
	defer rows.Close()
	items := []M{}
	var prev, last string
	var item M
	for rows.Next() {
		var key, ref, date, status, id, typ, at string
		var mime, note, cat, cid, currency *string
		var amount float64
		var native *float64
		check(rows.Scan(&key, &ref, &date, &mime, &status, &id, &note, &cat, &cid, &amount, &typ, &currency, &native, &at))
		if key != prev {
			var a M
			check(json.Unmarshal([]byte(ref), &a))
			item = M{"key": key, "attachment": a, "happened_at": date, "mime_type": mime, "status": status, "transactions": []M{}}
			items = append(items, item)
			prev = key
			last = ""
		}
		if last == id {
			continue
		}
		last = id
		item["transactions"] = append(item["transactions"].([]M), M{"id": id, "ledger_id": l.external, "note": note, "category_name": cat, "category_id": cid, "amount": amount, "tx_type": typ, "currency_code": currency, "native_amount": native, "happened_at": at})
	}
	check(rows.Err())
	return M{"items": items, "total": total, "transaction_total": n, "limit": limit, "offset": offset}
}
