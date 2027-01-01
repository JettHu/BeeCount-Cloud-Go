package server

import (
	"database/sql"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/csvimport"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"strconv"
	"strings"
)

type candidate struct {
	Transaction createArgs `json:"transaction"`
	Sources     []M        `json:"sources"`
	Action      string     `json:"action"`
	Existing    string     `json:"existing_sync_id"`
	Allow       bool       `json:"allow_similar"`
}

// Source links can change without advancing the ledger sync cursor.
// Pin the reference IDs as well as the transaction revision at preview time.
func sourceState(t *store.Tx, l ledger, src M) (ref, target string) {
	e := t.QueryRow("SELECT id,sync_id FROM mcp_sources WHERE ledger_id=? AND system=? AND external_id=?", l.id, src["source_system"], src["source_id"]).Scan(&ref, &target)
	if e != sql.ErrNoRows {
		check(e)
	}
	return
}

func (c *command) imports() any {
	if c.name == "preview_import_file" {
		return c.importFile()
	}
	if c.name == "preview_import" {
		var items []candidate
		decode(c.args["candidates"], &items)
		return c.preview(items)
	}
	if !c.confirmed() {
		return confirmation()
	}
	var result any
	notices := map[ledger]int64{}
	c.tx(func(t *store.Tx) {
		r, l := c.load(t, c.str("plan_id"), "import_plan", true)
		require(r.Revision == number(c.args["expected_revision"], 0), 409)
		undo := c.name == "undo_import_plan"
		if undo && r.Status == "undone" || !undo && r.Status == "completed" {
			result = r.Data["result"]
			return
		}
		keys := []string{}
		status := "completed"
		if undo {
			require(r.Status == "completed", 409)
			status = "undone"
			for k, v := range r.Data["created_revisions"].(M) {
				checkRevision(t, l, k, v)
				var count int
				check(t.QueryRow("SELECT count(*) FROM mcp_sources WHERE ledger_id=? AND sync_id=? AND plan_id IS NOT ?", l.id, k, r.ID).Scan(&count))
				require(count == 0, 409)
				c.apply(t, l, delta{Entity: "transaction", ID: k, Action: "delete"}, notices)
				keys = append(keys, k)
			}
			exec(t, "DELETE FROM mcp_sources WHERE ledger_id=? AND plan_id=?", l.id, r.ID)
		} else {
			require(r.Status == "ready" && r.Data["ready"] == true && bookRevision(t, l) == int64(number(r.Data["base_revision"], -1)), 409)
			created := M{}
			var items []M
			decode(r.Data["items"], &items)
			for _, item := range items {
				if item["status"] == "skip" {
					continue
				}
				k := textValue(item["existing_sync_id"])
				if item["status"] == "ready" {
					var b createArgs
					decode(item["transaction"], &b)
					key, n := c.create(t, l, b, notices)
					k = key
					created[k] = n
					keys = append(keys, k)
				}
				var sources []M
				decode(item["sources"], &sources)
				var expected []string
				decode(item["source_refs"], &expected)
				require(len(expected) == len(sources), 409)
				for i, src := range sources {
					ref, _ := sourceState(t, l, src)
					require(ref == expected[i], 409)
					linkSource(t, l, k, src, r.ID)
				}
			}
			r.Data["created_revisions"] = created
		}
		out := c.complete(t, l, r, keys, status)
		result = out
	})
	for l, n := range notices {
		c.broadcast(l, n)
	}
	return result
}
func (c *command) preview(items []candidate) *workflowRecord {
	require(len(items) > 0 && len(items) <= 200, 422)
	var plan *workflowRecord
	c.tx(func(t *store.Tx) {
		l := c.book(t, true)
		ready := true
		seen := map[[2]string]bool{}
		errors, preview := []M{}, []M{}
		effects := map[string]float64{}
		base := bookRevision(t, l)
		for i, row := range items {
			b := row.Transaction
			item := M{"index": i, "sources": row.Sources, "status": "ready", "similar": []M{}}
			preview = append(preview, item)
			if row.Action == "skip" {
				item["status"] = "skip"
				continue
			}
			// Normalization may create missing tags. Discard every preview side effect.
			exec(t, "SAVEPOINT preview_row")
			err := attemptStep(func() {
				require(len(row.Sources) <= 20 && (row.Action == "" || row.Action == "create" || row.Action == "link"), 422)
				k := row.Existing
				if row.Action == "link" {
					checkRevision(t, l, k, nil)
					item["status"] = "link"
				} else {
					require(k == "", 422)
				}
				refs := make([]string, 0, len(row.Sources))
				for _, src := range row.Sources {
					pair := [2]string{textValue(src["source_system"]), textValue(src["source_id"])}
					require(pair[0] != "" && pair[1] != "" && !seen[pair], 409)
					seen[pair] = true
					ref, target := sourceState(t, l, src)
					refs = append(refs, ref)
					if ref != "" {
						require(k == "" || k == target, 409)
						k = target
						if row.Action != "link" {
							item["status"] = "existing"
						}
					}
				}
				item["source_refs"] = refs
				item["existing_sync_id"] = k
				b.Kind = orString(b.Kind, "expense")
				require(b.Amount > 0 && (b.Kind == "expense" || b.Kind == "income" || b.Kind == "transfer"), 422)
				b.At = orString(boundary(b.At, mcpZone(c.str("time_zone")), false), now())
				b.Zone = "UTC"
				body, e := b.body(t, l, c.user.uid, c.user.device, now())
				check(e)
				// The quote cache can refresh independently of ledger changes.
				if native, ok := body["native_amount"].(float64); ok {
					b.Native = &native
				}
				item["normalized"] = body
				item["transaction"] = b
				if k != "" {
					return
				}
				rows, e := t.Query("SELECT sync_id FROM read_tx_projection WHERE ledger_id=? AND tx_type=? AND amount=? AND abs(julianday(happened_at)-julianday(?))<=1 LIMIT 10", l.id, b.Kind, b.Amount, b.At)
				check(e)
				defer rows.Close()
				similar := []M{}
				for rows.Next() {
					var key string
					check(rows.Scan(&key))
					similar = append(similar, M{"sync_id": key})
				}
				check(rows.Err())
				item["similar"] = similar
				if len(similar) > 0 && !row.Allow {
					item["status"] = "review_required"
					ready = false
				}
				for field, sign := range map[string]float64{"account_id": 1, "from_account_id": -1, "to_account_id": 1} {
					if id := textValue(body[field]); id != "" {
						if b.Kind == "expense" {
							sign = -1
						}
						effects[id] += sign * b.Amount
					}
				}
			})
			exec(t, "ROLLBACK TO preview_row")
			exec(t, "RELEASE preview_row")
			if err != nil {
				ready = false
				item["status"] = "invalid"
				errors = append(errors, M{"index": i, "code": "INVALID_TRANSACTION_OR_SOURCE"})
			}
		}
		status := "ready"
		if !ready {
			status = "needs_review"
		}
		plan = c.saveRecord(t, l, "import_plan", status, M{"ready": ready, "items": preview, "errors": errors, "balance_effects": effects, "base_revision": base, "time_zone": c.str("time_zone")}, c.str("plan_id"))
	})
	return plan
}
func (c *command) importFile() M {
	meta, blob := c.file()
	c.args["ledger_id"] = meta["ledger_id"]
	sheet, e := csvimport.Parse(blob, 0)
	check(e)
	m := sheet.Suggested
	if c.args["mapping"] != nil {
		m = csvimport.Mapping{Strip: true}
		decode(c.args["mapping"], &m)
	}
	start := min(len(sheet.Rows), max(0, number(c.args["offset"], 0)))
	end := min(len(sheet.Rows), start+min(200, max(1, number(c.args["limit"], 200))))
	out := M{"status": "mapping_or_data_errors", "file_id": meta["file_id"], "file_sha256": meta["sha256"], "headers": sheet.Headers, "suggested_mapping": m, "total_rows": len(sheet.Rows), "offset": start, "next_offset": nil, "warnings": []M{}, "plan": nil}
	if m.Category == "" || m.Amount == "" || m.At == "" || m.Type == "" {
		out["errors"] = []M{{"code": "PARSE_MAPPING_INCOMPLETE", "row_number": 0}}
		return out
	}
	if end < len(sheet.Rows) {
		out["next_offset"] = end
	}
	errors := []M{}
	items := []candidate{}
	for i := start; i < end; i++ {
		raw := sheet.Rows[i]
		row, problem := m.Decode(raw, "", nil)
		key := textValue(meta["sha256"]) + ":" + strconv.Itoa(i+2)
		if col := c.str("source_id_column"); col != "" {
			key = strings.TrimSpace(raw[col])
			if key == "" {
				problem = "EMPTY_SOURCE_ID"
			}
		}
		if problem != "" {
			errors = append(errors, M{"row_number": i + 2, "code": problem})
			continue
		}
		at := row.At
		mapping, _ := c.args["mapping"].(M)
		if mapping["tz_offset_minutes"] == nil && c.str("time_zone") != "" && !strings.HasSuffix(raw[m.At], "Z") && !strings.ContainsAny(raw[m.At][min(10, len(raw[m.At])):], "+-") {
			at = strings.TrimSuffix(at, "Z")
		}
		items = append(items, candidate{Transaction: createArgs{Kind: row.Type, Amount: float64(row.Cents) / 100, At: at, Account: row.Account, Category: row.Category, From: row.From, To: row.To, Note: row.Note, Tags: row.Tags, Currency: raw[m.Currency]}, Sources: []M{{"source_system": orString(c.str("source_system"), "file"), "source_id": key, "file_sha256": meta["sha256"], "row_number": i + 2}}})
	}
	out["errors"] = errors
	if len(errors) == 0 && len(items) > 0 {
		plan := c.preview(items)
		out["plan"] = plan
		out["status"] = plan.Status
	}
	return out
}
