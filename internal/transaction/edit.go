package transaction

import (
	"errors"
	"strings"
	"time"
)

var ErrShape = errors.New("invalid transaction field")
var ErrValue = errors.New("invalid transaction value")

const MobileFields = "id,tx_type,amount,happened_at,note,category_id,category_name,category_kind,account_id,account_name,from_account_id,from_account_name,to_account_id,to_account_name,tags,tag_ids,attachments,tx_index,created_by_user_id,updated_by_user_id,exclude_from_stats,exclude_from_budget,currency_code,native_amount"

var mobileNames = strings.Split(MobileFields, ",")
var Fields = [...]string{"syncId", "type", "amount", "happenedAt", "note", "categoryId", "categoryName", "categoryKind", "accountId", "accountName", "fromAccountId", "fromAccountName", "toAccountId", "toAccountName", "tags", "tagIds", "attachments", "txIndex", "createdByUserId", "updatedByUserId", "excludeFromStats", "excludeFromBudget", "currencyCode", "nativeAmount"}

func Valid(m map[string]any) bool {
	a, ok := m["amount"].(float64)
	at, _ := m["happenedAt"].(string)
	_, e := time.Parse(time.RFC3339Nano, at)
	if e != nil { // Dart's local DateTime.toIso8601String omits the offset.
		_, e = time.Parse("2006-01-02T15:04:05", at)
	}
	return e == nil && ok && a > 0 && (m["type"] == "expense" || m["type"] == "income" || m["type"] == "transfer")
}

// Apply merges a sparse REST patch into a transaction owned by the caller.
// Explicit null and absent fields have different meanings on the wire.
func Apply(p, patch map[string]any) error {
	for i, k := range mobileNames {
		if v, ok := patch[k]; ok && i != 0 && k != "created_by_user_id" && k != "updated_by_user_id" && k != "tx_index" {
			p[Fields[i]] = v
		}
	}
	if tags, ok := p["tags"].([]string); ok {
		p["tags"] = strings.Join(tags, ",")
	}
	if tags, ok := p["tags"].([]any); ok {
		var names []string
		for _, tag := range tags {
			name, valid := tag.(string)
			if !valid {
				return ErrShape
			}
			names = append(names, name)
		}
		p["tags"] = strings.Join(names, ",")
	}
	for _, k := range []string{"excludeFromBudget", "excludeFromStats"} {
		_, ok := p[k].(bool)
		if !ok {
			return ErrShape
		}
	}
	if !Valid(p) {
		return ErrValue
	}
	if p["type"] == "transfer" {
		p["accountId"], p["accountName"] = nil, nil
	} else {
		for _, k := range []string{"fromAccountId", "fromAccountName", "toAccountId", "toAccountName"} {
			delete(p, k)
		}
	}
	return nil
}
