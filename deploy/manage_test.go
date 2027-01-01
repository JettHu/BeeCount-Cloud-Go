package deploy

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLifecycle(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "binary")
	if e := os.WriteFile(bin, []byte("sample"), 0755); e != nil {
		t.Fatal(e)
	}
	busy, fail, active := false, false, false
	restarts := 0
	m := manager{root, bin, func(a ...string) (string, error) {
		switch a[0] {
		case "show":
			if a[2] == "LoadState" {
				return "not-found", nil
			}
			if a[4] == job && busy {
				return "activating", nil
			}
			if a[4] == api && active {
				return "active", nil
			}
			return "inactive", nil
		case "restart":
			restarts++
			if fail {
				fail = false
				return "", errors.New("failed startup")
			}
		}
		return "", nil
	}, func() (int, int, error) { return -1, -1, nil }}
	if e := os.MkdirAll(m.unit(""), 0755); e != nil {
		t.Fatal(e)
	}
	run := func(ok bool, args ...string) {
		t.Helper()
		if e := m.run(args...); (e == nil) != ok {
			t.Fatalf("%v: %v", args, e)
		}
	}
	current := func(v string) {
		t.Helper()
		p, e := m.resolve("current")
		if e != nil || filepath.Base(p) != v {
			t.Fatal(p, e)
		}
	}
	run(true, "install", "v1")
	jwt := filepath.Join(root, "etc/beecount-go/jwt")
	key, e := os.ReadFile(jwt)
	if e != nil || len(key) != 97 {
		t.Fatal(e)
	}
	run(false, "install", "v1")
	run(false, "upgrade", "../bad")
	run(false, "upgrade", "v1")
	run(true, "upgrade", "v2")
	current("v2")
	if restarts != 0 {
		t.Fatal("unexpected start")
	}
	active = true
	run(true, "rollback")
	current("v1")
	busy = true
	run(false, "upgrade", "v3")
	busy = false
	fail = true
	run(false, "upgrade", "v3")
	current("v1")
	if restarts != 3 {
		t.Fatal(restarts)
	}
	if b, e := os.ReadFile(jwt); e != nil || string(b) != string(key) {
		t.Fatal("key changed")
	}
	if e = os.WriteFile(m.unit(api), []byte("custom"), 0644); e != nil {
		t.Fatal(e)
	}
	run(false, "rollback")
}
func TestInstallConflict(t *testing.T) {
	m := manager{root: t.TempDir()}
	if e := os.MkdirAll(filepath.Join(m.root, dirs[0]), 0700); e != nil {
		t.Fatal(e)
	}
	if m.run("install", "first") == nil || unused(m.home()) != nil {
		t.Fatal("existing data must prevent install")
	}
}
