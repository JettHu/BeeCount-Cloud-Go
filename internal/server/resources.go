package server

import (
	"github.com/JettHu/BeeCount-Cloud-Go/internal/feed"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"strings"
)

// Only static names from this table are allowed to become SQL identifiers.
type resource struct{ table, columns, keys string }

var resources = map[string]resource{
	"exchange_rate_override": {"manual_rates", "base_currency,quote_currency,rate,updated_at", "baseCurrency,quoteCurrency,rate,updatedAt"},
	"tag":                    {"user_tag_projection", "name,color", "name,color"},
	"account":                {"user_account_projection", "name,account_type,currency,initial_balance,note,credit_limit,billing_day,payment_due_day,bank_name,card_last_four,hidden,exclude_from_total,billing_day_rule", "name,type,currency,initialBalance,note,creditLimit,billingDay,paymentDueDay,bankName,cardLastFour,hidden,excludeFromTotal,billingDayRule"},
	"category":               {"user_category_projection", "name,kind,level,sort_order,icon,icon_type,custom_icon_path,icon_cloud_file_id,icon_cloud_sha256,parent_name,parent_sync_id", "name,kind,level,sortOrder,icon,iconType,customIconPath,iconCloudFileId,iconCloudSha256,parentName,parentSyncId"},
}

func storeResource(t *store.Tx, user string, d delta, p M, n int64) {
	spec := resources[d.Entity]
	if d.Action == "delete" {
		exec(t, "DELETE FROM "+spec.table+" WHERE user_id=? AND sync_id=?", user, d.ID)
		return
	}
	columns := []string{"user_id", "sync_id", "source_change_id"}
	args := []any{user, d.ID, n}
	updates := []string{"source_change_id=excluded.source_change_id"}
	keys := strings.Split(spec.keys, ",")
	for i, col := range strings.Split(spec.columns, ",") {
		v, ok := p[keys[i]]
		if !ok {
			v, ok = p[col]
		}
		if !ok {
			continue
		}
		if col == "billing_day_rule" && v != "current_cycle" && v != "next_cycle" {
			v = nil
		}
		columns = append(columns, col)
		args = append(args, v)
		updates = append(updates, col+"=excluded."+col)
	}
	exec(t, "INSERT INTO "+spec.table+"("+strings.Join(columns, ",")+") VALUES(?"+strings.Repeat(",?", len(args)-1)+") ON CONFLICT(user_id,sync_id) DO UPDATE SET "+strings.Join(updates, ","), args...)
}
func resourceItems(t *store.Tx, kind string, l ledger) []M {
	spec := resources[kind]
	rows, e := t.Query("SELECT sync_id,"+spec.columns+" FROM "+spec.table+" WHERE user_id=? ORDER BY rowid", l.owner)
	check(e)
	defer rows.Close()
	keys := strings.Split("syncId,"+spec.keys, ",")
	out := []M{}
	for rows.Next() {
		vals := make([]any, len(keys))
		ptrs := make([]any, len(keys))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		check(rows.Scan(ptrs...))
		m := M{}
		for i, k := range keys {
			v := vals[i]
			if v == nil {
				continue
			}
			if k == "hidden" || k == "excludeFromTotal" {
				v = v != int64(0)
			}
			m[k] = v
		}
		if kind == "account" && l.role != "owner" {
			feed.RedactAccount(m)
		}
		out = append(out, m)
	}
	check(rows.Err())
	return out
}
func (s *server) ledgers(u session) []M {
	rows, e := s.reads.QueryContext(s.ctx, "SELECT l.external_id,m.role,c.updated_at,(SELECT count(*) FROM read_tx_projection p WHERE p.ledger_id=l.id) FROM ledgers l JOIN ledger_members m ON m.ledger_id=l.id JOIN sync_changes c ON c.change_id=(SELECT max(change_id) FROM sync_changes WHERE ledger_id=l.id) WHERE m.user_id=? ORDER BY l.created_at DESC", u.uid)
	check(e)
	defer rows.Close()
	out := []M{}
	for rows.Next() {
		var external, stamp, role string
		var count int
		check(rows.Scan(&external, &role, &stamp, &count))
		out = append(out, M{"ledger_id": external, "path": external, "updated_at": stamp, "size": 512 + 300*count, "metadata": M{"source": "lazy_rebuild"}, "role": role})
	}
	check(rows.Err())
	return out
}
