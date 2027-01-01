package store

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/transaction"
)

func TestSnapshotRowFields(t *testing.T) {
	typ := reflect.TypeFor[snapshotRow]()
	if typ.NumField() != len(transaction.Fields) {
		t.Fatal("transaction and snapshot layouts differ")
	}
	for i, key := range transaction.Fields {
		if strings.Split(typ.Field(i).Tag.Get("json"), ",")[0] != key {
			t.Fatalf("wrong snapshot key at %d: want %s", i, key)
		}
	}
	db, _, err := Open(t.Context(), t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`INSERT INTO users(id,email,password_hash) VALUES('u','u@example.org','unused');
 INSERT INTO ledgers(id,user_id,external_id,name) VALUES('l','u','book','Book');
 INSERT INTO read_tx_projection(ledger_id,user_id,sync_id,happened_at,tx_type,amount,note,tag_sync_ids_json,attachments_json,last_edited_by_user_id,tx_index)
 VALUES('l','u','a','2026-05-03T12:00:00Z','expense',3,'text','["food"]','[{"name":"x"}]','u',1),
 ('l','u','b','2026-05-02T12:00:00Z','income',4,'','[]','[]','u',0);`)
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	err = Within(t.Context(), db, func(tx *Tx) error {
		return tx.WalkSnapshot("l", func(raw []byte) error {
			var m map[string]any
			if err := json.Unmarshal(raw, &m); err != nil {
				return err
			}
			if _, ok := m["updatedByUserId"]; ok {
				return fmt.Errorf("unexpected editor")
			}
			rows = append(rows, m)
			return nil
		})
	})
	if err != nil || len(rows) != 2 {
		t.Fatal(err, len(rows))
	}
	if rows[0]["syncId"] != "a" || rows[0]["tagIds"] == nil || rows[0]["attachments"] == nil || rows[0]["txIndex"] != float64(1) {
		t.Fatal(rows[0])
	}
	if rows[1]["note"] != "" || rows[1]["excludeFromStats"] != false || rows[1]["tagIds"] != nil || rows[1]["attachments"] != nil || rows[1]["txIndex"] != nil {
		t.Fatal(rows[1])
	}
}
