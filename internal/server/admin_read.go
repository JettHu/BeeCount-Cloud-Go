package server

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

func (s *server) registerDiagnostics() {
	for _, path := range []string{"overview", "health", "devices", "devices/online", "sync/errors", "logs", "debug/snapshot/{ledger_external_id}"} {
		s.api("GET admin/"+path, (*request).adminRead)
	}
}

func (q *request) adminRead() (any, error) {
	var out any
	p := q.r.URL.Query()
	q.view(func(t *store.Tx) {
		admin := q.adminScope(t)
		switch q.parts()[1] {
		case "devices":
			online := len(q.parts()) == 3
			user := q.u.uid
			if admin && !online {
				user = p.Get("user_id")
			}
			out = adminDevices(t, user, p, online)
		case "health":
			users := map[string]bool{}
			for _, peer := range q.peers(false) {
				users[peer.user.uid] = true
			}
			out = M{"status": "ok", "db": "connected", "time": now(), "online_ws_users": len(users)}
		case "sync":
			out = syncErrors(t, q.u.uid)
		case "logs":
			require(admin, 403)
			out = q.logs.page(p)
		case "overview":
			require(admin, 403)
			counts := M{}
			for field, table := range map[string]string{"users": "users", "users_enabled": "users WHERE is_enabled=1", "ledgers": "ledgers", "transactions": "read_tx_projection", "accounts": "user_account_projection", "categories": "user_category_projection", "tags": "user_tag_projection"} {
				var n int
				check(t.QueryRow("SELECT count(*) FROM " + table).Scan(&n))
				counts[field+"_total"] = n
			}
			out = counts
		case "debug":
			require(admin, 403)
			out = snapshotInfo(t, q.param("ledger_external_id"), bounded(p, "recent_changes", 20, 1, 100))
		}
	})
	return out, nil
}
func bounded(p url.Values, k string, def, min, max int) int {
	if !p.Has(k) {
		return def
	}
	n, e := strconv.Atoi(p.Get(k))
	require(e == nil && n >= min && n <= max, 422)
	return n
}
func adminDevices(t *store.Tx, user string, p url.Values, online bool) M {
	limit, offset := -1, 0
	cond := " FROM devices d JOIN users u ON u.id=d.user_id WHERE d.revoked_at IS NULL AND (?1='' OR d.user_id=?1)"
	args := []any{user}
	only := online
	if !online {
		limit, offset = adminPage(p)
		days := bounded(p, "active_within_days", 30, 0, 3650)
		v, e := strconv.ParseBool(cmp.Or(p.Get("online_only"), "false"))
		require(e == nil, 422)
		only = v
		cond += " AND (d.id LIKE ?2 OR d.name LIKE ?2 OR d.platform LIKE ?2 OR u.email LIKE ?2)"
		args = append(args, "%"+strings.TrimSpace(p.Get("q"))+"%")
		if days > 0 {
			cond += " AND datetime(d.last_seen_at)>=datetime('now',?)"
			args = append(args, "-"+strconv.Itoa(days)+" days")
		}
	}
	const active = "datetime(d.last_seen_at)>=datetime('now','-10 minutes')"
	if only {
		cond += " AND " + active
	}
	var total int
	check(t.QueryRow("SELECT count(*)"+cond, args...).Scan(&total))
	rows, e := t.Query("SELECT d.id,d.name,d.platform,d.app_version,d.os_version,d.device_model,d.last_ip,d.created_at,d.last_seen_at,"+active+",u.id,u.email"+cond+" ORDER BY d.last_seen_at DESC,d.created_at DESC LIMIT ? OFFSET ?", append(args, limit, offset)...)
	check(e)
	defer rows.Close()
	items := []M{}
	for rows.Next() {
		var id, name, platform, created, seen, uid, email string
		var app, os, model, ip *string
		var active bool
		check(rows.Scan(&id, &name, &platform, &app, &os, &model, &ip, &created, &seen, &active, &uid, &email))
		if online {
			items = append(items, M{"id": id, "name": name, "platform": platform, "lastSeenAt": seen})
			continue
		}
		items = append(items, M{"id": id, "name": name, "platform": platform, "app_version": app, "os_version": os, "device_model": model, "last_ip": ip, "created_at": created, "last_seen_at": seen, "is_online": active, "user_id": uid, "user_email": email})
	}
	check(rows.Err())
	if online {
		return M{"devices": items, "count": total}
	}
	return M{"total": total, "items": items}
}
func syncErrors(t *store.Tx, user string) M {
	rows, e := t.Query("SELECT id,action,metadata_json,created_at FROM audit_logs WHERE user_id=? AND action IN ('sync_error','sync_conflict') ORDER BY id DESC LIMIT 200", user)
	check(e)
	defer rows.Close()
	items := []M{}
	for rows.Next() {
		var id int64
		var action, raw, stamp string
		check(rows.Scan(&id, &action, &raw, &stamp))
		var meta M
		check(json.Unmarshal([]byte(raw), &meta))
		safe := M{}
		for _, k := range []string{"direction", "reason", "count", "status"} {
			if v, ok := meta[k]; ok {
				safe[k] = v
			}
		}
		items = append(items, M{"id": id, "action": action, "metadata": safe, "createdAt": stamp})
	}
	check(rows.Err())
	return M{"count": len(items), "items": items}
}

func snapshotInfo(t *store.Tx, ext string, limit int) M {
	var lid string
	var count int
	check(t.QueryRow("SELECT coalesce(min(id),''),count(*) FROM ledgers WHERE external_id=?", ext).Scan(&lid, &count))
	require(count > 0, 404)
	require(count == 1, 409)
	snap := M{"exists": false}
	var id int64
	var updated string
	var raw *string
	e := t.QueryRow("SELECT change_id,updated_at,json_extract(payload_json,'$.content') FROM sync_changes WHERE ledger_id=? AND entity_type='ledger_snapshot' ORDER BY change_id DESC LIMIT 1", lid).Scan(&id, &updated, &raw)
	if e != sql.ErrNoRows {
		check(e)
		counts := M{}
		for _, k := range []string{"accounts", "categories", "tags", "items"} {
			var n int
			check(t.QueryRow("SELECT CASE WHEN json_valid(?) THEN coalesce(json_array_length(?,?),0) ELSE 0 END", raw, raw, "$."+k).Scan(&n))
			counts[k] = n
		}
		snap = M{"exists": true, "change_id": id, "updated_at": updated, "entity_counts": counts, "raw_preview": "", "source": nil}
	}
	rows, e := t.Query("SELECT change_id,entity_type,entity_sync_id,action,updated_at,updated_by_device_id FROM sync_changes WHERE ledger_id=? ORDER BY change_id DESC LIMIT ?", lid, limit)
	check(e)
	defer rows.Close()
	items := []M{}
	distribution := map[string]int{}
	for rows.Next() {
		var kind, key, action string
		var device *string
		check(rows.Scan(&id, &kind, &key, &action, &updated, &device))
		distribution[kind]++
		items = append(items, M{"change_id": id, "entity_type": kind, "entity_sync_id": key, "action": action, "updated_at": updated, "updated_by_device_id": device})
	}
	check(rows.Err())
	return M{"ledger_id": ext, "ledger_internal_id": lid, "snapshot": snap, "recent_changes": M{"count": len(items), "entity_type_distribution": distribution, "items": items}}
}

// Record only registered route templates and response codes. Never retain
// raw URLs, headers, request bodies or error strings.
type adminLogs struct {
	mu      sync.Mutex
	seq     int
	entries [512]logEntry
}
type logEntry struct {
	Seq     int     `json:"seq"`
	Time    string  `json:"ts"`
	Level   string  `json:"level"`
	Source  string  `json:"logger"`
	Message string  `json:"message"`
	Ledger  *string `json:"ledger_id"`
	User    *string `json:"user_id"`
	Device  *string `json:"device_id"`
}

var priorities = map[string]int{"DEBUG": 0, "INFO": 1, "WARNING": 2, "ERROR": 3}

func (l *adminLogs) add(pattern string, status int) {
	if pattern == "GET /api/v1/admin/logs" {
		return
	}
	level := "INFO"
	if status >= 500 {
		level = "ERROR"
	} else if status >= 400 {
		level = "WARNING"
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seq++
	l.entries[(l.seq-1)%len(l.entries)] = logEntry{Seq: l.seq, Time: now(), Level: level, Source: "beecount.http", Message: pattern + " " + strconv.Itoa(status)}
}
func (l *adminLogs) page(p url.Values) M {
	n := bounded(p, "limit", 200, 1, 1000)
	since := bounded(p, "since_seq", 0, 0, 1<<53)
	level := priorities[strings.ToUpper(p.Get("level"))]
	search := strings.ToLower(p.Get("q"))
	source := p.Get("source") == ""
	for prefix := range strings.SplitSeq(p.Get("source"), ",") {
		if prefix != "" && strings.HasPrefix("beecount.http", strings.TrimSpace(prefix)) {
			source = true
		}
	}
	items := []logEntry{}
	latest := since
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := max(since+1, l.seq-len(l.entries)+1); source && i <= l.seq; i++ {
		v := l.entries[(i-1)%len(l.entries)]
		if priorities[v.Level] >= level && strings.Contains(strings.ToLower(v.Message+" "+v.Source), search) {
			items = append(items, v)
			latest = i
		}
	}
	return M{"items": items[max(0, len(items)-n):], "capacity": len(l.entries), "latest_seq": latest}
}
