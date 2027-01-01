package server

import (
	"net/http"
	"strings"
)

// Keep method and path ownership here, grouped by domain. Prefer ServeMux
// patterns and PathValue to new string dispatch. Consider Chi only if nested
// route groups or scoped middleware justify another dependency. Preserve auth,
// WebSocket upgrades and error semantics, and update go_routes.txt with tests.
func (s *server) registerRoutes() {
	s.registerHealth()
	s.registerAuth()
	s.api("GET ai/docs-index/status", (*request).docsStatus)
	s.api("GET admin/rag/status", (*request).docsStatus)
	s.api("POST admin/rag/refresh", (*request).docsStatus)
	s.api("POST ai/ask", (*request).modelRequest)
	s.api("POST ai/parse-tx-image", (*request).modelRequest)
	s.api("POST ai/parse-tx-text", (*request).modelRequest)
	s.api("POST ai/test-provider", (*request).modelRequest)
	s.api("POST ai/discover-models", (*request).modelRequest)
	s.registerAdmin()
	s.registerLedgerBackups()
	s.registerManaged()
	s.registerDiagnostics()
	s.api("GET admin/data-cleanup/scan", (*request).cleanup)
	s.api("POST admin/data-cleanup/clean", (*request).cleanup)
	s.registerAccess()
	s.registerMCP()
	s.registerSync()
	s.registerMembers()
	s.registerFiles()
	s.registerImports()
	s.registerLedgerData()
	s.registerWorkspace()
	s.api("GET read/ledgers/{ledger_external_id}/annual-story", (*request).annualStory)
	s.api("GET notifications", (*request).notifications)
	s.api("POST notifications/read", (*request).notifications)
	// Preserve authentication before revealing unknown API paths.
	s.bind("/", false, func(q *request) (any, error) {
		if strings.HasPrefix(q.r.URL.Path, "/api/v1/attachments/") && q.r.Method != "GET" && q.r.Method != "POST" {
			return nil, problem(405)
		}
		return nil, problem(404)
	})
}
func (s *server) api(pattern string, fn endpoint) {
	method, p, _ := strings.Cut(pattern, " ")
	s.bind(method+" /api/v1/"+p, false, fn)
}
func (s *server) registerAuth() {
	s.bind("GET /api/v1/version", true, func(q *request) (any, error) {
		return M{"name": "BeeCount Cloud", "version": "1.13.0-local", "min_app_version": "4.0.0", "recommended_app_version": "4.3.0", "capabilities": []string{"transaction_move_v1", "recurring_rules_v1"}}, nil
	})
	s.bind("POST /api/v1/auth/register", true, func(q *request) (any, error) { return q.auth(q.b, true) })
	s.bind("POST /api/v1/auth/login", true, func(q *request) (any, error) { return q.auth(q.b, false) })
	s.bind("POST /api/v1/auth/refresh", true, func(q *request) (any, error) { return q.rotate(q.b.Refresh, nil) })
	s.api("POST auth/logout", func(q *request) (any, error) { return q.rotate(q.b.Refresh, &q.u) })
	s.bind("POST /api/v1/auth/2fa/verify", true, func(q *request) (any, error) { return q.verifyFactor() })
	for _, op := range []string{"status", "setup", "confirm", "disable", "recovery-codes/regenerate"} {
		method := "POST"
		if op == "status" {
			method = "GET"
		}
		s.api(method+" auth/2fa/"+op, func(q *request) (any, error) { return q.factor(op) })
	}
	s.api("GET devices", func(q *request) (any, error) { return q.devices(q.u), nil })
	s.api("POST devices/{device_id}/revoke", func(q *request) (any, error) { return q.revoke(q.u, q.param("device_id")), nil })
	s.api("GET profile/me", func(q *request) (any, error) { return q.profile(q.u, nil), nil })
	s.api("PATCH profile/me", func(q *request) (any, error) { return q.profile(q.u, q.b.Raw), nil })
	s.api("POST profile/annual-reminder", func(q *request) (any, error) { return q.reminder(q.u, q.b.Raw), nil })
}
func (s *server) registerSync() {
	s.bind("GET /ws", true, func(q *request) (any, error) {
		u, e := q.authenticate(q.r.URL.Query().Get("token"))
		if e != nil {
			return nil, e
		}
		q.socket(q.w, q.r, u)
		return nil, nil
	})
	s.api("GET sync/ledgers", func(q *request) (any, error) { return q.ledgers(q.u), nil })
	s.api("POST sync/push", func(q *request) (any, error) { return q.push(q.b, q.u) })
	s.api("GET sync/pull", func(q *request) (any, error) { return q.pull(q.r, q.u) })
	s.api("GET sync/full", func(q *request) (any, error) { return nil, q.full(q.r.URL.Query().Get("ledger_id")) })
}
func (s *server) registerMembers() {
	s.api("POST ledgers/{ledger_external_id}/transfer", func(q *request) (any, error) { return q.transfer(q.u, q.param("ledger_external_id"), q.b.NewOwner) })
	s.api("GET ledgers/{ledger_external_id}/members", func(q *request) (any, error) { return q.members(q.u, q.param("ledger_external_id")), nil })
	for _, pattern := range []string{
		"GET ledgers/{ledger_external_id}/invites", "POST ledgers/{ledger_external_id}/invites", "DELETE ledgers/{ledger_external_id}/invites/{code}",
		"PATCH ledgers/{ledger_external_id}/members/{user_id}", "DELETE ledgers/{ledger_external_id}/members/{user_id}",
		"GET ledgers/{ledger_external_id}/shared-resources", "GET ledgers/{ledger_external_id}/member-stats",
		"POST invites/{code}/preview", "POST invites/{code}/accept",
	} {
		s.api(pattern, func(q *request) (any, error) { return q.workspace(q.r, q.parts(), q.b, q.u), nil })
	}
}
func (s *server) registerFiles() {
	for _, pattern := range []string{"POST attachments/upload", "POST attachments/category-icons/upload", "POST profile/avatar"} {
		s.api(pattern, func(q *request) (any, error) { return q.upload(q.w, q.r, q.u), nil })
	}
	s.api("GET profile/avatar/{user_id}", func(q *request) (any, error) { q.avatar(q.w, q.u, q.param("user_id")); return nil, nil })
	s.api("GET attachments/{file_id}/thumbnail", (*request).thumbnail)
	s.api("GET attachments/{file_id}", func(q *request) (any, error) { q.download(q.w, q.u, q.param("file_id")); return nil, nil })
	s.api("POST attachments/batch-exists", func(q *request) (any, error) { return q.exists(q.u, q.b), nil })
}
func (s *server) registerLedgerData() {
	s.api("POST write/ledgers/{ledger_id}/transactions/batch", func(q *request) (any, error) { return q.batch(false) })
	s.api("POST write/ledgers/{ledger_id}/transactions/batch/delete", func(q *request) (any, error) { return q.batch(true) })
	s.api("GET read/workspace/analytics", func(q *request) (any, error) { return q.report(false) })
	s.api("GET read/workspace/net-worth-history", func(q *request) (any, error) { return q.report(true) })
	for _, method := range []string{"GET", "POST"} {
		s.api(method+" ledgers/{ledger_id}/recurring-rules", func(q *request) (any, error) {
			return q.rules(q.u, q.param("ledger_id"), q.b.Raw, q.r.Method == http.MethodPost), nil
		})
	}
	s.api("GET read/exchange-rates", exchangeRates)
	s.api("PUT write/exchange-rate-overrides", (*request).writeRate)
	s.api("DELETE write/exchange-rate-overrides", (*request).writeRate)
	s.api("GET read/exchange-rate-overrides", func(q *request) (any, error) { return q.rates(q.u), nil })
	for _, suffix := range []string{"", "/{ledger_external_id}", "/{ledger_external_id}/stats", "/{ledger_external_id}/transactions", "/{ledger_external_id}/accounts", "/{ledger_external_id}/categories", "/{ledger_external_id}/tags"} {
		s.api("GET read/ledgers"+suffix, func(q *request) (any, error) { return q.read(q.u, q.parts(), q.r.URL.Query()), nil })
	}
	for _, pattern := range []string{"GET read/ledgers/{ledger_external_id}/budgets", "GET read/ledgers/{ledger_external_id}/budgets/usage", "POST write/ledgers/{ledger_id}/budgets", "PATCH write/ledgers/{ledger_id}/budgets/{budget_id}", "DELETE write/ledgers/{ledger_id}/budgets/{budget_id}"} {
		s.api(pattern, func(q *request) (any, error) { return q.budgets(q.u, q.r, q.parts(), q.b), nil })
	}
	for _, suffix := range []string{"", "/prepare"} {
		s.api("POST write/ledgers/{ledger_id}/transactions/batch/move"+suffix, func(q *request) (any, error) {
			return q.move(q.u, q.param("ledger_id"), q.b.Raw, q.r.Header, suffix != ""), nil
		})
	}
	edit := func(q *request) (any, error) { return q.edit(q.r, q.parts(), q.b, q.u) }
	s.api("POST write/ledgers", edit)
	s.api("DELETE write/ledgers/{ledger_id}", (*request).deleteLedger)
	s.api("PATCH write/ledgers/{ledger_id}/meta", edit)
	for resource, key := range map[string]string{"accounts": "account_id", "tags": "tag_id", "categories": "category_id", "transactions": "tx_id"} {
		base := "write/ledgers/{ledger_id}/" + resource
		s.api("POST "+base, edit)
		s.api("PATCH "+base+"/{"+key+"}", edit)
		s.api("DELETE "+base+"/{"+key+"}", edit)
	}
}
