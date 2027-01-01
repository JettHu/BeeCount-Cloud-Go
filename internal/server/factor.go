package server

import (
	"crypto/hmac"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/factor"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

func (q *request) factor(op string) (any, error) {
	q.w.Header().Set("Cache-Control", "no-store")
	uid := q.u.uid
	var enabled bool
	var at *string
	if op == "status" {
		e := q.reads.QueryRowContext(q.ctx, "SELECT totp_enabled,totp_enabled_at FROM users WHERE id=?", uid).Scan(&enabled, &at)
		return M{"enabled": enabled, "enabled_at": at}, e
	}
	if !q.factors.allow(uid, time.Now()) {
		return nil, problem(429)
	}
	var pass string
	if op == "disable" {
		if len(q.b.Password) > 4096 {
			return nil, problem(422)
		}
		select {
		case q.hashing <- struct{}{}:
			defer func() { <-q.hashing }()
		default:
			return nil, problem(429)
		}
		if e := q.reads.QueryRowContext(q.ctx, "SELECT password_hash FROM users WHERE id=?", uid).Scan(&pass); e != nil {
			return nil, e
		}
		if !matches(q.b.Password, pass) {
			return nil, problem(401)
		}
	}
	var out M
	e := store.Within(q.ctx, q.db, func(t *store.Tx) error {
		var email, encrypted, currentPass string
		if e := t.QueryRow("SELECT email,totp_enabled,coalesce(totp_secret_encrypted,''),password_hash FROM users u WHERE u.id=? AND u.is_enabled=1 AND EXISTS(SELECT 1 FROM refresh_tokens r WHERE r.user_id=u.id AND r.id=? AND r.revoked_at IS NULL)", uid, q.u.sid).Scan(&email, &enabled, &encrypted, &currentPass); e != nil {
			return problem(401)
		}
		clock := time.Now()
		if op == "setup" || op == "confirm" {
			if enabled {
				return problem(409)
			}
		} else if !enabled {
			return problem(400)
		}
		if op == "setup" {
			secret, uri, ciphertext, e := factor.Setup(q.key, uid, email)
			if e != nil {
				return e
			}
			if _, e = t.Exec("UPDATE users SET totp_secret_encrypted=? WHERE id=?", ciphertext, uid); e != nil {
				return e
			}
			if _, e = t.Exec("INSERT OR REPLACE INTO factor_state(user_id,pending_until) VALUES(?,?)", uid, clock.Unix()+300); e != nil {
				return e
			}
			out = M{"secret": secret, "qr_code_uri": uri, "expires_in": 300}
			return nil
		}
		var until, last int64
		if e := t.QueryRow("SELECT pending_until,last_step FROM factor_state WHERE user_id=?", uid).Scan(&until, &last); e != nil {
			return problem(400)
		}
		if op == "confirm" && until <= clock.Unix() {
			return problem(400)
		}
		step, e := factor.Verify(q.key, uid, encrypted, q.b.Code, last, clock)
		if e != nil {
			return e
		}
		if step < 0 {
			return problem(400)
		}
		if op == "disable" {
			if pass != currentPass {
				return problem(401)
			}
			if _, e = t.Exec("UPDATE users SET totp_enabled=0,totp_enabled_at=NULL,totp_secret_encrypted=NULL WHERE id=?", uid); e != nil {
				return e
			}
			_, e = t.Exec("DELETE FROM factor_state WHERE user_id=?", uid)
			out = M{"disabled": true}
			return e
		}
		plain, hashes := factor.Recovery(q.key, uid)
		out = M{"recovery_codes": plain}
		if op == "confirm" {
			if _, e = t.Exec("UPDATE users SET totp_enabled=1,totp_enabled_at=? WHERE id=?", now(), uid); e != nil {
				return e
			}
			if _, e = t.Exec("UPDATE refresh_tokens SET revoked_at=? WHERE user_id=? AND id<>? AND revoked_at IS NULL", now(), uid, q.u.sid); e != nil {
				return e
			}
			out["enabled"] = true
		}
		_, e = t.Exec("UPDATE factor_state SET pending_until=0,last_step=?,recovery=?,challenge_hash=NULL WHERE user_id=?", step, encoded(hashes), uid)
		return e
	})
	if e == nil && op == "confirm" {
		for _, p := range q.peers(false) {
			if p.user.uid == uid && p.user.sid != q.u.sid {
				p.close()
			}
		}
	}
	return out, e
}

func (q *request) verifyFactor() (any, error) {
	q.w.Header().Set("Cache-Control", "no-store")
	b := q.b
	if b.Challenge == "" || len(b.Code) > 64 || len(b.Device) > 256 || b.Method != "" && b.Method != "totp" && b.Method != "recovery_code" {
		return nil, problem(422)
	}
	if b.Device == "" {
		b.Device = id()
	}
	if b.DeviceName == "" {
		b.DeviceName = "Unknown Device"
	}
	if b.Platform == "" {
		b.Platform = "unknown"
	}
	var out *tokens
	e := store.Within(q.ctx, q.db, func(t *store.Tx) error {
		var uid, secret, recovery string
		var web bool
		var last int64
		clock := time.Now()
		e := t.QueryRow(`SELECT u.id,u.email,u.totp_secret_encrypted,f.last_step,f.recovery,f.challenge_web
 FROM users u JOIN factor_state f ON u.id=f.user_id WHERE f.challenge_hash=? AND f.challenge_until>? AND f.attempts<5 AND u.is_enabled=1 AND u.totp_enabled=1`, digest(b.Challenge), clock.Unix()).Scan(&uid, &b.Email, &secret, &last, &recovery, &web)
		if e == sql.ErrNoRows {
			return problem(401)
		}
		if e != nil {
			return e
		}
		if !q.factors.allow(uid, clock) {
			return problem(429)
		}
		ok := false
		if b.Method == "recovery_code" {
			var hashes []string
			if e = json.Unmarshal([]byte(recovery), &hashes); e != nil {
				return e
			}
			target := factor.RecoveryHash(q.key, uid, b.Code)
			for i, h := range hashes {
				if hmac.Equal([]byte(h), []byte(target)) {
					recovery = encoded(slices.Delete(hashes, i, i+1))
					ok = true
					break
				}
			}
		} else {
			step, e := factor.Verify(q.key, uid, secret, b.Code, last, clock)
			if e != nil {
				return e
			}
			if step >= 0 {
				last = step
				ok = true
			}
		}
		if !ok {
			// Commit the failed attempt even though the HTTP response will be 401.
			_, e = t.Exec("UPDATE factor_state SET attempts=attempts+1 WHERE user_id=?", uid)
			return e
		}
		if _, e = t.Exec("UPDATE factor_state SET last_step=?,recovery=?,challenge_hash=NULL WHERE user_id=?", last, recovery, uid); e != nil {
			return e
		}
		b.Client = "app"
		if web {
			b.Client = "web"
		}
		out, e = q.issueDevice(t, uid, b)
		return e
	})
	if e != nil {
		return nil, e
	}
	if out == nil {
		return nil, problem(401)
	}
	out.Requires2FA = new(false)
	out.Methods = new([]string{})
	return out, nil
}

// A fresh installation creates a new JWT key. Detect an incomplete restore
// before accepting traffic, rather than locking out enrolled households.
func checkFactorKey(db *sql.DB, key []byte) error {
	rows, e := db.Query("SELECT u.id,coalesce(u.totp_secret_encrypted,'') FROM users u JOIN factor_state f ON f.user_id=u.id WHERE u.totp_enabled=1")
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var uid, sealed string
		if e = rows.Scan(&uid, &sealed); e != nil {
			return e
		}
		if factor.CheckKey(key, uid, sealed) != nil {
			return errors.New("cannot open enrolled TOTP secrets: restore the original JWT key and matching database")
		}
	}
	return rows.Err()
}
