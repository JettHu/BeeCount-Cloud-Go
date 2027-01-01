package ops

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

func TestRoundtrip(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	ctx := t.Context()
	db, _, e := store.Open(ctx, data, false)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.ExecContext(ctx, "insert into users(id,email,password_hash) values('u','local@example.org','fixture')"); e != nil {
		t.Fatal(e)
	}
	id, e := age.GenerateX25519Identity()
	if e != nil {
		t.Fatal(e)
	}
	key := filepath.Join(root, "key")
	opt := options{data: data, store: filepath.Join(root, "store"), instance: "test", recipient: key + ".pub", keep: 2}
	for p, s := range map[string]string{key: id.String(), opt.recipient: id.Recipient().String()} {
		if e = os.WriteFile(p, []byte(s+"\n"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	day := time.Now()
	if e = opt.create(ctx, day); e != nil {
		t.Fatal(e)
	}
	cipher := filepath.Join(opt.store, opt.instance, day.Format(time.DateOnly)+suffix)
	target := filepath.Join(root, "new")
	if e = restore(ctx, cipher, key, target); e != nil {
		t.Fatal(e)
	}
	if restore(ctx, cipher, key, target) == nil {
		t.Fatal("overwritten")
	}
	if e = os.Truncate(cipher, 128); e != nil {
		t.Fatal(e)
	}
	if restore(ctx, cipher, key, "") == nil || opt.create(ctx, day) == nil {
		t.Fatal("accepted damaged file")
	}
}

func TestManagedProvisionedAlias(t *testing.T) {
	if _, err := exec.LookPath("rclone"); err != nil {
		t.Skip("install rclone to exercise provisioned alias")
	}
	root := t.TempDir()
	a := Managed{Dir: filepath.Join(root, "private"), Recipient: "unused", Aliases: "fixture", Config: filepath.Join(root, "rclone.conf")}
	remote := filepath.Join(root, "remote")
	if err := os.Mkdir(remote, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.Config, []byte("[fixture]\ntype = alias\nremote = "+remote+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err := a.Probe(ctx, "fixture"); err != nil {
		t.Fatal(err)
	}
	name := "12345678-1234-1234-1234-123456789abc" + suffix
	path := filepath.Join(a.Dir, name)
	if err := os.WriteFile(path, []byte("opaque fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	sum, err := digest(path)
	if err != nil {
		t.Fatal(err)
	}
	if a.Copy(ctx, name, "unlisted", sum) == nil {
		t.Fatal("accepted unlisted alias")
	}
	if err = a.Copy(ctx, name, "fixture", sum); err != nil {
		t.Fatal(err)
	}
	if err = a.Remove(name, false); err != nil {
		t.Fatal(err)
	}
	if err = a.StageEncrypted(ctx, name, "fixture", sum); err != nil {
		t.Fatal(err)
	}
	if err = a.Remove(name, true); err != nil {
		t.Fatal(err)
	}
}

func TestRejectForeignDatabaseAtSameVersion(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, _, err := store.Open(ctx, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("insert into users(id,email,password_hash) values('u','local@example.org','fixture')"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, store.Filename)
	if err = validate(ctx, path); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("pragma application_id=12345"); err != nil {
		t.Fatal(err)
	}
	if validate(ctx, path) == nil {
		t.Fatal("accepted unrelated database with matching version")
	}
}
