package schedule

import (
	"testing"
	"time"
)

func TestMonthEnd(t *testing.T) {
	c := Calendar{Anchor: time.Date(2024, 1, 31, 8, 0, 0, 0, time.UTC), Frequency: "monthly", Interval: 1, Day: 31}
	got := c.Preview(0)
	if len(got) != 5 || got[1] != "2024-02-29T08:00:00Z" || got[2] != "2024-03-31T08:00:00Z" {
		t.Fatal(got)
	}
}
func TestRepeatedHour(t *testing.T) {
	loc, e := time.LoadLocation("America/New_York")
	if e != nil {
		t.Fatal(e)
	}
	c := Calendar{Anchor: time.Date(2025, 11, 1, 1, 30, 0, 0, loc), Frequency: "daily", Interval: 1}
	for policy, want := range map[string]string{"skip": "2025-11-03T01:30:00-05:00", "first": "2025-11-02T01:30:00-04:00", "second": "2025-11-02T01:30:00-05:00"} {
		c.Policy = policy
		_, got := c.Next(1, time.Time{})
		if got.Format(time.RFC3339) != want {
			t.Fatal(policy, got)
		}
	}
}
