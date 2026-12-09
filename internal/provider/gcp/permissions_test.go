package gcp

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

func readRole(t *testing.T, file string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "permissions", "gcp", file))
	if err != nil {
		t.Fatal(err)
	}
	var role struct {
		Title       string   `yaml:"title"`
		Stage       string   `yaml:"stage"`
		Permissions []string `yaml:"includedPermissions"`
	}
	if err = yaml.Unmarshal(raw, &role); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	if role.Title == "" || role.Stage != "GA" {
		t.Errorf("%s: title %q, stage %q", file, role.Title, role.Stage)
	}
	return role.Permissions
}

// TestPermissionRoles_CoverProvider keeps the shipped custom roles equal to
// the permissions the provider declares, so neither drifts.
func TestPermissionRoles_CoverProvider(t *testing.T) {
	for file, want := range map[string][]string{
		"tagctl-scan-role.yaml":      scanPermissions,
		"tagctl-apply-role.yaml":     applyPermissions,
		"tagctl-discovery-role.yaml": discoveryPermissions,
	} {
		got := slices.Sorted(slices.Values(readRole(t, file)))
		if !slices.Equal(got, slices.Sorted(slices.Values(want))) {
			t.Errorf("%s grants %v, the provider needs %v", file, got, want)
		}
	}
}
