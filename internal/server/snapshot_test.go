package server

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSnapshot(t *testing.T) {
	s := open(t.TempDir(), strings.Repeat("z", 48))
	defer s.Close()
	auth := call(t, s, "", "/auth/register", M{"email": "ios@example.org", "password": "temporary", "device_id": "dev1"}, 200)
	token := auth["access_token"].(string)
	item := M{"syncId": "tx1", "amount": 12.5, "type": "expense", "happenedAt": "2025-01-01T00:00:00Z"}
	snap := M{"ledgerName": "家庭", "ledgerSyncId": "family", "monthStartDay": 5, "items": []M{item}}
	change := M{"entity_type": "ledger_snapshot", "entity_sync_id": "family", "ledger_id": "family", "action": "upsert", "updated_at": "2025-02-01T00:00:00Z"}
	push := func(status int) {
		change["payload"] = M{"content": encoded(snap), "metadata": M{}}
		call(t, s, token, "/sync/push", M{"device_id": "dev1", "changes": []M{change}}, status)
	}
	snap["count"] = 2
	push(422)
	if call(t, s, token, fullPath, nil, 200)["snapshot"] != nil {
		t.Fatal("partial import")
	}
	snap["count"] = 1
	push(200)
	push(200)
	read := func() M {
		raw := call(t, s, token, fullPath, nil, 200)["snapshot"].(M)["payload"].(M)["content"].(string)
		var m M
		check(json.Unmarshal([]byte(raw), &m))
		return m
	}
	if m := read(); m["count"] != float64(1) || m["monthStartDay"] != float64(5) || m["ledgerName"] != "家庭" {
		t.Fatal(m)
	}
	call(t, s, token, writePath, purchase("extra"), 200)
	change["updated_at"] = "2025-03-01T00:00:00Z"
	push(409)
	if m := read(); m["count"] != float64(2) {
		t.Fatal(m)
	}
	change["action"] = "delete"
	change["updated_at"] = now()
	push(200)
	push(200)
	var n int
	check(s.db.QueryRow("SELECT count(*) FROM sync_changes WHERE ledger_id IS NOT NULL").Scan(&n))
	if n != 1 {
		t.Fatal("expected one deletion event", n)
	}
	feed := call(t, s, token, "/sync/pull?since=0", nil, 200)["changes"].([]any)
	if len(feed) != 1 || feed[0].(M)["action"] != "delete" {
		t.Fatal(feed)
	}
	if call(t, s, token, fullPath, nil, 200)["snapshot"] != nil {
		t.Fatal("deleted snapshot visible")
	}
}

// A client can discard a cached snapshot without deleting the actual ledger.
func TestDiscardedSnapshotKeepsTransactions(t *testing.T) {
	s, token := fixture(t)
	call(t, s, token, writePath, purchase("keep"), 200)
	_, err := s.db.Exec(`INSERT INTO sync_changes(user_id,ledger_id,entity_type,entity_sync_id,action,payload_json,updated_at)
 SELECT user_id,id,'ledger_snapshot',external_id,'delete','{}',? FROM ledgers`, now())
	check(err)
	raw := call(t, s, token, fullPath, nil, 200)["snapshot"].(M)["payload"].(M)["content"].(string)
	var snap M
	check(json.Unmarshal([]byte(raw), &snap))
	if snap["count"] != float64(1) || snap["items"].([]any)[0].(M)["note"] != "keep" {
		t.Fatal("projection was not restored")
	}
}
