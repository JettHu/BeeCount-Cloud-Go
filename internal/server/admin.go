package server

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"io"
	"net/mail"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

func validEmail(email string) bool {
	a, e := mail.ParseAddress(email)
	return e == nil && len(email) <= 320 && a.Address == email
}
func validPassword(pass string) bool {
	return utf8.ValidString(pass) && utf8.RuneCountInString(pass) >= 6 && len(pass) <= 4096
}
func newPassword(pass string) string {
	var salt [16]byte
	rand.Read(salt[:])
	return hash(pass, salt[:])
}

// InitAdmin is a local, create-only command. Never promote a pre-existing
// registration or reset an existing administrator through bootstrap.
func InitAdmin(ctx context.Context, args []string, in io.Reader) error {
	if len(args) != 2 || args[0] == "" {
		return errors.New("expected DATA_DIR EMAIL and password on stdin")
	}
	email := strings.ToLower(strings.TrimSpace(args[1]))
	raw, e := io.ReadAll(io.LimitReader(in, 4099))
	if e != nil {
		return e
	}
	pass := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	if !validEmail(email) || !validPassword(pass) || strings.ContainsAny(pass, "\r\n") {
		return errors.New("invalid email or password")
	}
	db, _, e := store.Open(ctx, args[0], false)
	if e != nil {
		return e
	}
	defer db.Close()
	key := newPassword(pass)
	return store.Within(ctx, db, func(t *store.Tx) error {
		uid := id()
		result, e := t.Exec("INSERT INTO users(id,email,password_hash,is_admin) SELECT ?,?,?,1 WHERE NOT EXISTS(SELECT 1 FROM users WHERE is_admin=1 OR lower(email)=?)", uid, email, key, email)
		if e != nil {
			return e
		}
		if n, e := result.RowsAffected(); e != nil || n != 1 {
			return errors.New("admin or address already exists")
		}
		_, e = t.Exec("INSERT INTO audit_logs(user_id,action,metadata_json) VALUES(?,'admin_bootstrap','{}')", uid)
		return e
	})
}

func (s *server) registerAdmin() {
	for _, path := range []string{"GET admin/users", "POST admin/users", "PATCH admin/users/{user_id}", "DELETE admin/users/{user_id}", "POST admin/users/{user_id}/password"} {
		s.api(path, (*request).adminUsers)
	}
}
func (q *request) adminScope(t *store.Tx) bool {
	require(q.u.ops, 403)
	q.w.Header().Set("Cache-Control", "private, no-store")
	var admin bool
	e := t.QueryRow("SELECT u.is_admin FROM users u JOIN devices d ON u.id=d.user_id WHERE u.id=? AND d.id=? AND u.is_enabled=1 AND d.revoked_at IS NULL AND "+activeSession, q.u.uid, q.u.device, q.u.sid).Scan(&admin)
	if e == sql.ErrNoRows {
		panic(problem(401))
	}
	check(e)
	return admin
}

type adminUser struct {
	ID      string  `json:"id"`
	Email   string  `json:"email"`
	Admin   bool    `json:"is_admin"`
	Enabled bool    `json:"is_enabled"`
	Created string  `json:"created_at"`
	Display *string `json:"display_name"`
	Avatar  any     `json:"avatar_url"`
	Version int     `json:"avatar_version"`
}

const userSelect = `SELECT u.id,u.email,u.is_admin,u.is_enabled,u.created_at,p.display_name,p.avatar_file_id,coalesce(p.avatar_version,0) FROM users u LEFT JOIN user_profiles p ON u.id=p.user_id `

func readAdminUser(row interface{ Scan(...any) error }) adminUser {
	var a adminUser
	var avatar *string
	e := row.Scan(&a.ID, &a.Email, &a.Admin, &a.Enabled, &a.Created, &a.Display, &avatar, &a.Version)
	if e == sql.ErrNoRows {
		panic(problem(404))
	}
	check(e)
	if avatar != nil && *avatar != "" {
		a.Avatar = avatarURL(a.ID, a.Version)
	}
	return a
}
func adminPage(p url.Values) (int, int) {
	if !p.Has("limit") {
		p.Set("limit", "100")
	}
	n, start := page(p)
	require(n <= 500, 422)
	return n, start
}
func usersPage(t *store.Tx, p url.Values) M {
	n, start := adminPage(p)
	cond := " WHERE (u.email LIKE ?1 OR u.id LIKE ?1)"
	pattern := "%" + strings.TrimSpace(p.Get("q")) + "%"
	switch p.Get("status") {
	case "enabled", "":
		cond += " AND u.is_enabled=1"
	case "disabled":
		cond += " AND u.is_enabled=0"
	case "all":
	default:
		panic(problem(422))
	}
	var total int
	check(t.QueryRow("SELECT count(*) FROM users u"+cond, pattern).Scan(&total))
	rows, e := t.Query(userSelect+cond+" ORDER BY u.created_at DESC,u.id DESC LIMIT ? OFFSET ?", pattern, n, start)
	check(e)
	defer rows.Close()
	items := []adminUser{}
	for rows.Next() {
		items = append(items, readAdminUser(rows))
	}
	check(rows.Err())
	return M{"items": items, "total": total}
}

type adminEdit struct {
	Email    *string `json:"email"`
	Enabled  *bool   `json:"is_enabled"`
	Password string  `json:"password"`
	New      string  `json:"new_password"`
	Verify   string  `json:"admin_password"`
}

func (q *request) adminUsers() (any, error) {
	var out any
	var verified string
	q.view(func(t *store.Tx) {
		require(q.adminScope(t), 403)
		if q.r.Method == "GET" {
			out = usersPage(t, q.r.URL.Query())
			return
		}
		if q.param("user_id") != "" && q.r.Method == "POST" {
			check(t.QueryRow("SELECT password_hash FROM users WHERE id=?", q.u.uid).Scan(&verified))
		}
	})
	if out != nil {
		return out, nil
	}
	target := q.param("user_id")
	create := target == ""
	var b adminEdit
	require(json.Unmarshal([]byte(encoded(q.b.Raw)), &b) == nil, 422)
	if b.Email != nil {
		*b.Email = strings.TrimSpace(strings.ToLower(*b.Email))
		require(validEmail(*b.Email), 422)
	}
	var key string
	if q.r.Method == "POST" {
		select {
		case q.hashing <- struct{}{}:
			defer func() { <-q.hashing }()
		default:
			return nil, problem(429)
		}
		if create {
			require(b.Email != nil && validPassword(b.Password), 422)
			key = newPassword(b.Password)
			target = id()
		} else {
			require(validPassword(b.New) && b.Verify != "" && len(b.Verify) <= 4096, 422)
			require(q.logins.allow("admin:"+q.u.uid, time.Now()), 429)
			require(matches(b.Verify, verified), 401)
			key = newPassword(b.New)
		}
	}
	revoke := false
	q.tx(func(t *store.Tx) {
		require(q.adminScope(t), 403)
		var action string
		if b.Email != nil && (create || q.r.Method == "PATCH") {
			var clash bool
			check(t.QueryRow("SELECT EXISTS(SELECT 1 FROM users WHERE email=? AND id<>?)", *b.Email, target).Scan(&clash))
			require(!clash, 409)
		}
		if create {
			action = "admin_user_create"
			exec(t, "INSERT INTO users(id,email,password_hash,is_admin,is_enabled) VALUES(?,?,?,0,?)", target, *b.Email, key, b.Enabled == nil || *b.Enabled)
		} else {
			old := readAdminUser(t.QueryRow(userSelect+" WHERE u.id=?", target))
			switch q.r.Method {
			case "PATCH":
				action = "admin_user_patch"
				if b.Enabled != nil && !*b.Enabled {
					require(!old.Admin, 400)
					revoke = true
				}
				exec(t, "UPDATE users SET email=coalesce(?,email),is_enabled=coalesce(?,is_enabled) WHERE id=?", b.Email, b.Enabled, target)
			case "DELETE":
				require(!old.Admin && target != q.u.uid, 400)
				action = "admin_user_soft_delete"
				revoke = true
				exec(t, "UPDATE users SET is_enabled=0 WHERE id=?", target)
				exec(t, "UPDATE devices SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL", now(), target)
			case "POST":
				var current string
				check(t.QueryRow("SELECT password_hash FROM users WHERE id=?", q.u.uid).Scan(&current))
				require(current == verified, 401)
				action = "admin_user_password_change"
				revoke = true
				exec(t, "UPDATE users SET password_hash=? WHERE id=?", key, target)
			}
		}
		if revoke {
			exec(t, "UPDATE refresh_tokens SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL", now(), target)
			exec(t, "DELETE FROM access_keys WHERE user_id=?", target)
			exec(t, "UPDATE factor_state SET challenge_hash=NULL WHERE user_id=?", target)
		}
		exec(t, "INSERT INTO audit_logs(user_id,action,metadata_json) VALUES(?,?,?)", q.u.uid, action, encoded(M{"targetUserId": target}))
		out = readAdminUser(t.QueryRow(userSelect+" WHERE u.id=?", target))
	})
	if revoke {
		for _, p := range q.peers(false) {
			if p.user.uid == target {
				p.close()
			}
		}
	}
	return out, nil
}
