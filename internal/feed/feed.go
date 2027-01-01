// Package feed defines incremental sync pagination and shared snapshot privacy rules.
package feed

import (
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
)

type Request struct {
	User, Device string
	Since, Limit int64
	Restore      bool
}

var ErrDevice = errors.New("invalid device")
var ErrRange = errors.New("invalid sync cursor or limit")
var ErrBoth = errors.New("conflicting device parameters")

func Parse(user string, q url.Values) (Request, error) {
	r := Request{User: user, Device: q.Get("device_id"), Restore: q.Has("restore_device_id"), Limit: 1000}
	var err error
	if q.Has("since") {
		r.Since, err = strconv.ParseInt(q.Get("since"), 10, 64)
		if err != nil || r.Since < 0 {
			return Request{}, ErrRange
		}
	}
	if q.Has("limit") {
		r.Limit, err = strconv.ParseInt(q.Get("limit"), 10, 64)
		if err != nil || r.Limit < 1 || r.Limit > 5000 {
			return Request{}, ErrRange
		}
	}
	if r.Restore {
		if q.Has("device_id") {
			return Request{}, ErrBoth
		}
		r.Device = q.Get("restore_device_id")
	}
	return r, nil
}

type Item struct {
	ID      int64           `json:"change_id"`
	Ledger  *string         `json:"ledger_id"`
	Entity  string          `json:"entity_type"`
	Key     string          `json:"entity_sync_id"`
	Action  string          `json:"action"`
	Payload json.RawMessage `json:"payload"`
	Updated string          `json:"updated_at"`
	Device  *string         `json:"updated_by_device_id"`
	Scope   string          `json:"scope"`
}
type Page struct {
	Changes []Item `json:"changes"`
	More    bool   `json:"has_more"`
	Cursor  int64  `json:"server_cursor"`
}
type Repository interface {
	ReadFeed(Request) ([]Item, error)
	SaveProgress(Request, string, int64, string) error
}

func Pull(repo Repository, r Request, stamp string) (Page, error) {
	changes, e := repo.ReadFeed(r)
	if e != nil {
		return Page{}, e
	}
	p := Page{Cursor: r.Since, Changes: changes, More: int64(len(changes)) > r.Limit}
	if p.More {
		p.Changes = p.Changes[:r.Limit]
	}
	progress := map[string]int64{}
	for i := range p.Changes {
		c := &p.Changes[i]
		if c.Scope == "user" {
			global := "__user_global__"
			c.Ledger = &global
		}
		if r.Device != "" && c.Ledger != nil {
			progress[*c.Ledger] = c.ID
		}
		p.Cursor = c.ID
	}
	for k, n := range progress {
		if e = repo.SaveProgress(r, k, n, stamp); e != nil {
			return Page{}, e
		}
	}
	return p, nil
}
func Redact(raw json.RawMessage) (json.RawMessage, error) {
	var outer map[string]json.RawMessage
	var body string
	var snap map[string]any
	if e := json.Unmarshal(raw, &outer); e != nil {
		return nil, e
	}
	if e := json.Unmarshal(outer["content"], &body); e != nil {
		return nil, e
	}
	if e := json.Unmarshal([]byte(body), &snap); e != nil {
		return nil, e
	}
	accounts, _ := snap["accounts"].([]any)
	for _, a := range accounts {
		if m, ok := a.(map[string]any); ok {
			RedactAccount(m)
		}
	}
	b, e := json.Marshal(snap)
	if e != nil {
		return nil, e
	}
	outer["content"], e = json.Marshal(string(b))
	if e != nil {
		return nil, e
	}
	return json.Marshal(outer)
}

// RedactAccount applies the same privacy boundary to projected accounts
// and older mobile snapshots, including legacy snake_case fields.
func RedactAccount(m map[string]any) {
	m["initialBalance"] = 0
	for _, key := range []string{"initial_balance", "note", "bankName", "bank_name", "cardLastFour", "card_last_four", "creditLimit", "credit_limit", "billingDay", "billing_day", "paymentDueDay", "payment_due_day", "billingDayRule", "billing_day_rule"} {
		delete(m, key)
	}
}
