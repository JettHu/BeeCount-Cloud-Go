package server

import (
	"cmp"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/fx"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/report"
	"github.com/JettHu/BeeCount-Cloud-Go/internal/store"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func period(q url.Values, loc *time.Location, day int, clock time.Time) (report.Period, error) {
	p := report.Period{Scope: cmp.Or(q.Get("scope"), "month"), Metric: cmp.Or(q.Get("metric"), "expense"), Location: loc, Day: day}
	if p.Metric != "income" && p.Metric != "expense" && p.Metric != "balance" {
		return p, problem(422)
	}
	if p.Scope == "all" {
		return p, nil
	}
	layout, months := "2006-01", 1
	if p.Scope == "year" {
		layout, months = "2006", 12
	} else if p.Scope != "month" {
		return p, problem(422)
	}
	label := strings.TrimSpace(q.Get("period"))
	if label == "" {
		local := clock.In(loc)
		if local.Day() < day {
			local = local.AddDate(0, 0, -local.Day())
		}
		label = local.Format(layout)
	}
	base, e := time.ParseInLocation(layout, label, loc)
	if e != nil || base.Year() < 1 || base.Year() >= 9999 {
		return p, problem(400)
	}
	start := base.AddDate(0, 0, day-1).UTC()
	end := base.AddDate(0, months, day-1).UTC().Add(-time.Second)
	p.Label = &label
	p.Start = &start
	p.End = &end
	return p, nil
}
func (q *request) report(worth bool) (any, error) {
	params := q.r.URL.Query()
	offset, e := strconv.Atoi(cmp.Or(params.Get("tz_offset_minutes"), "0"))
	if e != nil || offset < -720 || offset > 840 {
		return nil, problem(422)
	}
	loc := time.FixedZone("", offset*60)
	user, ext := q.u.uid, params.Get("ledger_id")
	var out any
	clock := time.Now()
	var quotes fx.Quote
	if worth && q.exchange.Enabled() {
		// Never wait for external I/O while occupying a SQLite connection.
		var base string
		if e = store.Within(q.ctx, q.reads, func(t *store.Tx) error {
			var err error
			base, err = t.MissingBase(user, ext)
			return err
		}); e != nil {
			return nil, e
		}
		if base != "" {
			quotes, _ = q.exchange.Get(q.ctx, base)
		}
	}
	e = store.Within(q.ctx, q.reads, func(t *store.Tx) error {
		if worth {
			accounts, e := t.Balances(user, ext, quotes)
			if e != nil {
				return e
			}
			history := report.NewHistory(accounts, loc)
			if e = t.Worth(user, ext, offset, history.Add); e != nil {
				return e
			}
			history.Finish(clock)
			out = history
			return nil
		}
		data, err := analytics(t, user, ext, params, loc, clock)
		out = data
		return err
	})
	return out, e
}
func analytics(t *store.Tx, user, ext string, params url.Values, loc *time.Location, clock time.Time) (report.Analytics, error) {
	day, e := t.ReportDay(user, ext)
	if e != nil {
		return report.Analytics{}, e
	}
	natural, e := strconv.ParseBool(cmp.Or(params.Get("natural_month"), "false"))
	if e != nil {
		return report.Analytics{}, problem(422)
	}
	if natural {
		day = 1
	}
	p, e := period(params, loc, day, clock)
	if e != nil {
		return report.Analytics{}, e
	}
	cats, e := t.Categories(user, ext)
	if e != nil {
		return report.Analytics{}, e
	}
	b := report.New(p, cats)
	if e = t.Analytics(user, ext, p, b.Add); e != nil {
		return report.Analytics{}, e
	}
	return b.Finish(), nil
}

func exchangeRates(q *request) (any, error) {
	base := q.r.URL.Query().Get("base")
	if !fx.Valid(base) {
		return nil, problem(422)
	}
	if !q.exchange.Enabled() {
		return nil, apiError{404, "exchange rate proxy disabled"}
	}
	rates, e := q.exchange.Get(q.ctx, base)
	if e != nil {
		if q.ctx.Err() != nil {
			return nil, q.ctx.Err()
		}
		return nil, apiError{503, "exchange rates unavailable"}
	}
	return rates, nil
}
