package server

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	domain "github.com/JettHu/BeeCount-Cloud-Go/internal/ledger"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func digest(raw string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(raw))) }

type account struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Admin bool   `json:"is_admin"`
}
type tokens struct {
	Access      string    `json:"access_token"`
	Refresh     string    `json:"refresh_token"`
	Device      string    `json:"device_id"`
	User        account   `json:"user"`
	Expires     int       `json:"expires_in"`
	Scopes      []string  `json:"scopes"`
	Requires2FA *bool     `json:"requires_2fa,omitempty"`
	Methods     *[]string `json:"available_methods,omitempty"`
}

func (s *server) issue(t *store.Tx, uid, email, device, sid string, web bool) (*tokens, error) {
	var admin bool
	if err := t.QueryRow("SELECT is_admin FROM users WHERE id=? AND is_enabled=1", uid).Scan(&admin); err != nil {
		return nil, err
	}
	scopes := []string{"app_write"}
	client := "app"
	if web {
		scopes = []string{"web_read", "web_write", "ops_write"}
		client = "web"
	}
	refresh := client + "." + id() + id()
	_, err := t.Exec("INSERT INTO refresh_tokens(id,user_id,device_id,token_hash,expires_at) VALUES(?,?,?,?,?)", sid, uid, device, digest(refresh), time.Now().UTC().Add(30*24*time.Hour).Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	token, e := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"sub": uid, "device": device, "type": "access", "scopes": scopes, "jti": id(), "sid": sid, "exp": time.Now().Add(time.Hour).Unix()}).SignedString(s.key)
	if e != nil {
		return nil, e
	}
	return &tokens{Access: token, Refresh: refresh, Device: device, User: account{ID: uid, Email: email, Admin: admin}, Expires: 3600, Scopes: scopes}, nil
}

// Consume and replace in one transaction. Logout consumes without replacing.
func (s *server) rotate(raw string, logout *session) (any, error) {
	var out any = struct {
		OK bool `json:"ok"`
	}{true}
	err := store.Within(s.ctx, s.db, func(t *store.Tx) error {
		var uid, device, email, sid string
		err := t.QueryRow(`UPDATE refresh_tokens SET revoked_at=? WHERE token_hash=? AND revoked_at IS NULL AND datetime(expires_at)>datetime('now') RETURNING user_id,device_id,id`, now(), digest(raw)).Scan(&uid, &device, &sid)
		if errors.Is(err, sql.ErrNoRows) {
			return problem(401)
		}
		if err != nil {
			return err
		}
		if logout != nil {
			if uid != logout.uid || device != logout.device || sid != logout.sid {
				return problem(403)
			}
			return nil
		}
		err = t.QueryRow("SELECT u.email FROM users u JOIN devices d ON d.user_id=u.id WHERE u.id=? AND d.id=? AND d.revoked_at IS NULL AND u.is_enabled=1 AND (u.totp_enabled=0 OR EXISTS(SELECT 1 FROM factor_state WHERE user_id=u.id AND pending_until=0))", uid, device).Scan(&email)
		if errors.Is(err, sql.ErrNoRows) {
			return problem(401)
		}
		if err != nil {
			return err
		}
		if _, err = t.Exec("DELETE FROM refresh_tokens WHERE id=?", sid); err != nil {
			return err
		}
		out, err = s.issue(t, uid, email, device, sid, strings.HasPrefix(raw, "web."))
		return err
	})
	if err == nil && logout != nil {
		s.disconnect(logout.uid, logout.device, logout.sid)
	}
	return out, err
}
func (s *server) revoke(u session, device string) M {
	s.tx(func(t *store.Tx) {
		var found string
		require(t.QueryRow("UPDATE devices SET revoked_at=coalesce(revoked_at,?) WHERE id=? AND user_id=? RETURNING id", now(), device, u.uid).Scan(&found) == nil, 404)
		exec(t, "UPDATE refresh_tokens SET revoked_at=? WHERE user_id=? AND device_id=? AND revoked_at IS NULL", now(), u.uid, device)
	})
	s.disconnect(u.uid, device, "")
	return M{"ok": true, "device_id": device}
}
func (s *server) devices(u session) []M {
	rows, e := s.reads.QueryContext(s.ctx, `SELECT d.id,name,platform,app_version,os_version,device_model,last_ip,last_seen_at,d.created_at,
 (SELECT count(*) FROM refresh_tokens r WHERE r.device_id=d.id AND r.user_id=d.user_id AND r.revoked_at IS NULL AND datetime(r.expires_at)>datetime('now'))
 FROM devices d WHERE user_id=? AND revoked_at IS NULL ORDER BY last_seen_at DESC`, u.uid)
	check(e)
	defer rows.Close()
	out := []M{}
	for rows.Next() {
		var device, name, platform, seen, created string
		var app, os, model, ip *string
		var n int
		check(rows.Scan(&device, &name, &platform, &app, &os, &model, &ip, &seen, &created, &n))
		out = append(out, M{"id": device, "name": name, "platform": platform, "app_version": app, "os_version": os, "device_model": model, "last_ip": ip, "last_seen_at": seen, "created_at": created, "session_count": n})
	}
	check(rows.Err())
	return out
}
func (s *server) members(u session, ext string) []domain.Member {
	var out []domain.Member
	s.view(func(t *store.Tx) { out = memberRows(t, lookupForRead(t, ext, u.uid, true), u) })
	return out
}
func memberRows(t *store.Tx, l ledger, u session) []domain.Member {
	out, err := t.Members(l.id, u.uid)
	check(err)
	return withAvatars(out)
}
func withAvatars(out []domain.Member) []domain.Member {
	for i, m := range out {
		if url, ok := avatarURL(m.ID, m.Version).(string); ok {
			out[i].Avatar = &url
		}
	}
	return out
}

// A session keeps the same primary key across refresh rotations. A logout
// invalidates every outstanding access token in that session only.
const activeSession = "EXISTS(SELECT 1 FROM refresh_tokens r WHERE r.id=? AND r.user_id=u.id AND r.device_id=d.id AND r.revoked_at IS NULL AND datetime(r.expires_at)>datetime('now'))"
