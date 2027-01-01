package server

import (
	"cmp"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/fx"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

type createArgs struct {
	Ledger     string   `json:"ledger_id,omitempty"`
	Amount     float64  `json:"amount"`
	Native     *float64 `json:"native_amount,omitempty"`
	Currency   string   `json:"currency,omitempty"`
	Kind       string   `json:"tx_type,omitempty"`
	At         string   `json:"happened_at,omitempty"`
	Zone       string   `json:"time_zone,omitempty"`
	Note       string   `json:"note,omitempty"`
	Category   string   `json:"category,omitempty"`
	CategoryID string   `json:"category_id,omitempty"`
	Account    string   `json:"account,omitempty"`
	AccountID  string   `json:"account_id,omitempty"`
	From       string   `json:"from_account,omitempty"`
	FromID     string   `json:"from_account_id,omitempty"`
	To         string   `json:"to_account,omitempty"`
	ToID       string   `json:"to_account_id,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	Files      []string `json:"attachments,omitempty"`
	Stats      bool     `json:"exclude_from_stats,omitempty"`
	Budget     bool     `json:"exclude_from_budget,omitempty"`
	Key        string   `json:"idempotency_key,omitempty"`
	Operation  string   `json:"operation_id,omitempty"`
}

func matchEntry(items []M, key, name, kind string) M {
	if key == "" && name == "" {
		return nil
	}
	var match M
	for _, item := range items {
		if key != "" && item["sync_id"] != key || name != "" && item["name"] != name || kind != "" && item["kind"] != kind {
			continue
		}
		require(match == nil, 422)
		match = item
	}
	require(match != nil, 422)
	return match
}
func (b createArgs) body(t *store.Tx, l ledger, user, device, stamp string) (M, error) {
	data := sharedResources(t, l)
	body := M{"tx_type": b.Kind, "amount": b.Amount, "note": b.Note, "happened_at": cmp.Or(b.At, stamp), "exclude_from_stats": b.Stats, "exclude_from_budget": b.Budget, "tags": b.Tags}
	if item := matchEntry(data["categories"].([]M), b.CategoryID, b.Category, b.Kind); item != nil {
		body["category_id"], body["category_name"], body["category_kind"] = item["sync_id"], item["name"], b.Kind
	}
	account := func(prefix, key, name string) string {
		item := matchEntry(data["accounts"].([]M), key, name, "")
		if item == nil {
			return ""
		}
		require(l.role == "owner" || item["hidden"] != true && item["exclude_from_total"] != true, 403)
		body[prefix+"_id"], body[prefix+"_name"] = item["sync_id"], item["name"]
		return cmp.Or(textValue(item["currency"]), l.currency)
	}
	if b.Kind == "transfer" {
		from := account("from_account", cmp.Or(b.FromID, b.AccountID), cmp.Or(b.From, b.Account))
		to := account("to_account", b.ToID, b.To)
		require(from != "" && from == to && body["from_account_id"] != body["to_account_id"], 422)
		body["currency_code"] = from
	} else {
		code := strings.ToUpper(cmp.Or(b.Currency, account("account", b.AccountID, b.Account), l.currency))
		require(currencyCode.MatchString(code), 422)
		body["currency_code"] = code
		if b.Native != nil {
			require(*b.Native > 0, 422)
			body["native_amount"] = *b.Native
		} else if code != l.currency {
			var rate float64
			check(t.QueryRow("SELECT coalesce((SELECT CAST(rate AS REAL) FROM manual_rates WHERE user_id=? AND base_currency=? AND quote_currency=? ORDER BY source_change_id DESC LIMIT 1),0)", user, l.currency, code).Scan(&rate))
			// The writer must never wait on a network request or read another
			// member's private override. Use the public cache as the second choice.
			if rate <= 0 {
				var quotes string
				check(t.QueryRow("SELECT coalesce((SELECT quotes FROM fx_latest WHERE base=?),'{}')", l.currency).Scan(&quotes))
				var snapshot fx.Quote
				check(json.Unmarshal([]byte(quotes), &snapshot.Rates))
				rate, _ = fx.Inverse(snapshot.Rates[code])
			}
			require(rate > 0 && rate <= 1e50, 422)
			body["native_amount"] = rate * b.Amount
		}
	}
	files := resolveFiles(t, l, b.Files)
	if len(files) > 0 {
		body["attachments"] = files
	}
	tags := map[string]string{}
	for _, tag := range data["tags"].([]M) {
		tags[textValue(tag["name"])] = textValue(tag["sync_id"])
	}
	e := (batchInput{Extra: "MCP", existingOnly: true}).annotate(body, tags, l, func(d delta) error {
		d.LocalWrite = true
		d.Updated = stamp
		if applyDelta(t, user, device, d, nil).Status != "accepted" {
			return problem(409)
		}
		return nil
	})
	return body, e
}

func createTool(s *server, u session, b createArgs) (any, error) {
	b.Kind = cmp.Or(b.Kind, "expense")
	require(slices.Contains([]string{"income", "expense", "transfer"}, b.Kind) && b.Amount > 0, 422)
	require(b.Key == "" || b.Operation == "" || b.Operation == b.Key, 422)
	key := cmp.Or(b.Key, b.Operation)
	require(len(key) <= 128 && (key == "" || strings.TrimSpace(key) != ""), 422)
	b.At = boundary(b.At, mcpZone(b.Zone), false)
	b.Key, b.Operation = key, ""
	seen := map[string]bool{}
	tags := []string{}
	for _, name := range b.Tags {
		name = strings.TrimSpace(name)
		if name != "" && !seen[name] {
			tags = append(tags, name)
			seen[name] = true
		}
	}
	b.Tags = tags
	var book ledger
	var choices []M
	s.view(func(t *store.Tx) {
		if b.Ledger == "" {
			books := catalog(t, u.uid)
			if len(books) > 1 {
				for _, v := range books {
					choices = append(choices, subset(v, "id name"))
				}
				return
			}
		}
		book = selectBook(t, u.uid, b.Ledger, true)
	})
	if choices != nil {
		return M{"status": "ledger_required", "message": "Specify ledger_id before writing.", "candidates": choices}, nil
	}
	r, _ := http.NewRequestWithContext(s.ctx, "POST", "/transactions", nil)
	r.Header.Set("Idempotency-Key", key)
	var raw M
	check(json.Unmarshal([]byte(encoded(b)), &raw))
	receipt, e := s.editPrepared(r, []string{"write", "ledgers", book.external, "transactions"}, input{Raw: raw}, u, func(t *store.Tx, l ledger, stamp string) (M, error) {
		require(l.id == book.id && l.owner == book.owner, 409)
		if b.Ledger == "" {
			require(len(catalog(t, u.uid)) == 1, 409)
		}
		return b.body(t, l, u.uid, u.device, stamp)
	})
	if e != nil {
		return nil, e
	}
	return M{"operation_id": receipt.Entity, "status": "created", "kind": "create_transaction", "completed_steps": 1, "total_steps": 1, "transaction_boundary": "Single transaction", "sync_ids": []string{receipt.Entity}, "results": []*writeResult{receipt}, "error": nil, "ledger": book.name, "ledger_id": book.external, "created_count": 1, "sync_id": receipt.Entity, "amount": b.Amount, "tx_type": b.Kind, "happened_at": cmp.Or(b.At, receipt.Timestamp), "entity_id": receipt.Entity, "idempotency_replayed": receipt.Replay}, nil
}

func resolveFiles(t *store.Tx, l ledger, keys []string) []M {
	files := []M{}
	for _, file := range keys {
		var name, mime, hash string
		var size int64
		require(t.QueryRow("SELECT file_name,mime_type,sha256,size_bytes FROM attachment_files WHERE id=? AND ledger_id=? AND attachment_kind='transaction'", file, l.id).Scan(&name, &mime, &hash, &size) == nil, 422)
		files = append(files, M{"cloudFileId": file, "fileName": name, "mimeType": mime, "sha256": hash, "sizeBytes": size})
	}
	return files
}
