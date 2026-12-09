package demo

import (
	"math"
	"time"

	"github.com/unicrons/tagctl/internal/types"
)

// Demo cost figures: what a mid-sized account spends a day, and how much of
// it each tag accounts for. Tags past the end of coverages reuse it.
const dailySpend = 1240.0

var coverages = []float64{0.62, 0.81, 0.47, 0.90}

// demoValues are the tag values the spend is spread over, most expensive first.
var demoValues = map[string][]string{
	"owner":       {"platform", "payments", "data", "web"},
	"team":        {"platform", "payments", "data", "web"},
	"environment": {"prod", "staging", "dev"},
	"env":         {"prod", "staging", "dev"},
	"cost-center": {"cc-1001", "cc-2040", "cc-3300"},
	"costcenter":  {"cc-1001", "cc-2040", "cc-3300"},
	"project":     {"checkout", "search", "analytics"},
	"application": {"checkout", "search", "analytics"},
}

// valueShares split a tag's attributed spend across its values.
var valueShares = []float64{0.46, 0.27, 0.17, 0.10}

// CostReport returns a fixed demo report for the tags over [start, end),
// split into periods when granularity is set, without calling AWS. The same
// arguments always give the same report.
func CostReport(tags []string, start, end time.Time, granularity types.CostGranularity) *types.CostReport {
	report := &types.CostReport{Start: start, End: end, Currency: "USD", Tags: make(map[string]*types.TagCost, len(tags))}
	days := float64(report.Days())
	report.Total = round(dailySpend * days)

	for i, tag := range tags {
		coverage := coverages[i%len(coverages)]
		cost := &types.TagCost{Tag: tag}
		if granularity != "" {
			periods := types.CostPeriods(start, end, granularity)
			for p := range periods {
				share := periodCoverage(coverage, i, p, len(periods))
				spend := dailySpend * float64(periods[p].Days())
				periods[p].Attributed = round(spend * share)
				periods[p].Unattributed = round(spend - periods[p].Attributed)
				cost.Attributed += periods[p].Attributed
				cost.Unattributed += periods[p].Unattributed
			}
			cost.Attributed, cost.Unattributed = round(cost.Attributed), round(cost.Unattributed)
			cost.Trend = types.NewCostTrend(granularity, periods)
		} else {
			cost.Attributed = round(report.Total * coverage)
			cost.Unattributed = round(report.Total - cost.Attributed)
		}
		cost.Values = valueCosts(tag, cost.Attributed)
		report.Tags[tag] = cost
	}
	return report
}

// periodCoverage moves a tag's coverage across the window: every other tag
// improves, the rest slip, by up to six points end to end.
func periodCoverage(coverage float64, tag, period, periods int) float64 {
	if periods < 2 {
		return coverage
	}
	drift := 0.06 * (float64(period)/float64(periods-1) - 0.5)
	if tag%2 == 0 {
		drift = -drift
	}
	return math.Min(1, math.Max(0, coverage+drift))
}

func valueCosts(tag string, attributed float64) []types.ValueCost {
	values, ok := demoValues[tag]
	if !ok {
		values = []string{tag + "-a", tag + "-b", tag + "-c"}
	}
	out := make([]types.ValueCost, 0, len(values))
	var shares float64
	for i := range values {
		shares += valueShares[i]
	}
	for i, value := range values {
		out = append(out, types.ValueCost{Value: value, Amount: round(attributed * valueShares[i] / shares)})
	}
	return out
}

func round(amount float64) float64 {
	return math.Round(amount*100) / 100
}
