package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMoveRollbackAndRetirement(t *testing.T) {
	s := open(t.TempDir(), strings.Repeat("s", 50))
	defer s.Close()
	a := call(t, s, "", "/auth/register", M{"email": "move@example.org", "password": "temporary", "device_id": "phone"}, 200)["access_token"].(string)
	for _, l := range []string{"family", "other"} {
		call(t, s, a, "/write/ledgers", M{"ledger_id": l, "ledger_name": l, "currency": "CNY"}, 200)
	}
	_, err := s.db.Exec(`INSERT INTO attachment_files(id,ledger_id,user_id,sha256,mime_type,file_name,size_bytes,storage_path) SELECT 'receipt',id,user_id,?,'text/plain','file',3,'sqlite:receipt' FROM ledgers WHERE external_id='family'`, digest("abc"))
	check(err)
	_, err = s.db.Exec("INSERT INTO attachment_blobs VALUES('receipt',?)", []byte("abc"))
	check(err)
	tx := purchase("move")
	tx["attachments"] = []M{{"cloudFileId": "receipt"}}
	created := call(t, s, a, writePath, tx, 200)
	key := created["entity_id"]
	source := command{s, s.verify(a), "link_transaction_source", M{"ledger_id": "family", "sync_id": key, "source": M{"source_system": "bank", "source_id": "moved"}}}
	ref := source.sources().(M)["id"]
	item := M{"sync_id": key, "revision": created["new_change_id"]}
	op := id()
	move := func(status int, items ...M) M {
		req := httptest.NewRequest("POST", "/api/v1/write/ledgers/family/transactions/batch/move", strings.NewReader(encoded(M{"target_ledger_id": "other", "items": items})))
		req.Header.Set("Authorization", "Bearer "+a)
		req.Header.Set("Idempotency-Key", op)
		req.Header.Set("X-Device-ID", "phone")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatal(w.Code)
		}
		var m M
		check(json.Unmarshal(w.Body.Bytes(), &m))
		return m
	}
	move(409, item, M{"sync_id": "missing", "revision": 2})
	var count int
	check(s.db.QueryRow("SELECT count(*) FROM attachment_blobs").Scan(&count))
	if count != 1 {
		t.Fatal("attachment copy escaped rollback")
	}
	m := move(200, item)
	var destination string
	check(s.db.QueryRow("SELECT l.external_id FROM mcp_sources s JOIN ledgers l ON l.id=s.ledger_id JOIN read_tx_projection r ON r.ledger_id=s.ledger_id AND r.sync_id=s.sync_id WHERE s.id=?", ref).Scan(&destination))
	if destination != "other" {
		t.Fatal("source not moved")
	}
	copied := m["attachment_ids"].(M)["receipt"].(string)
	var content []byte
	check(s.db.QueryRow("SELECT b.data FROM attachment_blobs b JOIN attachment_files f ON b.id=f.id JOIN ledgers l ON l.id=f.ledger_id WHERE l.external_id='other' AND b.id=?", copied).Scan(&content))
	if string(content) != "abc" {
		t.Fatal("missing receipt")
	}
	if encoded(m) != encoded(move(200, item)) {
		t.Fatal("replay changed")
	}
	d := M{"entity_type": "transaction", "entity_sync_id": key, "ledger_id": "family", "action": "upsert", "updated_at": now(), "payload": M{}}
	r := call(t, s, a, "/sync/push", M{"device_id": "phone", "changes": []M{d}, "return_results": true}, 200)
	if r["results"].([]any)[0].(M)["reason"] != "transaction_moved" {
		t.Fatal(r)
	}
}
