package store

import (
	"github.com/JettHu/BeeCount-Cloud-Go/internal/report"
	"strings"
	"testing"
)

func TestReportPlanAndTimeBoundaries(t *testing.T) {
	db, _, e := Open(t.Context(), t.TempDir(), false)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	_, e = db.Exec(`INSERT INTO users(id,email,password_hash) VALUES('u','dummy@example.org','fixture');
 INSERT INTO ledgers(id,user_id,external_id) VALUES('l','u','book');
 INSERT INTO ledger_members(ledger_id,user_id,role) VALUES('l','u','owner');
 INSERT INTO read_tx_projection(ledger_id,sync_id,user_id,tx_type,amount,happened_at) VALUES
 ('l','a','u','expense',5,'2026-01-31T15:59:59.999999999Z'),
 ('l','b','u','expense',6,'2026-01-31T16:00:00Z'),
 ('l','c','u','expense',7,'2026-02-01T00:00:00.000+08:00')`)
	if e != nil {
		t.Fatal(e)
	}
	rows, e := db.Query("EXPLAIN QUERY PLAN "+analyticsSQL+windowSQL, "u", "book", "2026-01-01", "2026-02-02")
	if e != nil {
		t.Fatal(e)
	}
	defer rows.Close()
	var plan string
	for rows.Next() {
		var a, b, c int
		var s string
		if e = rows.Scan(&a, &b, &c, &s); e != nil {
			t.Fatal(e)
		}
		plan += s + "\n"
	}
	t.Log(plan)
	if !strings.Contains(plan, "latest_ledger_snapshot") {
		t.Fatal("snapshot lookup lacks filtered index")
	}
	if !strings.Contains(plan, "snapshot_order") || !strings.Contains(plan, "happened_at>") {
		t.Fatal("missing indexed date range")
	}
	var totals []float64
	e = Within(t.Context(), db, func(tx *Tx) error {
		return tx.Worth("u", "book", 480, func(r report.Row) { totals = append(totals, r.Amount) })
	})
	if e != nil || len(totals) != 2 || totals[0] != 5 || totals[1] != 13 {
		t.Fatal(totals, e)
	}
}
