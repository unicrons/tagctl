package types

import (
	"testing"
	"time"
)

func TestNewTagCost(t *testing.T) {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 4)
	day := func(n int) time.Time { return start.AddDate(0, 0, n) }
	rows := []CostRow{
		{Day: day(0), Value: "web", Amount: 10},
		{Day: day(0), Value: "", Amount: 5},
		{Day: day(1), Value: "data", Amount: 10},
		{Day: day(3), Value: "", Amount: 15},
		{Day: day(9), Value: "web", Amount: 1}, // outside the window: totals only
	}

	got := NewTagCost("owner", rows, start, end, "")
	if got.Tag != "owner" || got.Attributed != 21 || got.Unattributed != 20 || got.Trend != nil {
		t.Fatalf("NewTagCost() = %+v", got)
	}
	if len(got.Values) != 3 || got.Values[0].Value != "" || got.Values[1].Value != "web" || got.Values[2].Value != "data" {
		t.Errorf("values = %+v, want by amount then name", got.Values)
	}

	got = NewTagCost("owner", rows, start, end, CostDaily)
	if got.Trend == nil || len(got.Trend.Periods) != 4 {
		t.Fatalf("trend = %+v", got.Trend)
	}
	if p := got.Trend.Periods[0]; p.Attributed != 10 || p.Unattributed != 5 {
		t.Errorf("first day = %+v", p)
	}
	if p := got.Trend.Periods[3]; p.Unattributed != 15 {
		t.Errorf("last day = %+v", p)
	}
	if got.Trend.Change == nil || got.Trend.Projection == nil {
		t.Error("a four-day daily trend has a change and a projection")
	}
}
