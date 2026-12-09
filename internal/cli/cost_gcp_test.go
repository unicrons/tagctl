package cli

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/types"
)

type fakeCostReader struct{ tags []string }

func (f *fakeCostReader) CostReport(_ context.Context, tags []string, start, end time.Time, _ types.CostGranularity) (*types.CostReport, error) {
	f.tags = tags
	report := &types.CostReport{Start: start, End: end, Currency: "EUR", Total: 100, Tags: map[string]*types.TagCost{}}
	for _, tag := range tags {
		report.Tags[tag] = &types.TagCost{Tag: tag, Attributed: 60, Unattributed: 40}
	}
	return report, nil
}

func TestCostGCP(t *testing.T) {
	var gotAccount config.GCPAccount
	var gotTable string
	reader := &fakeCostReader{}
	original := newGCPCostReader
	newGCPCostReader = func(_ context.Context, account config.GCPAccount, table string) (costReporter, error) {
		gotAccount, gotTable = account, table
		return reader, nil
	}
	t.Cleanup(func() { newGCPCostReader = original })

	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", costPolicy+"clouds:\n  gcp:\n    - project: app-prj\ncost:\n  gcp:\n    billing_table: billing-prj.billing.export_v1\n")
	run := execute(t, "-c", cfg, "cost", "gcp")
	if run.err != nil {
		t.Fatalf("cost gcp = %v\n%s", run.err, run.stderr)
	}
	if gotTable != "billing-prj.billing.export_v1" || gotAccount.Project != "app-prj" || len(reader.tags) != 2 || !strings.Contains(run.stdout, "owner") {
		t.Errorf("table %q, account %+v, tags %v, stdout:\n%s", gotTable, gotAccount, reader.tags, run.stdout)
	}

	run = execute(t, "-c", cfg, "cost", "gcp", "--billing-table", "other-prj.ds.t", "--project-id", "billing-prj", "--fail-under", "90")
	if gotTable != "other-prj.ds.t" || gotAccount.Project != "billing-prj" || ExitCode(run.err) != exitGateFailed {
		t.Errorf("flags: table %q, account %+v, err %v", gotTable, gotAccount, run.err)
	}
}

func TestCostGCP_Errors(t *testing.T) {
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", costPolicy)
	// Each run is a subtest: execute resets the flags when its test ends.
	t.Run("no table", func(t *testing.T) {
		if run := execute(t, "-c", cfg, "cost", "gcp"); run.err == nil || !strings.Contains(run.err.Error(), "--billing-table") {
			t.Errorf("err = %v", run.err)
		}
	})
	t.Run("mock with a GCP flag", func(t *testing.T) {
		if run := execute(t, "-c", cfg, "cost", "gcp", "--mock", "--billing-table", "a-prj.ds.t"); run.err == nil || !strings.Contains(run.err.Error(), "--mock reads no GCP account: drop --billing-table") {
			t.Errorf("err = %v", run.err)
		}
	})
	t.Run("mock", func(t *testing.T) {
		if run := execute(t, "-c", cfg, "cost", "gcp", "--mock"); run.err != nil || !strings.Contains(run.stderr, "no GCP call") {
			t.Errorf("err = %v\n%s", run.err, run.stderr)
		}
	})
}
