package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProfilePatch(t *testing.T) {
	s := open(t.TempDir(), strings.Repeat("x", 50))
	defer s.Close()
	a := call(t, s, "", "/auth/register", M{"email": "ios@example.org", "password": "testpass"}, 200)
	access := a["access_token"].(string)
	patch := func(m M, status int) {
		r := httptest.NewRequest("PATCH", "/api/v1/profile/me", strings.NewReader(encoded(m)))
		r.Header.Set("Authorization", "Bearer "+access)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != status || !json.Valid(w.Body.Bytes()) {
			t.Fatal(w.Code)
		}
	}
	patch(M{"display_name": "A", "primary_currency": "usd", "income_is_red": false}, 200)
	patch(M{"display_name": "B", "primary_currency": "!"}, 422)
	p := call(t, s, access, "/profile/me", nil, 200)
	if p["display_name"] != "A" || p["primary_currency"] != "USD" || p["income_is_red"] != false {
		t.Fatal(p)
	}
	for _, want := range []bool{true, false} {
		if call(t, s, access, "/profile/annual-reminder", M{"year": 2026, "action": "claim"}, 200)["granted"] != want {
			t.Fatal("claim replay")
		}
	}
}
