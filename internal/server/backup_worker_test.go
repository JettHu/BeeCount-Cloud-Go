package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/ops"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

func TestScheduledBackup(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	check(InitAdmin(t.Context(), []string{data, "ops@example.org"}, strings.NewReader("fixture-only")))
	s := open(data, strings.Repeat("s", 48))
	defer s.Close()
	key, e := age.GenerateX25519Identity()
	check(e)
	a := ops.Managed{Data: data, Dir: filepath.Join(root, "store"), Recipient: filepath.Join(root, "recipient")}
	s.archives = a
	check(os.WriteFile(a.Recipient, []byte(key.Recipient().String()+"\n"), 0600))
	identity := filepath.Join(root, "identity")
	check(os.WriteFile(identity, []byte(key.String()+"\n"), 0600))
	var uid string
	check(s.db.QueryRow("SELECT id FROM users WHERE is_admin=1").Scan(&uid))
	pending := time.Now().Add(-time.Minute)
	var pid int
	s.tx(func(t *store.Tx) {
		c := records{t, uid}
		n := c.newID("remotes")
		c.save(n, destination{ID: n, Name: "disk", Backend: "local"})
		pid = c.newID("schedules")
		p := plan{ID: pid, Enabled: true, Days: 3, Name: "daily", Next: &pending, Cron: "0 1 * * *", Remotes: []int{n}}
		c.save(pid, p)
		c.enqueue(p)
		if !c.busy() {
			panic("missing busy flag")
		}
	})
	check(s.interruptBackups())
	for range 2 {
		s.processBackups(t.Context())
	}
	var j job
	s.tx(func(tx *store.Tx) {
		c := records{tx, uid}
		runs := allRecords[job](c, "runs")
		if len(runs) != 2 || runs[1].Status != "failed" || runs[0].Status != "succeeded" || c.busy() {
			t.Fatal(runs)
		}
		j = runs[0]
		p := loadRecord[plan](c, "schedules", pid)
		if p.Next == nil || !p.Next.After(time.Now()) || p.Next.Hour() != 1 {
			t.Fatal(p)
		}
	})
	file := filepath.Join(a.Dir, j.File)
	check(ops.Run(t.Context(), []string{"backup", "restore", "--identity", identity, "--cipher", file, "--target", filepath.Join(root, "restored")}))
	if a.StageEncrypted(t.Context(), j.File, "", "wrong") == nil {
		t.Fatal("unchecked digest")
	}
	if a.Remove("../identity", false) == nil {
		t.Fatal("unsafe path")
	}
}
