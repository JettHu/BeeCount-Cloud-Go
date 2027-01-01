// Package store owns SQLite opening, schema versions and transaction lifetimes.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

const (
	Filename      = "beecount.sqlite"
	ApplicationID = 0x4243474f // BCGO, distinct from unpublished prototypes
	Version       = 2
)

//go:embed schema/*.sql
var schema embed.FS

func URI(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	return (&url.URL{Scheme: "file", Path: abs}).String()
}

// SupportedFormat permits read-only verification of backups before upgrading.
func SupportedFormat(v int) bool { return v == 1 || v == Version }

func Migrate(ctx context.Context, db *sql.DB, fresh bool) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var tag, version int
	if err = tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&tag); err != nil {
		return err
	}
	if err = tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if fresh {
		var n int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master").Scan(&n); err != nil {
			return err
		}
		if n != 0 || tag != 0 || version != 0 {
			return errors.New("expected a new SQLite database")
		}
		if _, err = tx.ExecContext(ctx, fmt.Sprintf("PRAGMA application_id=%d", ApplicationID)); err != nil {
			return err
		}
		if err = bootstrap(ctx, tx); err != nil {
			return err
		}
	} else if tag != ApplicationID || !SupportedFormat(version) {
		return fmt.Errorf("unsupported SQLite application or schema (%d/%d)", tag, version)
	}
	if !fresh {
		if version == 1 {
			if err = upgradeJournal(ctx, tx); err != nil {
				return err
			}
		}
		if err = consolidateWorkflows(ctx, tx); err != nil {
			return err
		}
		if err = applySchema(ctx, tx, "workflows.sql"); err != nil {
			return err
		}
		if err = applySchema(ctx, tx, "backup.sql"); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "SELECT u.id,c.change_id FROM users u,sync_changes c LIMIT 0"); err != nil {
		return err
	}
	return tx.Commit()
}

func Open(ctx context.Context, dir string, split bool) (*sql.DB, *sql.DB, error) {
	if dir == "" {
		return nil, nil, errors.New("DATA_DIR required")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, nil, err
	}
	path := filepath.Join(dir, Filename)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if _, legacy := os.Lstat(filepath.Join(dir, "go-prototype.sqlite")); !os.IsNotExist(legacy) {
			return nil, nil, errors.New("prototype database present: use a separate empty DATA_DIR for the first release")
		}
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	fresh := err == nil
	if fresh {
		if err = file.Close(); err != nil {
			return nil, nil, err
		}
	} else if !os.IsExist(err) {
		return nil, nil, err
	}
	uri := URI(path)
	db, err := sql.Open("sqlite3", uri+"?mode=rw&_foreign_keys=on&_synchronous=FULL&_busy_timeout=5000&_txlock=immediate")
	if err != nil {
		return nil, nil, err
	}
	db.SetMaxOpenConns(1)
	if err = Migrate(ctx, db, fresh); err != nil {
		db.Close()
		if fresh {
			os.Remove(path)
		}
		return nil, nil, err
	}
	var mode string
	if err = db.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&mode); err != nil || mode != "wal" {
		db.Close()
		return nil, nil, fmt.Errorf("cannot enable WAL (%s): %v", mode, err)
	}
	if !split {
		return db, db, nil
	}
	reads, err := sql.Open("sqlite3", uri+"?mode=ro&_query_only=on&_busy_timeout=5000")
	if err != nil {
		db.Close()
		return nil, nil, err
	}
	reads.SetMaxOpenConns(2)
	if err = reads.PingContext(ctx); err != nil {
		db.Close()
		reads.Close()
		return nil, nil, err
	}
	return db, reads, nil
}

// Tx binds all SQL operations to the request that owns the transaction.
type Tx struct {
	raw *sql.Tx
	ctx context.Context
}

func (t *Tx) Exec(q string, args ...any) (sql.Result, error) {
	return t.raw.ExecContext(t.ctx, q, args...)
}
func (t *Tx) Query(q string, args ...any) (*sql.Rows, error) {
	return t.raw.QueryContext(t.ctx, q, args...)
}
func (t *Tx) QueryRow(q string, args ...any) *sql.Row {
	return t.raw.QueryRowContext(t.ctx, q, args...)
}
func (t *Tx) Prepared(stmt *sql.Stmt, args ...any) (sql.Result, error) {
	return t.raw.StmtContext(t.ctx, stmt).ExecContext(t.ctx, args...)
}
func Within(ctx context.Context, db *sql.DB, fn func(*Tx) error) error {
	var start, acquired, ready time.Time
	if traceWrite {
		start = time.Now()
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if traceWrite {
		acquired = time.Now()
	}
	if err = fn(&Tx{tx, ctx}); err != nil {
		return err
	}
	if traceWrite {
		ready = time.Now()
	}
	err = tx.Commit()
	if traceWrite && db.Stats().MaxOpenConnections == 1 {
		fmt.Fprintln(os.Stderr, "write-us", acquired.Sub(start).Microseconds(), ready.Sub(acquired).Microseconds(), time.Since(ready).Microseconds())
	}
	return err
}

// All changes share the opening transaction. Older rows never recorded
// event times or delete cursors. NULL means unknown, not "migrated today".
func upgradeJournal(ctx context.Context, tx *sql.Tx) error {
	if err := applySchema(ctx, tx, "journal.sql"); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO notice_acks(recipient,receipt_key)
 SELECT user_id,notification_id FROM user_notification_reads;
 INSERT INTO move_replays(actor,request_id,fingerprint,response)
 SELECT user_id,operation_id,request_hash,result_json FROM transaction_move_receipts;
 INSERT INTO moved_entries(book,prior_id)
 SELECT ledger_id,sync_id FROM transaction_move_retirements;
 DROP TABLE user_notification_reads;
 DROP TABLE transaction_move_receipts;
 DROP TABLE transaction_move_retirements;
 DROP INDEX IF EXISTS ix_read_tx_ledger_time;
 PRAGMA user_version=2;`)
	return err
}

func bootstrap(ctx context.Context, tx *sql.Tx) error {
	files, e := schema.ReadDir("schema")
	if e != nil {
		return e
	}
	for _, file := range files {
		if file.Name() == "indexes.sql" || file.Name() == "journal.sql" {
			continue
		}
		if err := applySchema(ctx, tx, file.Name()); err != nil {
			return err
		}
	}
	if err := applySchema(ctx, tx, "journal.sql"); err != nil {
		return err
	}
	if err := applySchema(ctx, tx, "indexes.sql"); err != nil {
		return err
	}
	_, e = tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=%d", Version))
	return e
}
func applySchema(ctx context.Context, tx *sql.Tx, name string) error {
	data, e := schema.ReadFile("schema/" + name)
	if e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, string(data)); e != nil {
		return fmt.Errorf("bootstrap %s: %w", name, e)
	}
	return nil
}

// Pre-release v1 temporarily split MCP records from scheduled rules.
// Errors including duplicate IDs abort the outer transaction. Never replace
// a rule or silently discard a record on upgrade.
func consolidateWorkflows(ctx context.Context, tx *sql.Tx) error {
	var present bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='mcp_records')").Scan(&present); err != nil {
		return err
	}
	if present {
		if _, err := tx.ExecContext(ctx, `INSERT INTO rule_state(id,ledger_id,user_id,kind,revision,status,data_json,created_at,updated_at)
 SELECT id,ledger_id,user_id,kind,revision,status,data,created_at,updated_at FROM mcp_records;
 DROP TABLE mcp_records;`); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `DROP INDEX IF EXISTS idx_mcp_state_user;
DROP INDEX IF EXISTS idx_mcp_state_ledger;
DROP INDEX IF EXISTS idx_mcp_state_kind;
DROP INDEX IF EXISTS idx_mcp_state_status;
DROP INDEX IF EXISTS idx_mcp_state_due;
`)
	return err
}
