package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIncidentReadReceipts(t *testing.T) {
	s := open(t.TempDir(), strings.Repeat("k", 48))
	defer s.Close()
	a := call(t, s, "", "/auth/register", M{"email": "notice@example.org", "password": "temporary", "client_type": "web", "device_id": "test"}, 200)
	token := a["access_token"].(string)
	u := s.verify(token)
	run := func(sql string, args ...any) {
		_, e := s.db.Exec(sql, args...)
		if e != nil {
			t.Fatal(e)
		}
	}
	run("INSERT INTO user_category_projection(user_id,sync_id,kind,name,level,parent_sync_id) VALUES(?,'c','expense','snack',2,'gone')", u.uid)
	for _, d := range []string{"push", "pull"} {
		run("INSERT INTO device_sync_failures VALUES(?,?,'server_error',?,?,?,3)", u.device, d, d, now(), now())
	}
	list := func() []M {
		r := httptest.NewRequest("GET", "/api/v1/notifications", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		var ns []M
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &ns) != nil {
			t.Fatal(w.Code)
		}
		return ns
	}
	ns := list()
	if len(ns) != 2 || ns[0]["unread"] != true || ns[1]["count"] != float64(1) {
		t.Fatal(ns)
	}
	call(t, s, token, "/notifications/read", M{"ids": []any{ns[0]["id"], ns[1]["id"]}}, 204)
	run("DELETE FROM device_sync_failures WHERE direction='pull'")
	ns = list()
	if ns[0]["unread"] != false || ns[1]["unread"] != false {
		t.Fatal(ns)
	}
	run("UPDATE device_sync_failures SET incident_id='new'")
	if list()[0]["unread"] != true {
		t.Fatal("new incident hidden")
	}
}
