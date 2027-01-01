package store

import (
	"strings"
	"testing"
)

func TestServiceAccessPaths(t *testing.T) {
	db, _, err := Open(t.Context(), t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for name, q := range map[string]string{
		"book_changes":                           "SELECT change_id FROM sync_changes WHERE ledger_id='b' AND change_id>5 ORDER BY change_id",
		"account_changes":                        "SELECT change_id FROM sync_changes WHERE scope='user' AND user_id='u' AND change_id>5 ORDER BY change_id",
		"entity_revisions":                       "SELECT action FROM sync_changes WHERE ledger_id='b' AND entity_type='transaction' AND entity_sync_id='t' ORDER BY change_id DESC LIMIT 1",
		"book_files":                             "SELECT id FROM attachment_files WHERE ledger_id='b' AND sha256='a' AND attachment_kind='transaction'",
		"account_files":                          "SELECT id FROM attachment_files WHERE user_id='u' AND sha256='a' AND attachment_kind='category_icon'",
		"snapshot_order":                         "SELECT sync_id FROM read_tx_projection WHERE ledger_id='b' ORDER BY happened_at DESC,tx_index DESC,sync_id",
		"book_page":                              "SELECT amount FROM read_tx_projection WHERE ledger_id='b' ORDER BY julianday(happened_at) DESC,tx_index DESC,sync_id LIMIT 20",
		"current_quote":                          "SELECT rate FROM manual_rates WHERE user_id='u' AND base_currency='USD' AND quote_currency='CNY' ORDER BY source_change_id DESC,sync_id DESC LIMIT 1",
		"sqlite_autoindex_sync_push_idempotency": "SELECT request_hash FROM sync_push_idempotency WHERE user_id='u' AND device_id='d' AND idempotency_key='k'",
	} {
		t.Run(name, func(t *testing.T) {
			rows, err := db.Query("EXPLAIN QUERY PLAN " + q)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var plan string
			for rows.Next() {
				var a, b, c int
				var detail string
				if err := rows.Scan(&a, &b, &c, &detail); err != nil {
					t.Fatal(err)
				}
				plan += detail + "\n"
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(plan, "SEARCH ") || !strings.Contains(plan, name) || strings.Contains(plan, "TEMP B-TREE") {
				t.Fatal(plan)
			}
		})
	}
}
