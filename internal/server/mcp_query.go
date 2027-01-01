package server

import (
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
)

type queryArgs struct {
	Ledger     string   `json:"ledger_id,omitempty"`
	Query      string   `json:"q,omitempty"`
	Limit      *int     `json:"limit,omitempty"`
	Kind       string   `json:"tx_type,omitempty"`
	Cursor     string   `json:"cursor,omitempty"`
	Start      string   `json:"date_from,omitempty"`
	End        string   `json:"date_to,omitempty"`
	Zone       string   `json:"time_zone,omitempty"`
	Category   string   `json:"category,omitempty"`
	CategoryID string   `json:"category_id,omitempty"`
	Categories []string `json:"category_ids,omitempty"`
	Children   *bool    `json:"include_children,omitempty"`
	Direct     bool     `json:"direct_only,omitempty"`
	Excluded   *bool    `json:"include_excluded,omitempty"`
	Account    string   `json:"account,omitempty"`
	AccountID  string   `json:"account_id,omitempty"`
	Tag        string   `json:"tag_id,omitempty"`
	Min        *float64 `json:"min_amount,omitempty"`
	Max        *float64 `json:"max_amount,omitempty"`
}

func mcpZone(zone string) *time.Location {
	loc, e := time.LoadLocation(cmp.Or(zone, os.Getenv("SCHEDULER_TIMEZONE"), os.Getenv("TZ"), "UTC"))
	require(e == nil, 422)
	return loc
}
func boundary(v string, loc *time.Location, end bool) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if stamp, e := time.Parse(time.RFC3339Nano, v); e == nil {
		return stamp.UTC().Format(time.RFC3339Nano)
	}
	for _, layout := range []string{time.DateOnly, "2006-01-02T15:04", "2006-01-02T15:04:05", time.DateTime} {
		stamp, e := time.ParseInLocation(layout, v, loc)
		if e != nil {
			continue
		}
		if layout == time.DateOnly && end {
			stamp = stamp.AddDate(0, 0, 1)
		} else {
			// Reject nonexistent or repeated wall times at DST transitions.
			local, _ := time.Parse(layout, v)
			matches := 0
			offsets := map[int]bool{}
			for _, d := range []time.Duration{-24 * time.Hour, 0, 24 * time.Hour} {
				_, offset := stamp.Add(d).Zone()
				if offsets[offset] {
					continue
				}
				offsets[offset] = true
				candidate := local.Add(-time.Duration(offset) * time.Second).In(loc)
				if candidate.Format("2006-01-02T15:04:05") == local.Format("2006-01-02T15:04:05") {
					matches++
				}
			}
			require(matches == 1 && stamp.Format(layout) == local.Format(layout), 422)
		}
		return stamp.UTC().Format(time.RFC3339Nano)
	}
	panic(problem(422))
}

// Cursor offsets are valid only inside one immutable filter and revision.
func pageToken(key []byte, scope string, offset int) string {
	data := []byte(encoded(offset))
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("mcp-page/" + scope + "/"))
	mac.Write(data)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(data))
}
func mcpTx(row M, detail bool) M {
	out := subset(row, "revision tx_type amount happened_at note category_name category_id account_name account_id from_account_name from_account_id to_account_name to_account_id tags tag_ids currency_code native_amount exclude_from_stats exclude_from_budget created_by_user_id last_edited_by_user_id ledger_id")
	out["sync_id"] = row["id"]
	out["currency_code"] = cmp.Or(textValue(row["currency_code"]), textValue(row["ledger_currency"]))
	out["tags"] = textValue(row["tags"])
	if out["tag_ids"] == nil {
		out["tag_ids"] = []string{}
	}
	if detail {
		out["ledger"] = row["ledger_name"]
		out["attachments"] = row["attachments"]
		if out["attachments"] == nil {
			out["attachments"] = []M{}
		}
	}
	return out
}
func listTransactionsTool(s *server, u session, b queryArgs) (any, error) {
	require(slices.Contains([]string{"", "expense", "income", "transfer"}, b.Kind), 422)
	loc := mcpZone(b.Zone)
	ids := b.Categories
	if len(ids) == 0 && b.CategoryID != "" {
		ids = []string{b.CategoryID}
	}
	f := store.Filter{Workspace: store.Workspace{User: u.uid}, MCPOrder: true, Type: b.Kind, Account: b.Account, AccountID: b.AccountID, Tag: b.Tag, Text: strings.TrimSpace(b.Query), CategoryName: b.Category, CategoryIDs: ids, Children: !b.Direct && (b.Children == nil || *b.Children), SkipExcluded: b.Excluded != nil && !*b.Excluded, Min: b.Min, Max: b.Max, Start: boundary(b.Start, loc, false), End: boundary(b.End, loc, true)}
	limit := 50
	if b.Limit != nil {
		limit = max(1, min(200, *b.Limit))
	}
	var out M
	s.view(func(t *store.Tx) {
		if b.Ledger == "" && len(catalog(t, u.uid)) == 0 {
			out = M{"items": []M{}, "total": 0}
			return
		}
		l := selectBook(t, u.uid, b.Ledger, false)
		f.Ledger = l.external
		revision := bookRevision(t, l)
		scope := digest(encoded([]any{f, l.id, l.owner, l.role, revision}))
		offset := 0
		if b.Cursor != "" {
			raw, e := base64.RawURLEncoding.DecodeString(b.Cursor)
			require(e == nil && len(raw) > sha256.Size && json.Unmarshal(raw[:len(raw)-sha256.Size], &offset) == nil && offset > 0 && hmac.Equal([]byte(pageToken(s.key, scope, offset)), []byte(b.Cursor)), 422)
		}
		total, e := t.WorkspaceTotal(f)
		check(e)
		items := []M{}
		check(t.WorkspaceTransactions(f, limit, offset, func(row M) error { items = append(items, mcpTx(row, false)); return nil }))
		more := offset+len(items) < total
		out = M{"ledger": l.name, "ledger_id": l.external, "currency": l.currency, "revision": revision, "items": items, "total": total, "has_more": more, "next_cursor": nil}
		if more {
			out["next_cursor"] = pageToken(s.key, scope, offset+len(items))
		}
	})
	return out, nil
}
