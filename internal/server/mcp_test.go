package server

import (
	"strings"
	"testing"
	"time"
)

func TestMCPWallTime(t *testing.T) {
	loc := mcpZone("America/New_York")
	for _, stamp := range []string{"2026-03-08T02:30:00", "2026-11-01T01:30:00"} {
		t.Run(stamp, func(t *testing.T) {
			defer func() {
				if recover() != problem(422) {
					t.Fatal("expected ambiguous or nonexistent time refusal")
				}
			}()
			boundary(stamp, loc, false)
		})
	}
	for _, sample := range []struct {
		input, want string
		end         bool
	}{
		{"2026-11-01T01:30:00-04:00", "2026-11-01T05:30:00Z", false},
		{"2026-03-08", "2026-03-09T04:00:00Z", true},
		{"2026-11-01", "2026-11-02T05:00:00Z", true},
		{"2026-01-01T08:30:00.123", "2026-01-01T13:30:00.123Z", false},
	} {
		if got := boundary(sample.input, loc, sample.end); got != sample.want {
			t.Fatal(got)
		}
	}
}

func TestMCPRetryAndRollback(t *testing.T) {
	s, token := fixture(t)
	u := s.verify(token)
	u.device = "pat:test"
	b := createArgs{Amount: 8, Operation: "old-client", Tags: []string{"food", "food"}}
	result, e := createTool(s, u, b)
	if e != nil {
		t.Fatal(e)
	}
	b.Key, b.Operation = b.Operation, ""
	replay, e := createTool(s, u, b)
	if e != nil || result.(M)["sync_id"] != replay.(M)["sync_id"] {
		t.Fatal("alias did not replay")
	}
	b.Amount = 9
	if _, e = createTool(s, u, b); e != problem(409) {
		t.Fatal(e)
	}
	// Use a fresh dictionary so the default MCP tag must be created and rolled back.
	s, token = fixture(t)
	u = s.verify(token)
	u.device = "pat:test"
	_, e = s.db.Exec("CREATE TRIGGER reject_mcp BEFORE INSERT ON read_tx_projection BEGIN SELECT RAISE(ABORT,'test'); END")
	if e != nil {
		t.Fatal(e)
	}
	b.Key = "fresh"
	b.Tags = []string{"rollback"}
	if _, e = createTool(s, u, b); e == nil {
		t.Fatal("unexpected success")
	}
	var count int
	if e = s.reads.QueryRow("SELECT count(*) FROM user_tag_projection WHERE name IN ('rollback','MCP')").Scan(&count); e != nil || count != 0 {
		t.Fatal(count, e)
	}
	if _, e = time.Parse(time.RFC3339Nano, result.(M)["happened_at"].(string)); e != nil {
		t.Fatal(e)
	}
}

func TestOperationResumeAfterRestart(t *testing.T) {
	dir, key := t.TempDir(), strings.Repeat("s", 50)
	s := open(dir, key)
	token := call(t, s, "", "/auth/register", M{"email": "batch@example.org", "password": "testing-password"}, 200)["access_token"].(string)
	u := s.verify(token)
	call(t, s, token, "/write/ledgers", M{"ledger_id": "book", "ledger_name": "Book", "currency": "CNY"}, 200)
	_, e := s.db.Exec("CREATE TRIGGER fail_second BEFORE INSERT ON read_tx_projection WHEN new.amount=52 BEGIN SELECT RAISE(ABORT,'test'); END")
	check(e)
	var items []M
	for i := 1; i <= 53; i++ {
		items = append(items, M{"amount": i})
	}
	cmd := command{s, u, "create_transactions", M{"ledger_id": "book", "transactions": items, "idempotency_key": "resume"}}
	r := cmd.operations().(M)
	if r["status"] != "partial" || r["created_count"] != 50 {
		t.Fatal(r["status"])
	}
	check(s.Close())
	s = open(dir, key)
	defer s.Close()
	_, e = s.db.Exec("DROP TRIGGER fail_second")
	check(e)
	cmd.server = s
	done := make(chan string, 8)
	for range cap(done) {
		go func() { done <- textValue(cmd.resume(textValue(r["operation_id"]))["status"]) }()
	}
	for range cap(done) {
		if <-done != "completed" {
			t.Fatal("concurrent retry did not complete")
		}
	}
	cmd.operations()
	var n int
	var sum float64
	check(s.db.QueryRow("SELECT count(*),sum(amount) FROM read_tx_projection").Scan(&n, &sum))
	var plan string
	check(s.db.QueryRow("SELECT plan FROM mcp_operations WHERE id=?", r["operation_id"]).Scan(&plan))
	if plan != "null" {
		t.Fatal("completed batch kept its input")
	}
	if n != 53 || sum != 1431 {
		t.Fatal(n, sum)
	}
}

func TestImportIdentityAndConflicts(t *testing.T) {
	s, token := fixture(t)
	u := s.verify(token)
	u.device = "pat:import"
	row := func(amount int, src string) M {
		return M{"transaction": M{"amount": amount, "happened_at": "2026-02-01T01:00:00Z"}, "sources": []M{{"source_system": "test", "source_id": src}}}
	}
	preview := command{s, u, "preview_import", M{"ledger_id": "family", "candidates": []M{row(7, "one"), row(9, "two")}}}
	first := preview.imports().(*workflowRecord)
	if first.Status != "ready" {
		t.Fatal(first.Status)
	}
	args := M{"plan_id": first.ID, "expected_revision": float64(first.Revision), "confirm": true}
	apply := command{s, u, "execute_import_plan", args}
	count := func(want int) {
		t.Helper()
		var got int
		check(s.reads.QueryRow("SELECT count(*) FROM read_tx_projection").Scan(&got))
		if got != want {
			t.Fatalf("got %d want %d", got, want)
		}
	}
	count(0)
	denied := func(do func()) {
		t.Helper()
		if attemptStep(do) == nil {
			t.Fatal("expected refusal")
		}
	}
	outsider := command{s, session{uid: "different"}, "get_workflow_record", M{"record_id": first.ID}}
	denied(func() { outsider.records() })
	checkExec := func(sql string) { _, e := s.db.Exec(sql); check(e) }
	checkExec("CREATE TRIGGER break_import BEFORE INSERT ON read_tx_projection WHEN new.amount=9 BEGIN SELECT RAISE(ABORT,'simulated failure'); END")
	denied(func() { apply.imports() })
	count(0)
	checkExec("DROP TRIGGER break_import")
	saved := apply.imports().(M)
	if apply.imports().(M)["operation_id"] != saved["operation_id"] {
		t.Fatal("replayed a second operation")
	}
	count(2)
	dup := preview.imports().(*workflowRecord)
	if dup.Data["items"].([]any)[0].(M)["status"] != "existing" {
		t.Fatal("source was not recognized")
	}
	preview.args["candidates"] = []M{row(7, "new")}
	if preview.imports().(*workflowRecord).Status != "needs_review" {
		t.Fatal("identical amount and time need review")
	}
	ids := saved["sync_ids"].([]string)
	edit := command{s, u, "update_transaction", M{"ledger_id": "family", "sync_id": ids[1], "note": "edited"}}
	edit.operations()
	undo := command{s, u, "undo_import_plan", args}
	denied(func() { undo.imports() })
	count(2)
}

func TestClassificationRejectsStalePreview(t *testing.T) {
	s, token := fixture(t)
	u := s.verify(token)
	u.device = "pat:classification"
	cat := command{s, u, "create_category", M{"ledger_id": "family", "kind": "expense", "name": "Snack"}}
	cid := cat.manage().(M)["sync_id"]
	tx, e := createTool(s, u, createArgs{Amount: 3, Note: "apple"})
	check(e)
	save := command{s, u, "save_classification_rule", M{"ledger_id": "family", "confirm": true, "data": M{"name": "test", "note_contains": "apple", "confirmed": true, "category_id": cid}}}
	rule := save.classify().(*workflowRecord)
	preview := command{s, u, "apply_classification_rule", M{"rule_id": rule.ID, "expected_revision": float64(rule.Revision)}}
	p := preview.classify().(M)
	if len(p["items"].([]M)) != 1 {
		t.Fatal("missing target")
	}
	edit := command{s, u, "update_transaction", M{"ledger_id": "family", "sync_id": tx.(M)["sync_id"], "amount": float64(5)}}
	edit.operations()
	apply := command{s, u, "execute_classification_preview", M{"preview_id": p["preview_id"], "confirm": true}}
	if attemptStep(func() { apply.classify() }) == nil {
		t.Fatal("stale preview applied")
	}
	var count int
	check(s.reads.QueryRow("SELECT count(*) FROM read_tx_projection WHERE amount=5 AND category_sync_id IS NULL").Scan(&count))
	if count != 1 {
		t.Fatal("intervening edit not preserved")
	}
}

func TestRemovedSourceInvalidatesPreview(t *testing.T) {
	s, token := fixture(t)
	u := s.verify(token)
	tx, err := createTool(s, u, createArgs{Amount: 7})
	check(err)
	src := M{"source_system": "bank", "source_id": "receipt"}
	link := command{s, u, "link_transaction_source", M{"ledger_id": "family", "source": src, "sync_id": tx.(M)["sync_id"]}}
	ref := link.sources().(M)
	preview := command{s, u, "preview_import", M{"ledger_id": "family", "candidates": []M{{"transaction": M{"amount": 7}, "sources": []M{src}}}}}
	plan := preview.imports().(*workflowRecord)
	unlink := command{s, u, "unlink_transaction_source", M{"ledger_id": "family", "reference_id": ref["id"], "confirm": true}}
	unlink.sources()
	apply := command{s, u, "execute_import_plan", M{"plan_id": plan.ID, "expected_revision": float64(plan.Revision), "confirm": true}}
	if attemptStep(func() { apply.imports() }) == nil {
		t.Fatal("stale plan recreated a removed source")
	}
}

func TestWorkflowMembershipRechecked(t *testing.T) {
	s, owner := fixture(t)
	user := s.verify(joinFamily(t, s, owner, "second"))
	save := command{s, user, "save_review_item", M{"ledger_id": "family", "data": M{"question": "review"}}}
	rec := save.classify().(*workflowRecord)
	get := command{s, user, "get_workflow_record", M{"record_id": rec.ID}}
	get.records()
	_, e := s.db.Exec("DELETE FROM ledger_members WHERE user_id=?", user.uid)
	check(e)
	if attemptStep(func() { get.records() }) == nil {
		t.Fatal("removed user retained access")
	}
}
