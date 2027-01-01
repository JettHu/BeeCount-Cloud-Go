package push

import (
	"encoding/json"
	"testing"
	"time"
)

func TestDecision(t *testing.T) {
	prev := "phone"
	old := Change{ID: 3, Action: "upsert", Updated: "2026-01-02T00:00:00Z", Device: &prev}
	at, _ := time.Parse(time.RFC3339, old.Updated)
	winner := func() *Change { return &old }
	d := Delta{Action: "upsert"}
	r, e := Decide(d, &old, at, prev, winner)
	if e != nil || r.Status != "accepted" || *r.ID != 3 {
		t.Fatal(r, e)
	}
	d.LocalWrite = true
	if r, e = Decide(d, &old, at, prev, winner); r != nil || e != nil {
		t.Fatal(r, e)
	}
	var external Delta
	if e = json.Unmarshal([]byte(`{"LocalWrite":true}`), &external); e != nil || external.LocalWrite {
		t.Fatal(e, external)
	}
	old.Action = "delete"
	r, e = Decide(d, &old, at, prev, winner)
	if e != nil || *r.Reason != "entity_deleted" {
		t.Fatal(r, e)
	}
	d.Restore = &old.ID
	if r, e = Decide(d, &old, at, prev, winner); r != nil || e != nil {
		t.Fatal(r, e)
	}
}
func TestBatchCap(t *testing.T) {
	b := NewBatch(false)
	for range 30 {
		b.Record(Delta{}, Receipt{Status: "conflict"})
	}
	if b.Results != nil || b.Conflicts != 30 || b.Rejected != 30 || len(b.Samples) != 20 {
		t.Fatal(b)
	}
}
