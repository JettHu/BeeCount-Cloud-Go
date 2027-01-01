package server

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

const fullPath = "/sync/full?ledger_id=family"
const writePath = "/write/ledgers/family/transactions"

func purchase(note string) M {
	return M{"amount": 12.34, "happened_at": "2026-01-02T03:04:05Z", "tx_type": "expense", "note": note}
}
func call(t *testing.T, s *server, token, path string, body M, status int) M {
	t.Helper()
	method := "GET"
	if body != nil {
		method = "POST"
	}
	if strings.Contains(path, "/members/") {
		method = "DELETE"
	}
	r := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(encoded(body)))
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != status {
		t.Errorf("%s got %d want %d", path, w.Code, status)
		return nil
	}
	var out M
	if status == 200 || status == 201 {
		check(json.Unmarshal(w.Body.Bytes(), &out))
	}
	return out
}
func TestFamily(t *testing.T) {
	dir := t.TempDir()
	secret := strings.Repeat("a", 50)
	s := open(dir, secret)
	defer func() { s.Close() }()
	creds := func(name string) M { return M{"email": name + "@example.org", "password": "Temporary-test-pass"} }
	register := func(name string) M { return call(t, s, "", "/auth/register", creds(name), 200) }
	a := register("owner")["access_token"].(string)
	editor := register("editor")
	b := editor["access_token"].(string)
	uid := editor["user"].(M)["id"].(string)
	v := register("reader")["access_token"].(string)
	call(t, s, "", "/auth/login", M{"email": "owner@example.org", "password": "wrong-password"}, 401)
	call(t, s, "bad", fullPath, nil, 401)
	call(t, s, a, "/write/ledgers", M{"ledger_id": "family", "ledger_name": "Family", "currency": "CNY"}, 200)
	if call(t, s, b, fullPath, nil, 200)["snapshot"] != nil {
		t.Fatal("unauthorized ledger content")
	}
	for role, token := range map[string]string{"editor": b, "viewer": v} {
		code := call(t, s, a, "/ledgers/family/invites", M{"role": role}, 201)["code"].(string)
		call(t, s, token, "/invites/"+code+"/accept", M{}, 200)
		call(t, s, token, "/invites/"+code+"/accept", M{}, 403)
	}
	call(t, s, v, writePath, purchase("denied"), 403)
	call(t, s, b, "/ledgers/family/invites", M{}, 403)
	call(t, s, b, writePath, M{"amount": -1}, 400)
	// Fail between the change and audit writes. Nothing may be left behind.
	_, e := s.db.Exec("CREATE TRIGGER reject_tx BEFORE INSERT ON read_tx_projection BEGIN SELECT RAISE(ABORT,'injected failure'); END")
	check(e)
	call(t, s, a, writePath, purchase("rollback"), 500)
	_, e = s.db.Exec("DROP TRIGGER reject_tx")
	check(e)
	h := httptest.NewServer(s)
	defer h.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(h.URL, "http")+"/ws?token="+b, nil)
	check(err)
	defer ws.Close()
	ws.SetReadDeadline(time.Now().Add(4 * time.Second))
	check(ws.WriteMessage(websocket.TextMessage, []byte("ping")))
	var event M
	check(ws.ReadJSON(&event))
	if event["type"] != "pong" {
		t.Fatal(event)
	}
	d := call(t, s, a, writePath, purchase("initial"), 200)
	check(ws.ReadJSON(&event))
	if event["ledgerId"] != "family" || event["serverCursor"] != d["new_change_id"] {
		t.Fatal(event)
	}
	ws.Close()
	var group sync.WaitGroup
	for i, user := range []string{a, b} {
		group.Go(func() {
			for j := range 50 {
				call(t, s, user, writePath, purchase(fmt.Sprintf("%d-%d", i, j)), 200)
			}
		})
	}
	group.Wait()
	verify := func(user string) {
		out := call(t, s, user, fullPath, nil, 200)
		var data struct {
			Items []struct{ CreatedByUserId, Note string }
		}
		check(json.Unmarshal([]byte(out["snapshot"].(M)["payload"].(M)["content"].(string)), &data))
		unique := map[string]bool{}
		authors := map[string]int{}
		for _, item := range data.Items {
			unique[item.Note] = true
			authors[item.CreatedByUserId]++
		}
		if len(unique) != 101 || len(data.Items) != 101 || authors[uid] != 50 || len(authors) != 2 {
			t.Fatalf("wrong items %d, authors %v", len(unique), authors)
		}
	}
	verify(v)
	for table, want := range map[string]int{"audit_logs": 102, "sync_changes": 102, "read_tx_projection": 101} {
		var n int
		check(s.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n))
		if n != want {
			t.Fatal(table, n)
		}
	}
	call(t, s, a, "/ledgers/family/members/"+uid, nil, 204)
	if call(t, s, b, fullPath, nil, 200)["snapshot"] != nil {
		t.Fatal("unauthorized ledger content")
	}
	call(t, s, b, writePath, purchase("denied"), 403)
	check(s.Close())
	s = open(dir, secret)
	verify(call(t, s, "", "/auth/login", creds("owner"), 200)["access_token"].(string))
	var result string
	check(s.db.QueryRow("PRAGMA integrity_check").Scan(&result))
	if result != "ok" {
		t.Fatal(result)
	}
}
