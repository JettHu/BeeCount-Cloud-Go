package server

import (
	"encoding/json"
	"net/http"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/ai"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

type modelFailure struct {
	status int
	code   string
}

func (e modelFailure) Error() string { return e.code }
func (e modelFailure) write(w http.ResponseWriter) int {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(e.status)
	kind := map[int]string{400: "BAD_REQUEST", 422: "VALIDATION_ERROR", 429: "RATE_LIMITED"}[e.status]
	if kind == "" {
		kind = "INTERNAL_ERROR"
	}
	msg := http.StatusText(e.status)
	json.NewEncoder(w).Encode(M{"detail": msg, "error_code": e.code, "error": M{"code": kind, "message": msg, "request_id": id()}})
	return e.status
}
func aiError(status int, code string) (any, error) { return nil, modelFailure{status, code} }

func (q *request) modelRequest() (any, error) {
	q.w.Header().Set("Cache-Control", "no-store")
	if q.models == nil || q.parts()[1] == "ask" && q.docs == nil {
		return aiError(503, "AI_DISABLED")
	}
	action := q.parts()[1]
	if !q.models.Begin(q.u.uid, action) {
		code := "AI_RATE_LIMITED"
		if action == "test-provider" {
			code = "AI_TEST_RATE_LIMITED"
		} else if action == "discover-models" {
			code = "AI_DISCOVER_RATE_LIMITED"
		}
		return aiError(429, code)
	}
	defer q.models.End()
	body := json.NewDecoder(http.MaxBytesReader(q.w, q.r.Body, 1<<20))
	switch action {
	case "ask":
		in := ai.Question{Locale: "zh"}
		require(body.Decode(&in) == nil && in.Query != "" && utf8.RuneCountInString(in.Query) <= 1000 && slices.Contains([]string{"zh", "zh-CN", "zh-TW", "en"}, in.Locale) && (in.Mode == nil || slices.Contains([]string{"off", "followModel", "on"}, *in.Mode)) && (in.Effort == nil || slices.Contains([]string{"low", "high", "max"}, *in.Effort)), 422)
		return q.ask(in)
	case "parse-tx-image":
		return q.parseImage()
	case "parse-tx-text":
		in := ai.Input{Locale: "zh"}
		require(body.Decode(&in) == nil && len(in.Text) > 0 && utf8.RuneCountInString(in.Text) <= 5000 && slices.Contains([]string{"zh", "zh-CN", "zh-TW", "en"}, in.Locale), 422)
		return q.parseDrafts(in)
	case "test-provider":
		var p ai.Probe
		require(body.Decode(&p) == nil && p.Provider != nil && slices.Contains([]string{"chat", "text", "vision", "speech"}, p.Capability), 422)
		return q.models.Test(q.ctx, p), nil
	case "discover-models":
		var d ai.Discover
		require(body.Decode(&d) == nil, 422)
		return q.models.Discover(q.ctx, d), nil
	}
	return nil, problem(404)
}

// Extract names only. Never send balances, transaction history, IDs, bank
// details or other profile fields. Release SQLite before the provider call.
func (q *request) draftContext(ext string, image bool) (ai.Profile, ai.Book) {
	var profile ai.Profile
	book := ai.Book{Currency: "CNY", Accounts: []ai.Account{}, Categories: []ai.Category{}}
	q.view(func(t *store.Tx) {
		var config string
		check(t.QueryRow("SELECT coalesce((SELECT ai_config_json FROM user_profiles WHERE user_id=?),'{}')", q.u.uid).Scan(&config))
		require(json.Unmarshal([]byte(config), &profile) == nil, 422)
		if !profile.Configured(image) {
			return
		}
		owner := q.u.uid
		if ext != "" {
			l := lookup(t, ext, q.u.uid)
			require(l.role == "owner" || l.role == "editor", 403)
			owner = l.owner
			book.Currency = l.currency
		} else {
			var count int
			check(t.QueryRow("SELECT count(*),CASE WHEN count(*)=1 THEN max(l.currency) ELSE 'CNY' END FROM ledgers l JOIN ledger_members m ON m.ledger_id=l.id AND l.user_id=m.user_id WHERE l.user_id=?", owner).Scan(&count, &book.Currency))
			if count == 0 {
				return
			}
		}
		rows, e := t.Query("SELECT name,coalesce(parent_name,''),coalesce(kind,'') FROM user_category_projection WHERE user_id=? AND name<>'' ORDER BY sort_order,name LIMIT 500", owner)
		check(e)
		defer rows.Close()
		for rows.Next() {
			var c ai.Category
			check(rows.Scan(&c.Name, &c.Parent, &c.Kind))
			book.Categories = append(book.Categories, c)
		}
		check(rows.Err())
		accounts, e := t.Query("SELECT name,coalesce(currency,'') FROM user_account_projection WHERE user_id=? AND name<>'' AND coalesce(hidden,0)=0 AND (? OR coalesce(exclude_from_total,0)=0) ORDER BY name LIMIT 500", owner, owner == q.u.uid)
		check(e)
		defer accounts.Close()
		for accounts.Next() {
			var a ai.Account
			check(accounts.Scan(&a.Name, &a.Currency))
			book.Accounts = append(book.Accounts, a)
		}
		check(accounts.Err())
	})
	return profile, book
}
func (q *request) parseDrafts(in ai.Input) (any, error) {
	profile, book := q.draftContext(in.Ledger, in.Image != nil)
	drafts, code := q.models.Parse(q.ctx, profile, book, in)
	switch code {
	case "":
		out := M{"tx_drafts": drafts}
		if in.Image != nil {
			key := q.draftImages.add(q.u.uid, in, time.Now())
			if key == "" {
				return aiError(503, "AI_IMAGE_CACHE_FULL")
			}
			out["image_id"] = key
		}
		return out, nil
	case "AI_NO_CHAT_PROVIDER", "AI_NO_VISION_PROVIDER":
		return aiError(400, code)
	case "AI_PROVIDER_ERROR":
		return aiError(502, code)
	default:
		return aiError(422, code)
	}
}
