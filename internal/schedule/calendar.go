package schedule

import "time"

type Calendar struct {
	Anchor, End                   time.Time
	Frequency, Policy             string
	Interval, Month, Day, Weekday int
}

// Calculate each date from the original anchor. February must not permanently
// move a bill due on the 31st to the 28th.
func (c Calendar) occurrence(index int) (time.Time, bool) {
	a := c.Anchor
	loc := a.Location()
	step := index * c.Interval
	day := time.Date(a.Year(), a.Month(), a.Day(), 12, 0, 0, 0, loc)
	switch c.Frequency {
	case "daily":
		day = day.AddDate(0, 0, step)
	case "weekly":
		day = day.AddDate(0, 0, 7*step+(c.Weekday-int(a.Weekday())+7)%7)
	case "monthly", "yearly":
		y, m := a.Year(), a.Month()+time.Month(step)
		if c.Frequency == "yearly" {
			y, m = a.Year()+step, time.Month(c.Month)
		}
		last := time.Date(y, m+1, 0, 12, 0, 0, 0, loc)
		day = time.Date(y, m, min(last.Day(), c.Day), 12, 0, 0, 0, loc)
	}
	// Both possible offsets are checked for local times in a DST fold.
	wall := time.Date(day.Year(), day.Month(), day.Day(), a.Hour(), a.Minute(), a.Second(), a.Nanosecond(), time.UTC)
	var candidates []time.Time
	for _, h := range []int{-24, 24} {
		_, off := day.Add(time.Duration(h) * time.Hour).Zone()
		d := wall.Add(-time.Duration(off) * time.Second).In(loc)
		_, actual := d.Zone()
		if off == actual && (len(candidates) == 0 || !d.Equal(candidates[0])) {
			candidates = append(candidates, d)
		}
	}
	if len(candidates) == 0 || len(candidates) == 2 && c.Policy == "skip" {
		return time.Time{}, true
	}
	d := candidates[0]
	if len(candidates) == 2 && c.Policy == "second" {
		d = candidates[1]
	}
	if d.Before(a) {
		return time.Time{}, true
	}
	return d, c.End.IsZero() || !d.After(c.End)
}
func (c Calendar) Next(i int, from time.Time) (int, time.Time) {
	for ; i < 100000; i++ {
		d, ok := c.occurrence(i)
		if !ok || d.Year() > 9999 {
			break
		}
		if !d.IsZero() && !d.Before(from) {
			return i, d
		}
	}
	return i, time.Time{}
}
func (c Calendar) Preview(i int) []string {
	dates := []string{}
	for len(dates) < 5 {
		j, d := c.Next(i, time.Time{})
		if d.IsZero() {
			break
		}
		dates = append(dates, d.Format(time.RFC3339))
		i = j + 1
	}
	return dates
}
