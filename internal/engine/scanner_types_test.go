package engine

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/provider"
	"github.com/unicrons/tagctl/internal/types"
)

func typed(id, resourceType string) types.Resource {
	r := instance(id)
	r.Type = resourceType
	return r
}

func scannedTypes(t *testing.T, scanner *RealScanner) []string {
	t.Helper()
	result, err := scanner.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := make([]string, 0, len(result.Findings))
	for _, finding := range result.Findings {
		found = append(found, finding.Resource.Type)
	}
	slices.Sort(found)
	if result.TotalResources != len(found) {
		t.Errorf("TotalResources = %d, want one per finding (%d)", result.TotalResources, len(found))
	}
	return found
}

func TestRealScanner_OnlyTypes(t *testing.T) {
	resources := []types.Resource{
		typed("i-1", "aws_instance"),
		typed("b-1", "aws_s3_bucket"),
		typed("ap-1", "aws_s3_access_point"),
		typed("q-1", "aws_sqs_queue"),
	}
	policy := config.PolicyConfig{Required: []config.TagRequirement{{Name: "owner"}}}

	tests := []struct {
		name     string
		patterns []string
		ignore   []string
		want     []string
	}{
		{name: "no pattern keeps every type", want: []string{"aws_instance", "aws_s3_access_point", "aws_s3_bucket", "aws_sqs_queue"}},
		{name: "glob", patterns: []string{"aws_s3_*"}, want: []string{"aws_s3_access_point", "aws_s3_bucket"}},
		{name: "exact type", patterns: []string{"aws_instance"}, want: []string{"aws_instance"}},
		{name: "patterns are a union", patterns: []string{"aws_s3_*", "aws_sqs_queue"}, want: []string{"aws_s3_access_point", "aws_s3_bucket", "aws_sqs_queue"}},
		{name: "ignore.resources still applies", patterns: []string{"aws_s3_*"}, ignore: []string{"aws_s3_bucket"}, want: []string{"aws_s3_access_point"}},
		{name: "no match", patterns: []string{"aws_rds_*"}, want: []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scanner, err := NewScanner([]provider.Provider{listProvider{resources: resources}}, policy, config.IgnoreConfig{Resources: tt.ignore})
			if err != nil {
				t.Fatal(err)
			}
			if err = scanner.OnlyTypes(tt.patterns); err != nil {
				t.Fatal(err)
			}

			if got := scannedTypes(t, scanner); !slices.Equal(got, tt.want) {
				t.Errorf("scanned types = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRealScanner_ClassPatterns(t *testing.T) {
	resources := []types.Resource{
		typed("b-1", "aws_s3_bucket"),
		typed("b-2", "google_storage_bucket"),
		typed("b-3", "azurerm_storage_account"),
		typed("db-1", "aws_db_instance"),
		typed("db-2", "google_sql_database_instance"),
		typed("i-1", "aws_instance"),
	}
	policy := config.PolicyConfig{Required: []config.TagRequirement{{Name: "owner"}}}

	tests := []struct {
		name             string
		patterns, ignore []string
		want             []string
	}{
		{name: "a class covers its types on every cloud", patterns: []string{"class:object_storage"},
			want: []string{"aws_s3_bucket", "azurerm_storage_account", "google_storage_bucket"}},
		{name: "a class glob", patterns: []string{"class:*_database"}, want: []string{"aws_db_instance", "google_sql_database_instance"}},
		{name: "classes and globs mix", patterns: []string{"class:relational_database", "aws_instance"},
			want: []string{"aws_db_instance", "aws_instance", "google_sql_database_instance"}},
		{name: "ignore takes classes too", ignore: []string{"class:object_storage"},
			want: []string{"aws_db_instance", "aws_instance", "google_sql_database_instance"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scanner, err := NewScanner([]provider.Provider{listProvider{resources: resources}}, policy, config.IgnoreConfig{Resources: tt.ignore})
			if err != nil {
				t.Fatal(err)
			}
			if err = scanner.OnlyTypes(tt.patterns); err != nil {
				t.Fatal(err)
			}
			if got := scannedTypes(t, scanner); !slices.Equal(got, tt.want) {
				t.Errorf("scanned types = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRealScanner_OnlyTypesRejectsUnknownClasses(t *testing.T) {
	scanner := newTestScanner(t)
	if err := scanner.OnlyTypes([]string{"class:objet_storage"}); err == nil || !strings.Contains(err.Error(), "did you mean object_storage?") {
		t.Errorf("OnlyTypes(unknown class) error = %v", err)
	}
}

func TestRealScanner_OnlyTypesRejectsBadPatterns(t *testing.T) {
	scanner := newTestScanner(t)

	if err := scanner.OnlyTypes([]string{"aws_s3_*", "aws_["}); !errors.Is(err, path.ErrBadPattern) {
		t.Errorf("OnlyTypes(malformed) error = %v, want path.ErrBadPattern", err)
	}
	if err := scanner.OnlyTypes([]string{""}); err == nil {
		t.Error("OnlyTypes(empty pattern) error = nil")
	}
}
