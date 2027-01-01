package store

import "testing"

func TestJournalUpgradeIsAtomic(t *testing.T) {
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
	// Model only the input fields read by the converter. A malformed reply must
	// not discard existing receipts, or expose any half-created journal.
	exec(`DROP INDEX snapshot_order;
 DROP TABLE notice_acks; DROP TABLE move_replays; DROP TABLE moved_entries;
 INSERT INTO users(id,email,password_hash) VALUES('u','test@example.org','unused');
 INSERT INTO ledgers(id,external_id,user_id) VALUES('b','example','u');
 CREATE TABLE user_notification_reads AS SELECT 'n' notification_id,'u' user_id;
 CREATE TABLE transaction_move_receipts AS SELECT 'op' operation_id,'bad' result_json,'hash' request_hash,'u' user_id;
 CREATE TABLE transaction_move_retirements AS SELECT 'old' sync_id,'b' ledger_id;
 PRAGMA user_version=1;`)
	if Migrate(ctx, db, false) == nil {
		t.Fatal("accepted invalid JSON")
	}
	check := func(sql string, want int) {
		t.Helper()
		var n int
		if err := db.QueryRow(sql).Scan(&n); err != nil || n != want {
			t.Fatalf("%s: got %d want %d (%v)", sql, n, want, err)
		}
	}
	check("PRAGMA user_version", 1)
	check("SELECT count(*) FROM sqlite_master WHERE name='notice_acks'", 0)
	check("SELECT count(*) FROM user_notification_reads", 1)
	exec(`UPDATE transaction_move_receipts SET result_json='{"ok":true}'`)
	for range 2 {
		if err := Migrate(ctx, db, false); err != nil {
			t.Fatal(err)
		}
		check("PRAGMA user_version", Version)
		check("SELECT count(*) FROM notice_acks WHERE recipient='u' AND receipt_key='n' AND seen_at IS NULL", 1)
		check("SELECT count(*) FROM moved_entries WHERE book='b' AND prior_id='old' AND tombstone_cursor IS NULL", 1)
		check(`SELECT count(*) FROM move_replays WHERE actor='u' AND request_id='op' AND fingerprint='hash' AND response='{"ok":true}' AND finished_at IS NULL`, 1)
		check("SELECT count(*) FROM pragma_foreign_key_check", 0)
	}
	exec("DELETE FROM users WHERE id='u'")
	for _, table := range []string{"notice_acks", "move_replays", "moved_entries"} {
		check("SELECT count(*) FROM "+table, 0)
	}
}
