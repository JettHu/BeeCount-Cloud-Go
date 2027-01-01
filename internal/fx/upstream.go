// Package fx retrieves public quotes. Providers see only the base currency.
package fx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var currency = regexp.MustCompile("^[A-Za-z]{3,8}$")

// Provider response keys also include short and numeric asset symbols.
// Only base codes enter the outbound request URL.
var asset = regexp.MustCompile("^[A-Za-z0-9]{1,24}$")

func Valid(code string) bool { return currency.MatchString(code) }

type Config struct {
	Enabled  bool
	TTL      time.Duration
	Upstream string
}

func Settings() (Config, error) {
	cfg := Config{Enabled: true, TTL: 12 * time.Hour, Upstream: strings.TrimRight(os.Getenv("EXCHANGE_RATE_UPSTREAM"), "/")}
	if v := os.Getenv("EXCHANGE_RATE_PROXY_ENABLED"); v != "" {
		enabled, e := strconv.ParseBool(v)
		if e != nil {
			return cfg, errors.New("invalid EXCHANGE_RATE_PROXY_ENABLED")
		}
		cfg.Enabled = enabled
	}
	if v := os.Getenv("EXCHANGE_RATE_CACHE_TTL_HOURS"); v != "" {
		hours, e := strconv.Atoi(v)
		if e != nil || hours < 1 || hours > 8760 {
			return cfg, errors.New("invalid EXCHANGE_RATE_CACHE_TTL_HOURS")
		}
		cfg.TTL = time.Duration(hours) * time.Hour
	}
	if cfg.Upstream != "" {
		u, e := url.Parse(cfg.Upstream)
		if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || (u.Scheme != "https" && u.Scheme != "http") {
			return cfg, errors.New("invalid EXCHANGE_RATE_UPSTREAM")
		}
	}
	return cfg, nil
}

type Quote struct {
	Base    string            `json:"base"`
	Date    string            `json:"rate_date"`
	Source  string            `json:"source"`
	Fetched time.Time         `json:"fetched_at"`
	Stale   bool              `json:"stale"`
	Rates   map[string]string `json:"rates"`
}
type provider struct{ name, endpoint, field string }

func providers(custom, base string) []provider {
	path := "/v1/latest?base=" + base
	if custom != "" {
		return []provider{{"custom", custom + path, "rates"}}
	}
	lower := strings.ToLower(base)
	var result []provider
	for _, host := range []string{"fastly", "testingcf", "cdn"} {
		result = append(result, provider{"fawazahmed0", "https://" + host + ".jsdelivr.net/npm/@fawazahmed0/currency-api@latest/v1/currencies/" + lower + ".min.json", lower})
	}
	return append(result, provider{"frankfurter", "https://api.frankfurter.dev" + path, "rates"})
}

var unavailable = errors.New("exchange rates unavailable")

func fetch(ctx context.Context, c *http.Client, custom, base string) (Quote, error) {
	for _, p := range providers(custom, base) {
		if ctx.Err() != nil {
			break
		}
		attempt, cancel := context.WithTimeout(ctx, 2*time.Second)
		q, e := request(attempt, c, p, base)
		cancel()
		if e == nil {
			return q, nil
		}
	}
	return Quote{}, unavailable
}
func request(ctx context.Context, c *http.Client, p provider, base string) (Quote, error) {
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, p.endpoint, nil)
	if e != nil {
		return Quote{}, e
	}
	resp, e := c.Do(req)
	if e != nil {
		return Quote{}, e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return Quote{}, unavailable
	}
	const limit = 512 << 10
	raw, e := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if e != nil || len(raw) > limit {
		return Quote{}, unavailable
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return Quote{}, unavailable
	}
	q := Quote{Base: base, Source: p.name, Rates: map[string]string{}}
	if json.Unmarshal(obj["date"], &q.Date) != nil {
		return Quote{}, unavailable
	}
	if _, e = time.Parse(time.DateOnly, q.Date); e != nil {
		return Quote{}, unavailable
	}
	var data map[string]any
	d := json.NewDecoder(bytes.NewReader(obj[p.field]))
	d.UseNumber()
	if d.Decode(&data) != nil {
		return Quote{}, unavailable
	}
	for k, v := range data {
		if !asset.MatchString(k) {
			continue
		}
		var s string
		switch num := v.(type) {
		case string:
			s = num
		case json.Number:
			s = num.String()
		default:
			continue
		}
		if _, ok := Inverse(s); ok {
			q.Rates[strings.ToUpper(k)] = s
		}
	}
	if len(q.Rates) == 0 || len(q.Rates) == 1 && q.Rates[base] != "" {
		return Quote{}, unavailable
	}
	return q, nil
}

// Provider values are quote units per base. Account balances need the reverse.
func Inverse(s string) (float64, bool) {
	v, e := strconv.ParseFloat(s, 64)
	if e != nil || math.IsNaN(v) || v < 1e-50 || v > 1e50 {
		return 0, false
	}
	return 1 / v, true
}
