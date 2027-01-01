package report

import (
	"testing"
	"time"
)

func TestAnnualBoundaries(t *testing.T) {
	loc := time.FixedZone("Test", 8*3600)
	y := NewYear(2024, 5, loc, "CNY", time.Date(2026, 1, 1, 0, 0, 0, 0, loc))
	add := func(day string, amount float64, missing bool) {
		at, e := time.Parse(time.RFC3339, day)
		if e != nil || y.Add(at, true, amount, missing, "Food") != nil {
			t.Fatal(day)
		}
	}
	add("2024-01-04T15:59:59Z", 5, false)
	add("2024-01-04T16:00:00Z", 1.005, false)
	add("2025-01-04T15:59:59Z", 3, false)
	add("2025-01-04T16:00:00Z", 10, false)
	a := y.Result()
	if !a.Full || a.Entries != 2 || len(a.Days) != 366 || a.Totals[1] != "401" || a.Previous[1] != "500" || a.Months[11][1] != "300" || a.Hours[0] != 1 {
		t.Fatal(a)
	}
	add("2024-02-29T16:00:00Z", 42, true)
	a = y.Result()
	if a.Missing != 1 || a.Totals != nil || a.Months != nil || len(a.Groups) != 0 || a.Previous != nil {
		t.Fatal(a)
	}
}
