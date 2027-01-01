package server

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"net/http"
	"regexp"
	"strings"
	"time"
)

func avatarURL(user string, v int) any {
	if v == 0 {
		return nil
	}
	return fmt.Sprintf("/api/v1/profile/avatar/%s?v=%d", user, v)
}

var currencyCode = regexp.MustCompile("^[A-Za-z]{3,8}$")
var themeColor = regexp.MustCompile("^#[0-9a-fA-F]{6}$")

func (s *server) profile(u session, patch M) M {
	var email string
	var display, currency, theme, appearance, ai *string
	var red *bool
	var version int
	s.transaction(patch == nil, func(t *store.Tx) {
		if patch != nil {
			exec(t, "INSERT OR IGNORE INTO user_profiles(user_id,income_is_red) VALUES(?,NULL)", u.uid)
			for _, key := range []string{"display_name", "income_is_red", "primary_currency", "appearance", "ai_config", "theme_primary_color"} {
				v, ok := patch[key]
				if !ok {
					continue
				}
				col := key
				str, isString := v.(string)
				switch key {
				case "display_name":
					require(v == nil || isString && len([]rune(str)) <= 64, 422)
				case "theme_primary_color":
					require(v == nil || themeColor.MatchString(str), 422)
				case "primary_currency":
					if v != nil {
						require(currencyCode.MatchString(str), 422)
						v = strings.ToUpper(str)
					}
				case "income_is_red":
					_, ok := v.(bool)
					require(ok || v == nil, 422)
				case "appearance", "ai_config":
					col += "_json"
					if v != nil {
						_, ok := v.(M)
						require(ok, 422)
						v = encoded(v)
					}
				}
				exec(t, "UPDATE user_profiles SET "+col+"=?,updated_at=? WHERE user_id=?", v, now(), u.uid)
			}
		}
		check(t.QueryRow(`SELECT email,display_name,primary_currency,income_is_red,theme_primary_color,appearance_json,ai_config_json,coalesce(avatar_version,0) FROM users u LEFT JOIN user_profiles p ON p.user_id=u.id WHERE u.id=?`, u.uid).Scan(&email, &display, &currency, &red, &theme, &appearance, &ai, &version))
	})
	object := func(s *string) any {
		if s == nil {
			return nil
		}
		return json.RawMessage(*s)
	}
	return M{"user_id": u.uid, "email": email, "display_name": display, "avatar_url": avatarURL(u.uid, version), "avatar_version": version, "income_is_red": red, "theme_primary_color": theme, "appearance": object(appearance), "ai_config": object(ai), "primary_currency": currency}
}

func (s *server) reminder(u session, b M) M {
	year, _ := b["year"].(float64)
	require(year >= 1900 && year <= 9999 && year == float64(int(year)), 422)
	var muted, granted bool
	var shown, hidden, viewed, at int64
	s.tx(func(t *store.Tx) {
		exec(t, "INSERT OR IGNORE INTO annual_reminders(user_id) VALUES(?)", u.uid)
		switch b["action"] {
		case "claim":
			res, e := t.Exec("UPDATE annual_reminders SET shown_year=?1,shown_at=?2 WHERE user_id=?3 AND muted=0 AND max(shown_year,hidden_year,viewed_year)<?1", year, time.Now().UnixMilli(), u.uid)
			check(e)
			n, e := res.RowsAffected()
			check(e)
			granted = n == 1
		case "hide":
			exec(t, "UPDATE annual_reminders SET hidden_year=max(hidden_year,?) WHERE user_id=?", year, u.uid)
		case "view":
			exec(t, "UPDATE annual_reminders SET viewed_year=max(viewed_year,?) WHERE user_id=?", year, u.uid)
		case "mute", "unmute":
			exec(t, "UPDATE annual_reminders SET muted=? WHERE user_id=?", b["action"] == "mute", u.uid)
		case "status":
		default:
			panic(problem(422))
		}
		check(t.QueryRow("SELECT muted,shown_year,shown_at,viewed_year,hidden_year FROM annual_reminders WHERE user_id=?", u.uid).Scan(&muted, &shown, &at, &viewed, &hidden))
	})
	return M{"muted": muted, "granted": granted, "shownYear": shown, "shownAt": at, "viewedYear": viewed, "hiddenYear": hidden}
}

func (s *server) image(u session, avatar bool, name, hash string, data []byte) M {
	mime := http.DetectContentType(data)
	require(mime == "image/png" || mime == "image/jpeg" || mime == "image/webp" || mime == "image/gif", 415)
	file, kind := id(), "category_icon"
	if avatar {
		kind = "avatar"
	}
	var version int
	s.tx(func(t *store.Tx) {
		if avatar {
			exec(t, "DELETE FROM attachment_files WHERE user_id=? AND attachment_kind='avatar'", u.uid)
		} else {
			e := t.QueryRow("SELECT id FROM attachment_files WHERE user_id=? AND attachment_kind='category_icon' AND sha256=?", u.uid, hash).Scan(&file)
			if e == nil {
				return
			}
			if e != sql.ErrNoRows {
				check(e)
			}
		}
		exec(t, "INSERT INTO attachment_files(id,user_id,sha256,size_bytes,mime_type,file_name,storage_path,attachment_kind) VALUES(?,?,?,?,?,?,?,?)", file, u.uid, hash, len(data), mime, name, "sqlite:"+file, kind)
		exec(t, "INSERT INTO attachment_blobs VALUES(?,?)", file, data)
		if avatar {
			check(t.QueryRow(`INSERT INTO user_profiles(user_id,avatar_file_id,avatar_version,income_is_red) VALUES(?,?,1,NULL) ON CONFLICT(user_id) DO UPDATE SET avatar_file_id=excluded.avatar_file_id,avatar_version=avatar_version+1,updated_at=? RETURNING avatar_version`, u.uid, file, now()).Scan(&version))
		}
	})
	if avatar {
		return M{"avatar_url": avatarURL(u.uid, version), "avatar_version": version}
	}
	return M{"file_id": file, "ledger_id": "", "sha256": hash, "size": len(data), "mime_type": mime, "file_name": name}
}
func (s *server) avatar(w http.ResponseWriter, u session, user string) {
	var data []byte
	var mime string
	require(s.reads.QueryRowContext(s.ctx, `SELECT b.data,f.mime_type FROM user_profiles p JOIN attachment_files f ON f.id=p.avatar_file_id JOIN attachment_blobs b ON b.id=f.id WHERE p.user_id=?1 AND (?1=?2 OR EXISTS(SELECT 1 FROM ledger_members a JOIN ledger_members m ON a.ledger_id=m.ledger_id WHERE a.user_id=?1 AND m.user_id=?2))`, user, u.uid).Scan(&data, &mime) == nil, 404)
	w.Header().Set("Cache-Control", "private,no-store")
	w.Header().Set("Content-Type", mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(data)
}
