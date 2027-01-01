package server

import (
	"encoding/json"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"strconv"
)

type orphan struct {
	Type     string  `json:"type"`
	Title    string  `json:"title"`
	Subtitle string  `json:"subtitle"`
	User     string  `json:"user_id"`
	Row      string  `json:"row_id"`
	Sync     string  `json:"sync_id"`
	File     *string `json:"file_path"`
	Size     int64   `json:"size_bytes"`
	Clean    bool    `json:"can_clean"`
	Extra    struct {
		Sync    string `json:"sync_id"`
		Field   string `json:"field,omitempty"`
		Ledger  string `json:"ledger_id"`
		Version int64  `json:"source_change_id"`
		Ref     string `json:"reference"`
	} `json:"extra"`
}
type issueList struct {
	Database []orphan `json:"db_orphans"`
	Files    []orphan `json:"file_orphans"`
	Sync     []orphan `json:"sync_orphans"`
	Total    int      `json:"total_count"`
	Bytes    int64    `json:"total_size_bytes"`
}
type refSpec struct{ kind, column, table, key, label string }

// SQL identifiers come only from this fixed list. Never use the field, path,
// user or flag supplied by a browser as authority to clean a record.
var refs = []refSpec{
	{"tx_missing_category", "category_sync_id", "user_category_projection", "categoryId", "分类"},
	{"tx_missing_account", "account_sync_id", "user_account_projection", "accountId", "账户"},
	{"tx_missing_from_account", "from_account_sync_id", "user_account_projection", "fromAccountId", "转出账户"},
	{"tx_missing_to_account", "to_account_sync_id", "user_account_projection", "toAccountId", "转入账户"},
	{"budget_missing_category", "category_sync_id", "user_category_projection", "", "预算分类"},
}

func brokenRefs(t *store.Tx) []orphan {
	issues := []orphan{}
	for _, s := range refs {
		table := "read_tx_projection"
		if s.key == "" {
			table = "read_budget_projection"
		}
		rows, e := t.Query("SELECT l.user_id,r.ledger_id,r.sync_id,r.source_change_id,r." + s.column + " FROM " + table + " r JOIN ledgers l ON r.ledger_id=l.id WHERE coalesce(r." + s.column + ",'')<>'' AND NOT EXISTS(SELECT 1 FROM " + s.table + " a WHERE a.user_id=l.user_id AND a.sync_id=r." + s.column + ")")
		check(e)
		for rows.Next() {
			a := orphan{Type: s.kind, Clean: s.key != "", Title: s.label + "引用失效"}
			check(rows.Scan(&a.User, &a.Extra.Ledger, &a.Sync, &a.Extra.Version, &a.Extra.Ref))
			a.Extra.Sync = a.Sync
			if s.table == "user_account_projection" {
				a.Extra.Field = s.column
			}
			a.Row = a.Extra.Ledger + ":" + a.Sync
			a.Subtitle = "缺少 " + a.Extra.Ref
			issues = append(issues, a)
		}
		check(rows.Err())
		check(rows.Close())
	}
	return issues
}
func scanIssues(t *store.Tx) issueList {
	r := issueList{Database: brokenRefs(t), Files: []orphan{}, Sync: []orphan{}}
	rows, e := t.Query(`SELECT c.user_id,c.sync_id FROM user_category_projection c WHERE
 (c.level=2 OR trim(coalesce(c.parent_sync_id,''))<>'' OR trim(coalesce(c.parent_name,''))<>'')
 AND NOT EXISTS(SELECT 1 FROM user_category_projection p WHERE p.user_id=c.user_id AND p.sync_id<>c.sync_id AND p.kind=c.kind AND coalesce(p.level,1)=1 AND trim(coalesce(p.parent_sync_id,''))='' AND trim(coalesce(p.parent_name,''))='' AND (p.sync_id=trim(c.parent_sync_id) OR (trim(coalesce(c.parent_sync_id,''))='' AND trim(p.name)=trim(c.parent_name))))`)
	check(e)
	for rows.Next() {
		a := orphan{Type: "category_missing_parent", Title: "缺少父分类", Subtitle: "请检查父级关系"}
		check(rows.Scan(&a.User, &a.Sync))
		a.Row = a.User + ":" + a.Sync
		r.Database = append(r.Database, a)
	}
	check(rows.Err())
	check(rows.Close())
	// A new upload may still be awaiting its transaction. Report it but
	// never delete blobs based on a point-in-time absence of references.
	rows, e = t.Query(`SELECT f.id,f.user_id,f.size_bytes,b.id IS NULL FROM attachment_files f LEFT JOIN attachment_blobs b ON b.id=f.id
 WHERE b.id IS NULL OR (NOT EXISTS(SELECT 1 FROM user_profiles WHERE avatar_file_id=f.id)
 AND NOT EXISTS(SELECT 1 FROM user_category_projection WHERE icon_cloud_file_id=f.id)
 AND NOT EXISTS(SELECT 1 FROM read_tx_projection r,json_each(CASE WHEN json_valid(r.attachments_json) THEN r.attachments_json ELSE '[]' END) j
 WHERE r.ledger_id=f.ledger_id AND CASE WHEN j.type='object' THEN json_extract(j.value,'$.cloudFileId') END=f.id))`)
	check(e)
	for rows.Next() {
		a := orphan{Type: "attachment_no_ref", Title: "未关联的附件", Subtitle: "可能仍在同步"}
		var missing bool
		check(rows.Scan(&a.Row, &a.User, &a.Size, &missing))
		if missing {
			a.Type = "attachment_file_missing"
			a.Title = "附件内容缺失"
			a.Subtitle = "请检查备份"
		} else {
			r.Bytes += a.Size
		}
		r.Files = append(r.Files, a)
	}
	check(rows.Err())
	check(rows.Close())
	rows, e = t.Query(`SELECT DISTINCT r.user_id,r.ledger_id,r.sync_id FROM read_tx_projection r,json_each(CASE WHEN json_valid(r.attachments_json) THEN r.attachments_json ELSE '[]' END) j
 WHERE CASE WHEN j.type='object' THEN nullif(json_extract(j.value,'$.cloudFileId'),'') END IS NOT NULL
 AND NOT EXISTS(SELECT 1 FROM attachment_files f WHERE f.ledger_id=r.ledger_id AND f.id=json_extract(j.value,'$.cloudFileId'))`)
	check(e)
	for rows.Next() {
		a := orphan{Type: "tx_ref_broken_attachment", Title: "交易附件引用失效", Subtitle: "请检查备份"}
		check(rows.Scan(&a.User, &a.Extra.Ledger, &a.Sync))
		a.Row = a.Extra.Ledger + ":" + a.Sync
		r.Files = append(r.Files, a)
	}
	check(rows.Err())
	check(rows.Close())
	for kind, table := range map[string]string{"transaction": "read_tx_projection", "budget": "read_budget_projection", "account": "user_account_projection", "category": "user_category_projection", "tag": "user_tag_projection"} {
		scope := "p.user_id=c.user_id"
		if kind == "transaction" || kind == "budget" {
			scope = "p.ledger_id=c.ledger_id"
		}
		rows, e = t.Query("SELECT c.change_id,c.user_id,c.entity_sync_id FROM sync_changes c WHERE c.action!='delete' AND c.entity_type=? AND NOT EXISTS(SELECT 1 FROM "+table+" p WHERE "+scope+" AND p.sync_id=c.entity_sync_id)", kind)
		check(e)
		for rows.Next() {
			a := orphan{Type: "sync_change_missing_entity", Title: "同步记录缺少实体", Subtitle: kind}
			var id int64
			check(rows.Scan(&id, &a.User, &a.Sync))
			a.Row = strconv.FormatInt(id, 10)
			r.Sync = append(r.Sync, a)
		}
		check(rows.Err())
		check(rows.Close())
	}
	r.Total = len(r.Database) + len(r.Files) + len(r.Sync)
	return r
}

func (q *request) cleanup() (any, error) {
	if q.r.Method == "GET" {
		var report issueList
		q.view(func(t *store.Tx) { require(q.adminScope(t), 403); report = scanIssues(t) })
		return report, nil
	}
	if !q.u.ops {
		return nil, problem(403)
	}
	var body struct {
		Records []orphan `json:"records"`
	}
	require(json.Unmarshal([]byte(encoded(q.b.Raw)), &body) == nil && body.Records != nil && len(body.Records) <= 500, 422)
	failures := []M{}
	count := 0
	notices := map[ledger]int64{}
	q.tx(func(t *store.Tx) {
		require(q.adminScope(t), 403)
		// Re-scan under the same SQLite write lock and match the precise version.
		type identity struct{ Kind, Ledger, ID string }
		valid := map[identity]orphan{}
		for _, a := range brokenRefs(t) {
			if a.Clean {
				valid[identity{a.Type, a.Extra.Ledger, a.Sync}] = a
			}
		}
		type txKey struct{ ledger, id string }
		batch := map[txKey][]orphan{}
		for _, a := range body.Records {
			k := identity{a.Type, a.Extra.Ledger, a.Sync}
			current, ok := valid[k]
			if !ok || current.Row != a.Row || current.User != a.User || current.Extra != a.Extra {
				failures = append(failures, M{"record_key": a.Type + ":" + a.Row, "error": "stale or unsupported record"})
				continue
			}
			delete(valid, k)
			key := txKey{k.Ledger, k.ID}
			batch[key] = append(batch[key], current)
		}
		for k, records := range batch {
			var l ledger
			check(t.QueryRow("SELECT id,external_id,user_id,name,currency FROM ledgers WHERE id=?", k.ledger).Scan(&l.id, &l.external, &l.owner, &l.name, &l.currency))
			item, e := t.Transaction(k.ledger, k.id)
			check(e)
			require(validTransaction(item), 409)
			for _, a := range records {
				for _, s := range refs {
					if a.Type == s.kind {
						item[s.key] = nil
					}
				}
			}
			item["updatedByUserId"] = q.u.uid
			n := exec(t, insertChangeSQL, l.owner, l.id, "transaction", k.id, "upsert", encoded(item), now(), q.u.device, q.u.uid, "ledger")
			storeProjection(t, l, k.id, item, n)
			notices[l] = n
			count += len(records)
		}
		if count > 0 {
			exec(t, "INSERT INTO audit_logs(user_id,action,metadata_json) VALUES(?,'admin_repair_references',?)", q.u.uid, encoded(M{"count": count}))
		}
	})
	for l, n := range notices {
		q.broadcast(l, n)
	}
	return M{"success_count": count, "failures": failures}, nil
}
