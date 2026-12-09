package demo

import (
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/unicrons/tagctl/internal/types"
)

var (
	costStart = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	costEnd   = costStart.AddDate(0, 0, 30)
)

func TestCostReport_IsDeterministic(t *testing.T) {
	for _, granularity := range []types.CostGranularity{"", types.CostWeekly, types.CostDaily} {
		a := CostReport([]string{"owner", "environment"}, costStart, costEnd, granularity)
		b := CostReport([]string{"owner", "environment"}, costStart, costEnd, granularity)
		if !reflect.DeepEqual(a, b) {
			t.Errorf("granularity %q: two calls differ", granularity)
		}
	}
}

func TestCostReport_AddsUp(t *testing.T) {
	report := CostReport([]string{"owner", "environment", "cost-center", "custom"}, costStart, costEnd, "")
	if report.Currency != "USD" || report.Total != dailySpend*30 || len(report.Tags) != 4 {
		t.Fatalf("report = %+v", report)
	}
	for name, tag := range report.Tags {
		if math.Abs(tag.Total()-report.Total) > 0.01 {
			t.Errorf("%s: attributed + unattributed = %.2f, want %.2f", name, tag.Total(), report.Total)
		}
		if tag.CoveragePct() <= 0 || tag.CoveragePct() >= 100 || len(tag.Values) < 3 {
			t.Errorf("%s: coverage %.1f%%, %d values", name, tag.CoveragePct(), len(tag.Values))
		}
		for i := 1; i < len(tag.Values); i++ {
			if tag.Values[i].Amount > tag.Values[i-1].Amount {
				t.Errorf("%s: values not sorted by spend: %+v", name, tag.Values)
			}
		}
	}
	if report.Tags["custom"].Values[0].Value != "custom-a" || report.Tags["owner"].Values[0].Value != "platform" {
		t.Errorf("values = %+v / %+v", report.Tags["custom"].Values, report.Tags["owner"].Values)
	}
	if report.WorstCoverage().Tag != "cost-center" {
		t.Errorf("worst = %s, want cost-center", report.WorstCoverage().Tag)
	}
}

func TestCostReport_Trend(t *testing.T) {
	report := CostReport([]string{"owner", "environment"}, costStart, costEnd, types.CostWeekly)
	for name, tag := range report.Tags {
		trend := tag.Trend
		if trend == nil || trend.Granularity != types.CostWeekly || len(trend.Periods) != 5 || !trend.Periods[0].Partial {
			t.Fatalf("%s: trend = %+v, want a partial period and four weeks", name, trend)
		}
		if trend.Change == nil || trend.Projection == nil || !trend.Projection.Estimate {
			t.Errorf("%s: want a change and an estimated projection", name)
		}
		var attributed, unattributed float64
		for _, p := range trend.Periods {
			attributed += p.Attributed
			unattributed += p.Unattributed
		}
		if math.Abs(attributed-tag.Attributed) > 0.01 || math.Abs(unattributed-tag.Unattributed) > 0.01 {
			t.Errorf("%s: periods add up to %.2f/%.2f, tag says %.2f/%.2f", name, attributed, unattributed, tag.Attributed, tag.Unattributed)
		}
	}
	// One tag improves and the other slips, so the demo shows both directions.
	if report.Tags["owner"].Trend.Change.CoveragePoints >= 0 || report.Tags["environment"].Trend.Change.CoveragePoints <= 0 {
		t.Errorf("changes = %+v / %+v", report.Tags["owner"].Trend.Change, report.Tags["environment"].Trend.Change)
	}
}
