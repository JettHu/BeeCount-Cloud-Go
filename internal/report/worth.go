package report

import "time"

type Account struct {
	Balance, Rate float64
	Liability     bool
	Currency      string
}
type Month struct {
	Bucket string  `json:"bucket"`
	Net    float64 `json:"net_worth"`
	Assets float64 `json:"assets"`
	Debts  float64 `json:"liabilities"`
}
type History struct {
	Series   []Month `json:"series"`
	Multi    bool    `json:"multi_currency"`
	accounts map[string]*Account
	month    time.Time
	loc      *time.Location
	current  Month
}

func NewHistory(accounts map[string]*Account, loc *time.Location) *History {
	h := &History{accounts: accounts, loc: loc, Series: []Month{}}
	currencies := map[string]bool{}
	for _, a := range accounts {
		currencies[a.Currency] = true
		h.adjust(a, a.Balance)
	}
	h.Multi = len(currencies) > 1
	return h
}
func (h *History) adjust(a *Account, amount float64) {
	if a.Liability && a.Balance <= 0 {
		h.current.Debts += amount * a.Rate
	} else {
		h.current.Assets += amount * a.Rate
	}
}
func (h *History) apply(key string, amount float64) {
	if a := h.accounts[key]; a != nil {
		h.adjust(a, -a.Balance)
		a.Balance += amount
		h.adjust(a, a.Balance)
	}
}
func (h *History) advance(at time.Time) {
	local := at.In(h.loc)
	target := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, h.loc)
	if h.month.IsZero() {
		h.month = target
	}
	for h.month.Before(target) {
		h.appendMonth()
		h.month = h.month.AddDate(0, 1, 0)
	}
}
func (h *History) appendMonth() {
	h.current.Bucket = h.month.Format("2006-01")
	h.current.Net = h.current.Assets + h.current.Debts
	h.Series = append(h.Series, h.current)
}

// Rows must be supplied in chronological order.
func (h *History) Add(r Row) {
	h.advance(r.At)
	switch r.Kind {
	case "income":
		h.apply(r.Account, r.Amount)
	case "expense":
		h.apply(r.Account, -r.Amount)
	case "transfer":
		from := r.From
		if from == "" {
			from = r.Account
		}
		h.apply(from, -r.Amount)
		h.apply(r.To, r.Amount)
	}
}
func (h *History) Finish(now time.Time) {
	if h.month.IsZero() {
		if len(h.accounts) == 0 {
			return
		}
		h.advance(time.Date(now.UTC().Year(), now.UTC().Month(), 1, 0, 0, 0, 0, h.loc))
	}
	h.advance(now)
	h.appendMonth()
}
