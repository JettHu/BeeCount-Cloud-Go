package server

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealthStreak(t *testing.T) {
	s := open(t.TempDir(), strings.Repeat("k", 48))
	defer s.Close()
	a := call(t, s, "", "/auth/register", M{"email": "health@example.org", "password": "temporary", "client_type": "web", "device_id": "demo"}, 200)
	token := a["access_token"].(string)
	device := a["device_id"].(string)
	failures := func() []any {
		return call(t, s, token, "/devices/"+device+"/sync-health", nil, 200)["failures"].([]any)
	}
	d := M{"entity_type": "transaction", "action": "upsert", "entity_sync_id": "t", "updated_at": now()}
	send := func(code int) { call(t, s, token, "/sync/push", M{"device_id": device, "changes": []M{d}}, code) }
	send(200)
	send(200)
	f := failures()
	if len(f) != 1 || f[0].(M)["count"] != float64(2) || f[0].(M)["reason"] != "changes_rejected" {
		t.Fatal(f)
	}
	call(t, s, token, "/sync/pull?device_id="+device, nil, 200)
	if len(failures()) != 1 {
		t.Fatal("pull cleared push failure")
	}
	d["ledger_id"] = "book"
	d["entity_sync_id"] = "book"
	d["entity_type"] = "ledger"
	_, e := s.db.Exec("CREATE TRIGGER fail_ledger BEFORE INSERT ON ledgers BEGIN SELECT RAISE(ABORT,'test'); END")
	if e != nil {
		t.Fatal(e)
	}
	send(500)
	if f = failures(); len(f) != 1 || f[0].(M)["reason"] != "server_error" {
		t.Fatal(f)
	}
	if _, e = s.db.Exec("DROP TRIGGER fail_ledger"); e != nil {
		t.Fatal(e)
	}
	send(200)
	if len(failures()) != 0 {
		t.Fatal("push did not recover")
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(w.Body.String(), "beecount_sync_push_requests_total 4\n") || strings.Contains(w.Body.String(), device) {
		t.Fatal(w.Body.String())
	}
}
