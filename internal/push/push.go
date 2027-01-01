// Package push implements sync conflict resolution and response accounting.
package push

import "time"

type Delta struct {
	LocalWrite bool           `json:"-"`
	Ledger     string         `json:"ledger_id"`
	Entity     string         `json:"entity_type"`
	ID         string         `json:"entity_sync_id"`
	Action     string         `json:"action"`
	Payload    map[string]any `json:"payload"`
	Updated    string         `json:"updated_at"`
	Op         string         `json:"operation_id"`
	Fields     []string       `json:"changed_fields"`
	Restore    *int64         `json:"restore_after_change_id"`
	Scope      string         `json:"scope"`
}
type Change struct {
	ID      int64          `json:"change_id"`
	Ledger  *string        `json:"ledger_id"`
	Entity  string         `json:"entity_type"`
	Key     string         `json:"entity_sync_id"`
	Action  string         `json:"action"`
	Payload map[string]any `json:"payload"`
	Updated string         `json:"updated_at"`
	Device  *string        `json:"updated_by_device_id"`
	Scope   string         `json:"scope"`
}
type Receipt struct {
	Status string  `json:"status"`
	ID     *int64  `json:"change_id"`
	Reason *string `json:"reason"`
	Winner *Change `json:"winner"`
}

type Sample struct {
	Reason   *string `json:"reason"`
	Ledger   string  `json:"ledgerId"`
	Entity   string  `json:"entityType"`
	Key      string  `json:"entitySyncId"`
	Existing *int64  `json:"existingChangeId"`
}
type Batch struct {
	Results   []Receipt `json:"results"`
	Accepted  int       `json:"accepted"`
	Rejected  int       `json:"rejected"`
	Conflicts int       `json:"conflict_count"`
	Samples   []Sample  `json:"conflict_samples"`
	Cursor    int64     `json:"server_cursor"`
	Timestamp string    `json:"server_timestamp"`
}

func NewBatch(results bool) *Batch {
	b := &Batch{Samples: []Sample{}}
	if results {
		b.Results = []Receipt{}
	}
	return b
}
func (b *Batch) Record(d Delta, r Receipt) {
	if r.Status == "accepted" {
		b.Accepted++
	} else {
		b.Rejected++
	}
	if r.Status == "conflict" {
		b.Conflicts++
		if len(b.Samples) < 20 {
			b.Samples = append(b.Samples, Sample{r.Reason, d.Ledger, d.Entity, d.ID, r.ID})
		}
	}
	if b.Results != nil {
		b.Results = append(b.Results, r)
	}
}
func reject(reason string) Receipt { return Receipt{Status: "rejected", Reason: &reason} }

// Decide is called after operation replay and move-retirement checks. A nil
// receipt allows the write. Materialize the winner only when the client needs it.
func Decide(d Delta, last *Change, incoming time.Time, device string, winner func() *Change) (*Receipt, error) {
	if d.Restore != nil && (last == nil || last.Action != "delete" || last.ID != *d.Restore || d.Action != "upsert") {
		r := reject("restore_version_mismatch")
		if last != nil {
			r.ID = &last.ID
			r.Winner = winner()
		}
		return &r, nil
	}
	if last != nil {
		old, e := time.Parse(time.RFC3339Nano, last.Updated)
		if e != nil {
			return nil, e
		}
		prev := ""
		if last.Device != nil {
			prev = *last.Device
		}
		reason := ""
		if last.Action == "delete" && d.Action == "upsert" && (d.Restore == nil || d.Payload["restoredSnapshot"] == true) {
			reason = "entity_deleted"
			if d.Payload["restoredSnapshot"] == true {
				reason = "restore_deleted_transaction"
			}
		} else if old.After(incoming) || (old.Equal(incoming) && prev > device) {
			reason = "lww_rejected_older_change"
		}
		if reason != "" {
			return &Receipt{"conflict", &last.ID, &reason, winner()}, nil
		}
		if !d.LocalWrite && d.Op == "" && d.Fields == nil && d.Restore == nil && prev == device && old.Equal(incoming) {
			return &Receipt{Status: "accepted", ID: &last.ID}, nil
		}
	}
	return nil, nil
}
