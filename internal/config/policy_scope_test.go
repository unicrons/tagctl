package config

import "testing"

func TestTagRequirement_AppliesTo(t *testing.T) {
	cases := []struct {
		name      string
		resources []string
		resType   string
		want      bool
	}{
		{"no resources means every type", nil, "k8s_deployment", true},
		{"type glob", []string{"aws_s3_*"}, "aws_s3_bucket", true},
		{"type glob miss", []string{"aws_s3_*"}, "aws_instance", false},
		{"class on GCP", []string{"class:object_storage"}, "google_storage_bucket", true},
		{"class on Azure", []string{"class:object_storage"}, "azurerm_storage_account", true},
		{"class miss", []string{"class:object_storage"}, "google_compute_instance", false},
		{"any of several", []string{"aws_instance", "class:*_database"}, "google_sql_database_instance", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := (TagRequirement{Name: "x", Resources: tc.resources}).AppliesTo(tc.resType); got != tc.want {
				t.Errorf("TagRequirement.AppliesTo(%s) = %v, want %v", tc.resType, got, tc.want)
			}
			if got := (ForbiddenTag{Name: "x", Resources: tc.resources}).AppliesTo(tc.resType); got != tc.want {
				t.Errorf("ForbiddenTag.AppliesTo(%s) = %v, want %v", tc.resType, got, tc.want)
			}
		})
	}
}
