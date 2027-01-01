package server

import (
	"strings"
	"testing"
)

func TestAdminInit(t *testing.T) {
	dir := t.TempDir()
	init := func(email string) error {
		return InitAdmin(t.Context(), []string{dir, email}, strings.NewReader("temporary-only\n"))
	}
	if err := init("admin@example.org"); err != nil {
		t.Fatal(err)
	}
	if init("other@example.org") == nil || init("admin@example.org") == nil {
		t.Fatal("bootstrap repeated")
	}
	s := open(dir, strings.Repeat("z", 50))
	defer s.Close()
	a := call(t, s, "", "/auth/login", M{"email": "admin@example.org", "password": "temporary-only", "client_type": "web"}, 200)
	token := a["access_token"].(string)
	call(t, s, token, "/admin/users", nil, 200)
	if _, err := s.db.Exec("UPDATE users SET is_admin=0"); err != nil {
		t.Fatal(err)
	}
	call(t, s, token, "/admin/users", nil, 403)
	if init("admin@example.org") == nil {
		t.Fatal("existing user promoted")
	}
}
