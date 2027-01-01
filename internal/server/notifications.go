package server

import (
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"net/http"
)

type notice struct {
	data     M
	receipts []string
}

func deviceNotices(t *store.Tx, user string) []notice {
	rows, e := t.Query(`SELECT d.id,d.name,f.direction,f.failure_count,f.reason,f.first_failed_at,f.last_failed_at,f.incident_id
 FROM devices d JOIN device_sync_failures f ON d.id=f.device_id
 WHERE d.user_id=? AND d.revoked_at IS NULL AND f.failure_count>=3 ORDER BY d.id,f.direction`, user)
	check(e)
	defer rows.Close()
	var list []notice
	var incidents []string
	var last string
	for rows.Next() {
		var device, name, direction, reason, start, end, id string
		var count int
		check(rows.Scan(&device, &name, &direction, &count, &reason, &start, &end, &id))
		if device != last {
			list = append(list, notice{data: M{"type": "device_sync_failure", "device_id": device, "device_name": name, "failures": []M{}}})
			last = device
			incidents = nil
		}
		n := &list[len(list)-1]
		incidents = append(incidents, id)
		n.data["id"] = "device_sync_failure:" + digest(encoded([]any{user, device, incidents}))
		n.receipts = append(n.receipts, "device_sync_failure:"+digest(encoded([]string{id})))
		n.data["failures"] = append(n.data["failures"].([]M), M{"direction": direction, "count": count, "reason": reason, "first_failed_at": start, "last_failed_at": end})
	}
	check(rows.Err())
	return list
}
func categoryNotices(t *store.Tx, user string) []notice {
	rows, e := t.Query(`WITH child AS (
 SELECT sync_id,name,kind,level,user_id,nullif(trim(parent_name),'') pname,nullif(trim(parent_sync_id),'') pid FROM user_category_projection WHERE user_id=?)
 SELECT c.sync_id,c.name,c.pid,c.pname,(SELECT max(change_id) FROM sync_changes WHERE user_id=c.user_id AND scope='user' AND entity_type='category' AND entity_sync_id=c.pid)
 FROM child c WHERE (level=2 OR pid IS NOT NULL OR pname IS NOT NULL) AND NOT EXISTS(
 SELECT 1 FROM child p WHERE p.kind=c.kind AND p.sync_id<>c.sync_id AND coalesce(p.level,1)=1 AND p.pid IS NULL AND p.pname IS NULL AND (p.sync_id=c.pid OR (c.pid IS NULL AND trim(p.name)=c.pname))) ORDER BY c.sync_id`, user)
	check(e)
	defer rows.Close()
	var issues [][]any
	var items []M
	for rows.Next() {
		var id string
		var name, parent, pid *string
		var event *int64
		check(rows.Scan(&id, &name, &pid, &parent, &event))
		issues = append(issues, []any{id, name, pid, parent, event})
		if len(items) < 5 {
			items = append(items, M{"id": id, "name": name, "parent_name": parent})
		}
	}
	check(rows.Err())
	if len(items) == 0 {
		return nil
	}
	id := "category_missing_parent:" + digest(encoded([]any{user, issues}))
	return []notice{{M{"id": id, "type": "category_missing_parent", "count": len(issues), "categories": items}, []string{id}}}
}
func (q *request) notifications() (any, error) {
	write := q.r.Method == "POST"
	require(!write && q.u.webRead || write && q.u.webWrite, 403)
	q.w.Header().Set("Cache-Control", "no-store")
	requested := map[string]bool{}
	if write {
		require(len(q.b.NoticeIDs) > 0 && len(q.b.NoticeIDs) <= 200, 422)
		for _, id := range q.b.NoticeIDs {
			require(id != "" && len(id) <= 128, 422)
			requested[id] = true
		}
	}
	user := q.u.uid
	out := []M{}
	q.transaction(!write, func(t *store.Tx) {
		for _, n := range append(deviceNotices(t, user), categoryNotices(t, user)...) {
			unread := false
			for _, key := range n.receipts {
				if write {
					if requested[n.data["id"].(string)] {
						exec(t, "INSERT INTO notice_acks(recipient,receipt_key,seen_at) VALUES(?,?,?) ON CONFLICT(recipient,receipt_key) DO NOTHING", user, key, now())
					}
				} else {
					var read bool
					check(t.QueryRow("SELECT EXISTS(SELECT 1 FROM notice_acks WHERE recipient=? AND receipt_key=?)", user, key).Scan(&read))
					unread = unread || !read
				}
			}
			n.data["unread"] = unread
			out = append(out, n.data)
		}
	})
	if write {
		q.w.WriteHeader(http.StatusNoContent)
		return nil, nil
	}
	return out, nil
}
