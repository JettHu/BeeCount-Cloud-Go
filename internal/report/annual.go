package report

import (
	"cmp"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// The API represents monetary totals as decimal strings in minor units.
type Annual struct {
	Schema     int           `json:"schema"`
	Year       int           `json:"year"`
	Zone       string        `json:"zone"`
	Currency   string        `json:"currency"`
	Source     string        `json:"source"`
	Digits     int           `json:"digits"`
	Start      string        `json:"start"`
	Through    string        `json:"through"`
	FirstDay   int           `json:"firstDay"`
	Full       bool          `json:"fullYear"`
	Missing    int           `json:"missing"`
	Days       []int         `json:"days"`
	Hours      [24]int       `json:"hours"`
	Active     int           `json:"active"`
	Entries    int           `json:"entries"`
	Incomes    int           `json:"incomeCount"`
	Expenses   int           `json:"expenseCount"`
	MonthDays  [12]int       `json:"monthlyDays"`
	MonthCount int           `json:"monthCount"`
	Months     [][2]string   `json:"months"`
	Groups     []AnnualGroup `json:"categories"`
	Totals     *[2]string    `json:"totals"`
	Previous   *[2]string    `json:"previous"`
}
type AnnualGroup struct {
	Name   string `json:"name"`
	Minor  string `json:"minor"`
	Count  int    `json:"count"`
	amount int64
}
type YearBuilder struct {
	Annual
	Begin, End, PriorEnd time.Time
	sums, prior          [2]int64
	monthly              [12][2]int64
	groups               map[string]*AnnualGroup
	hasPrior, badPrior   bool
}

func civilDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}
func NewYear(year, day int, zone *time.Location, currency string, clock time.Time) *YearBuilder {
	start := time.Date(year, 1, day, 0, 0, 0, 0, zone)
	stop := start.AddDate(1, 0, 0)
	end := clock.In(zone)
	if end.After(stop) {
		end = stop
	}
	prior := end.AddDate(-1, 0, 0)
	if prior.Month() != end.Month() {
		prior = prior.AddDate(0, 0, -1)
	}
	n := int(civilDay(stop).Sub(civilDay(start)) / (24 * time.Hour))
	a := Annual{Schema: 1, Year: year, Zone: zone.String(), Currency: currency, Source: "web", Digits: 2, FirstDay: day, Start: start.Format(time.DateOnly), Through: end.Add(-time.Microsecond).Format(time.DateOnly), Full: end.Equal(stop), Days: make([]int, n), Groups: []AnnualGroup{}}
	switch currency {
	case "BIF", "CLP", "DJF", "GNF", "ISK", "JPY", "KMF", "KRW", "PYG", "RWF", "UGX", "VND", "VUV", "XAF", "XOF", "XPF":
		a.Digits = 0
	case "BHD", "IQD", "JOD", "KWD", "LYD", "OMR", "TND":
		a.Digits = 3
	case "CLF", "UYW":
		a.Digits = 4
	}
	for m := start; m.Before(end); m = m.AddDate(0, 1, 0) {
		a.MonthCount++
	}
	return &YearBuilder{Annual: a, Begin: start, End: end, PriorEnd: prior, groups: map[string]*AnnualGroup{}}
}

var ErrAnnualAmount = errors.New("invalid annual amount")

// Round half up from the shortest decimal, avoiding binary rounding of 1.005.
func minorUnits(v float64, digits int) (int64, error) {
	if math.IsNaN(v) || v < 0 || v > 1e15 {
		return 0, ErrAnnualAmount
	}
	whole, frac, _ := strings.Cut(strconv.FormatFloat(math.Abs(v), 'f', -1, 64), ".")
	frac += "00000"
	n, e := strconv.ParseInt(whole+frac[:digits], 10, 64)
	if e != nil || n > 1<<52 {
		return 0, ErrAnnualAmount
	}
	if frac[digits] >= '5' {
		n++
	}
	return n, nil
}
func (y *YearBuilder) Add(at time.Time, expense bool, amount float64, missing bool, label string) error {
	local := at.In(y.Begin.Location())
	prior := local.Before(y.Begin)
	if prior && (local.Before(y.Begin.AddDate(-1, 0, 0)) || !local.Before(y.PriorEnd)) || !local.Before(y.End) {
		return nil
	}
	k := 0
	if expense {
		k = 1
	}
	if missing {
		amount = 0
	}
	n, e := minorUnits(amount, y.Digits)
	if e != nil {
		return e
	}
	if prior {
		y.hasPrior = true
		y.badPrior = y.badPrior || missing
		y.prior[k] += n
		if y.prior[k] > 1<<52 {
			return ErrAnnualAmount
		}
		return nil
	}
	i := (local.Year()-y.Year)*12 + int(local.Month()) - 1
	if local.Day() < y.FirstDay {
		i--
	}
	d := int(civilDay(local).Sub(civilDay(y.Begin)) / (24 * time.Hour))
	if y.Days[d] == 0 {
		y.Active++
		y.MonthDays[i]++
	}
	y.Days[d]++
	y.Entries++
	if missing {
		y.Missing++
	}
	y.sums[k] += n
	if y.sums[k] > 1<<52 {
		return ErrAnnualAmount
	}
	y.monthly[i][k] += n
	if !expense {
		y.Incomes++
		return nil
	}
	y.Expenses++
	y.Hours[local.Hour()]++
	name := cmp.Or(label, "未分类")
	if y.groups[name] == nil {
		y.groups[name] = &AnnualGroup{Name: name}
	}
	g := y.groups[name]
	g.Count++
	g.amount += n
	return nil
}
func (y *YearBuilder) Result() *Annual {
	if y.Entries == 0 {
		return nil
	}
	a := y.Annual
	if a.Missing != 0 {
		return &a
	}
	amounts := func(v [2]int64) *[2]string {
		return &[2]string{strconv.FormatInt(v[0], 10), strconv.FormatInt(v[1], 10)}
	}
	a.Totals = amounts(y.sums)
	if y.hasPrior && !y.badPrior {
		a.Previous = amounts(y.prior)
	}
	for _, v := range y.monthly {
		a.Months = append(a.Months, *amounts(v))
	}
	for _, v := range y.groups {
		a.Groups = append(a.Groups, *v)
	}
	slices.SortFunc(a.Groups, func(l, r AnnualGroup) int {
		return cmp.Or(cmp.Compare(r.amount, l.amount), strings.Compare(l.Name, r.Name))
	})
	if len(a.Groups) > 5 {
		tail := AnnualGroup{Name: "其余分类"}
		for _, g := range a.Groups[4:] {
			tail.Count += g.Count
			tail.amount += g.amount
		}
		a.Groups = append(a.Groups[:4], tail)
	}
	for i, g := range a.Groups {
		name := []rune(strings.TrimSpace(strings.Map(func(r rune) rune {
			if !unicode.IsPrint(r) {
				return -1
			}
			return r
		}, g.Name)))
		a.Groups[i].Name = cmp.Or(string(name[:min(len(name), 16)]), "未分类")
		a.Groups[i].Minor = strconv.FormatInt(g.amount, 10)
	}
	return &a
}
