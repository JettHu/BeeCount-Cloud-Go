package server

import (
	"crypto/rand"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"net/http"
	"strings"
	"time"
)

func invite(code, role, expires, created string) M {
	formatted := code
	if len(code) == 6 {
		formatted = code[:3] + " " + code[3:]
	}
	// Local-only service. Do not disclose a private invite to a third-party host.
	return M{"code": code, "formatted_code": formatted, "target_role": role, "expires_at": expires, "created_at": created, "share_url": "/invite/" + code}
}
func createInvite(t *store.Tx, l ledger, b input) M {
	require(l.role == "owner", 403)
	if b.Role == "" {
		b.Role = "editor"
	}
	if b.Hours == 0 {
		b.Hours = 24
	}
	require((b.Role == "viewer" || b.Role == "editor") && b.Hours >= 1 && b.Hours <= 168, 422)
	created, expires := now(), time.Now().UTC().Add(time.Duration(b.Hours)*time.Hour).Format(time.RFC3339)
	for range 4 {
		var code [6]byte
		rand.Read(code[:])
		for i, v := range code {
			code[i] = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"[v%32]
		}
		res, e := t.Exec("INSERT INTO ledger_invites(code,ledger_id,invited_by,target_role,expires_at,created_at) VALUES(?,?,?,?,?,?) ON CONFLICT(code) DO NOTHING", string(code[:]), l.id, l.owner, b.Role, expires, created)
		check(e)
		n, e := res.RowsAffected()
		check(e)
		if n == 1 {
			return invite(string(code[:]), b.Role, expires, created)
		}
	}
	panic(problem(503))
}
func listInvites(t *store.Tx, l ledger) []M {
	require(l.role == "owner", 403)
	rows, e := t.Query("SELECT code,target_role,expires_at,created_at,invited_by FROM ledger_invites WHERE ledger_id=? AND used_at IS NULL AND datetime(expires_at)>datetime('now') ORDER BY created_at DESC", l.id)
	check(e)
	defer rows.Close()
	out := []M{}
	for rows.Next() {
		var code, role, expires, created, user string
		check(rows.Scan(&code, &role, &expires, &created, &user))
		m := invite(code, role, expires, created)
		m["invited_by_user_id"] = user
		out = append(out, m)
	}
	check(rows.Err())
	return out
}
func redeem(t *store.Tx, code, user string, preview bool) M {
	code = strings.ToUpper(strings.ReplaceAll(code, " ", ""))
	var lid, role, owner, ext, name, currency, display, expires string
	require(t.QueryRow(`SELECT i.ledger_id,i.target_role,i.invited_by,l.external_id,l.name,l.currency,coalesce(p.display_name,u.email),i.expires_at
 FROM ledger_invites i JOIN ledgers l ON l.id=i.ledger_id JOIN users u ON u.id=i.invited_by LEFT JOIN user_profiles p ON p.user_id=u.id
 WHERE i.code=? AND i.used_at IS NULL AND datetime(i.expires_at)>datetime('now')`, code).Scan(&lid, &role, &owner, &ext, &name, &currency, &display, &expires) == nil, 403)
	out := M{"ledger_external_id": ext, "ledger_currency": currency, "ledger_name": name}
	if preview {
		out["code"] = code
		out["target_role"] = role
		out["expires_at"] = expires
		out["invited_by_display"] = strings.Split(display, "@")[0]
		return out
	}
	var count int
	check(t.QueryRow("SELECT count(*) FROM ledger_members m JOIN ledgers l ON l.id=m.ledger_id WHERE m.user_id=? AND l.external_id=?", user, ext).Scan(&count))
	require(count == 0, 409)
	exec(t, "INSERT INTO ledger_members(ledger_id,user_id,role,invited_by) VALUES(?,?,?,?)", lid, user, role, owner)
	exec(t, "UPDATE ledger_invites SET used_at=?,used_by=? WHERE code=?", now(), user, code)
	check(t.QueryRow("SELECT count(*) FROM ledger_members WHERE ledger_id=?", lid).Scan(&count))
	out["role"] = role
	out["member_count"] = count
	return out
}
func (s *server) workspace(r *http.Request, p []string, b input, u session) any {
	var out any
	s.transaction(r.Method == "GET", func(t *store.Tx) {
		if len(p) == 3 && p[0] == "invites" && r.Method == "POST" && (p[2] == "preview" || p[2] == "accept") {
			out = redeem(t, p[1], u.uid, p[2] == "preview")
			return
		}
		require(len(p) >= 3 && p[0] == "ledgers", 404)
		l := lookupForRead(t, p[1], u.uid, r.Method == "GET")
		if len(p) == 3 {
			switch r.Method + " " + p[2] {
			case "GET invites":
				out = listInvites(t, l)
			case "POST invites":
				out = createInvite(t, l, b)
			case "GET shared-resources":
				out = sharedResources(t, l)
			case "GET member-stats":
				out = memberStats(t, l, r.URL.Query())
			default:
				panic(problem(404))
			}
			return
		}
		require(len(p) == 4, 404)
		require(l.role == "owner", 403)
		var target string
		switch r.Method + " " + p[2] {
		case "DELETE invites":
			require(t.QueryRow("DELETE FROM ledger_invites WHERE ledger_id=? AND code=? AND used_at IS NULL RETURNING code", l.id, p[3]).Scan(&target) == nil, 404)
		case "DELETE members":
			require(p[3] != l.owner, 403)
			require(t.QueryRow("DELETE FROM ledger_members WHERE ledger_id=? AND user_id=? RETURNING user_id", l.id, p[3]).Scan(&target) == nil, 404)
		case "PATCH members":
			require(p[3] != l.owner && (b.Role == "editor" || b.Role == "viewer"), 422)
			require(t.QueryRow("UPDATE ledger_members SET role=? WHERE ledger_id=? AND user_id=? RETURNING user_id", b.Role, l.id, p[3]).Scan(&target) == nil, 404)
			for _, m := range memberRows(t, l, u) {
				if m.ID == target {
					out = m
					return
				}
			}
		default:
			panic(problem(404))
		}
	})
	return out
}
func sharedResources(t *store.Tx, l ledger) M {
	out := M{"owner_user_id": l.owner}
	for kind, name := range map[string]string{"category": "categories", "account": "accounts", "tag": "tags"} {
		spec := resources[kind]
		cols := strings.Split("sync_id,"+spec.columns, ",")
		items := resourceItems(t, kind, l)
		for i, m := range items {
			row := M{}
			for j, k := range strings.Split("syncId,"+spec.keys, ",") {
				if k != "customIconPath" {
					row[cols[j]] = m[k]
				}
			}
			items[i] = row
		}
		out[name] = items
	}
	return out
}
