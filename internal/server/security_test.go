package server

import (
	"testing"
	"time"
)

func TestLimits(t *testing.T) {
	s, _ := fixture(t)
	s.registrationClosed = true
	call(t, s, "", "/auth/register", M{}, 403)
	b := M{"email": "missing@example.org", "password": "password"}
	for range 10 {
		call(t, s, "", "/auth/login", b, 401)
	}
	call(t, s, "", "/auth/login", b, 429)
	if !s.logins.allow("missing@example.org", time.Now().Add(time.Minute)) {
		t.Fatal("window did not reset")
	}
	for _, bad := range []string{"unused", "pbkdf2$600000$$", "$pbkdf2-sha256$29000$bad$bad"} {
		if matches("password", bad) {
			t.Fatal("accepted invalid hash")
		}
	}
}
