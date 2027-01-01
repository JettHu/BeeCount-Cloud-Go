package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

// Exercise the normal HTTP handler with a cancellable request and a fixed-size ledger.
func BenchmarkLedger(b *testing.B) {
	s := open(b.TempDir(), strings.Repeat("k", 50))
	defer s.Close()
	request := func(token, path string, body M) string {
		method := "GET"
		if body != nil {
			method = "POST"
		}
		ctx, cancel := context.WithCancel(b.Context())
		defer cancel()
		req := httptest.NewRequestWithContext(ctx, method, "/api/v1"+path, strings.NewReader(encoded(body)))
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != 200 {
			b.Fatalf("%s: %d", path, w.Code)
		}
		return w.Body.String()
	}
	var login tokens
	check(json.Unmarshal([]byte(request("", "/auth/register", M{"email": "bench@example.org", "password": "testpass"})), &login))
	token := login.Access
	request(token, "/write/ledgers", M{"ledger_id": "family", "ledger_name": "Test", "currency": "CNY"})
	for range 100 {
		request(token, writePath, purchase("item"))
	}
	for _, path := range []string{fullPath, "/read/ledgers/family/stats", "/sync/pull?since=0"} {
		b.Run(path, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				request(token, path, nil)
			}
		})
	}
}
