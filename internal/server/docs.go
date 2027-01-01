package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/ai"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

func (q *request) docsStatus() (any, error) {
	q.w.Header().Set("Cache-Control", "private, no-store")
	refresh := q.r.Method == http.MethodPost
	if q.parts()[0] == "admin" {
		q.view(func(t *store.Tx) { admin := q.adminScope(t); require(!refresh || admin, 403) })
	}
	checkLatest := false
	if q.r.URL.Query().Has("check_latest") {
		var e error
		checkLatest, e = strconv.ParseBool(q.r.URL.Query().Get("check_latest"))
		require(e == nil, 422)
	}
	if q.docs == nil {
		if refresh {
			return aiError(503, "AI_DISABLED")
		}
		return q.docs.Status(), nil
	}
	if refresh || checkLatest {
		if !q.models.Begin(q.u.uid, "docs-check") {
			return aiError(429, "AI_RATE_LIMITED")
		}
		defer q.models.End()
		return q.docs.Check(q.ctx, refresh), nil
	}
	return q.docs.Status(), nil
}

func (q *request) ask(in ai.Question) (any, error) {
	var raw string
	var profile ai.Profile
	check(q.reads.QueryRowContext(q.ctx, "SELECT coalesce((SELECT ai_config_json FROM user_profiles WHERE user_id=?),'{}')", q.u.uid).Scan(&raw))
	require(json.Unmarshal([]byte(raw), &profile) == nil, 422)
	answer, code := q.docs.Prepare(q.ctx, q.models, profile, in)
	if code == "AI_NO_CHAT_PROVIDER" {
		return aiError(400, code)
	}
	if code != "" {
		return aiError(503, code)
	}
	h := q.w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store, no-transform")
	h.Set("X-Accel-Buffering", "no")
	ctrl := http.NewResponseController(q.w)
	if ctrl.Flush() == nil {
		answer.Stream(q.ctx, func(event map[string]any) bool {
			raw, _ := json.Marshal(event)
			_, e := fmt.Fprintf(q.w, "data: %s\n\n", raw)
			return e == nil && ctrl.Flush() == nil
		})
	}
	return nil, nil
}
