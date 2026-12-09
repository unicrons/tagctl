package cli

import (
	"bytes"
	"encoding/csv"
	"path/filepath"
	"strings"
	"testing"

	"github.com/unicrons/tagctl/internal/types"
)

func diffFixture() *types.DiffResult {
	web := types.Resource{ID: "i-web", Name: "web", Type: "ec2_instance", Provider: "aws", Account: "111111111111", Region: "eu-west-1"}
	db := types.Resource{ID: "db-1", Name: "db", Type: "rds_instance", Provider: "aws", Account: "111111111111", Region: "eu-west-1"}
	return &types.DiffResult{
		Regressions:      []types.Finding{{Resource: web, Tag: "owner", Status: types.StatusFailed, Reason: types.ReasonInvalidValue, Actual: "=HYPERLINK(\"http://x\")"}},
		Resolved:         []types.Finding{{Resource: db, Tag: "env", Status: types.StatusFailed, Reason: types.ReasonMissing}},
		NewResources:     []types.Resource{{ID: "@new", Type: "s3_bucket", Provider: "aws", Account: "111111111111"}},
		RemovedResources: []types.Resource{{ID: "old-queue", Type: "sqs_queue", Provider: "aws", Account: "111111111111", Region: "us-east-1"}},
	}
}

func TestWriteDiffCSV(t *testing.T) {
	var buf bytes.Buffer
	if err := writeDiffCSV(&buf, diffFixture()); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&buf).ReadAll()
	if err != nil {
		t.Fatalf("output is not CSV: %v\n%s", err, buf.String())
	}

	want := [][]string{
		diffCSVHeader,
		{"regressed", "i-web", "web", "ec2_instance", "aws", "111111111111", "eu-west-1", "owner", string(types.ReasonInvalidValue), "'=HYPERLINK(\"http://x\")"},
		{"resolved", "db-1", "db", "rds_instance", "aws", "111111111111", "eu-west-1", "env", string(types.ReasonMissing), ""},
		{"new_resource", "'@new", "", "s3_bucket", "aws", "111111111111", "", "", "", ""},
		{"removed_resource", "old-queue", "", "sqs_queue", "aws", "111111111111", "us-east-1", "", "", ""},
	}
	if len(rows) != len(want) {
		t.Fatalf("got %d rows, want %d:\n%s", len(rows), len(want), buf.String())
	}
	for i := range want {
		if strings.Join(rows[i], "|") != strings.Join(want[i], "|") {
			t.Errorf("row %d = %q\nwant    %q", i, rows[i], want[i])
		}
	}
}

func TestWriteDiffCSV_NoDrift(t *testing.T) {
	var buf bytes.Buffer
	if err := writeDiffCSV(&buf, &types.DiffResult{}); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(buf.String()); got != strings.Join(diffCSVHeader, ",") {
		t.Errorf("output = %q, want the header only", got)
	}
}

func TestDiff_CSVOutput(t *testing.T) {
	dir := t.TempDir()
	passing := failedScan(0)
	passing.Findings[0].Status, passing.Findings[0].Reason = types.StatusPass, types.ReasonCompliant
	baseline := writeScan(t, dir, "baseline.json", passing)
	current := writeScan(t, dir, "current.json", failedScan(0))

	run := execute(t, "diff", baseline, current, "-o", "csv", "--output-dir", filepath.Join(dir, "unused"))

	if run.err != nil {
		t.Fatalf("diff -o csv error = %v\n%s", run.err, run.stderr)
	}
	rows, err := csv.NewReader(strings.NewReader(run.stdout)).ReadAll()
	if err != nil {
		t.Fatalf("stdout is not CSV only: %v\n%s", err, run.stdout)
	}
	if len(rows) != 2 || rows[0][0] != "change" || rows[1][0] != "regressed" {
		t.Errorf("rows = %q, want the header and one regression", rows)
	}
}
