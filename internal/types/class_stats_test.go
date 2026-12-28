package types

import (
	"reflect"
	"testing"
)

func classFinding(id, resType string, status FindingStatus) Finding {
	return Finding{Resource: Resource{ID: id, Type: resType}, Tag: "owner", Status: status}
}

func TestComplianceByClass(t *testing.T) {
	bucket := Resource{ID: "b-3", Type: "aws_s3_bucket"}
	scan := &ScanResult{
		Resources: []ResourceRef{bucket.Ref(), {Identity: "k-1", ID: "k-1", Type: "k8s_deployment"}},
		Findings: []Finding{
			classFinding("b-1", "aws_s3_bucket", StatusPass),
			classFinding("b-2", "aws_s3_bucket", StatusFailed),
			classFinding("g-1", "google_storage_bucket", StatusFailed),
			classFinding("v-1", "aws_instance", StatusPass),
			classFinding("v-2", "azurerm_virtual_machine", StatusPass),
		},
	}

	got := ComplianceByClass(scan)
	want := []ClassStats{
		{Class: "virtual_machine", Cloud: "aws", Total: 1, Compliant: 1, CompliancePct: 100},
		{Class: "virtual_machine", Cloud: "azure", Total: 1, Compliant: 1, CompliancePct: 100},
		{Class: "object_storage", Cloud: "aws", Total: 3, Compliant: 2, CompliancePct: float64(2) / float64(3) * 100},
		{Class: "object_storage", Cloud: "gcp", Total: 1, Compliant: 0, CompliancePct: 0},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ComplianceByClass() =\n%+v\nwant\n%+v", got, want)
	}
}

func TestComplianceByClass_CountsAResourceOnceWhateverItsFindings(t *testing.T) {
	failedTwice := classFinding("b-1", "aws_s3_bucket", StatusFailed)
	other := failedTwice
	other.Tag = "environment"
	got := ComplianceByClass(&ScanResult{Findings: []Finding{failedTwice, other, classFinding("b-1", "aws_s3_bucket", StatusPass)}})
	if len(got) != 1 || got[0].Total != 1 || got[0].Compliant != 0 {
		t.Errorf("ComplianceByClass() = %+v, want one failing bucket", got)
	}
}

func TestComplianceByClass_ReadsLegacyViolations(t *testing.T) {
	scan := &ScanResult{Violations: []Violation{Violation(classFinding("g-1", "google_storage_bucket", StatusFailed))}}
	got := ComplianceByClass(scan)
	if len(got) != 1 || got[0].Cloud != "gcp" || got[0].Compliant != 0 {
		t.Errorf("ComplianceByClass() = %+v, want one failing GCP bucket", got)
	}
}

func TestComplianceByClass_NoClassNoRow(t *testing.T) {
	if got := ComplianceByClass(&ScanResult{Findings: []Finding{classFinding("k", "k8s_deployment", StatusFailed)}}); len(got) != 0 {
		t.Errorf("ComplianceByClass() = %+v, want none", got)
	}
}
