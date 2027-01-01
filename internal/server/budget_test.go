package server

import (
	"encoding/json"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestMobileBudget(t *testing.T) {
	s := open(t.TempDir(), strings.Repeat("b", 50))
	defer s.Close()
	a := call(t, s, "", "/auth/register", M{"email": "budget@example.org", "password": "temporary", "device_id": "phone"}, 200)
	token := a["access_token"].(string)
	call(t, s, token, "/write/ledgers", M{"ledger_id": "family", "ledger_name": "Family", "currency": "CNY"}, 200)
	d := M{"entity_type": "budget", "entity_sync_id": "b1", "ledger_id": "family", "action": "upsert", "updated_at": "2025-01-01T00:00:00Z", "payload": M{"type": "total", "amount": 3000}}
	for _, count := range []int{1, 0} {
		r := call(t, s, token, "/sync/push", M{"device_id": "phone", "changes": []M{d}}, 200)
		if r["accepted"] != float64(1) {
			t.Fatal(r)
		}
		var snap M
		check(json.Unmarshal([]byte(call(t, s, token, fullPath, nil, 200)["snapshot"].(M)["payload"].(M)["content"].(string)), &snap))
		if len(snap["budgets"].([]any)) != count {
			t.Fatal(snap)
		}
		d["updated_at"] = "2025-02-01T00:00:00Z"
		d["action"] = "delete"
		d["payload"] = M{}
	}
	s.tx(func(tx *store.Tx) {
		start, end := usagePeriod(tx, lookup(tx, "family", a["user"].(M)["id"].(string)), url.Values{"time_zone": {"America/New_York"}}, time.Date(2027, 3, 10, 0, 0, 0, 0, time.UTC))
		if end.Sub(start) != 31*24*time.Hour-time.Hour {
			t.Fatal(start, end)
		}
	})
}
