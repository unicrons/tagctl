package engine

import (
	"reflect"
	"testing"

	"github.com/unicrons/tagctl/internal/types"
)

func classed(id, resType string, status types.FindingStatus) types.Finding {
	return types.Finding{Resource: types.Resource{ID: id, Type: resType}, Tag: tagOwner, Status: status}
}

func TestDiff_ByClass(t *testing.T) {
	baseline := scanWith(
		classed("b-1", "aws_s3_bucket", types.StatusFailed),
		classed("b-2", "aws_s3_bucket", types.StatusPass),
		classed("v-1", "aws_instance", types.StatusPass),
	)
	current := scanWith(
		classed("b-1", "aws_s3_bucket", types.StatusPass),
		classed("b-2", "aws_s3_bucket", types.StatusPass),
		classed("g-1", "google_storage_bucket", types.StatusFailed),
	)

	got := Diff(baseline, current).ByClass
	want := []types.ClassDelta{
		{Class: "virtual_machine", Cloud: "aws", CompliancePctBefore: 100, TotalBefore: 1},
		{Class: "object_storage", Cloud: "aws", CompliancePctBefore: 50, CompliancePctAfter: 100, TotalBefore: 2, TotalAfter: 2},
		{Class: "object_storage", Cloud: "gcp", TotalAfter: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ByClass =\n%+v\nwant\n%+v", got, want)
	}
	if got[1].Delta() != 50 {
		t.Errorf("object_storage/aws delta = %v, want 50", got[1].Delta())
	}
}

func TestDiff_ByClassIsEmptyWithoutClassedTypes(t *testing.T) {
	k8s := classed("k-1", "k8s_deployment", types.StatusFailed)
	if got := Diff(scanWith(k8s), scanWith(k8s)).ByClass; len(got) != 0 {
		t.Errorf("ByClass = %+v, want none", got)
	}
}
