package server

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func transferRequest(s *server, token, id string) int {
	r := httptest.NewRequest("POST", "/api/v1/ledgers/family/transfer", strings.NewReader(encoded(M{"new_owner_user_id": id})))
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w.Code
}
func joinFamily(t *testing.T, s *server, owner, name string) string {
	token := call(t, s, "", "/auth/register", M{"email": name + "@example.org", "password": "temporary"}, 200)["access_token"].(string)
	code := call(t, s, owner, "/ledgers/family/invites", M{"role": "editor"}, 201)["code"].(string)
	call(t, s, token, "/invites/"+code+"/accept", M{}, 200)
	return token
}
func TestTransfer(t *testing.T) {
	s, a := fixture(t)
	b := joinFamily(t, s, a, "editor")
	old, next := s.verify(a).uid, s.verify(b).uid
	status := func(token, uid string, want int) {
		t.Helper()
		if got := transferRequest(s, token, uid); got != want {
			t.Fatalf("got %d want %d", got, want)
		}
	}
	status(a, old, 409)
	status(a, "absent", 404)
	status(b, old, 404)
	status(a, " ", 400)
	call(t, s, a, writePath, purchase("history"), 200)
	code := call(t, s, a, "/ledgers/family/invites", M{"role": "viewer"}, 201)["code"].(string)
	snapshot := M{"content": encoded(M{"accounts": []M{{"syncId": "private", "initialBalance": 987654, "bankName": "private-bank", "card_last_four": "private-card"}}})}
	_, err := s.db.Exec(`INSERT INTO sync_changes(user_id,ledger_id,entity_type,entity_sync_id,action,payload_json,updated_at)
 SELECT user_id,id,'ledger_snapshot',external_id,'upsert',?,? FROM ledgers`, encoded(snapshot), now())
	check(err)
	h := httptest.NewServer(s)
	defer h.Close()
	c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(h.URL, "http")+"/ws?token="+b, nil)
	check(err)
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(4 * time.Second))
	check(c.WriteMessage(1, []byte("ping")))
	_, _, err = c.ReadMessage()
	check(err)
	_, err = s.db.Exec("CREATE TRIGGER abort_transfer BEFORE UPDATE ON ledgers BEGIN SELECT RAISE(ABORT,'test'); END")
	check(err)
	status(a, next, 500)
	_, err = s.db.Exec("DROP TRIGGER abort_transfer")
	check(err)
	if s.ledgers(s.verify(a))[0]["role"] != "owner" || s.ledgers(s.verify(b))[0]["role"] != "editor" {
		t.Fatal("partial transfer")
	}
	status(a, next, 200)
	for _, want := range []struct{ id, role string }{{next, "owner"}, {old, "editor"}} {
		var got M
		check(c.ReadJSON(&got))
		if got["type"] != "member_change" || got["changeType"] != "role_changed" || got["ledgerId"] != "family" || got["userId"] != want.id || got["newRole"] != want.role {
			t.Fatal(got)
		}
	}
	call(t, s, a, "/ledgers/family/invites", M{}, 403)
	call(t, s, a, "/invites/"+code+"/preview", M{}, 403)
	call(t, s, b, "/ledgers/family/invites", M{}, 201)
	for _, path := range []string{fullPath, "/sync/pull?since=0"} {
		body := encoded(call(t, s, b, path, nil, 200))
		if strings.Contains(body, "987654") || strings.Contains(body, "private-bank") || strings.Contains(body, "private-card") {
			t.Fatal("previous owner account details leaked")
		}
	}
	var author, owner string
	check(s.db.QueryRow("SELECT created_by_user_id,user_id FROM read_tx_projection").Scan(&author, &owner))
	if author != old || owner != next {
		t.Fatal("wrong attribution")
	}
}
func TestConcurrentTransfer(t *testing.T) {
	s, a := fixture(t)
	targets := []string{s.verify(joinFamily(t, s, a, "one")).uid, s.verify(joinFamily(t, s, a, "two")).uid}
	done := make(chan int, 2)
	for _, id := range targets {
		go func() { done <- transferRequest(s, a, id) }()
	}
	x, y := <-done, <-done
	if !(x == 200 && y == 404 || x == 404 && y == 200) {
		t.Fatal(x, y)
	}
	var owners int
	check(s.db.QueryRow("SELECT count(*) FROM ledger_members WHERE role='owner'").Scan(&owners))
	if owners != 1 {
		t.Fatal(owners)
	}
}
