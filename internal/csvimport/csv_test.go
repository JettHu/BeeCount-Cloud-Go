package csvimport

import (
	"strings"
	"testing"
)

func TestStatement(t *testing.T) {
	s, e := Parse([]byte("\ufeff日期,类型,账户,金额,标签\n2026-01-01 00:00:00,支出,钱包,\"￥1,234.56\",餐饮|家人\n"), 480)
	if e != nil {
		t.Fatal(e)
	}
	raw := s.Rows[0]
	row, field := s.Suggested.Decode(raw, "CNY", []string{"家人"})
	if field != "" || row.At != "2025-12-31T16:00:00Z" || row.Cents != 123456 || len(row.Tags) != 2 || row.Account != "钱包" {
		t.Fatal(row, field)
	}
	for _, bad := range []string{"0", "1,20", "NaN", "0.001", "$5", "1e3"} {
		raw["金额"] = bad
		if _, field = s.Suggested.Decode(raw, "CNY", nil); field == "" {
			t.Fatal(bad)
		}
	}
	for _, bad := range []string{"x,x\n1,2", "a,b\n1", "a\n" + strings.Repeat("r\n", 1001)} {
		if _, e = Parse([]byte(bad), 0); e == nil {
			t.Fatal("invalid file accepted")
		}
	}
}

func TestTabSeparatedStatement(t *testing.T) {
	sheet, err := Parse([]byte("date\ttype\tamount\tcategory\tnote\n2026-01-01\texpense\t3\tFood\tmeal, drink\n"), 0)
	if err != nil || len(sheet.Rows) != 1 || sheet.Rows[0]["note"] != "meal, drink" {
		t.Fatal(err)
	}
}
