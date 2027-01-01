package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAutomaticAndManualRates(t *testing.T) {
	var hits atomic.Int32
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.RequestURI() != "/v1/latest?base=CNY" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected upstream request")
		}
		w.Write([]byte(`{"date":"2026-01-10","rates":{"usd":0.125}}`))
	}))
	defer feed.Close()
	t.Setenv("EXCHANGE_RATE_UPSTREAM", feed.URL)
	t.Setenv("EXCHANGE_RATE_PROXY_ENABLED", "true")
	t.Setenv("BC_READERS", "0")
	dir, key := t.TempDir(), strings.Repeat("k", 48)
	s := open(dir, key)
	defer func() { s.Close() }()
	a := call(t, s, "", "/auth/register", M{"email": "rates@example.org", "password": "temporary"}, 200)
	token := a["access_token"].(string)
	uid := s.verify(token).uid
	call(t, s, token, "/write/ledgers", M{"ledger_id": "family", "ledger_name": "Test", "currency": "CNY"}, 200)
	call(t, s, token, "/write/ledgers/family/accounts", M{"name": "Foreign", "account_type": "bank_card", "currency": "USD", "initial_balance": 10}, 200)
	run := func(sql string, args ...any) {
		if _, e := s.db.Exec(sql, args...); e != nil {
			t.Fatal(e)
		}
	}
	run("INSERT INTO user_profiles(user_id,primary_currency) VALUES(?,'CNY') ON CONFLICT(user_id) DO UPDATE SET primary_currency='CNY'", uid)
	run("INSERT INTO manual_rates(user_id,sync_id,base_currency,quote_currency,rate,updated_at) VALUES(?,'r','CNY','USD','7','2026')", uid)
	worth := func(n float64, want int32) {
		t.Helper()
		out := call(t, s, token, "/read/workspace/net-worth-history", nil, 200)
		if out["series"].([]any)[0].(M)["net_worth"] != n || hits.Load() != want {
			t.Fatal(out, hits.Load())
		}
	}
	worth(70, 0)
	run("DELETE FROM manual_rates")
	worth(80, 1)
	s.Close()
	s = open(dir, key)
	worth(80, 1)
	run("INSERT INTO manual_rates(user_id,sync_id,base_currency,quote_currency,rate,updated_at) VALUES(?,'r','CNY','USD','7','2026')", uid)
	worth(70, 1)
	call(t, s, token, "/read/exchange-rates?base=XX1", nil, 422)
	call(t, s, "", "/read/exchange-rates?base=CNY", nil, 401)
	s.Close()
	t.Setenv("EXCHANGE_RATE_PROXY_ENABLED", "false")
	s = open(dir, key)
	call(t, s, token, "/read/exchange-rates?base=CNY", nil, 404)
	worth(70, 1)
}

func TestManualRateWakeupIsPrivate(t *testing.T) {
	s, token := fixture(t)
	other := call(t, s, "", "/auth/register", M{"email": "other@example.org", "password": "temporary"}, 200)["access_token"].(string)
	owner := newPeer(&blockedSocket{release: make(chan struct{})}, s.verify(token))
	stranger := newPeer(&blockedSocket{release: make(chan struct{})}, s.verify(other))
	s.clients[owner] = struct{}{}
	s.clients[stranger] = struct{}{}
	defer delete(s.clients, owner)
	defer delete(s.clients, stranger)
	for _, method := range []string{"PUT", "DELETE"} {
		r := httptest.NewRequest(method, "/api/v1/write/exchange-rate-overrides?base_currency=CNY&quote_currency=USD", nil)
		if method == "PUT" {
			r = httptest.NewRequest(method, r.URL.String(), strings.NewReader(`{"base_currency":"CNY","quote_currency":"USD","rate":"7"}`))
		}
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		hint, ok := owner.pending[""]
		if w.Code != 200 || !ok || hint.ledger.external != "__user_global__" || len(stranger.pending) != 0 {
			t.Fatal(w.Code, hint)
		}
		for peer, want := range map[*peer]string{owner: "live", stranger: ""} {
			got, e := s.socketAccessFor(peer, hint.ledger, hint.cursor)
			if e != nil || got != want {
				t.Fatal(got, e)
			}
		}
		delete(owner.pending, "")
	}
}
