package server

import (
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

func (s *server) registerAccess() {
	for _, p := range []string{"GET profile/pats", "POST profile/pats", "PATCH profile/pats/{pat_id}", "DELETE profile/pats/{pat_id}"} {
		s.api(p, func(q *request) (any, error) { return q.keys() })
	}
	s.api("GET profile/mcp-calls", func(q *request) (any, error) { return q.calls() })
}

type patInput struct {
	Name   *string   `json:"name"`
	Scopes *[]string `json:"scopes"`
	Days   *int      `json:"expires_in_days"`
}

func (q *request) keys() (any, error) {
	q.w.Header().Set("Cache-Control", "no-store")
	user := q.u.uid
	key := q.param("pat_id")
	method := q.r.Method
	var b patInput
	if method == "POST" || method == "PATCH" {
		if method == "POST" {
			b.Days = new(90)
			b.Scopes = &[]string{"mcp:read"}
		}
		if json.Unmarshal([]byte(encoded(q.b.Raw)), &b) != nil {
			return nil, problem(422)
		}
		if method == "POST" && (b.Name == nil || b.Scopes == nil) {
			return nil, problem(422)
		}
		if b.Name != nil {
			*b.Name = strings.TrimSpace(*b.Name)
			if *b.Name == "" || utf8.RuneCountInString(*b.Name) > 128 {
				return nil, problem(422)
			}
		}
		if b.Scopes != nil {
			if len(*b.Scopes) == 0 {
				return nil, problem(422)
			}
			for _, scope := range *b.Scopes {
				if scope != "mcp:read" && scope != "mcp:write" {
					return nil, problem(422)
				}
			}
		}
		if b.Days != nil && (*b.Days < 1 || *b.Days > 3650) {
			return nil, problem(422)
		}
	}
	var out any
	e := store.Within(q.ctx, q.db, func(t *store.Tx) error {
		switch method {
		case "POST":
			var raw [32]byte
			rand.Read(raw[:])
			token := "bcmcp_" + base64.RawURLEncoding.EncodeToString(raw[:])
			key = id()
			created := now()
			var expires *string
			if b.Days != nil {
				expires = new(time.Now().UTC().AddDate(0, 0, *b.Days).Format(time.RFC3339))
			}
			_, err := t.Exec("INSERT INTO access_keys(id,user_id,name,prefix,digest,scopes,created,expires) VALUES(?,?,?,?,?,?,?,?)", key, user, *b.Name, token[:14], digest(token), encoded(*b.Scopes), created, expires)
			out = M{"id": key, "name": *b.Name, "token": token, "prefix": token[:14], "scopes": *b.Scopes, "created_at": created, "expires_at": expires}
			return err
		case "DELETE":
			res, err := t.Exec("DELETE FROM access_keys WHERE id=? AND user_id=?", key, user)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil {
				return err
			} else if n == 0 {
				return problem(404)
			}
			return nil
		case "PATCH":
			var scopes *string
			if b.Scopes != nil {
				scopes = new(encoded(*b.Scopes))
			}
			if _, e := t.Exec("UPDATE access_keys SET name=coalesce(?,name),scopes=coalesce(?,scopes) WHERE id=? AND user_id=?", b.Name, scopes, key, user); e != nil {
				return e
			}
		}
		rows, e := t.Query("SELECT id,name,prefix,scopes,created,expires,last_used FROM access_keys WHERE user_id=? AND (?='' OR id=?) ORDER BY created DESC", user, key, key)
		if e != nil {
			return e
		}
		defer rows.Close()
		items := []M{}
		for rows.Next() {
			var k, name, prefix, scopes, created string
			var expires, used *string
			if e = rows.Scan(&k, &name, &prefix, &scopes, &created, &expires, &used); e != nil {
				return e
			}
			items = append(items, M{"id": k, "name": name, "prefix": prefix, "scopes": json.RawMessage(scopes), "created_at": created, "expires_at": expires, "last_used_at": used, "last_used_ip": nil, "revoked_at": nil})
		}
		if e = rows.Err(); e != nil {
			return e
		}
		if method == "PATCH" {
			if len(items) == 0 {
				return problem(404)
			}
			out = items[0]
		} else {
			out = items
		}
		return nil
	})
	return out, e
}

type principal struct {
	uid, key, label, prefix string
	read, write             bool
}

func (s *server) identify(r *http.Request) (principal, error) {
	var p principal
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || len(token) != 49 || !strings.HasPrefix(token, "bcmcp_") {
		return p, problem(401)
	}
	var scopes string
	e := s.reads.QueryRowContext(r.Context(), `SELECT k.user_id,k.id,k.name,k.prefix,k.scopes FROM access_keys k JOIN users u ON u.id=k.user_id WHERE k.digest=? AND u.is_enabled=1 AND (k.expires IS NULL OR datetime(k.expires)>datetime('now'))`, digest(token)).Scan(&p.uid, &p.key, &p.label, &p.prefix, &scopes)
	if e == sql.ErrNoRows {
		return p, problem(401)
	}
	if e != nil {
		return p, e
	}
	var names []string
	if e = json.Unmarshal([]byte(scopes), &names); e != nil {
		return p, e
	}
	for _, name := range names {
		switch name {
		case "mcp:read":
			p.read = true
		case "mcp:write":
			p.write = true
		}
	}
	if !p.read && !p.write {
		return p, problem(403)
	}
	return p, nil
}
func (q *request) calls() (any, error) {
	params := q.r.URL.Query()
	if !params.Has("limit") {
		params.Set("limit", "50")
	}
	limit, offset := page(params)
	status := params.Get("status")
	if limit > 200 || status != "" && status != "ok" && status != "error" {
		return nil, problem(422)
	}
	filter := ` FROM tool_calls c LEFT JOIN access_keys k ON k.id=c.key_id AND k.user_id=c.user_id
 WHERE c.user_id=?1 AND (?2='' OR c.status=?2) AND (?3='' OR c.key_id=?3) AND (?4='' OR c.tool=?4)`
	args := []any{q.u.uid, status, params.Get("pat_id"), params.Get("tool_name")}
	var total int
	items := []M{}
	e := store.Within(q.ctx, q.reads, func(t *store.Tx) error {
		if e := t.QueryRow("SELECT count(*)"+filter, args...).Scan(&total); e != nil {
			return e
		}
		rows, e := t.Query("SELECT c.id,c.tool,c.status,c.elapsed_ms,c.key_id,c.prefix,coalesce(k.name,c.label),k.id IS NOT NULL,c.called_at"+filter+" ORDER BY c.id DESC LIMIT ?5 OFFSET ?6", append(args, limit, offset)...)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var id, ms int64
			var tool, st, k, prefix, label, stamp string
			var active bool
			if e = rows.Scan(&id, &tool, &st, &ms, &k, &prefix, &label, &active, &stamp); e != nil {
				return e
			}
			items = append(items, M{"id": id, "tool_name": tool, "status": st, "duration_ms": ms, "pat_id": k, "pat_prefix": prefix, "client_label": label, "client_active": active, "called_at": stamp, "args_summary": nil, "error_message": nil, "client_ip": nil})
		}
		return rows.Err()
	})
	return M{"items": items, "total": total}, e
}
