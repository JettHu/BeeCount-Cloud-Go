package server

import (
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"testing"
	"time"
)

func TestSnapshotAndRevocation(t *testing.T) {
	t.Setenv("BC_READERS", "2")
	s, tok := fixture(t)
	u := s.verify(tok)
	for range 100 {
		s.touch(u)
	}
	if len(s.seen) != 1 {
		t.Fatal("touches not merged")
	}
	check(s.flush())
	if len(s.seen) != 0 {
		t.Fatal("unflushed")
	}
	s.touch(u)
	s.view(func(tx *store.Tx) {
		if _, e := tx.Exec("DELETE FROM devices"); e == nil {
			t.Fatal("writable reader")
		}
		read := func() bool {
			var ok bool
			check(tx.QueryRow("SELECT revoked_at IS NULL FROM devices").Scan(&ok))
			return ok
		}
		if !read() {
			t.Fatal("unexpected state")
		}
		done := make(chan error, 1)
		go func() { _, e := s.db.Exec("UPDATE devices SET revoked_at=?,last_seen_at='old'", now()); done <- e }()
		select {
		case err := <-done:
			check(err)
		case <-time.After(time.Second):
			t.Fatal("writer blocked by read snapshot")
		}
		if !read() {
			t.Fatal("inconsistent snapshot")
		}
		call(t, s, tok, fullPath, nil, 401)
	})
	check(s.flush())
	var seen string
	check(s.db.QueryRow("SELECT last_seen_at FROM devices").Scan(&seen))
	if seen != "old" {
		t.Fatal("revoked device was updated")
	}
}
