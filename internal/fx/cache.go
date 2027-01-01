package fx

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"
)

type flight struct {
	done  chan struct{}
	quote Quote
	err   error
}
type Service struct {
	cfg       Config
	db, reads *sql.DB
	http      *http.Client
	ctx       context.Context
	cancel    context.CancelFunc
	mu        sync.Mutex
	pending   map[string]*flight
	retry     map[string]time.Time
	wg        sync.WaitGroup
}

func New(cfg Config, db, reads *sql.DB) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{cfg: cfg, db: db, reads: reads, ctx: ctx, cancel: cancel, pending: make(map[string]*flight), retry: make(map[string]time.Time), http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (s *Service) Enabled() bool { return s.cfg.Enabled }
func (s *Service) Close() {
	s.mu.Lock()
	s.cancel()
	s.mu.Unlock()
	s.wg.Wait()
}
func (s *Service) load(ctx context.Context, base string) (Quote, error) {
	var q Quote
	var raw []byte
	var ts int64
	e := s.reads.QueryRowContext(ctx, "SELECT provider,as_of,received,quotes FROM fx_latest WHERE base=?", base).Scan(&q.Source, &q.Date, &ts, &raw)
	if e == sql.ErrNoRows {
		return Quote{}, nil
	}
	if e != nil {
		return Quote{}, e
	}
	if e = json.Unmarshal(raw, &q.Rates); e != nil {
		return Quote{}, e
	}
	q.Base = base
	q.Fetched = time.Unix(ts, 0).UTC()
	age := time.Since(q.Fetched)
	q.Stale = age < 0 || age >= s.cfg.TTL
	return q, nil
}

// One in-flight refresh per base; a disconnected client cannot cancel a
// shared refresh. A stale reader never waits on the network.
func (s *Service) Get(ctx context.Context, base string) (Quote, error) {
	if !s.Enabled() || !Valid(base) {
		return Quote{}, unavailable
	}
	base = strings.ToUpper(base)
	q, e := s.load(ctx, base)
	if e != nil || q.Base != "" && !q.Stale {
		return q, e
	}
	s.mu.Lock()
	f := s.pending[base]
	if f == nil && s.ctx.Err() == nil && len(s.pending) < 4 && !time.Now().Before(s.retry[base]) {
		f = &flight{done: make(chan struct{})}
		s.pending[base] = f
		s.wg.Add(1)
		go s.refresh(base, f)
	}
	s.mu.Unlock()
	if q.Stale {
		return q, nil
	}
	if f == nil {
		return Quote{}, unavailable
	}
	select {
	case <-ctx.Done():
		return Quote{}, ctx.Err()
	case <-f.done:
		return f.quote, f.err
	}
}
func (s *Service) refresh(base string, f *flight) {
	defer s.wg.Done()
	ctx, cancel := context.WithTimeout(s.ctx, 8*time.Second)
	defer cancel()
	q, e := s.load(ctx, base)
	if e == nil && (q.Base == "" || q.Stale) {
		var next Quote
		next, e = fetch(ctx, s.http, s.cfg.Upstream, base)
		if e == nil && next.Date < q.Date {
			e = unavailable
		}
		if e == nil {
			next.Fetched = time.Now().UTC().Truncate(time.Second)
			raw, _ := json.Marshal(next.Rates)
			_, e = s.db.ExecContext(ctx, `INSERT INTO fx_latest(base,provider,as_of,received,quotes) VALUES(?,?,?,?,?)
 ON CONFLICT(base) DO UPDATE SET provider=excluded.provider,as_of=excluded.as_of,received=excluded.received,quotes=excluded.quotes`, base, next.Source, next.Date, next.Fetched.Unix(), string(raw))
			if e == nil {
				q = next
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e != nil {
		now := time.Now()
		for k, until := range s.retry {
			if !now.Before(until) {
				delete(s.retry, k)
			}
		}
		if len(s.retry) < 256 {
			s.retry[base] = now.Add(time.Minute)
		}
	} else {
		delete(s.retry, base)
	}
	f.quote, f.err = q, e
	delete(s.pending, base)
	close(f.done)
}
