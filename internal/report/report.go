// Package report aggregates ledger projections without retaining transactions.
package report

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"
)

type Row struct {
	Owner, Kind, Category, CategoryID, CategoryKind, Account, From, To string
	Amount, Native                                                     float64
	At                                                                 time.Time
}
type Category struct{ ID, Name, Parent string }
type CategoryKey struct{ Owner, Kind, Key string }
type Categories map[CategoryKey]Category

type Series struct {
	Bucket  string  `json:"bucket"`
	Income  float64 `json:"income"`
	Expense float64 `json:"expense"`
	Balance float64 `json:"balance"`
}
type Summary struct {
	Count   int        `json:"transaction_count"`
	Income  float64    `json:"income_total"`
	Expense float64    `json:"expense_total"`
	Balance float64    `json:"balance"`
	Days    int        `json:"distinct_days"`
	First   *time.Time `json:"first_tx_at"`
	Last    *time.Time `json:"last_tx_at"`
}
type Sub struct {
	ID    *string `json:"category_id"`
	Name  string  `json:"category_name"`
	Total float64 `json:"total"`
	Count int     `json:"tx_count"`
}
type Rank struct {
	Sub
	Direct      float64 `json:"direct_total"`
	DirectCount int     `json:"direct_tx_count"`
	Children    []*Sub  `json:"sub_categories"`
	subs        map[string]*Sub
}
type Analytics struct {
	Summary   Summary   `json:"summary"`
	Series    []*Series `json:"series"`
	Ranks     []*Rank   `json:"category_ranks"`
	Anomalies []Anomaly `json:"anomaly_months"`
	Range     Period    `json:"range"`
}
type Period struct {
	Scope    string         `json:"scope"`
	Metric   string         `json:"metric"`
	Label    *string        `json:"period"`
	Start    *time.Time     `json:"start_at"`
	End      *time.Time     `json:"end_at"`
	Location *time.Location `json:"-"`
	Day      int            `json:"-"`
}
type Builder struct {
	Analytics
	categories Categories
	days       map[string]bool
	slots      map[string]*Series
	groups     map[CategoryKey]*Rank
	expenses   map[string]map[string]float64
}

func New(p Period, c Categories) *Builder {
	return &Builder{Analytics: Analytics{Range: p, Series: []*Series{}, Ranks: []*Rank{}, Anomalies: []Anomaly{}}, categories: c, days: map[string]bool{}, slots: map[string]*Series{}, groups: map[CategoryKey]*Rank{}, expenses: map[string]map[string]float64{}}
}
func sub(c Category) Sub {
	s := Sub{Name: cmp.Or(strings.TrimSpace(c.Name), "Uncategorized")}
	if c.ID != "" {
		s.ID = &c.ID
	}
	return s
}
func (b *Builder) Add(r Row) {
	p := b.Range
	if p.Start != nil && (r.At.Before(*p.Start) || !r.At.Before(p.End.Add(time.Second))) {
		return
	}
	local := r.At.In(p.Location)
	day := local.Format(time.DateOnly)
	b.days[day] = true
	s := &b.Summary
	s.Count++
	if s.First == nil || r.At.Before(*s.First) {
		at := r.At
		s.First = &at
	}
	if s.Last == nil || r.At.After(*s.Last) {
		at := r.At
		s.Last = &at
	}
	key := day
	if p.Scope != "month" {
		if local.Day() < p.Day {
			local = local.AddDate(0, 0, -local.Day())
		}
		key = local.Format("2006-01")
	}
	slot := b.slots[key]
	if slot == nil {
		slot = &Series{Bucket: key}
		b.slots[key] = slot
	}
	switch r.Kind {
	case "expense":
		s.Expense += r.Native
		slot.Expense += r.Native
	case "income":
		s.Income += r.Native
		slot.Income += r.Native
	default:
		return
	}
	slot.Balance = slot.Income - slot.Expense
	cat, ok := b.categories[CategoryKey{r.Owner, "", r.CategoryID}]
	if !ok {
		cat, ok = b.categories[CategoryKey{r.Owner, cmp.Or(r.CategoryKind, r.Kind), r.Category}]
	}
	if !ok {
		cat = Category{ID: strings.TrimSpace(r.CategoryID), Name: r.Category}
	}
	parent, child := b.categories[CategoryKey{r.Owner, "", cat.Parent}]
	if !child {
		parent = cat
	}
	top := sub(parent)
	if r.Kind == "expense" && p.Scope == "year" {
		if b.expenses[key] == nil {
			b.expenses[key] = map[string]float64{}
		}
		b.expenses[key][top.Name] += r.Native
	}
	if p.Metric != r.Kind {
		return
	}
	k := CategoryKey{r.Owner, r.Kind, cmp.Or(parent.ID, "name:"+top.Name)}
	rank := b.groups[k]
	if rank == nil {
		rank = &Rank{Sub: top, Children: []*Sub{}, subs: map[string]*Sub{}}
		b.groups[k] = rank
	}
	rank.Total += r.Native
	rank.Count++
	if !child {
		rank.Direct += r.Native
		rank.DirectCount++
		return
	}
	item := rank.subs[cat.ID]
	if item == nil {
		v := sub(cat)
		item = &v
		rank.subs[cat.ID] = item
	}
	item.Count++
	item.Total += r.Native
}
func compare(a, b Sub) int { return cmp.Or(cmp.Compare(b.Total, a.Total), cmp.Compare(a.Name, b.Name)) }
func (b *Builder) Finish() Analytics {
	b.Summary.Days = len(b.days)
	b.Summary.Balance = b.Summary.Income - b.Summary.Expense
	for _, k := range slices.Sorted(maps.Keys(b.slots)) {
		b.Series = append(b.Series, b.slots[k])
	}
	for _, r := range b.groups {
		if r.Total <= 0 {
			continue
		}
		for _, v := range r.subs {
			if v.Total > 0 {
				r.Children = append(r.Children, v)
			}
		}
		slices.SortFunc(r.Children, func(x, y *Sub) int { return compare(*x, *y) })
		b.Ranks = append(b.Ranks, r)
	}
	slices.SortFunc(b.Ranks, func(x, y *Rank) int { return compare(x.Sub, y.Sub) })
	if b.Range.Scope == "year" {
		b.Anomalies = anomalies(b.Series, b.expenses)
	}
	return b.Analytics
}

type Attribution struct {
	Name       string   `json:"category_name"`
	Amount     float64  `json:"amount"`
	Median     float64  `json:"median_others"`
	Multiplier *float64 `json:"multiplier"`
}
type Anomaly struct {
	Bucket    string        `json:"bucket"`
	Expense   float64       `json:"expense"`
	Baseline  float64       `json:"baseline"`
	Deviation float64       `json:"deviation_pct"`
	Causes    []Attribution `json:"top_attributions"`
}

func median(v []float64) float64 { slices.Sort(v); return (v[len(v)/2] + v[(len(v)-1)/2]) / 2 }
func anomalies(series []*Series, expenses map[string]map[string]float64) []Anomaly {
	out := []Anomaly{}
	var amounts []float64
	for _, s := range series {
		if s.Expense > 0 {
			amounts = append(amounts, s.Expense)
		}
	}
	if len(amounts) < 3 {
		return out
	}
	base := median(amounts)
	for _, s := range series {
		if s.Expense <= base*1.2 || s.Expense-base <= 200 {
			continue
		}
		a := Anomaly{s.Bucket, s.Expense, base, (s.Expense - base) / base, []Attribution{}}
		for name, amount := range expenses[s.Bucket] {
			var others []float64
			for _, v := range series {
				if v.Expense > 0 && v != s {
					others = append(others, expenses[v.Bucket][name])
				}
			}
			m := median(others)
			if amount <= m {
				continue
			}
			x := Attribution{Name: name, Amount: amount, Median: m}
			if m > 0 {
				x.Multiplier = new(amount / m)
			}
			a.Causes = append(a.Causes, x)
		}
		slices.SortFunc(a.Causes, func(x, y Attribution) int {
			return cmp.Or(cmp.Compare(y.Amount-y.Median, x.Amount-x.Median), cmp.Compare(x.Name, y.Name))
		})
		a.Causes = a.Causes[:min(2, len(a.Causes))]
		out = append(out, a)
	}
	slices.SortFunc(out, func(x, y Anomaly) int { return cmp.Compare(y.Expense, x.Expense) })
	return out
}
