package cli

import (
	"encoding/csv"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/unicrons/tagctl/internal/types"
)

// noAWS points the AWS SDK at a profile that does not exist, so any attempt
// to load AWS configuration fails the command.
func noAWS(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "missing-config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "missing-credentials"))
	t.Setenv("AWS_PROFILE", "tagctl-no-such-profile")
	for _, name := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_REGION", "AWS_DEFAULT_REGION"} {
		t.Setenv(name, "")
	}
}

const costPolicy = "policy:\n  required:\n    - name: owner\n    - name: environment\n"

func TestCost_MockOutputs(t *testing.T) {
	noAWS(t)
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", costPolicy)

	t.Run("table", func(t *testing.T) {
		run := execute(t, "-c", cfg, "cost", "--mock")
		if run.err != nil {
			t.Fatalf("cost --mock error = %v\n%s", run.err, run.stderr)
		}
		if !strings.Contains(run.stdout, "owner") || !strings.Contains(run.stdout, "environment") || !strings.Contains(run.stderr, "demo figures") {
			t.Errorf("stdout:\n%s\nstderr:\n%s", run.stdout, run.stderr)
		}
	})

	t.Run("json trend", func(t *testing.T) {
		run := execute(t, "-c", cfg, "cost", "--mock", "--trend", "-o", "json")
		if run.err != nil {
			t.Fatalf("cost --mock --trend error = %v\n%s", run.err, run.stderr)
		}
		var report types.CostReport
		if err := json.Unmarshal([]byte(run.stdout), &report); err != nil {
			t.Fatalf("stdout is not a JSON report: %v\n%s", err, run.stdout)
		}
		if report.Days() != 30 || report.Tags["owner"] == nil || report.Tags["owner"].Trend == nil || report.Tags["owner"].Trend.Granularity != types.CostWeekly {
			t.Errorf("report = %+v", report)
		}
	})

	t.Run("csv", func(t *testing.T) {
		run := execute(t, "-c", cfg, "cost", "--mock", "--tag", "team", "-o", "csv")
		if run.err != nil {
			t.Fatalf("cost --mock -o csv error = %v\n%s", run.err, run.stderr)
		}
		rows, err := csv.NewReader(strings.NewReader(run.stdout)).ReadAll()
		if err != nil || len(rows) != 2 || rows[1][0] != "team" {
			t.Errorf("rows = %q, err = %v", rows, err)
		}
	})

	t.Run("fail-under", func(t *testing.T) {
		run := execute(t, "-c", cfg, "cost", "--mock", "--fail-under", "95")
		if ExitCode(run.err) != exitGateFailed {
			t.Errorf("exit = %d (err %v), want %d", ExitCode(run.err), run.err, exitGateFailed)
		}
		if run := execute(t, "-c", cfg, "cost", "--mock", "--fail-under", "10"); run.err != nil {
			t.Errorf("--fail-under 10 = %v, want a pass", run.err)
		}
	})
}

func TestCost_WithoutMockNeedsAWS(t *testing.T) {
	noAWS(t)
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", costPolicy)
	if run := execute(t, "-c", cfg, "cost"); run.err == nil {
		t.Error("cost without --mock succeeded with no AWS configuration; the mock tests prove nothing")
	}
}

func TestCost_MockRejectsAWSFlags(t *testing.T) {
	cfg := writeFixture(t, t.TempDir(), "tagctl.yaml", costPolicy)
	run := execute(t, "-c", cfg, "cost", "--mock", "--profile", "billing")
	if run.err == nil || !strings.Contains(run.err.Error(), "drop --profile") {
		t.Errorf("error = %v", run.err)
	}
}
