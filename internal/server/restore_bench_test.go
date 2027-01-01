package server

import (
	"bufio"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"io"
	"strings"
	"testing"
)

// Use the same seeded book for each iteration, excluding setup and HTTP.
func BenchmarkFullSnapshot(b *testing.B) {
	s := open(b.TempDir(), strings.Repeat("s", 50))
	defer s.Close()
	l := ledger{"id", "family", "u", "Book", "CNY", "owner"}
	s.tx(func(t *store.Tx) {
		exec(t, "INSERT INTO users(id,email,password_hash) VALUES('u','bench@example.org','unused')")
		exec(t, "INSERT INTO ledgers(id,user_id,external_id,name,currency) VALUES('id','u','family','Book','CNY')")
		exec(t, `WITH RECURSIVE seq(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM seq WHERE i<3000)
 INSERT INTO read_tx_projection(ledger_id,user_id,sync_id,tx_type,amount,happened_at,note,created_by_user_id,category_name)
 SELECT 'id','u',printf('tx-%d',i),'expense',12.34,'2026-01-01T12:00:00Z','饭 "test"','u','food' FROM seq`)
	})
	w := bufio.NewWriterSize(io.Discard, 32<<10)
	b.ReportAllocs()
	for b.Loop() {
		s.view(func(t *store.Tx) { check(writeSnapshot(w, t, l, 3000, 3000)) })
		check(w.Flush())
	}
}
