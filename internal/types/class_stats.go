package types

import (
	"slices"

	"github.com/unicrons/tagctl/internal/equivalence"
)

// ClassStats is the compliance of the resources of one resource class on one
// cloud: object storage on GCP, for instance.
type ClassStats struct {
	// Class is the resource class name (tagctl classes).
	Class string `json:"class"`

	// Cloud is aws, gcp or azure.
	Cloud string `json:"cloud"`

	// Total is how many resources of the class the scan found on the cloud.
	Total int `json:"total"`

	// Compliant is how many of them pass every tag check.
	Compliant int `json:"compliant"`

	// CompliancePct is Compliant over Total, as a percentage.
	CompliancePct float64 `json:"compliance_percent"`
}

// ComplianceByClass groups a scan's resources by resource class and cloud. A
// resource counts in every class its type belongs to, and a type in no class
// (a Kubernetes resource, say) counts in none. Resources come from the
// inventory and from the findings, so scans without an inventory still count
// the resources their findings name. Rows follow the order of the classes,
// then AWS, GCP, Azure; a class or cloud with no resource has no row.
func ComplianceByClass(scan *ScanResult) []ClassStats {
	findings := scan.Findings
	if len(findings) == 0 {
		findings = ViolationsToFindings(scan.Violations)
	}

	resourceType := make(map[string]string, len(scan.Resources))
	for _, r := range scan.Resources {
		resourceType[r.Identity] = r.Type
	}
	failed := map[string]bool{}
	for _, f := range findings {
		id := f.Resource.Identity()
		if _, ok := resourceType[id]; !ok {
			resourceType[id] = f.Resource.Type
		}
		if f.Status == StatusFailed {
			failed[id] = true
		}
	}

	type key struct{ class, cloud string }
	stats := map[key]*ClassStats{}
	for id, t := range resourceType {
		for _, m := range equivalence.ClassesOfType(t) {
			k := key{m.Class, m.Cloud}
			s := stats[k]
			if s == nil {
				s = &ClassStats{Class: m.Class, Cloud: m.Cloud}
				stats[k] = s
			}
			s.Total++
			if !failed[id] {
				s.Compliant++
			}
		}
	}

	rows := make([]ClassStats, 0, len(stats))
	for _, c := range equivalence.Classes() {
		for _, cloud := range equivalence.Clouds {
			if s := stats[key{c.Name, cloud}]; s != nil {
				s.CompliancePct = float64(s.Compliant) / float64(s.Total) * 100
				rows = append(rows, *s)
			}
		}
	}
	return slices.Clip(rows)
}
