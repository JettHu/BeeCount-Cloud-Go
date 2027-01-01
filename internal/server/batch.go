package server

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"slices"
	"strings"
	"time"
)

type batchInput struct {
	existingOnly bool
	Items        []M      `json:"transactions"`
	IDs          []string `json:"tx_ids"`
	Auto         bool     `json:"auto_ai_tag"`
	Extra        string   `json:"extra_tag_name"`
	Image        string   `json:"attach_image_id"`
	Locale       string   `json:"locale"`
}

func (q *request) batch(remove bool) (any, error) {
	b := batchInput{Auto: true}
	if json.Unmarshal([]byte(encoded(q.b.Raw)), &b) != nil {
		return nil, problem(422)
	}
	if remove && (len(b.IDs) < 1 || len(b.IDs) > 200) || !remove && (len(b.Items) < 1 || len(b.Items) > 50) {
		return nil, problem(422)
	}
	if !remove && b.Image != "" && q.models == nil {
		return nil, apiError{501, "AI image cache unavailable"}
	}
	var finish func(bool)
	committed := false
	defer func() {
		if finish != nil {
			finish(committed)
		}
	}()
	ext := q.param("ledger_id")
	key := q.r.Header.Get("Idempotency-Key")
	var hash string
	if key != "" {
		hash = digest(encoded([]any{q.r.URL.Path, q.b.Raw}))
		key = "batch:" + key
	}
	notices := map[ledger]int64{}
	out := M{"ledger_id": ext, "base_change_id": q.b.Base}
	e := store.Within(q.ctx, q.db, func(t *store.Tx) error {
		l, found := findLedger(t, ext, q.u.uid)
		if !found || l.role != "editor" && l.role != "owner" {
			return problem(403)
		}
		if key != "" {
			var prior, body string
			err := t.QueryRow("SELECT request_hash,response_json FROM sync_push_idempotency WHERE user_id=? AND device_id=? AND idempotency_key=? AND datetime(expires_at)>datetime('now')", q.u.uid, q.u.device, key).Scan(&prior, &body)
			if err == nil {
				if prior != hash {
					return problem(409)
				}
				return json.Unmarshal([]byte(body), &out)
			}
			if err != sql.ErrNoRows {
				return err
			}
		}
		stamp := now()
		out["server_timestamp"] = stamp
		ids := []string{}
		action := "web_tx_batch_create"
		apply := func(d delta) error {
			d.Updated = stamp
			d.LocalWrite = true
			d.Ledger = ext
			res := applyDelta(t, q.u.uid, q.u.device, d, notices)
			if res.Status != "accepted" {
				return problem(409)
			}
			return nil
		}
		if remove {
			action = "web_tx_batch_delete"
			failed := []M{}
			seen := map[string]bool{}
			for _, key := range b.IDs {
				if seen[key] {
					continue
				}
				seen[key] = true
				d := delta{ID: key, Entity: "transaction", Action: "delete"}
				if e := editTransaction(t, l, &d, nil, false); e == problem(404) {
					failed = append(failed, M{"tx_id": key, "reason": "not_found", "message": "transaction not in ledger"})
					continue
				} else if e != nil {
					return e
				}
				if e := apply(d); e == problem(409) {
					failed = append(failed, M{"tx_id": key, "reason": "conflict", "message": "transaction changed"})
					continue
				} else if e != nil {
					return e
				}
				ids = append(ids, key)
			}
			out["failed"] = failed
			out["deleted_tx_ids"] = ids
		} else {
			var attachment M
			out["attachment_id"] = nil
			if b.Image != "" {
				var img *draftImage
				img, finish = q.draftImages.reserve(b.Image, q.u.uid, ext, time.Now())
				if img != nil {
					hash := fmt.Sprintf("%x", sha256.Sum256(img.data))
					name := "screenshot." + strings.TrimPrefix(img.mime, "image/")
					file := saveAttachment(t, l.id, q.u.uid, name, img.mime, hash, img.data)
					attachment = M{"cloudFileId": file, "fileName": name, "mimeType": img.mime, "sizeBytes": len(img.data), "sha256": hash}
					out["attachment_id"] = file
				}
			}
			tags := map[string]string{}
			for _, item := range resourceItems(t, "tag", l) {
				name, _ := item["name"].(string)
				tags[name], _ = item["syncId"].(string)
			}
			for _, item := range b.Items {
				if item == nil || item["amount"] == nil || item["happened_at"] == nil {
					return problem(422)
				}
				if _, ok := item["tx_type"]; !ok {
					item["tx_type"] = "expense"
				}
				if attachment != nil {
					item["attachments"] = []any{attachment}
				}
				if e := b.annotate(item, tags, l, apply); e != nil {
					return e
				}
				d := delta{ID: id(), Entity: "transaction", Action: "upsert"}
				if e := editTransaction(t, l, &d, item, true); e != nil {
					return e
				}
				if e := apply(d); e != nil {
					return e
				}
				ids = append(ids, d.ID)
			}
			out["created_sync_ids"] = ids
		}
		var cursor int64
		if e := t.QueryRow("SELECT coalesce(max(change_id),0) FROM sync_changes WHERE ledger_id=?", l.id).Scan(&cursor); e != nil {
			return e
		}
		out["new_change_id"] = cursor
		if _, e := t.Exec("INSERT INTO audit_logs(user_id,ledger_id,action,metadata_json) VALUES(?,?,?,?)", q.u.uid, l.id, action, encoded(M{"ids": ids, "newChangeId": cursor})); e != nil {
			return e
		}
		if key != "" {
			_, e := t.Exec("INSERT OR REPLACE INTO sync_push_idempotency(user_id,device_id,idempotency_key,request_hash,response_json,expires_at) VALUES(?,?,?,?,?,?)", q.u.uid, q.u.device, key, hash, encoded(out), time.Now().UTC().Add(24*time.Hour).Format(time.RFC3339))
			return e
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	committed = true
	for l, n := range notices {
		q.broadcast(l, n)
	}
	return out, nil
}

func (b batchInput) annotate(item M, known map[string]string, l ledger, apply func(delta) error) error {
	var names []string
	if e := json.Unmarshal([]byte(encoded(item["tags"])), &names); e != nil {
		return problem(422)
	}
	if b.Auto {
		tag := "AI记账"
		switch b.Locale {
		case "en":
			tag = "AI"
		case "zh-TW":
			tag = "AI記帳"
		}
		if !slices.Contains(names, tag) {
			names = append(names, tag)
		}
	}
	if b.Extra != "" && !slices.Contains(names, b.Extra) {
		names = append(names, b.Extra)
	}
	var labels, keys []any
	for _, name := range names {
		if name == "" {
			continue
		}
		// MCP resolves existing tag IDs and only provisions its default tag.
		if known[name] == "" && l.role == "owner" && (!b.existingOnly || name == b.Extra) {
			k := id()
			if e := apply(delta{Entity: "tag", ID: k, Action: "upsert", Payload: M{"syncId": k, "name": name}}); e != nil {
				return e
			}
			known[name] = k
		}
		labels = append(labels, name)
		if k := known[name]; k != "" {
			keys = append(keys, k)
		}
	}
	if len(labels) > 0 {
		item["tags"] = labels
		item["tag_ids"] = keys
	}
	return nil
}
