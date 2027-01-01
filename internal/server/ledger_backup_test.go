package server

import (
	"encoding/json"
	"testing"
)

func TestLedgerBackupRollback(t *testing.T) {
	s, token := fixture(t)
	web := call(t, s, "", "/auth/login", M{"email": "local@example.org", "password": "test-only", "client_type": "web", "device_id": "web"}, 200)["access_token"].(string)
	link := func(note string) string {
		k := call(t, s, token, writePath, purchase(note), 200)["entity_id"].(string)
		cmd := command{s, s.verify(token), "link_transaction_source", M{"ledger_id": "family", "sync_id": k, "source": M{"source_system": "bank", "source_id": note}}}
		cmd.sources()
		return k
	}
	kept := link("before")
	const prefix = "/admin/backups/"
	saved := call(t, s, web, prefix+"create", M{"ledger_id": "family"}, 200)
	link("after")
	bad := call(t, s, token, prefix+"upload-snapshot", M{"ledger_id": "family", "payload": M{"items": []any{}, "ledgerSyncId": "other"}}, 200)
	read := func(n int) {
		var snap M
		check(json.Unmarshal([]byte(call(t, s, token, fullPath, nil, 200)["snapshot"].(M)["payload"].(M)["content"].(string)), &snap))
		if snap["count"] != float64(n) {
			t.Fatal(snap)
		}
		if n == 1 && snap["items"].([]any)[0].(M)["note"] != "before" {
			t.Fatal("wrong transaction")
		}
	}
	call(t, s, web, prefix+"restore", M{"snapshot_id": bad["snapshot_id"]}, 422)
	read(2)
	call(t, s, web, prefix+"restore", M{"snapshot_id": saved["snapshot_id"]}, 200)
	read(1)
	var remaining int
	check(s.db.QueryRow("SELECT count(*) FROM mcp_sources WHERE sync_id=? AND external_id='before'", kept).Scan(&remaining))
	if remaining != 1 {
		t.Fatal("restore lost a surviving source")
	}
	check(s.db.QueryRow("SELECT count(*) FROM mcp_sources").Scan(&remaining))
	if remaining != 1 {
		t.Fatal("orphaned source after restore")
	}
	old := M{"ledger_id": "family", "entity_type": "transaction", "entity_sync_id": "offline", "updated_at": "2025-05-01T00:00:00Z", "action": "upsert", "payload": M{"amount": 8, "type": "expense", "happenedAt": "2025-05-01T00:00:00Z"}}
	result := call(t, s, web, "/sync/push", M{"device_id": "web", "changes": []M{old}, "return_results": true}, 200)
	if result["results"].([]any)[0].(M)["status"] != "rejected" {
		t.Fatal("stale write after restore", result)
	}
	read(1)
	_, e := s.db.Exec("UPDATE ledger_backups SET data=? WHERE snapshot_id=?", []byte("{}"), saved["snapshot_id"])
	check(e)
	call(t, s, web, prefix+"restore", M{"snapshot_id": saved["snapshot_id"]}, 409)
	read(1)
}
