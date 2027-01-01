package ops

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"filippo.io/age"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

func readonly(file string) (*sql.DB, error) {
	if err := regular(file); err != nil {
		return nil, err
	}
	return sql.Open("sqlite3", store.URI(file)+"?mode=ro&_busy_timeout=5000")
}
func regular(path string) error {
	st, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if !st.Mode().IsRegular() {
		return errors.New("expected regular file")
	}
	return nil
}
func validate(ctx context.Context, path string) error {
	db, e := readonly(path)
	if e != nil {
		return e
	}
	defer db.Close()
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var app, v, count int
	if e = tx.QueryRowContext(ctx, "SELECT application_id,user_version FROM pragma_application_id,pragma_user_version").Scan(&app, &v); e != nil {
		return e
	}
	if app != store.ApplicationID || !store.SupportedFormat(v) {
		return errors.New("unsupported Go database")
	}
	var result string
	if e = tx.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result); e != nil {
		return e
	}
	if result != "ok" {
		return errors.New("SQLite integrity")
	}
	if e = tx.QueryRowContext(ctx, "select exists(select 1 from users) and not exists(select 1 from pragma_foreign_key_check)").Scan(&count); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, "select change_id from sync_changes limit 0"); e != nil {
		return e
	}
	if count == 0 {
		return errors.New("empty installation or foreign key violation")
	}
	rows, e := tx.QueryContext(ctx, "SELECT f.size_bytes,f.sha256,b.data FROM attachment_files f LEFT JOIN attachment_blobs b USING(id)")
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var n sql.NullInt64
		var hash string
		var data []byte
		if e = rows.Scan(&n, &hash, &data); e != nil {
			return e
		}
		if data == nil {
			return errors.New("missing attachment")
		}
		if !n.Valid || int64(len(data)) != n.Int64 || fmt.Sprintf("%x", sha256.Sum256(data)) != hash {
			return errors.New("attachment integrity")
		}
	}
	return rows.Err()
}

func seal(ctx context.Context, source, recipient, dir string) error {
	db, e := readonly(source)
	if e != nil {
		return e
	}
	defer db.Close()
	snapshot := filepath.Join(dir, "snapshot")
	if _, e = db.ExecContext(ctx, "VACUUM INTO ?", snapshot); e != nil {
		return e
	}
	if e = validate(ctx, snapshot); e != nil {
		return e
	}
	key, e := os.Open(recipient)
	if e != nil {
		return e
	}
	defer key.Close()
	recipients, e := age.ParseRecipients(key)
	if e != nil {
		return e
	}
	src, e := os.Open(snapshot)
	if e != nil {
		return e
	}
	defer src.Close()
	out, e := os.OpenFile(filepath.Join(dir, "sealed"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer out.Close()
	enc, e := age.Encrypt(out, recipients...)
	if e != nil {
		return e
	}
	z := gzip.NewWriter(enc)
	_, e = io.Copy(z, src)
	return errors.Join(e, z.Close(), enc.Close(), out.Sync())
}

// Publish only a closed, validated database. Never replace an existing database.
// Stage builds and validates a database in isolation before publishing it
// to an empty destination. An empty target requests validation only.
func Stage(ctx context.Context, target string, build func(string) error) error {
	if target != "" {
		if e := os.MkdirAll(target, 0700); e != nil {
			return e
		}
		info, e := os.Lstat(target)
		if e != nil {
			return e
		}
		entries, e := os.ReadDir(target)
		if e != nil {
			return e
		}
		if !info.IsDir() || len(entries) != 0 {
			return errors.New("target must be empty")
		}
	}
	dir, e := os.MkdirTemp(target, ".restore-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	if e = build(dir); e != nil {
		return e
	}
	path := filepath.Join(dir, store.Filename)
	if e = validate(ctx, path); e != nil {
		return e
	}
	if target == "" {
		return nil
	}
	return os.Link(path, filepath.Join(target, store.Filename))
}

func restore(ctx context.Context, cipher, key, target string) error {
	return Stage(ctx, target, func(dir string) error {
		f, e := os.Open(key)
		if e != nil {
			return e
		}
		defer f.Close()
		ids, e := age.ParseIdentities(f)
		if e != nil {
			return e
		}
		file, e := os.Open(cipher)
		if e != nil {
			return e
		}
		defer file.Close()
		in, e := age.Decrypt(file, ids...)
		if e != nil {
			return e
		}
		z, e := gzip.NewReader(in)
		if e != nil {
			return e
		}
		defer z.Close()
		out, e := os.OpenFile(filepath.Join(dir, store.Filename), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		_, e = io.Copy(out, z)
		return errors.Join(e, out.Sync(), out.Close())
	})
}
