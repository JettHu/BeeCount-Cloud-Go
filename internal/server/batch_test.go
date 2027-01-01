package server

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBatchRollbackAndReplay(t *testing.T) {
	s := open(t.TempDir(), strings.Repeat("k", 48))
	defer s.Close()
	a := call(t, s, "", "/auth/register", M{"email": "batch@example.org", "password": "temporary"}, 200)
	token := a["access_token"].(string)
	call(t, s, token, "/write/ledgers", M{"ledger_id": "family", "ledger_name": "Test", "currency": "CNY"}, 200)
	submit := func(items []M, code int) string {
		r := httptest.NewRequest("POST", "/api/v1"+writePath+"/batch", strings.NewReader(encoded(M{"transactions": items})))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Idempotency-Key", "example")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	count := func(want int) {
		var n int
		if e := s.db.QueryRow("SELECT count(*) FROM read_tx_projection").Scan(&n); e != nil || n != want {
			t.Fatal(n, e)
		}
	}
	submit([]M{purchase("one"), {}}, 422)
	count(0)
	rows := []M{purchase("one"), purchase("two")}
	if submit(rows, 200) != submit(rows, 200) {
		t.Fatal("idempotent response changed")
	}
	submit(rows[:1], 409)
	count(2)
}
