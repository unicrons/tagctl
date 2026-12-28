package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/unicrons/tagctl/internal/types"
)

func TestOutputScanTable_ShowsTheScopeOfATag(t *testing.T) {
	result := types.NewScanResult()
	result.ScannedAt = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	result.TotalResources = 1
	result.ByTag["owner"] = &types.TagStats{Tag: "owner", Required: true, Present: 1, CompliancePct: 100}
	result.ByTag["data"] = &types.TagStats{Tag: "data", Required: true, Missing: 1, Resources: []string{"class:object_storage"}}

	out := captureStdout(t, func() {
		if err := outputScanTable(result, false); err != nil {
			t.Fatalf("outputScanTable() error = %v", err)
		}
	})

	if !strings.Contains(out, "data (class:object_storage)") {
		t.Errorf("output lacks the scope of data:\n%s", out)
	}
	for line := range strings.SplitSeq(out, "\n") {
		if strings.Contains(line, "owner") && strings.Contains(line, "(") {
			t.Errorf("unscoped owner shows a scope: %q", line)
		}
	}
}
