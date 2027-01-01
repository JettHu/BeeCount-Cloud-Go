// Package csvimport handles bounded, single-currency CSV statements.
package csvimport

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type Sheet struct {
	Headers   []string
	Rows      []map[string]string
	Suggested Mapping
}
type Mapping struct {
	Type     string   `json:"tx_type"`
	Amount   string   `json:"amount"`
	At       string   `json:"happened_at"`
	Category string   `json:"category_name"`
	Sub      string   `json:"subcategory_name"`
	Account  string   `json:"account_name"`
	From     string   `json:"from_account_name"`
	To       string   `json:"to_account_name"`
	Note     string   `json:"note"`
	Currency string   `json:"currency"`
	Tags     []string `json:"tags"`
	Format   string   `json:"datetime_format"`
	Strip    bool     `json:"strip_currency_symbols"`
	Negative bool     `json:"expense_is_negative"`
	Offset   int      `json:"tz_offset_minutes"`
}

var Invalid = errors.New("unsupported or malformed CSV")

func Parse(data []byte, offset int) (Sheet, error) {
	var s Sheet
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 || offset < -720 || offset > 840 {
		return s, Invalid
	}
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	header, _, _ := bytes.Cut(data, []byte("\n"))
	if bytes.Count(header, []byte("\t")) > bytes.Count(header, []byte(",")) {
		r.Comma = '\t'
	}
	var rows [][]string
	for {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil || len(row) > 40 || len(rows) >= 1001 {
			return s, Invalid
		}
		rows = append(rows, row)
	}
	if len(rows) < 2 {
		return s, Invalid
	}
	s.Headers = rows[0]
	m := &s.Suggested
	m.Strip = true
	m.Offset = offset
	m.Tags = []string{}
	seen := map[string]bool{}
	for i, key := range s.Headers {
		k := strings.TrimSpace(key)
		if k == "" || len(k) > 128 || seen[k] {
			return s, Invalid
		}
		seen[k] = true
		s.Headers[i] = k
		switch strings.ToLower(k) {
		case "类型", "收支", "收/支", "type", "tx_type":
			m.Type = k
		case "金额", "金额(元)", "amount":
			m.Amount = k
		case "时间", "日期", "交易时间", "date", "happened_at":
			m.At = k
		case "账户", "账户名称", "account", "account_name":
			m.Account = k
		case "分类", "类别", "category", "category_name":
			m.Category = k
		case "子分类", "subcategory_name":
			m.Sub = k
		case "转出账户", "from_account_name":
			m.From = k
		case "转入账户", "to_account_name":
			m.To = k
		case "备注", "note":
			m.Note = k
		case "币种", "currency":
			m.Currency = k
		case "标签", "tags":
			m.Tags = append(m.Tags, k)
		}
	}
	for _, row := range rows[1:] {
		item := map[string]string{}
		for i, v := range row {
			if len(v) > 2048 {
				return s, Invalid
			}
			item[s.Headers[i]] = strings.TrimSpace(v)
		}
		s.Rows = append(s.Rows, item)
	}
	return s, nil
}

var decimal = regexp.MustCompile(`^[+-]?(?:[0-9]{1,10}|[0-9]{1,3}(?:,[0-9]{3}){1,2})(?:\.[0-9]{1,2})?$`)

type Row struct {
	Type, At, Account, Category, From, To, Note string
	Tags                                        []string
	Cents                                       int64
}

func Money(c int64) string {
	if c < 0 {
		return "-" + Money(-c)
	}
	return fmt.Sprintf("%d.%02d", c/100, c%100)
}
func (m Mapping) Decode(raw map[string]string, currency string, extra []string) (Row, string) {
	var r Row
	if m.Offset < -720 || m.Offset > 840 || len(m.Tags) > 10 || len(extra) > 10 {
		return r, "mapping"
	}
	for _, k := range append([]string{m.Type, m.Amount, m.At, m.Category, m.Account, m.From, m.To, m.Note, m.Currency, m.Sub}, m.Tags...) {
		if _, ok := raw[k]; k != "" && !ok {
			return r, "mapping"
		}
	}
	if raw[m.Sub] != "" {
		return r, "subcategory_name"
	}
	if x := raw[m.Currency]; x != "" && currency != "" && !strings.EqualFold(x, currency) {
		return r, "currency"
	}
	a := raw[m.Amount]
	if m.Strip {
		if currency != "" {
			for symbol, code := range map[string]string{"¥": "CNY", "￥": "CNY", "$": "USD", "€": "EUR", "£": "GBP"} {
				if strings.HasPrefix(a, symbol) && currency != code {
					return r, "currency"
				}
			}
		}
		if i := strings.IndexAny(a, "¥￥$€£"); i == 0 {
			_, size := utf8.DecodeRuneInString(a)
			a = strings.TrimSpace(a[size:])
		}
	}
	if !decimal.MatchString(a) {
		return r, "amount"
	}
	whole, frac, _ := strings.Cut(strings.ReplaceAll(strings.TrimLeft(a, "+-"), ",", ""), ".")
	r.Cents, _ = strconv.ParseInt(whole+(frac + "00")[:2], 10, 64)
	if r.Cents == 0 {
		return r, "amount"
	}
	switch strings.ToLower(raw[m.Type]) {
	case "支出", "expense":
		r.Type = "expense"
	case "收入", "income":
		r.Type = "income"
	case "转账", "transfer":
		r.Type = "transfer"
	case "":
		if !m.Negative {
			return r, "tx_type"
		}
		r.Type = "income"
		if a[0] == '-' {
			r.Type = "expense"
		}
	default:
		return r, "tx_type"
	}
	r.Account = raw[m.Account]
	r.From = raw[m.From]
	r.To = raw[m.To]
	r.Category = raw[m.Category]
	r.Note = raw[m.Note]
	if r.Type == "transfer" && (r.From == "" || r.To == "" || r.From == r.To || r.Account != "") || r.Type != "transfer" && (r.From != "" || r.To != "") {
		return r, "account_name"
	}
	layouts := []string{time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02", "2006/01/02 15:04:05", "2006/01/02"}
	if m.Format != "" {
		layouts = []string{strings.NewReplacer("%Y", "2006", "%m", "01", "%d", "02", "%H", "15", "%M", "04", "%S", "05").Replace(m.Format)}
		if !strings.Contains(m.Format, "%Y") || !strings.Contains(m.Format, "%m") || !strings.Contains(m.Format, "%d") {
			return r, "datetime_format"
		}
	}
	zone := time.FixedZone("", m.Offset*60)
	for _, layout := range layouts {
		if t, e := time.ParseInLocation(layout, raw[m.At], zone); e == nil && t.Year() > 0 {
			r.At = t.UTC().Format(time.RFC3339Nano)
			break
		}
	}
	if r.At == "" {
		return r, "happened_at"
	}
	r.Tags = []string{}
	seen := map[string]bool{}
	for _, k := range m.Tags {
		extra = append(extra, strings.FieldsFunc(raw[k], func(c rune) bool { return strings.ContainsRune(",，;|", c) })...)
	}
	for _, tag := range extra {
		tag = strings.TrimSpace(tag)
		if tag != "" && !seen[tag] {
			if len(tag) > 128 || len(r.Tags) >= 20 || strings.Contains(tag, ",") {
				return r, "tags"
			}
			r.Tags = append(r.Tags, tag)
			seen[tag] = true
		}
	}
	return r, ""
}
