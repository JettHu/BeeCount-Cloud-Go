package server

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/transaction"
)

func (s *server) rates(u session) []M {
	rows, e := s.reads.QueryContext(s.ctx, "SELECT sync_id,base_currency,quote_currency,rate,updated_at FROM manual_rates WHERE user_id=? ORDER BY quote_currency,sync_id", u.uid)
	check(e)
	defer rows.Close()
	out := []M{}
	for rows.Next() {
		var key, base, quote, rate, updated string
		check(rows.Scan(&key, &base, &quote, &rate, &updated))
		out = append(out, M{"sync_id": key, "base_currency": base, "quote_currency": quote, "rate": rate, "updated_at": updated})
	}
	check(rows.Err())
	return out
}

func editTransaction(t *store.Tx, l ledger, d *delta, patch M, create bool) error {
	p := M{"syncId": d.ID, "tags": "", "tagIds": []string{}, "excludeFromStats": false, "excludeFromBudget": false}
	if !create {
		var err error
		p, err = t.Transaction(l.id, d.ID)
		if err != nil {
			return err
		}
		if len(p) == 0 {
			return problem(404)
		}
		if d.Action == "delete" {
			return nil
		}
	}
	// A name-only web write must affect the matching account balance. Never
	// choose arbitrarily between accounts with the same display name.
	for _, prefix := range []string{"account", "from_account", "to_account"} {
		name, changed := patch[prefix+"_name"]
		if _, explicit := patch[prefix+"_id"]; !changed || explicit {
			continue
		}
		key := map[string]string{"account": "accountId", "from_account": "fromAccountId", "to_account": "toAccountId"}[prefix]
		delete(p, key)
		if label, ok := name.(string); ok && label != "" {
			var found string
			var n int
			if e := t.QueryRow("SELECT coalesce(min(sync_id),''),count(*) FROM user_account_projection WHERE user_id=? AND name=?", l.owner, label).Scan(&found, &n); e != nil {
				return e
			}
			if n == 1 {
				p[key] = found
			}
		}
	}
	if err := transaction.Apply(p, patch); err != nil {
		if err == transaction.ErrShape {
			return problem(422)
		}
		return problem(400)
	}
	d.Payload = p
	return nil
}
func editResource(t *store.Tx, l ledger, d *delta, patch M, create bool) {
	require(l.role == "owner", 403)
	spec := resources[d.Entity]
	p := M{"syncId": d.ID}
	if !create {
		found := false
		for _, m := range resourceItems(t, d.Entity, l) {
			if m["syncId"] == d.ID {
				p = m
				found = true
				break
			}
		}
		require(found, 404)
	}
	if d.Action == "delete" {
		var n int
		if d.Entity == "category" {
			check(t.QueryRow("SELECT count(*) FROM user_category_projection WHERE user_id=? AND parent_sync_id=?", l.owner, d.ID).Scan(&n))
			ensure(n == 0, 400, "category has child categories")
			check(t.QueryRow("SELECT count(*) FROM read_tx_projection WHERE user_id=? AND category_sync_id=?", l.owner, d.ID).Scan(&n))
			ensure(n == 0, 400, "category referenced by transaction")
			check(t.QueryRow("SELECT count(*) FROM read_budget_projection WHERE user_id=? AND category_sync_id=?", l.owner, d.ID).Scan(&n))
			ensure(n == 0, 400, "category referenced by budget")
		}
		if d.Entity == "account" {
			check(t.QueryRow("SELECT count(*) FROM read_tx_projection WHERE user_id=?1 AND ?2 IN (account_sync_id,from_account_sync_id,to_account_sync_id)", l.owner, d.ID).Scan(&n))
			ensure(n == 0, 400, "account referenced by transaction")
		}
		return
	}
	keys := strings.Split(spec.keys, ",")
	for i, col := range strings.Split(spec.columns, ",") {
		if v, ok := patch[col]; ok {
			p[keys[i]] = v
		}
	}
	name, _ := p["name"].(string)
	require(strings.TrimSpace(name) != "", 422)
	if d.Entity == "account" {
		typ, _ := p["type"].(string)
		require(strings.TrimSpace(typ) != "", 422)
		p["type"] = strings.TrimSpace(typ)
		if currency, ok := p["currency"].(string); ok {
			p["currency"] = strings.ToUpper(strings.TrimSpace(currency))
		}
		rule := p["billingDayRule"]
		require(rule == nil || rule == "current_cycle" || rule == "next_cycle", 422)
	}
	if d.Entity == "category" {
		require(p["kind"] == "income" || p["kind"] == "expense" || p["kind"] == "transfer", 422)
		if parent, ok := p["parentName"].(string); ok && parent != "" {
			var key string
			require(t.QueryRow("SELECT sync_id FROM user_category_projection WHERE user_id=? AND name=? AND kind=? AND parent_sync_id IS NULL", l.owner, parent, p["kind"]).Scan(&key) == nil && key != d.ID, 400)
			p["parentSyncId"] = key
		} else if _, ok := patch["parent_name"]; ok {
			p["parentSyncId"] = nil
		}
	}
	d.Payload = p
}

type writeResult struct {
	Ledger    string `json:"ledger_id"`
	Change    int64  `json:"new_change_id"`
	Base      int64  `json:"base_change_id"`
	Entity    string `json:"entity_id"`
	Timestamp string `json:"server_timestamp"`
	Replay    bool   `json:"idempotency_replayed"`
}

func (s *server) edit(r *http.Request, path []string, b input, u session) (*writeResult, error) {
	return s.editPrepared(r, path, b, u, nil)
}

// Resolve MCP dictionary IDs and attachment ownership inside the same
// transaction as the write, after replay checks and before projection.
type prepareWrite func(*store.Tx, ledger, string) (M, error)

func (s *server) editPrepared(r *http.Request, path []string, b input, u session, prepare prepareWrite) (*writeResult, error) {
	create := r.Method == "POST"
	meta := len(path) == 4 && path[3] == "meta" && r.Method == "PATCH"
	if !(create && (len(path) == 2 || len(path) == 4) || meta || len(path) == 5 && (r.Method == "DELETE" || r.Method == "PATCH")) {
		return nil, problem(404)
	}
	ext, kind := b.Ledger, "ledger"
	if len(path) > 2 {
		ext = path[2]
		if !meta {
			kind = map[string]string{"accounts": "account", "categories": "category", "tags": "tag", "transactions": "transaction"}[path[3]]
			if kind == "" {
				return nil, problem(404)
			}
		}
	}
	if ext == "" || strings.Contains(ext, "/") {
		return nil, problem(422)
	}
	key := r.Header.Get("Idempotency-Key")
	var hash string
	if key != "" {
		hash = digest(encoded([]any{r.Method, path, b.Raw}))
	}
	// Prepare on the DB before opening our single-connection transaction.
	var change, projection *sql.Stmt
	if create && kind == "transaction" {
		change = s.stmt(insertChangeSQL)
		projection = s.stmt(insertProjectionSQL)
	}
	audit := s.stmt("INSERT INTO audit_logs(user_id,ledger_id,action,metadata_json) VALUES(?,?,?,?)")
	notices := map[ledger]int64{}
	var out writeResult
	err := store.Within(s.ctx, s.db, func(t *store.Tx) error {
		if prepare != nil {
			l := lookup(t, ext, u.uid)
			require(l.role == "owner" || l.role == "editor", 403)
		}
		if key != "" {
			var prior, body string
			e := t.QueryRow("SELECT request_hash,response_json FROM sync_push_idempotency WHERE user_id=? AND device_id=? AND idempotency_key=? AND datetime(expires_at)>datetime('now')", u.uid, u.device, "rest:"+key).Scan(&prior, &body)
			if e == nil {
				if hash != prior {
					return problem(409)
				}
				if err := json.Unmarshal([]byte(body), &out); err != nil {
					return err
				}
				out.Replay = true
				return nil
			}
			if e != sql.ErrNoRows {
				return e
			}
		}
		stamp := time.Now().UTC().Truncate(time.Millisecond).Format(time.RFC3339Nano)
		d := delta{Entity: kind, Ledger: ext, ID: id(), Action: "upsert", Payload: M{}, Updated: stamp}
		if !create && !meta {
			d.ID = path[4]
			if d.ID == "" {
				return problem(422)
			}
		}
		if r.Method == "DELETE" {
			d.Action = "delete"
		}
		l, exists := findLedger(t, ext, u.uid)
		if kind == "ledger" && create {
			if exists {
				return problem(409)
			}
			if b.Name == "" || len(b.Currency) != 3 {
				return problem(400)
			}
			l = ledger{id(), ext, u.uid, b.Name, b.Currency, "owner"}
			if _, e := t.Exec("INSERT INTO ledgers(id,user_id,external_id,name,currency) VALUES(?,?,?,?,?)", l.id, u.uid, ext, b.Name, b.Currency); e != nil {
				return e
			}
			if _, e := t.Exec("INSERT INTO ledger_members(ledger_id,user_id,role) VALUES(?,?,'owner')", l.id, u.uid); e != nil {
				return e
			}
		} else {
			if !exists || l.role == "viewer" {
				return problem(403)
			}
		}
		switch kind {
		case "ledger":
			if l.role != "owner" {
				return problem(403)
			}
			var day int
			if e := t.QueryRow("SELECT month_start_day FROM ledgers WHERE id=?", l.id).Scan(&day); e != nil {
				return e
			}
			if b.Name != "" {
				l.name = b.Name
			}
			if b.Currency != "" {
				if len(b.Currency) != 3 {
					return problem(422)
				}
				l.currency = strings.ToUpper(b.Currency)
			}
			d.ID = ext
			d.Payload = M{"ledgerName": l.name, "currency": l.currency, "monthStartDay": float64(number(b.Raw["month_start_day"], day))}
		case "transaction":
			if prepare != nil {
				body, e := prepare(t, l, stamp)
				if e != nil {
					return e
				}
				b.Raw = body
			}
			if e := editTransaction(t, l, &d, b.Raw, create); e != nil {
				return e
			}
		default:
			editResource(t, l, &d, b.Raw, create)
		}
		var cursor int64
		if create && kind == "transaction" {
			// Only the server assigns this new UUID. No old revision or conflict
			// winner can exist. A primary-key collision must roll back, never upsert.
			d.Payload["createdByUserId"], d.Payload["updatedByUserId"] = u.uid, u.uid
			result, e := t.Prepared(change, u.uid, l.id, kind, d.ID, d.Action, encoded(d.Payload), stamp, u.device, u.uid, "ledger")
			if e != nil {
				return e
			}
			cursor, e = result.LastInsertId()
			if e != nil {
				return e
			}
			if _, e = t.Prepared(projection, projectionArgs(l, d.ID, d.Payload, cursor)...); e != nil {
				return e
			}
			notices[l] = cursor
		} else {
			d.LocalWrite = true
			device := u.device
			// The official REST create endpoint stamps the ledger itself with
			// web-console even when X-Device-ID is set. Keep sync push untouched.
			if create && kind == "ledger" {
				device = "web-console"
			}
			res := applyDelta(t, u.uid, device, d, notices)
			if res.Status != "accepted" {
				return problem(409)
			}
			cursor = *res.ID
		}
		if _, e := t.Prepared(audit, u.uid, l.id, r.Method, encoded(M{"entityType": kind, "entityId": d.ID})); e != nil {
			return e
		}
		out = writeResult{Ledger: ext, Change: cursor, Base: b.Base, Entity: d.ID, Timestamp: stamp}
		if prepare != nil {
			op := operation(out.Entity, "create_transaction", 1)
			op["status"] = "completed"
			op["completed_steps"] = 1
			op["results"] = []writeResult{out}
			op["sync_ids"] = []string{out.Entity}
			journal(t, l, u, "", "", nil, op)
		}
		if key != "" {
			if _, e := t.Exec("INSERT OR REPLACE INTO sync_push_idempotency(user_id,device_id,idempotency_key,request_hash,response_json,expires_at) VALUES(?,?,?,?,?,?)", u.uid, u.device, "rest:"+key, hash, encoded(out), time.Now().UTC().Add(24*time.Hour).Format(time.RFC3339)); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for l, n := range notices {
		s.broadcast(l, n)
	}
	return &out, nil
}
