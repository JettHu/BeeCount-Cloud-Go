package server

import (
	"context"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"log"
	"net"
	"net/http"
	"os"

	sig "os/signal"
	"syscall"
	"time"
)

type deviceKey struct{ uid, device string }

func (s *server) touch(u session) {
	s.seenMu.Lock()
	defer s.seenMu.Unlock()
	k := deviceKey{u.uid, u.device}
	if _, ok := s.seen[k]; ok || len(s.seen) < 4096 {
		s.seen[k] = now()
	}
}
func (s *server) flush() (err error) {
	s.seenMu.Lock()
	batch := s.seen
	s.seen = make(map[deviceKey]string)
	s.seenMu.Unlock()
	if len(batch) == 0 {
		return nil
	}
	defer func() {
		if err != nil {
			s.seenMu.Lock()
			defer s.seenMu.Unlock()
			for k, v := range batch {
				if s.seen[k] < v && len(s.seen) < 4096 {
					s.seen[k] = v
				}
			}
		}
	}()
	t, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer t.Rollback()
	st, err := t.Prepare("UPDATE devices SET last_seen_at=? WHERE user_id=? AND id=? AND revoked_at IS NULL AND (last_seen_at IS NULL OR last_seen_at<?)")
	if err != nil {
		return err
	}
	defer st.Close()
	for k, v := range batch {
		if _, err = st.Exec(v, k.uid, k.device, v); err != nil {
			return err
		}
	}
	return t.Commit()
}
func (s *server) Close() error {
	s.docs.Close()
	s.models.Close()
	s.exchange.Close()
	s.stopSockets()
	err := s.flush()
	if s.reads != s.db {
		if e := s.reads.Close(); err == nil {
			err = e
		}
	}
	if e := s.db.Close(); err == nil {
		err = e
	}
	return err
}
func (s *server) serve(h *http.Server) {
	listener, err := net.Listen("tcp", h.Addr)
	check(err)
	defer listener.Close()
	ctx, cancel := sig.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var jobs chan struct{}
	if s.archives.Enabled() {
		// The database may be a restored snapshot taken by an active job.
		// Do not replay a pre-restart request or publish a second copy.
		check(s.interruptBackups())
		jobs = make(chan struct{})
		go func() { defer close(jobs); s.backupLoop(ctx) }()
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		s.sweep(time.Now())
		for i := 1; ; i++ {
			select {
			case <-ctx.Done():
				return
			case tick := <-ticker.C:
				if err := s.flush(); err != nil {
					log.Println("last seen:", err)
				}
				if i%2 == 0 {
					s.sweep(tick)
				}
			}
		}
	}()
	result := make(chan error, 1)
	go func() {
		if h.TLSConfig != nil {
			result <- h.ServeTLS(listener, "", "")
			return
		}
		result <- h.Serve(listener)
	}()
	check(notifyReady())
	select {
	case <-ctx.Done():
		timeout, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		if e := h.Shutdown(timeout); e != nil {
			log.Fatal(e)
		}
	case err = <-result:
		cancel()
	}
	<-done
	if jobs != nil {
		<-jobs
	}
	check(s.Close())
	check(err)
}
func (s *server) view(f func(*store.Tx)) {
	check(store.Within(s.ctx, s.reads, func(t *store.Tx) error { f(t); return nil }))
}
func (s *server) transaction(readOnly bool, f func(*store.Tx)) {
	if readOnly {
		s.view(f)
	} else {
		s.tx(f)
	}
}
