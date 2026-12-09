package gcp

import (
	"context"
	"fmt"
	"slices"
	"strings"

	crm "google.golang.org/api/cloudresourcemanager/v3"

	"github.com/unicrons/tagctl/internal/provider"
)

// permissionTester answers which of the given permissions the caller holds
// on a project; restResourceManager implements it, tests fake it.
type permissionTester interface {
	TestPermissions(ctx context.Context, project string, permissions []string) ([]string, error)
}

// restResourceManager implements permissionTester with
// projects.testIamPermissions, which needs no permission of its own.
type restResourceManager struct {
	svc *crm.Service
}

func (r restResourceManager) TestPermissions(ctx context.Context, project string, permissions []string) ([]string, error) {
	resp, err := r.svc.Projects.TestIamPermissions("projects/"+project, &crm.TestIamPermissionsRequest{Permissions: permissions}).Context(ctx).Do()
	if err != nil {
		return nil, err
	}
	return resp.Permissions, nil
}

// permissionTypes maps each permission to the resource types it serves.
var permissionTypes = buildPermissionTypes()

func buildPermissionTypes() map[string]string {
	types := map[string]string{
		permissionSearchAssets:         "every type but instances, disks and buckets",
		"compute.instances.list":       ResourceTypeInstance,
		"compute.disks.list":           ResourceTypeDisk,
		"storage.buckets.list":         ResourceTypeBucket,
		"compute.snapshots.list":       "the source_volume parent of google_compute_snapshot",
		"compute.zoneOperations.get":   "zonal Compute Engine resources",
		"compute.regionOperations.get": "regional Compute Engine resources",
		"compute.globalOperations.get": "global Compute Engine resources",
	}
	for _, k := range catalog {
		types[k.Get], types[k.Update] = k.Type, k.Type
	}
	return types
}

// CheckAccess asks the project which of the permissions scan (and with
// write, apply) needs the identity holds. Project-level grants, inherited
// ones and custom roles are all counted; IAM conditions and deny policies
// that depend on the resource are not.
func (p *Provider) CheckAccess(ctx context.Context, write bool) (provider.AccessReport, error) {
	if p.permissions == nil {
		return provider.AccessReport{Unchecked: "no permission tester"}, nil
	}
	needed := slices.Clone(scanPermissions)
	if write {
		needed = append(needed, applyPermissions...)
	}
	allowed, err := p.permissions.TestPermissions(ctx, p.project, needed)
	if err != nil {
		return provider.AccessReport{}, provider.NewProviderError(providerName, "test_iam_permissions", p.project, err)
	}

	var denied []string
	for _, perm := range needed {
		if !slices.Contains(allowed, perm) {
			denied = append(denied, perm)
		}
	}
	slices.Sort(denied)
	return provider.AccessReport{Checked: len(needed), Denied: denied, Impact: accessImpact(denied)}, nil
}

// accessImpact says what the denied permissions cost, one line per command.
func accessImpact(denied []string) []string {
	var skipped, unwritable []string
	for _, perm := range denied {
		what := permissionTypes[perm]
		target := &unwritable
		if strings.HasSuffix(perm, ".list") || perm == permissionSearchAssets {
			target = &skipped
		}
		if !slices.Contains(*target, what) {
			*target = append(*target, what)
		}
	}
	var impact []string
	if len(skipped) > 0 {
		slices.Sort(skipped)
		impact = append(impact, fmt.Sprintf("scan skips: %s", strings.Join(skipped, ", ")))
	}
	if len(unwritable) > 0 {
		slices.Sort(unwritable)
		impact = append(impact, fmt.Sprintf("apply fails for: %s", strings.Join(unwritable, ", ")))
	}
	return impact
}
