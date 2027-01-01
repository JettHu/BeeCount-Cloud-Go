package server

import (
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestMuxInventory(t *testing.T) {
	s := open(t.TempDir(), strings.Repeat("x", 48))
	defer s.Close()
	inventory, e := os.ReadFile("../../go_routes.txt")
	if e != nil {
		t.Fatal(e)
	}
	wild := regexp.MustCompile(`\{\w+\}`)
	for _, line := range strings.Split(strings.TrimSpace(string(inventory)), "\n") {
		method, path, _ := strings.Cut(line, " ")
		r := httptest.NewRequest(method, wild.ReplaceAllString(path, "sample"), nil)
		_, got := s.mux.Handler(r)
		if got != line {
			t.Errorf("%s matched %s", line, got)
		}
	}
}
func TestMuxBoundaries(t *testing.T) {
	s := open(t.TempDir(), strings.Repeat("x", 48))
	defer s.Close()
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/api/v1/version", 200}, {"HEAD", "/api/v1/version", 405},
		{"GET", "/api/v1/sync/full", 401}, {"POST", "/api/v1/version", 401},
		{"GET", "/api/v1/unknown", 401}, {"GET", "/api/v1/version/", 404},
		{"GET", "/api/v1//version", 404}, {"GET", "/api/v1/a/../version", 404},
		{"GET", "/api/v1/profile/avatar/a%2Fb", 404}, {"GET", "/ws", 401},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != tc.status || w.Header().Get("Location") != "" {
			t.Errorf("%+v got %d", tc, w.Code)
		}
	}
}
