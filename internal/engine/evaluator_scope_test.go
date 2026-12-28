package engine

import (
	"testing"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/types"
)

func scopedEvaluator(t *testing.T, policy config.PolicyConfig) *Evaluator {
	t.Helper()
	e, err := NewEvaluator(policy)
	if err != nil {
		t.Fatalf("NewEvaluator() error = %v", err)
	}
	return e
}

func findingTags(findings []types.Finding) map[string]types.Finding {
	byTag := make(map[string]types.Finding, len(findings))
	for _, f := range findings {
		byTag[f.Tag] = f
	}
	return byTag
}

func TestEvaluator_RequiredTagLimitedToAClass(t *testing.T) {
	e := scopedEvaluator(t, config.PolicyConfig{Required: []config.TagRequirement{
		{Name: "owner"},
		{Name: "data-classification", Values: []string{"public", "internal"}, Resources: []string{"class:object_storage"}},
	}})

	cases := []struct {
		resType string
		tags    map[string]string
		want    map[string]types.ViolationReason
	}{
		{"aws_s3_bucket", map[string]string{"owner": "a"}, map[string]types.ViolationReason{"owner": types.ReasonCompliant, "data-classification": types.ReasonMissing}},
		{"google_storage_bucket", map[string]string{"owner": "a", "data-classification": "secret"}, map[string]types.ViolationReason{"owner": types.ReasonCompliant, "data-classification": types.ReasonInvalidValue}},
		{"azurerm_storage_account", map[string]string{"owner": "a", "data-classification": "internal"}, map[string]types.ViolationReason{"owner": types.ReasonCompliant, "data-classification": types.ReasonCompliant}},
		{"aws_instance", map[string]string{"owner": "a"}, map[string]types.ViolationReason{"owner": types.ReasonCompliant}},
		{"google_compute_instance", map[string]string{"data-classification": "nonsense"}, map[string]types.ViolationReason{"owner": types.ReasonMissing}},
	}
	for _, tc := range cases {
		t.Run(tc.resType, func(t *testing.T) {
			got := findingTags(e.EvaluateResourceFindings(types.Resource{ID: "r", Type: tc.resType, Tags: tc.tags}))
			if len(got) != len(tc.want) {
				t.Fatalf("findings = %+v, want tags %v", got, tc.want)
			}
			for tag, reason := range tc.want {
				if got[tag].Reason != reason {
					t.Errorf("%s: reason = %s, want %s", tag, got[tag].Reason, reason)
				}
			}
		})
	}
}

func TestEvaluator_OptionalTagLimitedToATypeGlob(t *testing.T) {
	e := scopedEvaluator(t, config.PolicyConfig{Optional: []config.TagRequirement{
		{Name: "backup", Values: []string{"daily"}, Resources: []string{"aws_db_*"}},
	}})

	if got := e.EvaluateResourceFindings(types.Resource{Type: "aws_db_instance", Tags: map[string]string{"backup": "weekly"}}); len(got) != 1 || got[0].Reason != types.ReasonInvalidValue {
		t.Errorf("aws_db_instance findings = %+v, want one invalid_value", got)
	}
	if got := e.EvaluateResourceFindings(types.Resource{Type: "aws_instance", Tags: map[string]string{"backup": "weekly"}}); len(got) != 0 {
		t.Errorf("aws_instance findings = %+v, want none outside the scope", got)
	}
}

func TestEvaluator_ForbiddenTagLimitedToAClass(t *testing.T) {
	e := scopedEvaluator(t, config.PolicyConfig{Forbidden: []config.ForbiddenTag{
		{Name: "public-access", Values: []string{"true"}, Resources: []string{"class:object_storage"}},
	}})

	if got := e.EvaluateResourceFindings(types.Resource{Type: "google_storage_bucket", Tags: map[string]string{"public-access": "true"}}); len(got) != 1 || got[0].Reason != types.ReasonForbidden {
		t.Errorf("bucket findings = %+v, want one forbidden", got)
	}
	if got := e.EvaluateResourceFindings(types.Resource{Type: "aws_instance", Tags: map[string]string{"public-access": "true"}}); len(got) != 0 {
		t.Errorf("instance findings = %+v, want none outside the scope", got)
	}
}

// A tag both required everywhere and forbidden on some values for a class:
// the forbidden values fail only inside the class, and the requirement is
// still checked everywhere.
func TestEvaluator_RequiredEverywhereForbiddenOnAClass(t *testing.T) {
	e := scopedEvaluator(t, config.PolicyConfig{
		Required:  []config.TagRequirement{{Name: "environment"}},
		Forbidden: []config.ForbiddenTag{{Name: "environment", Values: []string{"sandbox"}, Resources: []string{"class:relational_database"}}},
	})

	db := e.EvaluateResourceFindings(types.Resource{Type: "aws_db_instance", Tags: map[string]string{"environment": "sandbox"}})
	if len(db) != 1 || db[0].Reason != types.ReasonForbidden {
		t.Errorf("database findings = %+v, want one forbidden", db)
	}
	vm := e.EvaluateResourceFindings(types.Resource{Type: "aws_instance", Tags: map[string]string{"environment": "sandbox"}})
	if len(vm) != 1 || vm[0].Reason != types.ReasonCompliant {
		t.Errorf("instance findings = %+v, want one compliant", vm)
	}
}

// A tag required on a class and forbidden everywhere else on some values:
// outside the class the forbidden check still runs on its own.
func TestEvaluator_RequiredOnAClassForbiddenEverywhere(t *testing.T) {
	e := scopedEvaluator(t, config.PolicyConfig{
		Required:  []config.TagRequirement{{Name: "environment", Resources: []string{"class:object_storage"}}},
		Forbidden: []config.ForbiddenTag{{Name: "environment", Values: []string{"tmp"}}},
	})

	vm := e.EvaluateResourceFindings(types.Resource{Type: "aws_instance", Tags: map[string]string{"environment": "tmp"}})
	if len(vm) != 1 || vm[0].Reason != types.ReasonForbidden {
		t.Errorf("instance findings = %+v, want one forbidden", vm)
	}
	bucket := e.EvaluateResourceFindings(types.Resource{Type: "aws_s3_bucket", Tags: map[string]string{"environment": "tmp"}})
	if len(bucket) != 1 || bucket[0].Reason != types.ReasonForbidden {
		t.Errorf("bucket findings = %+v, want one forbidden (reported once)", bucket)
	}
}

func TestEvaluator_ScopedTagStatsCountOnlyItsResources(t *testing.T) {
	e := scopedEvaluator(t, config.PolicyConfig{Required: []config.TagRequirement{
		{Name: "owner"},
		{Name: "data", Resources: []string{"class:object_storage"}},
		{Name: "backup", Resources: []string{"class:relational_database"}},
	}})

	result := e.EvaluateResources([]types.Resource{
		{ID: "b-1", Type: "aws_s3_bucket", Tags: map[string]string{"owner": "a", "data": "x"}},
		{ID: "b-2", Type: "google_storage_bucket", Tags: map[string]string{"owner": "a"}},
		{ID: "i-1", Type: "aws_instance", Tags: map[string]string{"owner": "a"}},
	})

	data := result.ByTag["data"]
	if data.Present != 1 || data.Missing != 1 || data.CompliancePct != 50 || data.Scope() != "class:object_storage" {
		t.Errorf("data stats = %+v, want 1 present, 1 missing, 50%%, scoped", data)
	}
	if backup := result.ByTag["backup"]; backup.Present+backup.Missing != 0 || backup.CompliancePct != 100 {
		t.Errorf("backup stats = %+v, want nothing to check and 100%%", backup)
	}
	if result.CompliantCount != 2 || result.ViolationCount != 1 {
		t.Errorf("compliant/violations = %d/%d, want 2/1", result.CompliantCount, result.ViolationCount)
	}
}
