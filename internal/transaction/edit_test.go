package transaction

import "testing"

func TestPatch(t *testing.T) {
	if len(mobileNames) != len(Fields) {
		t.Fatal("field mapping mismatch")
	}
	v := map[string]any{"createdByUserId": "owner", "happenedAt": "2025-01-02T00:00:00Z", "type": "expense", "amount": 10.0, "note": "old", "excludeFromBudget": false, "excludeFromStats": false}
	if e := Apply(v, map[string]any{"created_by_user_id": "other", "note": nil}); e != nil || v["createdByUserId"] != "owner" || v["note"] != nil || v["amount"] != 10.0 {
		t.Fatal(v, e)
	}
	if Apply(v, map[string]any{"tags": []any{42}}) != ErrShape {
		t.Fatal("invalid tags")
	}
}
