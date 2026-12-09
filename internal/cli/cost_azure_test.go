package cli

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/types"
)

type fakeAzureCostReader struct{ tags []string }

func (f *fakeAzureCostReader) CostReport(_ context.Context, tags []string, start, end time.Time, _ types.CostGranularity) (*types.CostReport, error) {
	f.tags = tags
	report := &types.CostReport{Start: start, End: end, Currency: "EUR", Total: 100, Tags: map[string]*types.TagCost{}}
	for _, tag := range tags {
		report.Tags[tag] = &types.TagCost{Tag: tag, Attributed: 60, Unattributed: 40}
	}
	return report, nil
}

const costSub = "00000000-0000-0000-0000-000000000001"

func TestCostAzure(t *testing.T) {
	var gotAccount config.AzureAccount
	var gotScope string
	reader := &fakeAzureCostReader{}
	original := newAzureCostReader
	newAzureCostReader = func(_ context.Context, account config.AzureAccount, scope string) (costReporter, error) {
		gotAccount, gotScope = account, scope
		return reader, nil
	}
	t.Cleanup(func() { newAzureCostReader = original })
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", costPolicy+"clouds:\n  azure:\n    - subscription: "+costSub+"\n")

	t.Run("subscription", func(t *testing.T) {
		run := execute(t, "-c", cfg, "cost", "azure")
		if run.err != nil {
			t.Fatalf("cost azure = %v\n%s", run.err, run.stderr)
		}
		if gotScope != "" || gotAccount.Subscription != costSub || len(reader.tags) != 2 || !strings.Contains(run.stdout, "owner") {
			t.Errorf("scope %q, account %+v, tags %v", gotScope, gotAccount, reader.tags)
		}
	})
	t.Run("scope flag", func(t *testing.T) {
		run := execute(t, "-c", cfg, "cost", "az", "--scope", "/providers/Microsoft.Management/managementGroups/mg", "--fail-under", "90")
		if gotScope != "/providers/Microsoft.Management/managementGroups/mg" || ExitCode(run.err) != exitGateFailed {
			t.Errorf("scope %q, err %v", gotScope, run.err)
		}
	})
	t.Run("bad scope", func(t *testing.T) {
		if run := execute(t, "-c", cfg, "cost", "azure", "--scope", "mg"); run.err == nil || !strings.Contains(run.err.Error(), "--scope") {
			t.Errorf("err = %v", run.err)
		}
	})
	t.Run("mock with an Azure flag", func(t *testing.T) {
		if run := execute(t, "-c", cfg, "cost", "azure", "--mock", "--az-cli-auth"); run.err == nil || !strings.Contains(run.err.Error(), "--mock reads no Azure account: drop --az-cli-auth") {
			t.Errorf("err = %v", run.err)
		}
	})
}
