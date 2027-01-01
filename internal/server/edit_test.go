package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMobileRetry(t *testing.T) {
	dir, secret := t.TempDir(), strings.Repeat("r", 50)
	s := open(dir, secret)
	defer func() { s.Close() }()
	a := call(t, s, "", "/auth/register", M{"email": "retry@example.org", "password": "temporary"}, 200)["access_token"].(string)
	call(t, s, a, "/write/ledgers", M{"ledger_id": "family", "ledger_name": "Home", "currency": "CNY"}, 200)
	key := id()
	post := func(note string, status int) M {
		req := httptest.NewRequest("POST", "/api/v1"+writePath, strings.NewReader(encoded(purchase(note))))
		req.Header.Set("Authorization", "Bearer "+a)
		req.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatal(w.Code)
		}
		var result M
		check(json.Unmarshal(w.Body.Bytes(), &result))
		return result
	}
	created := post("one", 200)
	check(s.Close())
	s = open(dir, secret)
	retry := post("one", 200)
	if retry["idempotency_replayed"] != true || retry["entity_id"] != created["entity_id"] {
		t.Fatal(retry)
	}
	post("two", 409)
	if call(t, s, a, "/read/ledgers/family/stats", nil, 200)["transaction_count"] != float64(1) {
		t.Fatal("duplicate")
	}
}
