package server

import (
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestReserveToPosted(t *testing.T) {
	dir, key := t.TempDir(), strings.Repeat("k", 50)
	s := open(dir, key)
	defer func() { s.Close() }()
	a := call(t, s, "", "/auth/register", M{"email": "rent@example.org", "password": "temporary", "device_id": "phone"}, 200)
	uid, token := a["user"].(M)["id"].(string), a["access_token"].(string)
	call(t, s, token, "/write/ledgers", M{"ledger_id": "family", "ledger_name": "Family", "currency": "CNY"}, 200)
	call(t, s, token, "/write/ledgers/family/budgets", M{"type": "total", "amount": 1000}, 200)
	path := "/ledgers/family/recurring-rules"
	rule := M{"name": "房租", "transaction": M{"amount": 100}, "starts_at": "2030-01-10T00:00:00", "frequency": "monthly", "time_zone": "UTC", "allow_backfill": true}
	req := M{"action": "create", "data": rule, "client_id": id()}
	if call(t, s, token, path, req, 200)["status"] != "confirmation_required" {
		t.Fatal("preview")
	}
	req["confirm"] = true
	r := call(t, s, token, path, req, 200)
	if r["id"] != call(t, s, token, path, req, 200)["id"] {
		t.Fatal("duplicated schedule")
	}
	call(t, s, token, path, M{"record_id": r["id"], "action": "pause", "expected_revision": 3, "confirm": true}, 409)
	due := time.Date(2030, 1, 10, 0, 0, 0, 0, time.UTC)
	assertUsage := func(used, reserved float64) {
		s.tx(func(tx *store.Tx) {
			m := budgetUsage(tx, lookup(tx, "family", uid), url.Values{"include_recurring": {"true"}}, due)
			if m["recurring_reserve"] != reserved || m["items"].([]M)[0]["used"] != used {
				t.Fatal(m)
			}
		})
	}
	assertUsage(0, 100)
	var group sync.WaitGroup
	for range 3 {
		group.Go(func() { s.sweep(due) })
	}
	group.Wait()
	assertUsage(100, 0)
	check(s.Close())
	s = open(dir, key)
	s.sweep(due)
	assertUsage(100, 0)
	if call(t, s, token, path, nil, 200)["items"].([]any)[0].(M)["last_generated_local_date"] != "2030-01-10" {
		t.Fatal("missing posted date")
	}
}
func TestCalendar(t *testing.T) {
	rule := M{"time_zone": "Asia/Shanghai", "starts_at": "2028-01-31T09:00:00", "frequency": "monthly"}
	dates := parseCalendar(rule).Preview(0)
	if dates[1] != "2028-02-29T09:00:00+08:00" || dates[2] != "2028-03-31T09:00:00+08:00" {
		t.Fatal(dates)
	}
	rule = M{"time_zone": "America/New_York", "starts_at": "2027-03-13T02:30:00", "frequency": "daily"}
	if d := parseCalendar(rule).Preview(0); d[1] != "2027-03-15T02:30:00-04:00" {
		t.Fatal(d)
	}
}
