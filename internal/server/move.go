package server

import (
	"database/sql"
	"encoding/json"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"net/http"
	"regexp"
	"strings"
)

var uuidPattern = regexp.MustCompile("(?i)^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")

func moveFiles(t *store.Tx, src, dst ledger, p M, ids M, prepare bool) {
	if p["attachments"] == nil {
		return
	}
	files, ok := p["attachments"].([]any)
	ensure(ok, 409, "MOVE_ATTACHMENT_MISSING")
	for _, v := range files {
		m, _ := v.(M)
		old, _ := m["cloudFileId"].(string)
		if dest, ok := ids[old]; ok {
			m["cloudFileId"] = dest
			continue
		}
		var hash string
		ensure(t.QueryRow("SELECT sha256 FROM attachment_files f JOIN attachment_blobs b ON b.id=f.id WHERE f.id=? AND ledger_id=? AND attachment_kind='transaction'", old, src.id).Scan(&hash) == nil, 409, "MOVE_ATTACHMENT_MISSING")
		if prepare {
			continue
		}
		var next string
		e := t.QueryRow("SELECT id FROM attachment_files WHERE ledger_id=? AND sha256=? AND attachment_kind='transaction'", dst.id, hash).Scan(&next)
		if e == sql.ErrNoRows {
			next = id()
			exec(t, `INSERT INTO attachment_files(id,ledger_id,user_id,sha256,size_bytes,mime_type,file_name,storage_path) SELECT ?,?,user_id,sha256,size_bytes,mime_type,file_name,? FROM attachment_files WHERE id=?`, next, dst.id, "sqlite:"+next, old)
			exec(t, "INSERT INTO attachment_blobs SELECT ?,data FROM attachment_blobs WHERE id=?", next, old)
		} else {
			check(e)
		}
		ids[old] = next
		m["cloudFileId"] = next
	}
}
func (s *server) move(u session, source string, b M, h http.Header, prepare bool) any {
	target, _ := b["target_ledger_id"].(string)
	op := strings.ToLower(h.Get("Idempotency-Key"))
	values, _ := b["items"].([]any)
	if prepare {
		values, _ = b["transaction_ids"].([]any)
	} else {
		require(uuidPattern.MatchString(op) && h.Get("X-Device-ID") == u.device, 422)
	}
	require(len(values) > 0 && len(values) <= 500 && target != "", 422)
	hash := digest(encoded([]any{source, b}))
	result := M{}
	items := []M{}
	files := M{}
	notices := map[ledger]int64{}
	s.tx(func(t *store.Tx) {
		if !prepare {
			var prior, raw string
			e := t.QueryRow("SELECT fingerprint,response FROM move_replays WHERE actor=? AND request_id=?", u.uid, op).Scan(&prior, &raw)
			if e == nil {
				ensure(hash == prior, 409, "MOVE_OPERATION_REUSED")
				check(json.Unmarshal([]byte(raw), &result))
				return
			}
			if e != sql.ErrNoRows {
				check(e)
			}
		}
		ensure(source != target, 409, "MOVE_SAME_LEDGER")
		load := func(ext string) ledger {
			l, ok := findLedger(t, ext, u.uid)
			ensure(ok, 404, "Ledger not found")
			ensure(l.owner == u.uid, 403, "MOVE_REQUIRES_OWNER")
			var n int
			check(t.QueryRow("SELECT count(*) FROM ledger_members WHERE ledger_id=?", l.id).Scan(&n))
			ensure(n == 1, 409, "MOVE_REQUIRES_PRIVATE_LEDGERS")
			return l
		}
		src, dst := load(source), load(target)
		ensure(strings.EqualFold(src.currency, dst.currency), 409, "MOVE_REQUIRES_SAME_CURRENCY")
		seen := map[string]bool{}
		stamp := now()
		var index int64
		check(t.QueryRow("SELECT coalesce(max(tx_index),0) FROM read_tx_projection WHERE ledger_id=?", dst.id).Scan(&index))
		for _, v := range values {
			key, _ := v.(string)
			var rev float64
			if !prepare {
				m, _ := v.(M)
				key, _ = m["sync_id"].(string)
				rev, _ = m["revision"].(float64)
			}
			require(key != "", 422)
			ensure(!seen[key], 422, "MOVE_DUPLICATE_SELECTION")
			seen[key] = true
			var n int64
			ensure(t.QueryRow("SELECT source_change_id FROM read_tx_projection WHERE ledger_id=? AND sync_id=?", src.id, key).Scan(&n) == nil && (prepare || float64(n) == rev), 409, "MOVE_SOURCE_CHANGED")
			var conflict bool
			check(t.QueryRow(`SELECT EXISTS(SELECT 1 FROM mcp_sources a JOIN mcp_sources b
 ON a.system=b.system AND a.external_id=b.external_id
 WHERE a.ledger_id=? AND a.sync_id=? AND b.ledger_id=?)`, src.id, key, dst.id).Scan(&conflict))
			ensure(!conflict, 409, "MOVE_SOURCE_CONFLICT")
			p := projection(t, src.id, key)
			moveFiles(t, src, dst, p, files, prepare)
			for k, v := range p {
				if v == nil || k == "updatedByUserId" || k == "txIndex" && v == int64(0) {
					delete(p, k)
				}
			}
			if prepare {
				items = append(items, M{"sync_id": key, "revision": n, "transaction": p})
				continue
			}
			next := id()
			index++
			p["syncId"] = next
			p["txIndex"] = index
			emit := func(l ledger, key, action string, data M) int64 {
				cursor := exec(t, `INSERT INTO sync_changes(user_id,ledger_id,entity_type,entity_sync_id,action,payload_json,updated_at,updated_by_device_id,updated_by_user_id) VALUES(?,?,'transaction',?,?,?,?,'server-transaction-move',?)`, u.uid, l.id, key, action, encoded(data), stamp, u.uid)
				notices[l] = cursor
				return cursor
			}
			storeProjection(t, dst, next, p, emit(dst, next, "upsert", p))
			deletedAtCursor := emit(src, key, "delete", M{})
			// Both ledgers are private and owned by this user. The old import
			// plan cannot undo a transaction after it has moved to a new ledger.
			exec(t, "UPDATE mcp_sources SET ledger_id=?,sync_id=?,plan_id=NULL WHERE ledger_id=? AND sync_id=?", dst.id, next, src.id, key)
			exec(t, "DELETE FROM read_tx_projection WHERE ledger_id=? AND sync_id=?", src.id, key)
			exec(t, "DELETE FROM sync_changes WHERE ledger_id=? AND entity_type='transaction' AND entity_sync_id=? AND action!='delete'", src.id, key)
			exec(t, "INSERT INTO moved_entries(book,prior_id,tombstone_cursor) VALUES(?,?,?)", src.id, key, deletedAtCursor)
			items = append(items, M{"source_sync_id": key, "target_sync_id": next})
		}
		if prepare {
			return
		}
		result = M{"operation_id": op, "items": items, "attachment_ids": files, "server_timestamp": stamp}
		exec(t, "INSERT INTO move_replays(actor,request_id,fingerprint,response,finished_at) VALUES(?,?,?,?,?)", u.uid, op, hash, encoded(result), stamp)
	})
	if prepare {
		return items
	}
	for l, n := range notices {
		s.broadcast(l, n)
	}
	return result
}
