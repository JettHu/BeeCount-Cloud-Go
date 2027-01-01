package server

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRotateOnce(t *testing.T) {
	s := open(t.TempDir(), strings.Repeat("x", 48))
	defer s.Close()
	a := call(t, s, "", "/auth/register", M{"email": "ios@example.org", "password": "testpass", "device_id": "dev_1", "platform": "ios"}, 200)
	token := a["refresh_token"].(string)
	done := make(chan int, 2)
	for range 2 {
		go func() {
			r := httptest.NewRequest("POST", "/api/v1/auth/refresh", strings.NewReader(encoded(M{"refresh_token": token})))
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			done <- w.Code
		}()
	}
	first, second := <-done, <-done
	if !(first == 200 && second == 401 || first == 401 && second == 200) {
		t.Fatal(first, second)
	}
	access := a["access_token"].(string)
	call(t, s, access, "/devices/dev_1/revoke", M{}, 200)
	call(t, s, access, "/profile/me", nil, 401)
}

func TestLogoutSessionIsolation(t *testing.T) {
	s := open(t.TempDir(), strings.Repeat("x", 48))
	defer s.Close()
	creds := M{"email": "a@example.org", "password": "testpass", "device_id": "same"}
	first := call(t, s, "", "/auth/register", creds, 200)
	second := call(t, s, "", "/auth/login", creds, 200)
	next := call(t, s, "", "/auth/refresh", M{"refresh_token": first["refresh_token"]}, 200)
	logout := M{"refresh_token": next["refresh_token"]}
	call(t, s, second["access_token"].(string), "/auth/logout", logout, 403)
	call(t, s, next["access_token"].(string), "/auth/logout", logout, 200)
	for _, x := range []M{first, next} {
		call(t, s, x["access_token"].(string), "/profile/me", nil, 401)
	}
	call(t, s, "", "/auth/refresh", logout, 401)
	call(t, s, second["access_token"].(string), "/profile/me", nil, 200)
}

func (s *server) verify(raw string) session { u, e := s.authenticate(raw); check(e); return u }
