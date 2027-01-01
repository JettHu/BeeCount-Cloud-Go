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
	for _, q := range []string{"PRAGMA application_id=114722; PRAGMA user_version=1", "PRAGMA application_id=0x42434347; PRAGMA user_version=999", "PRAGMA user_version=0;PRAGMA application_id=0"} {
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

func TestRejectMisplacedDatabase(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "other.sqlite"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Open(t.Context(), dir, false); err == nil {
		t.Fatal("silently created a new ledger")
	}
	if _, err := os.Stat(filepath.Join(dir, Filename)); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
