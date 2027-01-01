package server

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

func (s *server) registerLedgerBackups() {
	for _, path := range []string{"GET admin/backups/artifacts", "POST admin/backups/create", "POST admin/backups/upload-db", "POST admin/backups/upload-snapshot", "POST admin/backups/restore"} {
		s.api(path, (*request).ledgerBackups)
	}
}

func (q *request) listArtifacts() []M {
	p := q.r.URL.Query()
	kind, ext := p.Get("kind"), p.Get("ledger_id")
	require(kind == "" || kind == "snapshot" || kind == "db", 422)
	limit := bounded(p, "limit", 100, 1, 500)
	out := []M{}
	q.view(func(t *store.Tx) {
		if ext != "" {
			_, ok := findLedger(t, ext, q.u.uid)
			require(ok, 404)
		}
		rows, e := t.Query(`SELECT b.info FROM ledger_backups b JOIN ledgers l ON b.ledger_id=l.id
 JOIN ledger_members m ON m.ledger_id=l.id AND m.user_id=l.user_id
 WHERE l.user_id=?1 AND (?2='' OR l.external_id=?2) AND (?3='' OR b.kind=?3)
 AND b.kind!='internal' ORDER BY b.created_at DESC LIMIT ?4`, q.u.uid, ext, kind, limit)
		check(e)
		defer rows.Close()
		for rows.Next() {
			var raw []byte
			check(rows.Scan(&raw))
			var v M
			check(json.Unmarshal(raw, &v))
			out = append(out, v)
		}
		check(rows.Err())
	})
	return out
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]`)

type artifactInput struct {
	Ledger   string  `json:"ledger_id"`
	Note     *string `json:"note"`
	Metadata M       `json:"metadata"`
	Payload  M       `json:"payload"`
}

func (q *request) ledgerBackups() (any, error) {
	q.w.Header().Set("Cache-Control", "no-store")
	action := q.parts()[2]
	switch action {
	case "artifacts":
		return q.listArtifacts(), nil
	case "restore":
		return q.restoreLedger(), nil
	}
	var b artifactInput
	var data []byte
	var snap *string
	key, stamp := id(), now()
	kind, name, mime := "db", "", ""
	if action == "upload-db" {
		r := q.r
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			return nil, missing("body", nil, "ledger_id", "file")
		}
		r.Body = http.MaxBytesReader(q.w, r.Body, 65<<20)
		if e := r.ParseMultipartForm(1 << 20); e != nil {
			if _, ok := errors.AsType[*http.MaxBytesError](e); ok {
				return nil, problem(413)
			}
			return nil, problem(400)
		}
		defer r.MultipartForm.RemoveAll()
		b.Ledger = r.PostForm.Get("ledger_id")
		if v := r.PostForm.Get("metadata"); v != "" {
			require(json.Unmarshal([]byte(v), &b.Metadata) == nil && b.Metadata != nil, 400)
		}
		if v := r.PostForm.Get("note"); v != "" {
			b.Note = &v
		}
		f, h, e := r.FormFile("file")
		require(e == nil, 422)
		defer f.Close()
		require(h.Size > 0, 400)
		require(h.Size <= 64<<20, 413)
		data, e = io.ReadAll(f)
		check(e)
		name = unsafeName.ReplaceAllString(h.Filename, "_")
		name = name[:min(255, len(name))]
		mime = h.Header.Get("Content-Type")
	} else {
		if action == "upload-snapshot" {
			var absent []string
			for _, name := range []string{"ledger_id", "payload"} {
				if _, ok := q.b.Raw[name]; !ok {
					absent = append(absent, name)
				}
			}
			if len(absent) > 0 {
				return nil, missing("body", M{}, absent...)
			}
		}
		require(json.Unmarshal([]byte(encoded(q.b.Raw)), &b) == nil, 422)
		sid := id()
		snap = &sid
		kind, name, mime = "snapshot", unsafeName.ReplaceAllString(b.Ledger, "_")+"-"+key+".json", "application/json"
		if action == "create" {
			require(q.u.ops, 403)
			kind = "internal"
		} else {
			require(b.Payload != nil, 422)
			payload := b.Payload
			if raw, ok := payload["content"].(string); ok && strings.TrimSpace(raw) != "" {
				var obj M
				require(json.Unmarshal([]byte(raw), &obj) == nil && obj != nil, 400)
			} else {
				payload = M{"content": encoded(b.Payload)}
			}
			meta, _ := payload["metadata"].(M)
			if meta == nil {
				meta = M{}
			}
			for k, v := range b.Metadata {
				meta[k] = v
			}
			if b.Note != nil {
				meta["note"] = *b.Note
			}
			payload["metadata"] = meta
			data = []byte(encoded(payload))
		}
	}
	require(b.Ledger != "", 422)
	if b.Metadata == nil {
		b.Metadata = M{}
	}
	var out M
	q.tx(func(t *store.Tx) {
		l, found := findLedger(t, b.Ledger, q.u.uid)
		require(found, 404)
		require(l.role == "owner" || l.role == "editor", 403)
		if kind == "internal" {
			body := snapshotMetadata(t, l)
			items := []M{}
			check(t.WalkTransactions(l.id, func(v M) error { items = append(items, v); return nil }))
			body["items"], body["count"] = items, len(items)
			data = []byte(encoded(M{"content": encoded(body), "metadata": M{}}))
		}
		info := M{"id": key, "ledger_id": l.external, "kind": kind, "created_at": stamp, "created_by": q.u.uid, "note": b.Note, "metadata": b.Metadata, "file_name": name, "size": len(data), "checksum": fmt.Sprintf("%x", sha256.Sum256(data)), "content_type": mime}
		exec(t, "INSERT INTO ledger_backups(id,ledger_id,creator,snapshot_id,kind,info,data,created_at) VALUES(?,?,?,?,?,?,?,?)", key, l.id, q.u.uid, snap, kind, encoded(info), data, stamp)
		exec(t, "INSERT INTO audit_logs(user_id,action,metadata_json) VALUES(?,?,?)", q.u.uid, "backup_"+kind, encoded(M{"id": key}))
		out = info
		if kind == "internal" {
			out = M{"created_at": stamp, "ledger_id": l.external}
		}
		out["snapshot_id"] = snap
	})
	return out, nil
}

func (q *request) restoreLedger() M {
	require(q.u.ops, 403)
	sid, _ := q.b.Raw["snapshot_id"].(string)
	require(sid != "", 422)
	notices := map[ledger]int64{}
	var out M
	q.tx(func(t *store.Tx) {
		var raw []byte
		var kind, creator, ext, lid, checksum string
		e := t.QueryRow("SELECT b.data,b.kind,b.creator,l.external_id,l.id,json_extract(b.info,'$.checksum') FROM ledger_backups b JOIN ledgers l ON l.id=b.ledger_id WHERE b.snapshot_id=? AND l.user_id=?", sid, q.u.uid).Scan(&raw, &kind, &creator, &ext, &lid, &checksum)
		require(e != sql.ErrNoRows, 404)
		check(e)
		l, ok := findLedger(t, ext, q.u.uid)
		require(ok && l.id == lid && l.role == "owner" && creator == q.u.uid, 404)
		ensure(fmt.Sprintf("%x", sha256.Sum256(raw)) == checksum, 409, "snapshot checksum mismatch")
		var payload M
		check(json.Unmarshal(raw, &payload))
		d := delta{ID: ext, Ledger: ext, Action: "upsert", Updated: now(), Payload: payload}
		receipt := applySnapshot(t, l, q.u.uid, q.u.device, d, notices, kind == "internal")
		exec(t, "INSERT OR REPLACE INTO ledger_restore_points(ledger_id,cursor,restored_at) VALUES(?,?,?)", lid, receipt.ID, d.Updated)
		exec(t, "INSERT INTO audit_logs(user_id,action,metadata_json) VALUES(?,'backup_restore',?)", q.u.uid, encoded(M{"snapshot_id": sid}))
		out = M{"restored": true, "ledger_id": ext, "change_id": receipt.ID}
	})
	for l, n := range notices {
		q.broadcast(l, n)
	}
	return out
}
