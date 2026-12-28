package cli

import (
	"strings"
	"testing"

	"github.com/unicrons/tagctl/internal/types"
)

func TestPrintClassDeltas(t *testing.T) {
	result := &types.DiffResult{ByClass: []types.ClassDelta{
		{Class: "virtual_machine", Cloud: "aws", CompliancePctBefore: 100, CompliancePctAfter: 100, TotalBefore: 2, TotalAfter: 2},
		{Class: "object_storage", Cloud: "aws", CompliancePctBefore: 50, CompliancePctAfter: 100, TotalBefore: 2, TotalAfter: 2},
		{Class: "object_storage", Cloud: "gcp", CompliancePctAfter: 0, TotalAfter: 1},
		{Class: "relational_database", Cloud: "azure", CompliancePctBefore: 80, CompliancePctAfter: 40, TotalBefore: 5, TotalAfter: 5},
		{Class: "nosql_database", Cloud: "aws", CompliancePctBefore: 100, TotalBefore: 3},
	}}

	out := captureStdout(t, func() { printClassDeltas(result) })

	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 5 || lines[0] != "By class:" {
		t.Fatalf("output =\n%s\nwant a heading and four rows", out)
	}
	for i, want := range [][]string{
		{"relational_database", "Azure", "80.0% of 5 → 40.0% of 5", "(-40.0%)"},
		{"object_storage", "AWS", "50.0% of 2 → 100.0% of 2", "(+50.0%)"},
		{"object_storage", "GCP", "— → 0.0% of 1", "(new)"},
		{"nosql_database", "AWS", "100.0% of 3 → —", "(gone)"},
	} {
		for _, part := range want {
			if !strings.Contains(lines[i+1], part) {
				t.Errorf("row %d = %q, want %q", i+1, lines[i+1], part)
			}
		}
	}
	if strings.Contains(out, "virtual_machine") {
		t.Errorf("an unchanged class is listed:\n%s", out)
	}
}

func TestPrintClassDeltas_NothingMoved(t *testing.T) {
	result := &types.DiffResult{ByClass: []types.ClassDelta{{Class: "object_storage", Cloud: "aws", CompliancePctBefore: 50, CompliancePctAfter: 50, TotalBefore: 2, TotalAfter: 2}}}
	if out := captureStdout(t, func() { printClassDeltas(result) }); out != "" {
		t.Errorf("output = %q, want nothing", out)
	}
}
