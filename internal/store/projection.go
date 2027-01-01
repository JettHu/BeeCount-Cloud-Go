package store

import (
	"database/sql"
	"encoding/json"
	"time"

	"github.com/JettHu/BeeCount-Cloud-Go/internal/transaction"
)

const TransactionColumns = "sync_id,tx_type,amount,happened_at,note,category_sync_id,category_name,category_kind,account_sync_id,account_name,from_account_sync_id,from_account_name,to_account_sync_id,to_account_name,tags_csv,tag_sync_ids_json,attachments_json,tx_index,created_by_user_id,last_edited_by_user_id,exclude_from_stats,exclude_from_budget,currency_code,native_amount"

// Reuse scan destinations per query. Only materialize returned snapshot fields.
type projectionScanner struct {
	vals [len(transaction.Fields)]any
	ptrs [len(transaction.Fields)]any
}

func newScanner() *projectionScanner {
	s := new(projectionScanner)
	for i := range s.vals {
		s.ptrs[i] = &s.vals[i]
	}
	return s
}
func (s *projectionScanner) read(row interface{ Scan(...any) error }, compact bool) error {
	if err := row.Scan(s.ptrs[:]...); err != nil {
		return err
	}
	for i, k := range transaction.Fields {
		v := s.vals[i]
		if k == "happenedAt" {
			if text, ok := v.(string); ok {
				if at, e := time.Parse(time.RFC3339Nano, text); e == nil {
					v = at.UTC().Format("2006-01-02T15:04:05.999999999-07:00")
				}
			}
		}
		if k == "tagIds" || k == "attachments" {
			if s, ok := v.(string); ok {
				if err := json.Unmarshal([]byte(s), &v); err != nil {
					return err
				}
			}
		}
		if compact {
			if v == nil || (v == "" && k != "note") || (k == "txIndex" && v == int64(0)) || k == "updatedByUserId" {
				s.vals[i] = nil
				continue
			}
			if a, ok := v.([]any); ok && len(a) == 0 {
				s.vals[i] = nil
				continue
			}
		}
		s.vals[i] = v
	}
	return nil
}
func (s *projectionScanner) fields() map[string]any {
	m := make(map[string]any, len(transaction.Fields))
	for i, k := range transaction.Fields {
		m[k] = s.vals[i]
	}
	return m
}
func (t *Tx) Transaction(lid, key string) (map[string]any, error) {
	s := newScanner()
	err := s.read(t.QueryRow("SELECT "+TransactionColumns+" FROM read_tx_projection WHERE ledger_id=? AND sync_id=?", lid, key), false)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.fields(), nil
}
func (t *Tx) WalkTransactions(lid string, visit func(map[string]any) error) error {
	return t.walkProjection(lid, false, func(s *projectionScanner) error { return visit(s.fields()) })
}

// Keep the SQL column order aligned with transaction.Fields. A nil interface
// omits a compact field, while false, zero and an empty note remain present.
// Reuse the row to avoid allocating and sorting a map for every transaction.
type snapshotRow struct {
	SyncId            any `json:"syncId,omitempty"`
	Type              any `json:"type,omitempty"`
	Amount            any `json:"amount,omitempty"`
	HappenedAt        any `json:"happenedAt,omitempty"`
	Note              any `json:"note,omitempty"`
	CategoryId        any `json:"categoryId,omitempty"`
	CategoryName      any `json:"categoryName,omitempty"`
	CategoryKind      any `json:"categoryKind,omitempty"`
	AccountId         any `json:"accountId,omitempty"`
	AccountName       any `json:"accountName,omitempty"`
	FromAccountId     any `json:"fromAccountId,omitempty"`
	FromAccountName   any `json:"fromAccountName,omitempty"`
	ToAccountId       any `json:"toAccountId,omitempty"`
	ToAccountName     any `json:"toAccountName,omitempty"`
	Tags              any `json:"tags,omitempty"`
	TagIds            any `json:"tagIds,omitempty"`
	Attachments       any `json:"attachments,omitempty"`
	TxIndex           any `json:"txIndex,omitempty"`
	CreatedByUserId   any `json:"createdByUserId,omitempty"`
	UpdatedByUserId   any `json:"updatedByUserId,omitempty"`
	ExcludeFromStats  any `json:"excludeFromStats,omitempty"`
	ExcludeFromBudget any `json:"excludeFromBudget,omitempty"`
	CurrencyCode      any `json:"currencyCode,omitempty"`
	NativeAmount      any `json:"nativeAmount,omitempty"`
}

func (t *Tx) WalkSnapshot(lid string, visit func([]byte) error) error {
	var row snapshotRow
	return t.walkProjection(lid, true, func(s *projectionScanner) error {
		v := &s.vals
		row = snapshotRow{v[0], v[1], v[2], v[3], v[4], v[5], v[6], v[7], v[8], v[9], v[10], v[11], v[12], v[13], v[14], v[15], v[16], v[17], v[18], v[19], v[20], v[21], v[22], v[23]}
		raw, err := json.Marshal(&row)
		if err != nil {
			return err
		}
		return visit(raw)
	})
}
func (t *Tx) walkProjection(lid string, compact bool, visit func(*projectionScanner) error) error {
	rows, e := t.Query("SELECT "+TransactionColumns+" FROM read_tx_projection WHERE ledger_id=? ORDER BY happened_at DESC,tx_index DESC,sync_id", lid)
	if e != nil {
		return e
	}
	defer rows.Close()
	scanner := newScanner()
	for rows.Next() {
		if err := scanner.read(rows, compact); err != nil {
			return err
		}
		if err := visit(scanner); err != nil {
			return err
		}
	}
	return rows.Err()
}
