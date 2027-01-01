package fx

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

type transport func(*http.Request) (*http.Response, error)

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) { return t(r) }
func response(s string) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(s)), Header: make(http.Header)}, nil
}
func fixture(t *testing.T, rt transport) *Service {
	t.Helper()
	db, e := sql.Open("sqlite3", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	sql, e := os.ReadFile("../store/schema/fx.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(string(sql)); e != nil {
		t.Fatal(e)
	}
	s := New(Config{Enabled: true, TTL: time.Hour, Upstream: "http://test"}, db, db)
	s.http.Transport = rt
	t.Cleanup(s.Close)
	return s
}

const sample = `{"date":"2026-01-10","rates":{"usd":"0.125","JPY":20,"1inch":3,"ar":0.5,"BAD":"NaN","XYZ":-1}}`

func TestCoalescingAndStale(t *testing.T) {
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	s := fixture(t, func(r *http.Request) (*http.Response, error) {
		switch calls.Add(1) {
		case 1:
			return response(sample)
		case 2:
			close(entered)
			select {
			case <-release:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			return response(`{"date":"2026-01-11","rates":{"USD":0.2}}`)
		default:
			return nil, unavailable
		}
	})
	var group sync.WaitGroup
	for range 32 {
		group.Go(func() {
			q, e := s.Get(t.Context(), "cny")
			if e != nil || q.Stale || len(q.Rates) != 4 || q.Rates["1INCH"] != "3" || q.Rates["AR"] != "0.5" || q.Rates["USD"] != "0.125" {
				t.Errorf("unexpected quote: %+v, %v", q, e)
			}
		})
	}
	group.Wait()
	if calls.Load() != 1 {
		t.Fatal("duplicate cold fetch")
	}
	expire := func() {
		if _, e := s.db.Exec("UPDATE fx_latest SET received=0"); e != nil {
			t.Fatal(e)
		}
	}
	expire()
	q, e := s.Get(t.Context(), "CNY")
	if e != nil || !q.Stale {
		t.Fatal(q, e)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("refresh not started")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if e = s.db.PingContext(ctx); e != nil {
		t.Fatal("network held DB", e)
	}
	for range 5 {
		if q, e = s.Get(ctx, "CNY"); e != nil || !q.Stale {
			t.Fatal(q, e)
		}
	}
	close(release)
	s.wg.Wait()
	q, e = s.Get(t.Context(), "CNY")
	if e != nil || q.Stale || q.Rates["USD"] != "0.2" || calls.Load() != 2 {
		t.Fatal(q, e)
	}
	expire()
	for range 3 {
		q, e = s.Get(t.Context(), "CNY")
		s.wg.Wait()
		if e != nil || !q.Stale || q.Rates["USD"] != "0.2" {
			t.Fatal(q, e)
		}
	}
	if calls.Load() != 3 {
		t.Fatal("no backoff")
	}
}
func TestProviderChain(t *testing.T) {
	var n int
	c := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		n++
		if r.URL.Host == "api.frankfurter.dev" {
			return response(sample)
		}
		if n == 1 {
			return response(`{"date":"2026-01-10","cny":{"usd":0.5}}`)
		}
		return response(`{"date":"2026-01-10","jpy":{"usd":0}}`)
	})}
	q, e := fetch(t.Context(), c, "", "CNY")
	if e != nil || q.Rates["USD"] != "0.5" || q.Source != "fawazahmed0" {
		t.Fatal(q, e)
	}
	q, e = fetch(t.Context(), c, "", "JPY")
	if e != nil || n != 5 || q.Source != "frankfurter" {
		t.Fatal(n, q, e)
	}
}
func TestBackoffAndShutdown(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{})
	s := fixture(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.Query().Get("base") == "EUR" {
			close(started)
			<-r.Context().Done()
		}
		return nil, unavailable
	})
	for range 2 {
		if _, e := s.Get(t.Context(), "USD"); e == nil {
			t.Fatal("cold error hidden")
		}
	}
	if calls.Load() != 1 {
		t.Fatal("repeated upstream request")
	}
	done := make(chan error, 1)
	go func() { _, e := s.Get(t.Context(), "EUR"); done <- e }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("not started")
	}
	s.Close()
	if <-done == nil {
		t.Fatal("cancellation lost")
	}
}
