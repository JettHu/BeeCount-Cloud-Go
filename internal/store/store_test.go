package store

import (
	"context"
	"database/sql"
	"errors"
	"os"

	"path/filepath"
	"testing"
)

func TestSchema(t *testing.T) {
	ctx := t.Context()
	path := t.TempDir()
	db, e := sql.Open("sqlite3", filepath.Join(path, Filename))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if err := Migrate(ctx, db, true); err != nil {
		t.Fatal(err)
	}
	if _, e = db.Exec("INSERT INTO users(id,email,password_hash) VALUES('u','a@example.org','unused')"); e != nil {
		t.Fatal(e)
	}
	for range 2 {
		if e = Migrate(ctx, db, false); e != nil {
			t.Fatal(e)
		}
	}
	var n int
	if e = db.QueryRow("select count(*) from users where id='u'").Scan(&n); e != nil || n != 1 {
		t.Fatal(e, n)
	}
	if e = db.QueryRow("pragma user_version").Scan(&n); e != nil || n != Version {
		t.Fatal(e, n)
	}
	for _, q := range []string{"PRAGMA application_id=114722; PRAGMA user_version=1", "PRAGMA application_id=1111705423; PRAGMA user_version=999", "PRAGMA user_version=0;PRAGMA application_id=0"} {
		if _, e = db.Exec(q); e != nil {
			t.Fatal(e)
		}
		if Migrate(ctx, db, false) == nil {
			t.Fatal("invalid database accepted")
		}
	}
}
func TestCancelAndRollback(t *testing.T) {
	db, _, err := Open(t.Context(), t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err = Within(ctx, db, func(tx *Tx) error {
		if _, err := tx.Exec("insert into users(id,email,password_hash) values('u','e','p')"); err != nil {
			return err
		}
		cancel()
		_, err := tx.Exec("delete from users")
		return err
	})
	if !errors.Is(err, context.Canceled) && !errors.Is(err, sql.ErrTxDone) {
		t.Fatal(err)
	}
	var n int
	if err = db.QueryRow("SELECT count(*) FROM users").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}

func TestRejectPrototypeDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go-prototype.sqlite"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Open(t.Context(), dir, false); err == nil {
		t.Fatal("silently created a new ledger")
	}
	if _, err := os.Stat(filepath.Join(dir, Filename)); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestWorkflowUpgradeAtomic(t *testing.T) {
	ctx := t.Context()
	db, _, err := Open(ctx, t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO users(id,email,password_hash) VALUES('u','x@example.org','unused');
 INSERT INTO ledgers(id,user_id,external_id,name,currency) VALUES('l','u','book','test','CNY');
 INSERT INTO rule_state(id,ledger_id,user_id,kind,status,revision,data_json) VALUES('a','l','u','recurring_rule','paused',2,'{}');
 CREATE TABLE mcp_records(id,ledger_id,user_id,kind,revision,status,data,created_at,updated_at);
 INSERT INTO mcp_records VALUES('a','l','u','review_item',3,'open','{"question":"keep"}','a','b');`)
	if Migrate(ctx, db, false) == nil {
		t.Fatal("collision must not replace an existing rule")
	}
	exec("UPDATE mcp_records SET id='b'")
	for range 2 {
		if err := Migrate(ctx, db, false); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM rule_state WHERE (id='a' AND status='paused' AND revision=2) OR (id='b' AND status='open' AND revision=3 AND json_extract(data_json,'$.question')='keep')`).Scan(&n); err != nil || n != 2 {
		t.Fatal(n, err)
	}
}
