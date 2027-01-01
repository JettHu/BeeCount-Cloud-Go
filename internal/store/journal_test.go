package store

import "testing"

func TestJournalConstraintsAndCascades(t *testing.T) {
	ctx := t.Context()
	db, _, err := Open(ctx, t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(sql string) {
		t.Helper()
		if _, err := db.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO users(id,email,password_hash) VALUES('u','demo@example.org','unused');
 INSERT INTO ledgers(id,user_id,external_id) VALUES('l','u','book');
 INSERT INTO notice_acks(recipient,receipt_key) VALUES('u','n');
 INSERT INTO move_replays(actor,request_id,fingerprint,response) VALUES('u','op','hash','{}');
 INSERT INTO moved_entries(book,prior_id) VALUES('l','old');`)
	if _, err := db.Exec("UPDATE move_replays SET response='bad'"); err == nil {
		t.Fatal("invalid JSON accepted")
	}
	check := func(sql string, want int) {
		t.Helper()
		var n int
		if err := db.QueryRow(sql).Scan(&n); err != nil || n != want {
			t.Fatalf("%s: got %d want %d (%v)", sql, n, want, err)
		}
	}
	exec("DELETE FROM users WHERE id='u'")
	for _, table := range []string{"notice_acks", "move_replays", "moved_entries"} {
		check("SELECT count(*) FROM "+table, 0)
	}
}
