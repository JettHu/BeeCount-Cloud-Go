package server

import (
	"crypto/rand"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func (s *server) auth(b input, register bool) (any, error) {
	if register && s.registrationClosed {
		return nil, problem(403)
	}
	if len(b.Email) > 320 || len(b.Password) > 4096 || len(b.Device) > 256 {
		return nil, problem(422)
	}
	var out *tokens
	var challenge string
	b.Email = strings.ToLower(strings.TrimSpace(b.Email))
	if strings.Count(b.Email, "@") != 1 || strings.ContainsAny(b.Email, " \t\n") || len(b.Password) < 6 {
		return nil, problem(422)
	}
	if !s.logins.allow(b.Email, time.Now()) {
		return nil, problem(429)
	}
	select {
	case s.hashing <- struct{}{}:
		defer func() { <-s.hashing }()
	default:
		return nil, problem(429)
	}
	if b.DeviceName == "" {
		b.DeviceName = "Unknown Device"
	}
	if b.Platform == "" {
		b.Platform = "unknown"
	}
	uid := id()
	if b.Device == "" {
		b.Device = id()
	}
	var passwordHash, verified string
	if register {
		salt := make([]byte, 16)
		rand.Read(salt)
		passwordHash = hash(b.Password, salt)
	} else {
		var h string
		if s.reads.QueryRowContext(s.ctx, "SELECT id,password_hash FROM users WHERE email=? AND is_enabled=1 ", b.Email).Scan(&uid, &h) != nil {
			return nil, problem(401)
		}
		verified = h
		if !matches(b.Password, h) {
			return nil, problem(401)
		}

	}
	err := store.Within(s.ctx, s.db, func(t *store.Tx) error {
		if register {
			_, err := t.Exec("INSERT INTO users(id,email,password_hash) VALUES(?,?,?)", uid, b.Email, passwordHash)
			if err != nil {
				return problem(409)
			}
		}
		if !register {
			var enabled bool
			if e := t.QueryRow("SELECT totp_enabled FROM users WHERE id=? AND is_enabled=1 AND password_hash=?", uid, verified).Scan(&enabled); e != nil {
				return problem(401)
			}
			if enabled {
				challenge = rand.Text() + rand.Text()
				res, e := t.Exec("UPDATE factor_state SET challenge_hash=?,challenge_until=?,challenge_web=?,attempts=0 WHERE user_id=?", digest(challenge), time.Now().Unix()+300, b.Client == "web", uid)
				if e != nil {
					return e
				}
				if n, e := res.RowsAffected(); e != nil || n != 1 {
					return problem(401)
				}
				return nil
			}
		}
		var e error
		out, e = s.issueDevice(t, uid, b)
		return e
	})
	if err != nil {
		return nil, err
	}
	if challenge != "" {
		return M{"requires_2fa": true, "challenge_token": challenge, "available_methods": []string{"totp", "recovery_code"}, "user": nil, "access_token": nil, "refresh_token": nil, "expires_in": nil, "device_id": nil, "scopes": []string{}}, nil
	}
	if !register {
		out.Requires2FA = new(false)
		out.Methods = new([]string{})
	}
	return out, nil
}
func (s *server) authenticate(raw string) (session, error) {
	t, e := jwt.Parse(raw, func(*jwt.Token) (any, error) { return s.key, nil }, jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired())
	if e != nil || !t.Valid {
		return session{}, problem(401)
	}
	c := t.Claims.(jwt.MapClaims)
	if c["type"] != "access" {
		return session{}, problem(401)
	}
	uid, _ := c.GetSubject()
	exp, _ := c.GetExpirationTime()
	device, _ := c["device"].(string)
	sid, _ := c["sid"].(string)
	var enabled bool
	if s.stmt("SELECT u.is_enabled FROM users u JOIN devices d ON u.id=d.user_id WHERE u.id=? AND d.id=? AND d.revoked_at IS NULL AND "+activeSession).QueryRowContext(s.ctx, uid, device, sid).Scan(&enabled) != nil || !enabled {
		return session{}, problem(401)
	}
	u := session{uid: uid, device: device, sid: sid, expires: exp.Time}
	scopes, _ := c["scopes"].([]any)
	for _, scope := range scopes {
		if scope == "ops_write" {
			u.ops = true
		}
		if scope == "web_write" {
			u.webWrite = true
		}
		if scope == "web_read" {
			u.webRead = true
		}
	}
	return u, nil
}

func (s *server) issueDevice(t *store.Tx, uid string, b input) (*tokens, error) {
	res, e := t.Exec(`INSERT INTO devices(id,user_id,name,platform,app_version,os_version,device_model,last_ip)
 VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET last_ip=excluded.last_ip,last_seen_at=excluded.last_seen_at,
 name=excluded.name,platform=excluded.platform,app_version=excluded.app_version,os_version=excluded.os_version,device_model=excluded.device_model
 WHERE devices.user_id=excluded.user_id AND revoked_at IS NULL`, b.Device, uid, b.DeviceName, b.Platform, b.AppVersion, b.OSVersion, b.Model, b.RemoteIP)
	if e != nil {
		return nil, e
	}
	n, e := res.RowsAffected()
	if e != nil {
		return nil, e
	}
	if n != 1 {
		return nil, problem(409)
	}
	return s.issue(t, uid, b.Email, b.Device, id(), b.Client == "web")
}
