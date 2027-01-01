package server

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

func (q *request) writeRate() (any, error) {
	var base, quote, rate string
	remove := q.r.Method == http.MethodDelete
	if remove {
		v := q.r.URL.Query()
		require(v.Has("base_currency") && v.Has("quote_currency"), 422)
		base, quote = v.Get("base_currency"), v.Get("quote_currency")
	} else {
		var in struct {
			Base  string `json:"base_currency"`
			Quote string `json:"quote_currency"`
			Rate  string `json:"rate"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(q.w, q.r.Body, 1<<20))
		require(dec.Decode(&in) == nil && dec.Decode(new(any)) == io.EOF, 422)
		base, quote, rate = in.Base, in.Quote, in.Rate
		require(currencyCode.MatchString(base) && currencyCode.MatchString(quote) && !strings.EqualFold(base, quote) && utf8.RuneCountInString(rate) <= 32, 422)
		v, e := strconv.ParseFloat(strings.TrimSpace(rate), 64)
		require(e == nil && v > 1e-6 && v < 1e9 && !strings.ContainsAny(rate, "xX"), 422)
	}
	base, quote = strings.ToUpper(base), strings.ToUpper(quote)
	result := M{"base_currency": base, "quote_currency": quote, "rate": nil}
	device := cmp.Or(q.r.Header.Get("X-Device-ID"), "web-console")
	uid := q.u.uid
	var cursor int64
	q.tx(func(t *store.Tx) {
		d := delta{Entity: "exchange_rate_override", Action: "delete", LocalWrite: true, Updated: now()}
		err := t.QueryRow("SELECT sync_id FROM manual_rates WHERE user_id=? AND base_currency=? AND quote_currency=? ORDER BY source_change_id DESC,sync_id DESC LIMIT 1", uid, base, quote).Scan(&d.ID)
		if err == sql.ErrNoRows {
			require(!remove, 404)
			d.ID = "rate-" + id()
		} else {
			check(err)
		}
		result["sync_id"] = d.ID
		if !remove {
			result["rate"] = rate
			d.Action = "upsert"
			d.Payload = M{"syncId": d.ID, "baseCurrency": base, "quoteCurrency": quote, "rate": rate, "updatedAt": d.Updated}
		}
		r := applyDelta(t, uid, device, d, nil)
		require(r.Status == "accepted", 409)
		cursor = *r.ID
	})
	// Only wake this user's devices after the write transaction commits.
	for _, p := range q.peers(false) {
		if p.user.uid == uid {
			p.enqueue(ledger{external: "__user_global__", owner: uid}, cursor)
		}
	}
	return result, nil
}
