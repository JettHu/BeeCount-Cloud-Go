package report

import (
	"testing"
	"time"
)

func TestCyclesAndHierarchy(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	b := New(Period{Scope: "year", Day: 10, Metric: "expense", Location: loc}, Categories{
		{Owner: "o", Key: "child"}:  {ID: "child", Name: "Lunch", Parent: "parent"},
		{Owner: "o", Key: "parent"}: {ID: "parent", Name: "Food"},
	})
	for i, v := range []float64{1, 2, 500} {
		b.Add(Row{Owner: "o", CategoryID: "child", Kind: "expense", Native: v, At: time.Date(2026, time.Month(i+2), 9, 15, 59, 59, 0, time.UTC)})
	}
	a := b.Finish()
	if a.Series[0].Bucket != "2026-01" || a.Ranks[0].Children[0].Total != 503 || a.Ranks[0].Name != "Food" || len(a.Anomalies) != 1 || a.Anomalies[0].Causes[0].Median != 1.5 {
		t.Fatal(a)
	}
}
func TestHistoryTransferAndDebt(t *testing.T) {
	h := NewHistory(map[string]*Account{"a": {Currency: "CNY", Balance: 100, Rate: 1}, "b": {Currency: "USD", Balance: -10, Rate: 7, Liability: true}}, time.UTC)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	h.Add(Row{At: now, Kind: "transfer", From: "a", To: "b", Amount: 5})
	h.Add(Row{At: now.AddDate(0, 2, 0), Kind: "income", Account: "b", Amount: 10})
	h.Finish(now.AddDate(0, 2, 0))
	if !h.Multi || len(h.Series) != 3 || h.Series[1].Net != 60 || h.Series[2].Net != 130 || h.Series[2].Debts != 0 {
		t.Fatal(h)
	}
}
