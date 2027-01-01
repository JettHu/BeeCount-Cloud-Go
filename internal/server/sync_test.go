package server

import (
	"crypto/rand"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestSyncReplay(t *testing.T) {
	dir := t.TempDir()
	secret := strings.Repeat("b", 50)
	s := open(dir, secret)
	defer func() { s.Close() }()
	a := call(t, s, "", "/auth/register", M{"email": "owner@example.org", "password": rand.Text(), "device_id": "dev"}, 200)["access_token"].(string)
	call(t, s, a, "/write/ledgers", M{"ledger_id": "family", "ledger_name": "Family", "currency": "CNY"}, 200)
	change := M{"operation_id": "train", "ledger_id": "family", "entity_type": "transaction", "entity_sync_id": "T", "action": "upsert", "payload": M{"type": "expense", "amount": 24.5, "happenedAt": "2025-03-01T08:10:00+08:00"}, "updated_at": "2025-03-01T01:00:00Z"}
	body := M{"device_id": "dev", "changes": []M{change}, "return_results": true}
	replay := func() {
		r := call(t, s, a, "/sync/push", body, 200)
		if r == nil {
			return
		}
		item := r["results"].([]any)[0].(M)
		if item["status"] != "accepted" || item["change_id"] != float64(2) {
			t.Errorf("bad replay: %v", r)
		}
	}
	var g sync.WaitGroup
	for range 12 {
		g.Go(replay)
	}
	g.Wait()
	check(s.Close())
	s = open(dir, secret)
	replay()
	var n int
	check(s.db.QueryRow("SELECT COUNT(*) FROM sync_changes WHERE entity_type='transaction'").Scan(&n))
	if n != 1 {
		t.Fatal("replayed operation duplicated", n)
	}
	call(t, s, a, "/sync/pull?since=0&device_id=dev", nil, 200)
	call(t, s, a, "/sync/pull?since=0&device_id=dev&limit=1", nil, 200)
	check(s.db.QueryRow("SELECT last_cursor FROM sync_cursors WHERE device_id='dev' AND ledger_external_id='family'").Scan(&n))
	if n != 2 {
		t.Fatal("cursor regressed", n)
	}
	change["action"] = "delete"
	change["operation_id"] = "remove"
	change["payload"] = M{}
	call(t, s, a, "/sync/push", body, 200)
	check(s.Close())
	s = open(dir, secret)
	change["action"] = "upsert"
	change["operation_id"] = "late"
	change["updated_at"] = "2025-03-02T00:00:00Z"
	if call(t, s, a, "/sync/push", body, 200)["conflict_count"] != float64(1) {
		t.Fatal("resurrection")
	}
}
func TestSyncSharing(t *testing.T) {
	s := open(t.TempDir(), strings.Repeat("s", 50))
	defer s.Close()
	register := func(name string) M {
		return call(t, s, "", "/auth/register", M{"email": name + "@example.org", "password": rand.Text(), "device_id": name}, 200)
	}
	a := register("owner")["access_token"].(string)
	editor := register("member")
	b := editor["access_token"].(string)
	uid := editor["user"].(M)["id"].(string)
	call(t, s, a, "/write/ledgers", M{"ledger_id": "family", "ledger_name": "Family", "currency": "CNY"}, 200)
	code := call(t, s, a, "/ledgers/family/invites", M{"role": "editor"}, 201)["code"].(string)
	call(t, s, b, "/invites/"+code+"/accept", M{}, 200)
	h := httptest.NewServer(s)
	defer h.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(h.URL, "http")+"/ws?token="+a, nil)
	check(err)
	defer ws.Close()
	ws.SetReadDeadline(time.Now().Add(4 * time.Second))
	check(ws.WriteMessage(websocket.TextMessage, []byte("ping")))
	var event M
	check(ws.ReadJSON(&event))
	c := M{"ledger_id": "family", "entity_type": "transaction", "entity_sync_id": "T", "action": "upsert", "payload": M{"type": "expense", "amount": 10, "happenedAt": "2025-03-01T08:10:00+08:00"}, "updated_at": "2025-03-01T01:00:00Z"}
	body := M{"device_id": "member", "changes": []M{c}}
	call(t, s, a, "/sync/push", body, 401)
	call(t, s, b, "/sync/push", body, 200)
	check(ws.ReadJSON(&event))
	if event["serverCursor"] != float64(2) || event["ledgerId"] != "family" {
		t.Fatal(event)
	}
	body["device_id"] = "owner"
	c["changed_fields"] = []string{"amount"}
	c["payload"] = M{"amount": 12}
	c["updated_at"] = "2025-03-01T02:00:00Z"
	call(t, s, a, "/sync/push", body, 200)
	var snapshot struct {
		Items []struct {
			CreatedByUserId string
			Amount          float64
		}
	}
	content := call(t, s, b, fullPath, nil, 200)["snapshot"].(M)["payload"].(M)["content"].(string)
	check(json.Unmarshal([]byte(content), &snapshot))
	if len(snapshot.Items) != 1 || snapshot.Items[0].CreatedByUserId != uid || snapshot.Items[0].Amount != 12 {
		t.Fatal("author changed or amount lost")
	}
	call(t, s, a, "/ledgers/family/members/"+uid, nil, 204)
	body["device_id"] = "member"
	call(t, s, b, "/sync/push", body, 403)
	if len(call(t, s, b, "/sync/pull?since=0", nil, 200)["changes"].([]any)) != 0 {
		t.Fatal("revoked user obtained changes")
	}
}
