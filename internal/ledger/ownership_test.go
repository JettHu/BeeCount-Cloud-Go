package ledger

import "testing"

type testBook struct {
	eligible, conflict, changed bool
	members                     []Member
}

func (*testBook) OwnedID(string, string) (string, error) { return "book", nil }
func (b *testBook) Eligible(string, string, string) (bool, bool, error) {
	return b.eligible, b.conflict, nil
}
func (b *testBook) Reassign(string, string, string) error    { b.changed = true; return nil }
func (b *testBook) Members(string, string) ([]Member, error) { return b.members, nil }

func TestChangeOwner(t *testing.T) {
	for _, tc := range []struct {
		target             string
		eligible, conflict bool
		want               error
	}{
		{"", true, false, ErrInvalid}, {" ", true, false, ErrEmpty}, {"old", true, false, ErrAlready}, {"new", false, false, ErrTarget}, {"new", true, true, ErrConflict},
	} {
		b := testBook{eligible: tc.eligible, conflict: tc.conflict}
		if _, e := ChangeOwner(&b, "external", "old", tc.target); e != tc.want || b.changed {
			t.Fatalf("case %+v: %v changed=%v", tc, e, b.changed)
		}
	}
	next := Member{ID: "new", Role: "owner"}
	old := Member{ID: "old", Role: "owner"}
	for _, members := range [][]Member{nil, {old}, {next, old}, {next}} {
		b := testBook{eligible: true, members: members}
		result, e := ChangeOwner(&b, "external", "old", " new ")
		if len(members) == 1 && members[0].ID == "new" {
			if e != nil || result.Next != "new" || result.ID != "book" {
				t.Fatal(result, e)
			}
		} else if e == nil {
			t.Fatal("failed to enforce single new owner")
		}
	}
}
